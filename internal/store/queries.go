package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const zeroAddress = "0x0000000000000000000000000000000000000000"
const participantFilter = `address NOT IN ('', '` + zeroAddress + `')`
const oneKnownUnit = `COUNT(DISTINCT NULLIF(reference_symbol, '')) = 1
	AND MIN(NULLIF(reference_symbol, '')) <> 'unknown' AND MIN(NULLIF(reference_symbol, '')) NOT LIKE 'UNKNOWN-%'`
const eventFilter = `($1::text = '' OR e.project_id = $1)
	AND e.block_time BETWEEN $2 AND $3
	AND ($4::text = '' OR upper(e.reference_symbol) = $4)`

type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type Reader struct {
	q queryer
}

type Window struct {
	Since uint64 `json:"since"`
	Until uint64 `json:"until"`
}

func (w Window) args(projectID, asset string) []any {
	return []any{projectID, w.Since, w.Until, strings.ToUpper(asset)}
}

func (r *Reader) Coverage(ctx context.Context) (Coverage, error) {
	var coverage Coverage
	err := r.q.QueryRow(ctx, `
		SELECT COALESCE((SELECT timestamp FROM blocks ORDER BY number LIMIT 1), 0),
		       COALESCE(last.number, 0), COALESCE(last.timestamp, 0)
		FROM (SELECT 1) AS singleton
		LEFT JOIN (SELECT number, timestamp FROM blocks ORDER BY number DESC LIMIT 1) AS last ON true
	`).Scan(&coverage.FirstIndexedTime, &coverage.LastIndexedBlock, &coverage.LastIndexedTime)
	return coverage, err
}

func (r *Reader) Status(ctx context.Context) (IndexerStatus, error) {
	var status IndexerStatus
	coverage, err := r.Coverage(ctx)
	if err != nil {
		return status, err
	}
	status.Coverage = coverage
	err = r.q.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM blocks),
		(SELECT COUNT(*) FROM raw_logs), (SELECT COUNT(*) FROM events)`).
		Scan(&status.BlockCount, &status.RawLogCount, &status.EventCount)
	return status, err
}

func (r *Reader) ProjectStats(ctx context.Context, projectID string, window Window, asset string) (ProjectStats, error) {
	stats := ProjectStats{ProjectID: projectID}
	err := r.q.QueryRow(ctx, `
		WITH scoped AS (
		  SELECT tx_hash, actor, counterparty, reference_amount, reference_symbol, block_time
		  FROM events e WHERE `+eventFilter+`
		)
		SELECT COUNT(*), COUNT(DISTINCT tx_hash), COALESCE(MAX(block_time), 0),
		       CASE WHEN `+oneKnownUnit+` THEN SUM(reference_amount) ELSE 0 END,
		       CASE WHEN `+oneKnownUnit+` THEN MIN(NULLIF(reference_symbol, ''))
		            WHEN COUNT(DISTINCT NULLIF(reference_symbol, '')) > 1 THEN 'mixed'
		            ELSE '' END,
		       ARRAY(SELECT DISTINCT reference_symbol FROM scoped WHERE reference_symbol <> '' ORDER BY 1),
		       (SELECT COUNT(DISTINCT address) FROM scoped
		          CROSS JOIN LATERAL (VALUES (actor), (counterparty)) AS participant(address)
		          WHERE `+participantFilter+`)
		FROM scoped`, window.args(projectID, asset)...).
		Scan(&stats.EventCount, &stats.TxCount, &stats.LatestBlockTime, &stats.Volume,
			&stats.VolumeUnit, &stats.ReferenceUnits, &stats.ActiveAddresses)
	return stats, err
}

func IntervalSeconds(interval string) (uint64, bool) {
	switch interval {
	case "minute":
		return 60, true
	case "hour":
		return 3600, true
	case "day":
		return 86400, true
	}
	return 0, false
}

func (r *Reader) Timeseries(ctx context.Context, projectID, metric, interval string, window Window, asset string) ([]TimeseriesPoint, error) {
	step, ok := IntervalSeconds(interval)
	if !ok {
		return nil, fmt.Errorf("unsupported interval %q", interval)
	}
	const bucket = `e.block_time / $5::bigint * $5::bigint`
	var query string
	switch metric {
	case "events":
		query = `SELECT ` + bucket + ` AS bucket, COUNT(*)::double precision FROM events e WHERE ` + eventFilter +
			` GROUP BY bucket ORDER BY bucket`
	case "txs":
		query = `SELECT ` + bucket + ` AS bucket, COUNT(DISTINCT tx_hash)::double precision FROM events e WHERE ` + eventFilter +
			` GROUP BY bucket ORDER BY bucket`
	case "volume":
		query = `WITH scoped AS (
		  SELECT ` + bucket + ` AS bucket, reference_symbol, reference_amount
		  FROM events e WHERE ` + eventFilter + `
		)
		SELECT bucket, SUM(reference_amount) FROM scoped
		WHERE reference_symbol <> '' AND (SELECT ` + oneKnownUnit + ` FROM scoped)
		GROUP BY bucket ORDER BY bucket`
	case "active_addresses":
		query = `SELECT ` + bucket + ` AS bucket, COUNT(DISTINCT address)::double precision
		FROM events e
		CROSS JOIN LATERAL (VALUES (e.actor), (e.counterparty)) AS participant(address)
		WHERE ` + eventFilter + ` AND ` + participantFilter + `
		GROUP BY bucket ORDER BY bucket`
	default:
		return nil, fmt.Errorf("unsupported metric %q", metric)
	}
	rows, err := r.q.Query(ctx, query, append(window.args(projectID, asset), step)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (TimeseriesPoint, error) {
		var point TimeseriesPoint
		var timestamp int64
		err := row.Scan(&timestamp, &point.Value)
		point.Bucket = time.Unix(timestamp, 0).UTC().Format(time.RFC3339)
		return point, err
	})
}

func (r *Reader) Breakdown(ctx context.Context, projectID, dimension string, window Window, asset string, limit int) ([]BreakdownRow, error) {
	var column string
	switch dimension {
	case "asset":
		column = "asset_symbol"
	case "event_type":
		column = "event_type"
	case "reference_asset":
		column = "reference_symbol"
	default:
		return nil, fmt.Errorf("unsupported dimension %q", dimension)
	}
	rows, err := r.q.Query(ctx, `
		SELECT COALESCE(NULLIF(`+column+`, ''), 'unknown') AS label, COUNT(*) AS event_count,
		       CASE WHEN COUNT(DISTINCT asset_symbol) = 1 AND MIN(asset_symbol) <> ''
		                  AND MIN(asset_symbol) NOT LIKE 'UNKNOWN-%' THEN SUM(amount) ELSE 0 END,
		       CASE WHEN `+oneKnownUnit+` THEN SUM(reference_amount) ELSE 0 END,
		       CASE WHEN `+oneKnownUnit+` THEN MIN(NULLIF(reference_symbol, '')) ELSE '' END
		FROM events e
		WHERE `+eventFilter+`
		GROUP BY label ORDER BY event_count DESC, label LIMIT $5`, append(window.args(projectID, asset), limit)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (BreakdownRow, error) {
		var result BreakdownRow
		err := row.Scan(&result.Label, &result.EventCount, &result.Amount, &result.ReferenceAmount, &result.ReferenceSymbol)
		return result, err
	})
}

func (r *Reader) TopAddresses(ctx context.Context, projectID string, window Window, asset string, limit int) ([]TopAddressRow, error) {
	rows, err := r.q.Query(ctx, `
		SELECT address, COUNT(*) AS event_count,
		       CASE WHEN `+oneKnownUnit+` THEN SUM(reference_amount) ELSE 0 END,
		       CASE WHEN `+oneKnownUnit+` THEN MIN(NULLIF(reference_symbol, '')) ELSE '' END
		FROM events e
		CROSS JOIN LATERAL (VALUES (e.actor), (NULLIF(e.counterparty, e.actor))) AS participant(address)
		WHERE `+eventFilter+` AND `+participantFilter+`
		GROUP BY address ORDER BY event_count DESC, address LIMIT $5`, append(window.args(projectID, asset), limit)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (TopAddressRow, error) {
		var result TopAddressRow
		err := row.Scan(&result.Address, &result.EventCount, &result.ReferenceAmount, &result.ReferenceSymbol)
		return result, err
	})
}

func (r *Reader) Events(ctx context.Context, projectID string, window Window, asset string, limit int, newestFirst bool) ([]Event, error) {
	order := `ORDER BY block_number, log_index`
	if newestFirst {
		order = `ORDER BY block_number DESC, log_index DESC`
	}
	rows, err := r.q.Query(ctx, `
		SELECT project_id, contract_address, protocol, event_type, block_number, block_time, tx_hash, log_index,
		       actor, counterparty, asset_symbol, amount, amount_raw, token0_symbol, token0_amount,
		       token1_symbol, token1_amount, reference_amount, reference_symbol, payload_json::text
		FROM events e
		WHERE `+eventFilter+` `+order+` LIMIT $5`, append(window.args(projectID, asset), limit)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Event, error) {
		var event Event
		err := row.Scan(&event.ProjectID, &event.ContractAddress, &event.Protocol, &event.EventType,
			&event.BlockNumber, &event.BlockTime, &event.TxHash, &event.LogIndex,
			&event.Actor, &event.Counterparty, &event.AssetSymbol, &event.Amount, &event.AmountRaw,
			&event.Token0Symbol, &event.Token0Amount, &event.Token1Symbol, &event.Token1Amount,
			&event.ReferenceAmount, &event.ReferenceSymbol, &event.PayloadJSON)
		return event, err
	})
}
