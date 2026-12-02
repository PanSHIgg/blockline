package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const checkpointKey = "last_indexed_block"
const saveCheckpoint = `INSERT INTO meta(key, value) VALUES($1, $2)
	ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`

//go:embed schema.sql
var schema string

type Store struct {
	*Reader
	pool *pgxpool.Pool
}

func Open(ctx context.Context, databaseURL string) (*Store, error) {
	if databaseURL == "" && os.Getenv("PGHOST") == "" {
		return nil, errors.New("set DATABASE_URL or the PostgreSQL PGHOST/PGUSER/PGDATABASE environment variables")
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		// Parse errors can contain the connection string, including the password.
		return nil, errors.New("invalid PostgreSQL connection configuration")
	}
	cfg.MaxConns = 8
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s := &Store{Reader: &Reader{q: pool}, pool: pool}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("initialize PostgreSQL: %w", err)
	}
	return s, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// The optional indexer and the HTTP service can start at the same time.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(825304751)`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY)`); err != nil {
		return err
	}
	var applied bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = 1)`).Scan(&applied); err != nil {
		return err
	}
	if !applied {
		if _, err := tx.Exec(ctx, schema); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES(1)`); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) Snapshot(ctx context.Context, read func(*Reader) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := read(&Reader{q: tx}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) LastIndexedBlock(ctx context.Context) (uint64, bool, error) {
	var raw string
	err := s.pool.QueryRow(ctx, `SELECT value FROM meta WHERE key = $1`, checkpointKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	number, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("parse checkpoint %q: %w", raw, err)
	}
	return number, true, nil
}

func (s *Store) GetBlockHash(ctx context.Context, number uint64) (string, bool, error) {
	var hash string
	err := s.pool.QueryRow(ctx, `SELECT hash FROM blocks WHERE number = $1`, number).Scan(&hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return hash, err == nil, err
}

func (s *Store) DeleteFromBlock(ctx context.Context, blockNumber uint64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM blocks WHERE number >= $1`, blockNumber); err != nil {
		return fmt.Errorf("roll back from block %d: %w", blockNumber, err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM meta WHERE key LIKE 'project_start:%' AND value::bigint >= $1`, blockNumber); err != nil {
		return err
	}
	var checkpoint uint64
	if blockNumber > 0 {
		checkpoint = blockNumber - 1
	}
	if _, err := tx.Exec(ctx, saveCheckpoint, checkpointKey, strconv.FormatUint(checkpoint, 10)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) SaveRange(ctx context.Context, blocks []Block, rawLogs []RawLog, events []Event, throughBlock uint64) error {
	return s.SaveIndexedRange(ctx, blocks, rawLogs, events, throughBlock, nil)
}

func (s *Store) SaveIndexedRange(ctx context.Context, blocks []Block, rawLogs []RawLog, events []Event, throughBlock uint64, tracked []string) error {
	var from uint64
	if len(blocks) > 0 {
		from = blocks[0].Number
	}
	return s.saveRange(ctx, blocks, rawLogs, events, &throughBlock, tracked, from, nil)
}

func (s *Store) SaveProjectRange(ctx context.Context, projectID string, from uint64, blocks []Block, rawLogs []RawLog, events []Event) error {
	return s.saveRange(ctx, nil, rawLogs, events, nil, []string{projectID}, from, blocks)
}

func (s *Store) saveRange(ctx context.Context, blocks []Block, rawLogs []RawLog, events []Event, checkpoint *uint64, tracked []string, from uint64, expected []Block) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	for _, block := range expected {
		var hash string
		err := tx.QueryRow(ctx, `SELECT hash FROM blocks WHERE number=$1 FOR SHARE`, block.Number).Scan(&hash)
		if err != nil || hash != block.Hash {
			return fmt.Errorf("indexed block %d changed during project backfill", block.Number)
		}
	}
	batch := &pgx.Batch{}
	now := time.Now().Unix()
	for _, block := range blocks {
		batch.Queue(`INSERT INTO blocks(number, hash, parent_hash, timestamp, indexed_at)
			VALUES($1, $2, $3, $4, $5) ON CONFLICT (number) DO NOTHING`,
			block.Number, strings.ToLower(block.Hash), strings.ToLower(block.ParentHash), block.Timestamp, now)
	}
	for _, lg := range rawLogs {
		batch.Queue(`INSERT INTO raw_logs(block_number, block_hash, tx_hash, tx_index, log_index, address, topic0, topics_json, data, removed)
			VALUES($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) ON CONFLICT (block_number, log_index) DO NOTHING`,
			lg.BlockNumber, strings.ToLower(lg.BlockHash), strings.ToLower(lg.TxHash), lg.TxIndex, lg.LogIndex,
			strings.ToLower(lg.Address), strings.ToLower(lg.Topic0), lg.TopicsJSON, lg.Data, lg.Removed)
	}
	for _, event := range events {
		payload := event.PayloadJSON
		if payload == "" {
			payload = "{}"
		}
		batch.Queue(`INSERT INTO events(project_id, contract_address, protocol, event_type,
			block_number, block_time, tx_hash, log_index, actor, counterparty, asset_symbol, amount, amount_raw,
			token0_symbol, token0_amount, token1_symbol, token1_amount, reference_amount, reference_symbol, payload_json)
			VALUES($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
			ON CONFLICT (block_number, log_index) DO NOTHING`,
			event.ProjectID, strings.ToLower(event.ContractAddress), event.Protocol, event.EventType,
			event.BlockNumber, event.BlockTime, strings.ToLower(event.TxHash), event.LogIndex,
			strings.ToLower(event.Actor), strings.ToLower(event.Counterparty), event.AssetSymbol, event.Amount,
			event.AmountRaw, event.Token0Symbol, event.Token0Amount, event.Token1Symbol, event.Token1Amount,
			event.ReferenceAmount, event.ReferenceSymbol, payload)
	}
	if checkpoint != nil {
		batch.Queue(saveCheckpoint, checkpointKey, strconv.FormatUint(*checkpoint, 10))
	}
	for _, projectID := range tracked {
		batch.Queue(saveProjectStart,
			projectStartKey(projectID), strconv.FormatUint(from, 10))
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return fmt.Errorf("save indexed range: %w", err)
	}
	return tx.Commit(ctx)
}
