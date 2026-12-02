package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"time"

	"eth-defi-indexer/internal/config"
	"eth-defi-indexer/internal/gas"
	"eth-defi-indexer/internal/store"
)

type Server struct {
	cfg    *config.Config
	store  *store.Store
	static fs.FS
	mux    *http.ServeMux
	gas    *gas.Tracker
}

func NewServer(cfg *config.Config, st *store.Store, static fs.FS, tracker *gas.Tracker) *Server {
	s := &Server{cfg: cfg, store: st, static: static, mux: http.NewServeMux(), gas: tracker}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes() {
	s.mux.HandleFunc("/api/health", s.handleHealth)
	s.mux.HandleFunc("/api/projects", s.handleProjects)
	s.mux.HandleFunc("/api/dashboard", s.handleDashboard)
	s.mux.HandleFunc("GET /api/gas", s.handleGas)
	s.mux.HandleFunc("/api/overview", s.handleOverview)
	s.mux.HandleFunc("/api/timeseries", s.handleTimeseries)
	s.mux.HandleFunc("/api/breakdown", s.handleBreakdown)
	s.mux.HandleFunc("/api/top-addresses", s.handleTopAddresses)
	s.mux.HandleFunc("/api/events/recent", s.handleRecentEvents)
	s.mux.HandleFunc("/api/events/export.csv", s.handleExportEventsCSV)
	if s.static != nil {
		s.mux.Handle("/", http.FileServer(http.FS(s.static)))
	}
}

func (s *Server) handleGas(w http.ResponseWriter, r *http.Request) {
	if s.gas == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("gas tracker not configured"))
		return
	}
	result, err := s.gas.Read(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("mainnet gas data unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("PostgreSQL is unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "time": time.Now().UTC()})
}

func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"chainId": s.cfg.Chain.ChainID, "projects": s.cfg.Projects, "assets": s.cfg.Assets,
	})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	window, hours, err := windowFromQuery(r, 24)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	type projectOverview struct {
		ID       string             `json:"id"`
		Name     string             `json:"name"`
		Category string             `json:"category"`
		Color    string             `json:"color"`
		Stats    store.ProjectStats `json:"stats"`
	}
	projects := make([]projectOverview, 0, len(s.cfg.Projects))
	var status store.IndexerStatus
	err = s.store.Snapshot(r.Context(), func(reader *store.Reader) error {
		var err error
		status, err = reader.Status(r.Context())
		if err != nil {
			return err
		}
		for _, project := range s.cfg.Projects {
			stats, err := reader.ProjectStats(r.Context(), project.ID, window, "")
			if err != nil {
				return fmt.Errorf("project stats %s: %w", project.ID, err)
			}
			projects = append(projects, projectOverview{
				ID: project.ID, Name: project.Name, Category: project.Category, Color: project.Color, Stats: stats,
			})
		}
		return nil
	})
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"indexer":     status,
		"projects":    projects,
		"windowHours": hours,
	})
}

func (s *Server) handleTimeseries(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project")
	if projectID == "" {
		writeError(w, http.StatusBadRequest, errors.New("project query parameter is required"))
		return
	}
	if !s.projectExists(projectID) {
		writeError(w, http.StatusNotFound, fmt.Errorf("unknown project %q", projectID))
		return
	}
	metric := defaultString(r.URL.Query().Get("metric"), "events")
	if !validMetric(metric) {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unsupported metric %q", metric))
		return
	}
	interval := defaultString(r.URL.Query().Get("interval"), "hour")
	if _, ok := store.IntervalSeconds(interval); !ok {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unsupported interval %q", interval))
		return
	}
	window, _, err := windowFromQuery(r, 24)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	asset := r.URL.Query().Get("asset")
	points, err := s.store.Timeseries(r.Context(), projectID, metric, interval, window, asset)
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"project":  projectID,
		"metric":   metric,
		"interval": interval,
		"asset":    asset,
		"points":   points,
	})
}

func (s *Server) handleBreakdown(w http.ResponseWriter, r *http.Request) {
	projectID := defaultString(r.URL.Query().Get("project"), "aave")
	if !s.projectExists(projectID) {
		writeError(w, http.StatusNotFound, fmt.Errorf("unknown project %q", projectID))
		return
	}
	dimension := defaultString(r.URL.Query().Get("dimension"), "asset")
	if !validDimension(dimension) {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unsupported dimension %q", dimension))
		return
	}
	window, _, err := windowFromQuery(r, 24)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	rows, err := s.store.Breakdown(r.Context(), projectID, dimension, window, r.URL.Query().Get("asset"), limitQuery(r, 20, 100))
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"project": projectID, "dimension": dimension, "rows": rows})
}

func (s *Server) handleTopAddresses(w http.ResponseWriter, r *http.Request) {
	projectID := defaultString(r.URL.Query().Get("project"), "usdt")
	if !s.projectExists(projectID) {
		writeError(w, http.StatusNotFound, fmt.Errorf("unknown project %q", projectID))
		return
	}
	window, _, err := windowFromQuery(r, 24)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	rows, err := s.store.TopAddresses(r.Context(), projectID, window, r.URL.Query().Get("asset"), limitQuery(r, 10, 100))
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"project": projectID, "rows": rows})
}

func (s *Server) handleRecentEvents(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project")
	if projectID != "" && !s.projectExists(projectID) {
		writeError(w, http.StatusNotFound, fmt.Errorf("unknown project %q", projectID))
		return
	}
	window, _, err := windowFromQuery(r, 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	events, err := s.store.Events(r.Context(), projectID, window, r.URL.Query().Get("asset"), limitQuery(r, 50, 200), true)
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) handleExportEventsCSV(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project")
	if projectID != "" && !s.projectExists(projectID) {
		writeError(w, http.StatusNotFound, fmt.Errorf("unknown project %q", projectID))
		return
	}
	window, _, err := windowFromQuery(r, 24)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	events, err := s.store.Events(r.Context(), projectID, window, r.URL.Query().Get("asset"), limitQuery(r, 10000, 50000), false)
	if err != nil {
		serverError(w, r, err)
		return
	}

	filenameProject := projectID
	if filenameProject == "" {
		filenameProject = "all"
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s-events.csv\"", filenameProject))
	writer := csv.NewWriter(w)
	defer writer.Flush()
	_ = writer.Write([]string{
		"project_id", "protocol", "event_type", "block_number", "block_time_utc", "tx_hash", "log_index",
		"contract_address", "actor", "counterparty", "asset_symbol", "amount", "amount_raw",
		"token0_symbol", "token0_amount", "token1_symbol", "token1_amount", "reference_amount", "reference_symbol", "payload_json",
	})
	for _, event := range events {
		_ = writer.Write([]string{
			event.ProjectID,
			event.Protocol,
			event.EventType,
			strconv.FormatUint(event.BlockNumber, 10),
			time.Unix(int64(event.BlockTime), 0).UTC().Format(time.RFC3339),
			event.TxHash,
			strconv.FormatUint(uint64(event.LogIndex), 10),
			event.ContractAddress,
			event.Actor,
			event.Counterparty,
			event.AssetSymbol,
			strconv.FormatFloat(event.Amount, 'f', -1, 64),
			event.AmountRaw,
			event.Token0Symbol,
			strconv.FormatFloat(event.Token0Amount, 'f', -1, 64),
			event.Token1Symbol,
			strconv.FormatFloat(event.Token1Amount, 'f', -1, 64),
			strconv.FormatFloat(event.ReferenceAmount, 'f', -1, 64),
			event.ReferenceSymbol,
			event.PayloadJSON,
		})
	}
}

func (s *Server) projectExists(id string) bool {
	for _, project := range s.cfg.Projects {
		if project.ID == id {
			return true
		}
	}
	return false
}

func windowFromQuery(r *http.Request, defaultHours int) (store.Window, int, error) {
	hours, err := hoursFromQuery(r, defaultHours)
	if err != nil {
		return store.Window{}, 0, err
	}
	until := uint64(time.Now().Unix())
	if raw := r.URL.Query().Get("until"); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 63)
		if err != nil || parsed == 0 {
			return store.Window{}, 0, errors.New("until must be a positive Unix timestamp in seconds")
		}
		until = parsed
	}
	return windowEndingAt(hours, until), hours, nil
}

func windowEndingAt(hours int, until uint64) store.Window {
	if span := uint64(hours) * 3600; hours != 0 && until > span {
		return store.Window{Since: until - span, Until: until}
	}
	return store.Window{Until: until}
}

func hoursFromQuery(r *http.Request, defaultHours int) (int, error) {
	if raw := r.URL.Query().Get("hours"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 24*366 {
			return 0, fmt.Errorf("hours must be between 1 and %d", 24*366)
		}
		return value, nil
	}
	return defaultHours, nil
}

func limitQuery(r *http.Request, fallback, maxLimit int) int {
	if value, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && value > 0 && value <= maxLimit {
		return value
	}
	return fallback
}

func validMetric(metric string) bool {
	return metric == "events" || metric == "txs" || metric == "volume" || metric == "active_addresses"
}

func validDimension(dimension string) bool {
	return dimension == "asset" || dimension == "reference_asset" || dimension == "event_type"
}

func defaultString(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]any{"error": err.Error()})
}

func serverError(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("%s: %v", r.URL.Path, err)
	writeError(w, http.StatusInternalServerError, errors.New("could not query index data"))
}
