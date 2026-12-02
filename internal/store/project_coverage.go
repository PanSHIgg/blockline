package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func projectStartKey(projectID string) string { return "project_start:" + projectID }

const saveProjectStart = `INSERT INTO meta(key,value) VALUES($1,$2)
	ON CONFLICT(key) DO UPDATE SET value=LEAST(meta.value::bigint, excluded.value::bigint)::text`

func (r *Reader) ProjectStart(ctx context.Context, projectID string) (uint64, error) {
	var timestamp uint64
	err := r.q.QueryRow(ctx, `
		SELECT COALESCE((SELECT b.timestamp FROM blocks b WHERE b.number = (
		  SELECT value::bigint FROM meta WHERE key = $1
		)), 0)`, projectStartKey(projectID)).Scan(&timestamp)
	return timestamp, err
}

func (s *Store) StoredBlocks(ctx context.Context, from, to uint64) ([]Block, error) {
	rows, err := s.pool.Query(ctx, `SELECT number, hash, parent_hash, timestamp
		FROM blocks WHERE number BETWEEN $1 AND $2 ORDER BY number`, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Block, error) {
		var block Block
		err := row.Scan(&block.Number, &block.Hash, &block.ParentHash, &block.Timestamp)
		return block, err
	})
}
