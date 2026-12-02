# Blockline · Ethereum DeFi Indexer

**简体中文** | [English](i18n/README.en.md)

以太坊主网链上活动索引与研究台。Go 索引器从 RPC 读取区块头与事件日志，标准化后写入 PostgreSQL；前端用 React + Tailwind CSS + Recharts 展示趋势、事件分布、活跃地址与事件明细，支持筛选、深链分享和 CSV 导出，并内置独立的 Gas 费率追踪器。

![链上活动看板](assets/overview.png)

![Gas 费率追踪](assets/gas-tracker.png)

![移动端视图](assets/mobile.png)

## 覆盖范围

- USDT / USDC 主网 ERC-20 转账
- Uniswap V2 / V3 USDC/WETH 池兑换事件
- Aave V3 核心池 Supply / Withdraw / Borrow / Repay / LiquidationCall
- OpenSea Seaport 1.6 上可归因的 ERC-721 / ERC-1155 挂单与报价成交
- Gas：基础费、优先费、低 / 标准 / 快速三档价格，以及常见链上操作的成本估算

## 启动

依赖：Go、Node.js、PostgreSQL（或使用 Docker Compose）。

```bash
# 1. 构建前端
cd web
npm ci
npm run build
cd ..

# 2. 构建后端（内嵌前端产物）
go build -tags embed_ui -o bin/defi-indexer ./cmd/defi-indexer

# 3. 配置环境变量（也可以写入 .env）
export DATABASE_URL="postgres://defi:password@localhost:5432/defi?sslmode=disable"
export ETH_RPC_URL="https://your-ethereum-mainnet-rpc"

# 4. 初始化数据库并启动
./bin/defi-indexer -mode init   # 初始化表结构
./bin/defi-indexer -mode all    # API + 前端 + 索引器，监听 :18080
```

其他常用方式：

```bash
./bin/defi-indexer -mode serve  # 只启动 API 和前端，不索引
cd web && npm run dev           # 前端开发模式，API 代理到 18080

go test ./...                   # 运行测试
```

Docker Compose 一键启动 PostgreSQL、看板和索引器：

```bash
cp .env.example .env   # 填写 POSTGRES_PASSWORD；需要持续索引再填 ETH_RPC_URL
docker compose --profile indexer up -d --build
```

打开 <http://localhost:18080>。
