package api

import (
	"errors"
	"fmt"
	"net/http"

	"eth-defi-indexer/internal/store"
)

type dashboardWindow struct {
	store.Window
	Hours        int    `json:"hours"`
	CoveredSince uint64 `json:"coveredSince"`
	Interval     string `json:"interval"`
	Pending      bool   `json:"pending,omitempty"`
}

type dashboardReport struct {
	Indexer   store.Coverage          `json:"indexer"`
	Window    dashboardWindow         `json:"window"`
	Stats     store.ProjectStats      `json:"stats"`
	Points    []store.TimeseriesPoint `json:"points"`
	Breakdown []store.BreakdownRow    `json:"breakdown"`
	Addresses []store.TopAddressRow   `json:"addresses"`
	Events    []store.Event           `json:"events"`
}

var errTooManyBuckets = errors.New("choose a coarser interval (maximum 1000 chart buckets)")

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	projectID := defaultString(query.Get("project"), s.cfg.Projects[0].ID)
	var tracked bool
	found := false
	for _, p := range s.cfg.Projects {
		if p.ID == projectID {
			found, tracked = true, p.TracksCoverage()
			break
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, fmt.Errorf("unknown project %q", projectID))
		return
	}
	metric := defaultString(query.Get("metric"), "events")
	if !validMetric(metric) {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unsupported metric %q", metric))
		return
	}
	dimension := defaultString(query.Get("dimension"), "event_type")
	if !validDimension(dimension) {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unsupported dimension %q", dimension))
		return
	}
	interval := defaultString(query.Get("interval"), "auto")
	if _, ok := store.IntervalSeconds(interval); interval != "auto" && !ok {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unsupported interval %q", interval))
		return
	}
	hours, err := hoursFromQuery(r, 24)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	asset := query.Get("asset")
	ctx := r.Context()
	var report dashboardReport
	err = s.store.Snapshot(ctx, func(reader *store.Reader) error {
		coverage, err := reader.Coverage(ctx)
		if err != nil {
			return err
		}
		window := windowEndingAt(hours, coverage.LastIndexedTime)
		covered := max(window.Since, coverage.FirstIndexedTime)
		scope := window
		pending := false
		if tracked {
			start, err := reader.ProjectStart(ctx, projectID)
			if err != nil {
				return err
			}
			pending = start == 0
			if pending {
				covered, scope.Since = window.Until, window.Until+1
			} else {
				covered = max(covered, start)
				scope.Since = covered
			}
		}
		grain := interval
		if grain == "auto" {
			grain = automaticInterval(window.Until - covered)
		}
		step, _ := store.IntervalSeconds(grain)
		if window.Until/step-covered/step+1 > 1000 {
			return errTooManyBuckets
		}
		report.Indexer = coverage
		report.Window = dashboardWindow{Window: window, Hours: hours, CoveredSince: covered, Interval: grain, Pending: pending}
		report.Stats, err = reader.ProjectStats(ctx, projectID, scope, asset)
		if err != nil {
			return err
		}
		report.Points, err = reader.Timeseries(ctx, projectID, metric, grain, scope, asset)
		if err != nil {
			return err
		}
		report.Breakdown, err = reader.Breakdown(ctx, projectID, dimension, scope, asset, 6)
		if err != nil {
			return err
		}
		report.Addresses, err = reader.TopAddresses(ctx, projectID, scope, asset, 8)
		if err != nil {
			return err
		}
		report.Events, err = reader.Events(ctx, projectID, scope, asset, 8, true)
		return err
	})
	if errors.Is(err, errTooManyBuckets) {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func automaticInterval(coverageSeconds uint64) string {
	switch {
	case coverageSeconds <= 6*3600:
		return "minute"
	case coverageSeconds <= 7*86400:
		return "hour"
	default:
		return "day"
	}
}
