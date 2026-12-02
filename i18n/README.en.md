# Blockline · Ethereum DeFi Indexer

[简体中文](../README.md) | **English**

An indexing and research workbench for Ethereum mainnet activity. A Go indexer reads block headers and event logs over RPC and normalizes them into PostgreSQL; a React + Tailwind CSS + Recharts frontend renders trends, event breakdowns, active addresses and event details — with filters, shareable deep links and CSV export, plus a built-in independent gas fee tracker.

![On-chain activity dashboard](../assets/overview.png)

![Gas fee tracker](../assets/gas-tracker.png)

![Mobile view](../assets/mobile.png)

## Coverage

- USDT / USDC ERC-20 transfers on mainnet
- Uniswap V2 / V3 USDC-WETH pool swap events
- Aave V3 core pool Supply / Withdraw / Borrow / Repay / LiquidationCall
- Attributable OpenSea ERC-721 / ERC-1155 listing and offer sales on Seaport 1.6
- Gas: base fee, priority fee, low / standard / fast tiers, and cost estimates for common on-chain operations

## Getting started

Requirements: Go, Node.js, PostgreSQL (or Docker Compose).

```bash
# 1. Build the frontend
cd web
npm ci
npm run build
cd ..

# 2. Build the backend (embeds the frontend bundle)
go build -tags embed_ui -o bin/defi-indexer ./cmd/defi-indexer

# 3. Configure the environment (a .env file works too)
export DATABASE_URL="postgres://defi:password@localhost:5432/defi?sslmode=disable"
export ETH_RPC_URL="https://your-ethereum-mainnet-rpc"

# 4. Initialize the database and start
./bin/defi-indexer -mode init   # create the schema
./bin/defi-indexer -mode all    # API + frontend + indexer on :18080
```

Other common commands:

```bash
./bin/defi-indexer -mode serve  # API and frontend only, no indexing
cd web && npm run dev           # frontend dev server, API proxied to 18080

go test ./...                   # run tests
```

Or start PostgreSQL, the dashboard and the indexer in one step with Docker Compose:

```bash
cp .env.example .env   # set POSTGRES_PASSWORD; add ETH_RPC_URL for continuous indexing
docker compose --profile indexer up -d --build
```

Open <http://localhost:18080>.
