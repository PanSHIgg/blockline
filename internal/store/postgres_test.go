package store

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestPostgresRoundTrip(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to an empty, disposable PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	status, err := st.Status(ctx)
	if err != nil || status.BlockCount != 0 || status.EventCount != 0 {
		t.Fatalf("requires an empty test database: %+v, %v", status, err)
	}
	if _, found, err := st.LastIndexedBlock(ctx); err != nil || found {
		t.Fatalf("test database already has a checkpoint: %v, %v", found, err)
	}

	const start uint64 = 1_768_000_000
	blocks := []Block{{Number: 10, Hash: "0xA", Timestamp: start}, {Number: 11, Hash: "0xB", Timestamp: start + 12}}
	logs := []RawLog{{BlockNumber: 10, LogIndex: 1, TopicsJSON: `["0xa"]`}}
	events := []Event{
		{ProjectID: "aave", EventType: "supply", BlockNumber: 10, BlockTime: start,
			LogIndex: 1, TxHash: "0xtx1", Actor: "0xA", Counterparty: "0xb", ReferenceSymbol: "USDC", ReferenceAmount: 2},
		{ProjectID: "aave", EventType: "supply", BlockNumber: 10, BlockTime: start,
			LogIndex: 2, TxHash: "0xtx1", Actor: "0xb", Counterparty: "0xb", ReferenceSymbol: "USDC", ReferenceAmount: 4},
		{ProjectID: "aave", EventType: "borrow", BlockNumber: 11, BlockTime: start + 12,
			LogIndex: 1, TxHash: "0xtx2", Actor: "0xc", Counterparty: zeroAddress, ReferenceSymbol: "WETH", ReferenceAmount: 5},
	}
	for range 2 {
		if err := st.SaveRange(ctx, blocks, logs, events, 11); err != nil {
			t.Fatalf("write idempotent batch: %v", err)
		}
	}
	window := Window{Since: start, Until: start + 12}
	err = st.Snapshot(ctx, func(r *Reader) error {
		stats, err := r.ProjectStats(ctx, "aave", window, "")
		if err != nil || stats.EventCount != 3 || stats.TxCount != 2 || stats.ActiveAddresses != 3 ||
			stats.VolumeUnit != "mixed" || stats.Volume != 0 {
			t.Fatalf("unexpected mixed summary: %+v, %v", stats, err)
		}
		addresses, err := r.TopAddresses(ctx, "aave", window, "usdc", 5)
		if err != nil || len(addresses) != 2 || addresses[0].Address != "0xb" || addresses[0].EventCount != 2 {
			t.Fatalf("unexpected participant ranking: %+v, %v", addresses, err)
		}
		series, err := r.Timeseries(ctx, "aave", "volume", "hour", window, "")
		if err != nil || len(series) != 0 {
			t.Fatalf("mixed asset volume leaked into chart: %+v, %v", series, err)
		}
		series, err = r.Timeseries(ctx, "aave", "volume", "hour", window, "usdc")
		if err != nil || len(series) != 1 || series[0].Value != 6 {
			t.Fatalf("unexpected single asset volume: %+v, %v", series, err)
		}
		series, err = r.Timeseries(ctx, "aave", "txs", "hour", window, "")
		if err != nil || len(series) != 1 || series[0].Value != 2 {
			t.Fatalf("transactions are not deduplicated: %+v, %v", series, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	backfill := []Event{
		{ProjectID: "gondi", EventType: "loan_originated", BlockNumber: 11, BlockTime: start + 12,
			LogIndex: 2, TxHash: "0xtx3", ReferenceSymbol: "WETH", ReferenceAmount: 2},
		{ProjectID: "gondi", EventType: "loan_repaid", BlockNumber: 11, BlockTime: start + 12,
			LogIndex: 3, TxHash: "0xtx4", AmountRaw: "2200000000000000000"},
	}
	saved, err := st.StoredBlocks(ctx, 11, 11)
	if err != nil || len(saved) != 1 {
		t.Fatalf("read existing backfill block: %+v, %v", saved, err)
	}
	for range 2 {
		if err := st.SaveProjectRange(ctx, "gondi", 11, saved, nil, backfill); err != nil {
			t.Fatal(err)
		}
	}
	if stats, err := st.ProjectStats(ctx, "gondi", window, ""); err != nil || stats.EventCount != 2 ||
		stats.VolumeUnit != "WETH" || stats.Volume != 2 {
		t.Fatalf("repayment without currency must not hide or inflate origination volume: %+v, %v", stats, err)
	}
	if first, err := st.ProjectStart(ctx, "gondi"); err != nil || first != start+12 {
		t.Fatalf("backfill should establish project coverage: %d, %v", first, err)
	}
	if block, found, err := st.LastIndexedBlock(ctx); err != nil || !found || block != 11 {
		t.Fatalf("backfill moved the global checkpoint: %d, %v, %v", block, found, err)
	}
	if err := st.DeleteFromBlock(ctx, 11); err != nil {
		t.Fatal(err)
	}
	status, err = st.Status(ctx)
	if err != nil || status.BlockCount != 1 || status.RawLogCount != 1 || status.EventCount != 2 ||
		status.LastIndexedBlock != 10 {
		t.Fatalf("reorg did not remove dependent rows: %+v, %v", status, err)
	}
	if block, found, err := st.LastIndexedBlock(ctx); err != nil || !found || block != 10 {
		t.Fatalf("reorg checkpoint is wrong: %d, %v, %v", block, found, err)
	}
	if first, err := st.ProjectStart(ctx, "gondi"); err != nil || first != 0 {
		t.Fatalf("reorg should clear coverage that only existed after rollback: %d, %v", first, err)
	}
}
