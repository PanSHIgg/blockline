CREATE TABLE meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE blocks (
  number BIGINT PRIMARY KEY,
  hash TEXT NOT NULL,
  parent_hash TEXT NOT NULL,
  timestamp BIGINT NOT NULL,
  indexed_at BIGINT NOT NULL
);

CREATE TABLE raw_logs (
  block_number BIGINT NOT NULL REFERENCES blocks(number) ON DELETE CASCADE,
  block_hash TEXT NOT NULL,
  tx_hash TEXT NOT NULL,
  tx_index INTEGER NOT NULL,
  log_index INTEGER NOT NULL,
  address TEXT NOT NULL,
  topic0 TEXT NOT NULL,
  topics_json JSONB NOT NULL,
  data TEXT NOT NULL,
  removed BOOLEAN NOT NULL DEFAULT FALSE,
  PRIMARY KEY (block_number, log_index)
);

CREATE TABLE events (
  project_id TEXT NOT NULL,
  contract_address TEXT NOT NULL,
  protocol TEXT NOT NULL,
  event_type TEXT NOT NULL,
  block_number BIGINT NOT NULL REFERENCES blocks(number) ON DELETE CASCADE,
  block_time BIGINT NOT NULL,
  tx_hash TEXT NOT NULL,
  log_index INTEGER NOT NULL,
  actor TEXT NOT NULL DEFAULT '',
  counterparty TEXT NOT NULL DEFAULT '',
  asset_symbol TEXT NOT NULL DEFAULT '',
  amount DOUBLE PRECISION NOT NULL DEFAULT 0,
  amount_raw TEXT NOT NULL DEFAULT '',
  token0_symbol TEXT NOT NULL DEFAULT '',
  token0_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
  token1_symbol TEXT NOT NULL DEFAULT '',
  token1_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
  reference_amount DOUBLE PRECISION NOT NULL DEFAULT 0,
  reference_symbol TEXT NOT NULL DEFAULT '',
  payload_json JSONB NOT NULL DEFAULT '{}',
  PRIMARY KEY (block_number, log_index)
);

CREATE INDEX events_project_time ON events (project_id, block_time);
CREATE INDEX events_project_asset_time ON events (project_id, upper(reference_symbol), block_time);
CREATE INDEX events_time ON events (block_time);
