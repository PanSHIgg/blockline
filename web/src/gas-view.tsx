import { useCallback, useEffect, useState } from 'react'
import { Area, CartesianGrid, ComposedChart, Line, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { integer, percent, utc } from './data'
import { ExplorerLink, Icon, Mark } from './icons'
import './gas-view.css'

type Priority = 'low' | 'normal' | 'fast'
interface Quote { id: Priority; tipGwei: number; priceGwei: number }
interface GasPoint { block: number; baseFeeGwei: number; standardGwei?: number; samples: number }
interface GasSnapshot {
  block: number
  blockTime: number
  fetchedAt: number
  baseFeeGwei: number
  gasUsedRatio: number
  quotes: Quote[]
  points: GasPoint[]
  ethUsd?: number
  priceTime?: number
  stale: boolean
}

const priorities: { id: Priority; label: string; percentile: string }[] = [
  { id: 'low', label: '经济', percentile: 'P10' },
  { id: 'normal', label: '标准', percentile: 'P50' },
  { id: 'fast', label: '快速', percentile: 'P90' },
]

const operations = [
  { name: 'ETH 转账', detail: '普通地址，不触发合约', gas: 21000, mark: 'ethereum' },
  { name: 'ERC-20 转账', detail: '典型代币 transfer', gas: 65000, mark: 'usdc' },
  { name: 'ERC-20 授权', detail: '典型代币 approve', gas: 45000, mark: 'usdt' },
  { name: 'Uniswap 兑换', detail: '单跳 Swap，不含单独授权', gas: 175000, mark: 'uniswap' },
  { name: 'Aave 存入', detail: '单资产 Supply，不含授权', gas: 250000, mark: 'aave' },
  { name: 'ERC-721 转账', detail: '单个 NFT，不含接收方额外逻辑', gas: 85000, mark: '' },
  { name: 'NFT 铸造', detail: '单个 NFT，不含铸造售价', gas: 150000, mark: '' },
]

const usd = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 2 })
const blank = '\u2014'
function gwei(value: number) {
  if (value === 0) return '0'
  return value < .000001 ? '<0.000001' : value.toLocaleString('en-US', { maximumFractionDigits: 6 })
}
function eth(value: number) {
  return value > 0 && value < .0000000001 ? '<0.0000000001' : value.toLocaleString('en-US', { maximumFractionDigits: 10 })
}
function dollars(value: number) {
  if (value > 0 && value < .0001) return '<$0.0001'
  return value < .01 && value > 0 ? `$${value.toFixed(4)}` : usd.format(value)
}

function GasTrend({ snapshot }: { snapshot: GasSnapshot }) {
  const [short, setShort] = useState(false)
  const points = short ? snapshot.points.filter(p => p.block + p.samples > snapshot.block - 300) : snapshot.points
  const samples = points.reduce((count, point) => count + point.samples, 0)
  const chart = points.map(point => ({ ...point, center: point.block + (point.samples - 1) / 2 }))
  return (
    <section className="sheet gas-trend" aria-labelledby="gas-trend-title">
      <header className="gas-sheet-head">
        <div><p className="micro report-index">01 / FEE HISTORY</p><h2 id="gas-trend-title" className="section-title">Gas 价格走势</h2></div>
        <div className="segments" role="group" aria-label="Gas 图表范围">
          <button type="button" aria-pressed={short} onClick={() => setShort(true)}>约 1 小时</button>
          <button type="button" aria-pressed={!short} onClick={() => setShort(false)}>约 6 小时</button>
        </div>
      </header>
      <ul className="gas-key" aria-label="图例">
        <li><span aria-hidden="true" />标准价（含 P50 优先费）</li>
        <li><span aria-hidden="true" />基础费</li>
      </ul>
      <div className="gas-chart">
        <ResponsiveContainer width="100%" height="100%" minWidth={0}>
          <ComposedChart data={chart} margin={{ top: 8, right: 36, bottom: 4, left: 2 }} accessibilityLayer>
            <CartesianGrid vertical={false} stroke="var(--chart-line)" />
            <XAxis dataKey="center" type="number" domain={['dataMin', 'dataMax']} tickCount={5}
              tickFormatter={value => integer.format(Math.round(value))}
              tickLine={false} axisLine={false} tickMargin={10} minTickGap={20}
              tick={{ fill: 'var(--muted)', fontSize: 11 }} />
            <YAxis width={58} domain={[0, 'auto']} tickCount={5} tickFormatter={gwei} tickMargin={8}
              tickLine={false} axisLine={false} tick={{ fill: 'var(--muted)', fontSize: 11 }} />
            <Tooltip isAnimationActive={false} cursor={{ stroke: 'var(--chart-cursor)', strokeDasharray: '3 3' }}
              content={({ active, payload }) => {
                const point = payload?.[0]?.payload as GasPoint | undefined
                return active && point ? (
                  <div className="chart-tooltip">
                    <p className="mono">#{integer.format(point.block)} 至 #{integer.format(point.block + point.samples - 1)}</p>
                    {point.standardGwei !== undefined && <p>标准价 <strong className="mono">{gwei(point.standardGwei)} Gwei</strong></p>}
                    <p>基础费 <strong className="mono">{gwei(point.baseFeeGwei)} Gwei</strong></p>
                  </div>
                ) : null
              }} />
            <Area dataKey="baseFeeGwei" name="基础费" type="linear" stroke="var(--chart-cursor)" strokeDasharray="4 3"
              strokeWidth={1.4} fill="var(--chart-fill)" fillOpacity={1} dot={chart.length === 1}
              isAnimationActive={false} />
            <Line dataKey="standardGwei" name="标准价" type="linear" stroke="var(--accent)"
              strokeWidth={1.8} dot={chart.length === 1} isAnimationActive={false} />
          </ComposedChart>
        </ResponsiveContainer>
      </div>
      <div className="sheet-foot"><span>已采样 {integer.format(samples)} 个区块 · 每 15 个区块取均值</span><span className="mono">Gwei / 区块</span></div>
    </section>
  )
}

export default function GasView() {
  const [priority, setPriority] = useState<Priority>('normal')
  const [snapshot, setSnapshot] = useState<GasSnapshot>()
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState(false)
  const [custom, setCustom] = useState('')
  const [revision, setRevision] = useState(0)

  const refresh = useCallback(() => setRevision(value => value + 1), [])
  useEffect(() => {
    const controller = new AbortController()
    async function load() {
      setBusy(true)
      try {
        const response = await fetch('/api/gas', { signal: controller.signal, cache: 'no-store' })
        if (!response.ok) throw new Error(`Gas RPC: ${response.status}`)
        const data: GasSnapshot = await response.json()
        if (!controller.signal.aborted) {
          setSnapshot(data)
          setFailed(false)
        }
      } catch {
        if (!controller.signal.aborted) setFailed(true)
      } finally {
        if (!controller.signal.aborted) setBusy(false)
      }
    }
    void load()
    const timer = window.setInterval(() => { if (!document.hidden) void load() }, 65000)
    return () => { controller.abort(); window.clearInterval(timer) }
  }, [revision])

  const quote = snapshot?.quotes.find(item => item.id === priority)
  const price = snapshot?.ethUsd
  const selectedLabel = priorities.find(item => item.id === priority)?.label
  const customUnits = custom.trim() ? Number(custom) : 0
  const stale = Boolean(snapshot?.stale || (snapshot && failed))
  const cost = (units: number) => quote ? quote.priceGwei * units / 1e9 : undefined

  function costCells(units: number) {
    const fee = cost(units)
    return <>
      <td className="num mono">{fee === undefined ? blank : eth(fee)}{fee !== undefined && <span className="gas-unit"> ETH</span>}</td>
      <td className="num mono">{fee === undefined || price === undefined ? blank : dollars(fee * price)}</td>
    </>
  }

  return (
    <>
      <div className="masthead frame">
        <div className="masthead-copy">
          <p className="micro masthead-kicker"><span aria-hidden="true" /> CHAIN 1 / FEE MARKET</p>
          <h1><span lang="en">Ethereum</span> <span>Gas 费率</span></h1>
          <p className="masthead-note">看主网基础费走势，估算转账、兑换和 NFT 操作成本。</p>
        </div>
        <div className="checkpoint">
          <p>{stale ? '上次可用区块' : '费率参考区块'}</p>
          <strong className="mono">
            {snapshot ? <ExplorerLink type="block" value={snapshot.block}># {integer.format(snapshot.block)}</ExplorerLink> : blank}
          </strong>
          <p className="mono">{snapshot ? `${utc(snapshot.blockTime, true)} UTC` : '等待主网 RPC'}</p>
        </div>
      </div>
      <main className="frame main-frame" id="main" tabIndex={-1}>
        <div className="gas-toolbar">
          <span className="gas-source"><span className="status-light" data-stale={stale || failed} />
            {stale ? 'RPC 暂不可用 · 显示上次快照' : snapshot ? '主网 RPC · 每分钟更新' : '主网 RPC'}
          </span>
          <button type="button" className="icon-button" aria-label="刷新 Gas 费率" title="刷新 Gas 费率"
            disabled={busy} onClick={refresh}><Icon name="refresh" size={19} /></button>
        </div>
        {failed && !snapshot ? (
          <div className="request-error" role="alert">
            <div><strong>无法读取主网费率</strong><p>请检查网络，或在部署配置中指定 GAS_RPC_URL。</p></div>
            <button type="button" className="retry" onClick={refresh}>重试</button>
          </div>
        ) : null}
        <div className="gas-layout">
          {snapshot ? <GasTrend snapshot={snapshot} /> : (
            <section className="sheet gas-trend" aria-busy={busy}>
              <header className="gas-sheet-head"><div><p className="micro report-index">01 / FEE HISTORY</p>
                <h2 className="section-title">Gas 价格走势</h2></div></header>
              <div className="empty gas-empty"><span className="empty-mark"><Icon name="line" size={22} /></span>
                <strong>{failed ? '暂无主网数据' : '正在读取主网区块'}</strong>
              </div>
            </section>
          )}
          <aside className="sheet gas-quote" aria-labelledby="gas-quote-title">
            <div className="gas-sheet-head"><div><p className="micro report-index">02 / NEXT BLOCK</p>
              <h2 id="gas-quote-title" className="section-title">下一区块估算</h2></div>
              <span className="micro muted">GWEI</span>
            </div>
            <div className="gas-choice" role="group" aria-label="Gas 优先档位">
              {priorities.map(tier => {
                const point = snapshot?.quotes.find(item => item.id === tier.id)
                return <button type="button" key={tier.id} aria-pressed={priority === tier.id} onClick={() => setPriority(tier.id)}>
                  <span><strong>{tier.label}</strong><span className="micro muted">{tier.percentile}</span></span>
                  <span className="mono">{point ? gwei(point.priceGwei) : blank}</span>
                </button>
              })}
            </div>
            <dl className="gas-context">
              <div><dt>预测基础费</dt><dd className="mono">{snapshot ? gwei(snapshot.baseFeeGwei) : blank}</dd></div>
              <div><dt>{selectedLabel}优先费</dt><dd className="mono">{quote ? gwei(quote.tipGwei) : blank}</dd></div>
              <div><dt>参考区块 Gas 使用率</dt><dd className="mono">{snapshot ? percent.format(snapshot.gasUsedRatio) : blank}</dd></div>
              <div><dt>ETH / USD</dt><dd className="mono" title={snapshot?.priceTime ? `${utc(snapshot.priceTime, true)} UTC · Chainlink` : undefined}>
                {price === undefined ? blank : usd.format(price)}
              </dd></div>
            </dl>
          </aside>
        </div>
        <section className="sheet gas-costs" aria-labelledby="gas-cost-title">
          <header className="gas-sheet-head"><div><p className="micro report-index">03 / TRANSACTION COST</p>
            <h2 id="gas-cost-title" className="section-title">常见操作费用</h2></div>
            <span className="gas-selected">{selectedLabel}档{quote ? ` · ${gwei(quote.priceGwei)} Gwei` : ''}</span>
          </header>
          <div className="table-scroll" tabIndex={0} role="region" aria-label="操作费用表格">
            <table>
              <thead><tr><th scope="col">操作</th><th scope="col" className="num">参考 Gas</th>
                <th scope="col" className="num">估算 ETH</th><th scope="col" className="num">约 USD</th></tr></thead>
              <tbody>
                {operations.map(operation => (
                  <tr key={operation.name}>
                    <td><div className="gas-operation"><Mark id={operation.mark} size={22} />
                      <span><strong>{operation.name}</strong><small>{operation.detail}</small></span></div></td>
                    <td className="num mono">{integer.format(operation.gas)}</td>
                    {costCells(operation.gas)}
                  </tr>
                ))}
                <tr>
                  <td><label htmlFor="gas-units" className="gas-custom-label">自定义 Gas 用量</label></td>
                  <td className="num"><input id="gas-units" className="gas-custom mono" inputMode="numeric"
                    value={custom} placeholder="21000" onChange={event => {
                      if (/^\d{0,8}$/.test(event.target.value)) setCustom(event.target.value)
                    }} /></td>
                  {customUnits > 0 ? costCells(customUnits) : <><td className="num mono">{blank}</td><td className="num mono">{blank}</td></>}
                </tr>
              </tbody>
            </table>
          </div>
          <div className="sheet-foot gas-method">
            <p>费用 = 预计 Gas 用量 ×（基础费 + 优先费）。实际消耗取决于合约、路由和链上状态；不保证成交时间。美元换算来自 Chainlink，报价不可用时仅显示 ETH。</p>
          </div>
        </section>
        <footer className="footer"><span className="micro">BLOCKLINE / FEE MARKET</span>
          <p>历史标准价用各区块的基础费加 P50 优先费；下一区块的档位使用近期区块对应分位数的中值。此页与项目索引断点独立。</p></footer>
      </main>
    </>
  )
}
