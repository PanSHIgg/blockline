import { StrictMode, lazy, Suspense, useEffect, useState, type ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import '@fontsource-variable/manrope/wght.css'
import '@fontsource-variable/newsreader'
import '@fontsource/ibm-plex-mono/latin-400.css'
import '@fontsource/ibm-plex-mono/latin-500.css'
import {
  amount, assetLabel, compactAmount, duration, eventLabels, initialFilters, integer, intervalLabel,
  intervals, intervalSeconds, metrics, percent, projectLabel, rangeLabel, ranges, shortHex, utc,
  type Catalog, type Coverage, type Dashboard, type DataWindow, type Dimension, type Filters, type Metric, type Project,
} from './data'
import { ExplorerLink, Icon, Mark } from './icons'
import './styles.css'

const ActivityChart = lazy(() => import('./activity-chart'))
const GasView = lazy(() => import('./gas-view'))

function useRequest<T>(path: string | null, revision: number) {
  const [result, setResult] = useState<{ path: string; revision: number; data?: T; error?: string }>()
  const [last, setLast] = useState<T>()
  useEffect(() => {
    if (!path) return
    const controller = new AbortController()
    async function load() {
      try {
        const response = await fetch(path!, { signal: controller.signal, cache: 'no-store' })
        if (!response.ok) {
          const detail = await response.json().catch(() => null)
          throw new Error(response.status < 500 && detail?.error ? detail.error : `HTTP ${response.status}`)
        }
        const data = (await response.json()) as T
        if (!controller.signal.aborted) {
          setResult({ path: path!, revision, data })
          setLast(data)
        }
      } catch (error) {
        if (!controller.signal.aborted) {
          setResult({ path: path!, revision, error: error instanceof Error ? error.message : '请求失败' })
        }
      }
    }
    void load()
    return () => controller.abort()
  }, [path, revision])
  return {
    data: result?.path === path ? result.data : undefined,
    stale: last,
    error: result?.path === path && result.revision === revision ? result.error : undefined,
    loading: path !== null && (result?.path !== path || result.revision !== revision),
  }
}

function SiteHeader({ status, state, gasPage = false }: { status?: string; state?: string; gasPage?: boolean }) {
  return (
    <>
      <a href="#main" className="skip-link">跳到数据面板</a>
      <header className="top-bar">
        <div className="frame flex items-center justify-between gap-2">
          <a className="wordmark flex min-w-0 items-center gap-3" href="/" aria-label="Blockline 首页">
            <img src="/blockline.svg" width="36" height="36" alt="" />
            <span>Blockline</span>
            <span className="wordmark-caption">链上研究台</span>
          </a>
          <nav className="site-nav" aria-label="工作台">
            <a href="/" aria-current={gasPage ? undefined : 'page'}>链上活动</a>
            <a href="/?view=gas" aria-current={gasPage ? 'page' : undefined}>Gas 费率</a>
          </nav>
          <div className="header-meta flex shrink-0 items-center gap-3 sm:gap-5">
            <span className="network"><Mark id="ethereum" size={19} /><span>Ethereum <span className="hidden sm:inline">主网</span></span></span>
            {status && <span className="sync-status" data-state={state}>
              <span className="status-light" aria-hidden="true" />
              {status}
            </span>}
          </div>
        </div>
      </header>
    </>
  )
}

function Header({ indexer, loading, error, chainId }: {
  indexer?: Coverage; loading: boolean; error?: string; chainId?: number
}) {
  const hasIndex = Boolean(indexer?.lastIndexedTime)
  return (
    <>
      <SiteHeader status={error ? '连接失败' : hasIndex ? '索引快照' : loading ? '读取中' : '未索引'}
        state={error ? 'error' : hasIndex ? 'saved' : 'idle'} />
      <div className="masthead frame">
        <div className="masthead-copy">
          <p className="micro masthead-kicker"><span aria-hidden="true" /> CHAIN {chainId ?? 1} / ETHEREUM</p>
          <h1><span lang="en">Ethereum</span> <span>链上活动</span></h1>
          <p className="masthead-note">稳定币转账、链上兑换、借贷与 NFT 成交。仅统计已索引合约。</p>
        </div>
        <div className="checkpoint">
          <p>索引至区块</p>
          <strong className="mono">
            {hasIndex && indexer ? (
              <ExplorerLink type="block" value={indexer.lastIndexedBlock}>
                <span className="checkpoint-hash">#</span> {integer.format(indexer.lastIndexedBlock)}
              </ExplorerLink>
            ) : '\u2014'}
          </strong>
          <p className="mono">
            {hasIndex && indexer ? `${utc(indexer.lastIndexedTime, true)} UTC` : '尚无已保存区块'}
          </p>
        </div>
      </div>
    </>
  )
}

function Segments<T extends string | number>({ items, value, onChange, label, className = '' }: {
  items: readonly { value: T; label: string }[]
  value: T
  onChange: (value: T) => void
  label: string
  className?: string
}) {
  return (
    <div className={`segments ${className}`} role="group" aria-label={label}>
      {items.map(item => (
        <button key={item.value} type="button" aria-pressed={item.value === value}
          onClick={() => onChange(item.value)}>{item.label}</button>
      ))}
    </div>
  )
}

function Select({ label, value, onChange, children }: {
  label: string; value: string; onChange: (value: string) => void; children: ReactNode
}) {
  return (
    <span className="select-shell">
      <select aria-label={label} value={value} onChange={event => onChange(event.target.value)}>
        {children}
      </select>
      <Icon name="chevron" size={13} />
    </span>
  )
}

function Empty({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="empty">
      <span className="empty-mark"><Icon name="line" size={22} /></span>
      <strong>{title}</strong>
      {children && <p>{children}</p>}
    </div>
  )
}

const metricNames: Record<Metric, string> = {
  volume: '代币量',
  events: '事件数',
  txs: '去重交易',
  active_addresses: '活跃地址',
}

const metricChoices = metrics.map(value => ({ value, label: metricNames[value] }))
const rangeChoices = ranges.map(value => ({ value, label: rangeLabel(value) }))

function usesAssetFilter(project?: Project) {
  return project?.category === 'lending' || project?.category === 'nft_lending' || project?.category === 'nft_marketplace'
}

function Trend({ project, filters, metric, report, onChange, options, loading }: {
  project: Project; filters: Filters; metric: Metric; report?: Dashboard
  onChange: (changes: Partial<Filters>) => void; options: string[]; loading: boolean
}) {
  const values = report?.stats
  const isMarket = project.category === 'nft_marketplace'
  const unit = metric === 'volume' && values && values.volumeUnit !== 'mixed' ? values.volumeUnit : ''
  const value = metric === 'volume'
    ? unit ? values?.volume : undefined
    : metric === 'events' ? values?.eventCount : metric === 'txs' ? values?.txCount : values?.activeAddresses
  const title = metric === 'volume'
    ? project.category === 'stablecoin' ? '转账量' : project.category === 'dex' ? '参考兑换量'
      : isMarket ? 'NFT 成交额' : project.category === 'nft_lending' ? '新增借款本金' : '资产事件量'
    : metric === 'events' && isMarket ? '成交笔数' : metricNames[metric]
  const window = report?.window
  const span = window ? window.until - window.coveredSince : 0
  return (
    <section className="sheet trend" aria-labelledby="trend-title" aria-busy={loading}>
      <div className="trend-head">
        <div className="min-w-0">
          <p className="micro report-index"><span>01</span><span aria-hidden="true">/</span>{projectLabel(project)}</p>
          <h2 id="trend-title">{title}</h2>
          <p className="headline-number mono" title={value === undefined ? undefined : amount(value)}>
            {value === undefined ? '\u2014' : compactAmount(value)}
            {unit && <span>{unit}</span>}
          </p>
        </div>
        <div className="trend-controls">
          <Segments items={isMarket ? metricChoices.map(item => ({
            ...item, label: item.value === 'volume' ? '成交额' : item.value === 'events' ? '成交笔数' : item.label,
          })) : metricChoices} value={metric} label="图表指标" onChange={value => {
            const preferred = isMarket ? 'ETH' : project.category === 'nft_lending' ? 'WETH' : 'USDC'
            const observed = values?.referenceUnits.filter(symbol => options.includes(symbol))
            const choices = isMarket && observed?.length ? observed : options
            const defaultAsset = choices.includes(preferred) ? preferred : choices[0]
            onChange({
              metric: value,
              asset: value === 'volume' && !filters.asset && usesAssetFilter(project)
                ? defaultAsset ?? '' : filters.asset,
            })
          }} />
          <div className="flex flex-wrap justify-start gap-2 sm:justify-end">
            {options.length > 0 && (
              <Select label={isMarket ? '支付币种' : '参考资产'} value={filters.asset} onChange={asset => onChange({
                asset,
                metric: !asset && usesAssetFilter(project) && metric === 'volume' ? 'events' : metric,
              })}>
                <option value="">{isMarket ? '全部币种' : '全部资产'}</option>
                {options.map(symbol => <option key={symbol} value={symbol}>{assetLabel(symbol)}</option>)}
              </Select>
            )}
            <Select label="时间粒度" value={filters.interval}
              onChange={interval => onChange({ interval: interval as Filters['interval'] })}>
              <option value="auto">自动粒度</option>
              {intervals.map(interval => <option key={interval} value={interval}
                disabled={span > intervalSeconds[interval] * 998 && filters.interval !== interval}>
                按{intervalLabel[interval]}
              </option>)}
            </Select>
          </div>
        </div>
      </div>
      <dl className="summary-strip">
        <div><dt>{isMarket ? '成交' : '事件'}</dt><dd>{values ? integer.format(values.eventCount) : '\u2014'}</dd></div>
        <div><dt>交易</dt><dd>{values ? integer.format(values.txCount) : '\u2014'}</dd></div>
        <div><dt>活跃地址</dt><dd>{values ? integer.format(values.activeAddresses) : '\u2014'}</dd></div>
      </dl>
      <div className="chart-field">
        {!report && loading
          ? <div className="chart-skeleton" role="status"><span className="sr-only">正在读取图表</span></div>
          : report && report.points.length > 0
            ? <Suspense fallback={<div className="chart-skeleton" />}><ActivityChart report={report} unit={unit} /></Suspense>
            : window?.pending
              ? <Empty title="该协议尚未建立覆盖">补录已索引区块，或开启持续索引后查看事件。</Empty>
            : metric === 'volume' && values?.eventCount && !unit
              ? <Empty title={values.volumeUnit === 'mixed' ? '无法合计不同资产' : '没有可汇总的代币量'}>
                选择单一参考资产，或切换到事件数。
              </Empty>
              : <Empty title={window?.until ? '该筛选范围没有事件' : '尚未索引区块'}>
                  {window?.until ? '试试扩大时间窗口或切换参考资产。' : '启动索引器或导入旧数据后，这里会显示活动。'}
                </Empty>}
      </div>
      <div className="sheet-foot">
        <span className="coverage-copy" title={window?.until ? `${utc(window.coveredSince, true)} 至 ${utc(window.until, true)} UTC` : undefined}>
          <span className="coverage-mark" aria-hidden="true" />
          {window?.until && !window.pending ? `已覆盖 ${duration(span)} / ${window.hours} 小时` : '暂无覆盖区块'}
          {window?.until && !window.pending && window.coveredSince > window.since ? <span className="partial-note">部分覆盖</span> : null}
        </span>
        <span className="chart-grain mono">{window ? `按${intervalLabel[window.interval]} / ` : ''}UTC</span>
      </div>
    </section>
  )
}

function SideReport({ project, report, dimension, setDimension }: {
  project: Project; report?: Dashboard; dimension: Dimension; setDimension: (value: Dimension) => void
}) {
  const total = report?.stats.eventCount ?? 0
  const raw = report?.breakdown ?? []
  const top = raw.slice(0, 5)
  const rest = total - top.reduce((count, row) => count + row.eventCount, 0)
  const rows = rest > 0 && top.length ? [...top, { label: '其他', eventCount: rest }] : top
  const isMarket = project.category === 'nft_marketplace'
  const kind = project.category === 'stablecoin' ? 'ERC-20 Transfer' : project.category === 'dex'
    ? 'V2 / V3 · USDC / WETH' : isMarket ? '以太坊主网 · OrderFulfilled'
      : project.category === 'nft_lending' ? 'NFT 抵押借贷 · V3.1 / V3.2' : 'Aave V3 Pool'
  return (
    <aside className="sheet side-report" aria-label="分布和索引范围">
      <section className="side-section" aria-labelledby="distribution-title">
        <div className="flex items-center justify-between gap-2">
          <h2 id="distribution-title" className="section-title">{isMarket ? '成交分布' : '事件分布'}</h2>
          <Select label="分布口径" value={dimension} onChange={value => setDimension(value as Dimension)}>
            <option value="event_type">按类型</option>
            <option value="reference_asset">{isMarket ? '按币种' : '按资产'}</option>
          </Select>
        </div>
        {rows.length
          ? <ul className="distribution">
              {rows.map((row, index) => {
                const share = total ? row.eventCount / total : 0
                const text = dimension === 'event_type' ? eventLabels[row.label] ?? row.label : assetLabel(row.label)
                return (
                  <li key={row.label}>
                    <div className="distribution-label">
                      <span className="flex min-w-0 items-center gap-2">
                        {dimension === 'reference_asset' && row.label !== '其他' && <Mark id={row.label} size={17} />}
                        <span className="truncate" title={row.label}>{text}</span>
                      </span>
                      <span className="mono distribution-count">{integer.format(row.eventCount)}</span>
                    </div>
                    <div className="distribution-bar" aria-hidden="true">
                      <span className={index ? 'secondary-fill' : ''} style={{ width: `${share * 100}%` }} />
                    </div>
                    <p className="distribution-share"><span className="mono">{percent.format(share)}</span> {isMarket ? '的成交' : '的事件'}</p>
                  </li>
                )
              })}
            </ul>
          : <p className="side-empty">{report ? '窗口内没有可分组的事件。' : '等待索引数据。'}</p>}
      </section>
      <section className="side-section scope" aria-labelledby="scope-title">
        <div>
          <h2 id="scope-title" className="section-title">覆盖合约</h2>
          <p className="scope-kind mono">{kind}</p>
        </div>
        <ul className="contract-list">
          {project.contracts.map(contract => (
            <li key={contract.address}>
              <span className="contract-label">{contract.label}</span>
              <span className="mono"><ExplorerLink type="address" value={contract.address}>
                {shortHex(contract.address)}
              </ExplorerLink></span>
            </li>
          ))}
        </ul>
        {isMarket && <p className="scope-note">只统计带 OpenSea 签名区或平台费标记的 NFT 成交。</p>}
      </section>
      <WindowCoverage window={report?.window} />
    </aside>
  )
}

function WindowCoverage({ window }: { window?: DataWindow }) {
  const share = window?.until ? (window.until - window.coveredSince) / (window.hours * 3600) : 0
  return (
    <section className="side-section window-coverage" aria-labelledby="window-title">
      <div className="flex items-center justify-between gap-2">
        <h2 id="window-title" className="section-title">索引窗口</h2><span className="micro muted">UTC</span>
      </div>
      {window?.until && !window.pending ? (
        <>
          <dl className="window-dates">
            <div><dt>起始</dt><dd className="mono">{utc(window.coveredSince, true)}</dd></div>
            <div><dt>截止</dt><dd className="mono">{utc(window.until, true)}</dd></div>
          </dl>
          <div className="coverage-ruler" aria-hidden="true"><span style={{ width: `${share * 100}%` }} /></div>
          <p className="scope-note">覆盖所选窗口的 <span className="mono">{percent.format(share)}</span>，以最新已索引区块为终点。</p>
        </>
      ) : <p className="side-empty">尚无覆盖时间。</p>}
    </section>
  )
}

function OpenSeaItemLink({ payload }: { payload: string }) {
  try {
    const items: unknown = JSON.parse(payload).nfts
    if (!Array.isArray(items) || !items.length) return null
    const item = items[0]
    const contract = item?.contract
    const tokenId = item?.tokenId
    if (typeof contract !== 'string' || typeof tokenId !== 'string' ||
      !/^0x[a-fA-F0-9]{40}$/.test(contract) || !/^\d{1,78}$/.test(tokenId)) return null
    const shortId = tokenId.length > 12 ? `${tokenId.slice(0, 5)}\u2026${tokenId.slice(-4)}` : tokenId
    return (
      <small className="sale-item mono">
        <a href={`https://opensea.io/item/ethereum/${contract}/${tokenId}`} target="_blank" rel="noreferrer"
          title={`在 OpenSea 查看 NFT #${tokenId}`}>#{shortId}</a>
        {items.length > 1 && <span> +{items.length - 1}</span>}
      </small>
    )
  } catch {
    return null
  }
}

function Ledgers({ report, isMarket }: { report?: Dashboard; isMarket: boolean }) {
  const title = isMarket ? '最近成交' : '最近事件'
  return (
    <div className="ledger-layout">
      <section className="sheet ledger" aria-labelledby="events-title">
        <header className="ledger-head">
          <div><p className="micro report-index"><span>02</span> / {isMarket ? 'NFT SALES' : 'EVENT LOG'}</p><h2 id="events-title" className="section-title">{title}</h2></div>
          <span className="ledger-sub">{isMarket ? '所选时间与币种' : '所选时间与资产'}</span>
        </header>
        {report?.events.length ? (
          <div className="table-scroll" tabIndex={0} role="region" aria-label={`${title}表格`}>
            <table>
              <thead><tr><th scope="col">时间 / UTC</th><th scope="col">{isMarket ? '成交 / NFT' : '事件'}</th><th scope="col" className="num">{isMarket ? '成交额' : '参考量'}</th><th scope="col">交易</th></tr></thead>
              <tbody>
                {report.events.map(event => (
                  <tr key={`${event.blockNumber}:${event.logIndex}`}>
                    <td className="mono"><time dateTime={new Date(event.blockTime * 1000).toISOString()}
                      title={`${utc(event.blockTime, true)} UTC`}>{utc(event.blockTime)}</time></td>
                    <td>{eventLabels[event.eventType] ?? event.eventType}
                      {isMarket && <OpenSeaItemLink payload={event.payloadJson} />}
                    </td>
                    <td className="num">
                      <span className="event-amount">
                        {!event.referenceSymbol || event.referenceSymbol.startsWith('UNKNOWN-')
                          ? <span className="muted" title={event.referenceSymbol || undefined}>{event.referenceSymbol ? '未知单位' : '\u2014'}</span>
                          : <><span className="mono" title={amount(event.referenceAmount)}>{compactAmount(event.referenceAmount)}</span>
                              <span className="event-asset"><Mark id={event.referenceSymbol} size={15} />{event.referenceSymbol}</span></>}
                      </span>
                    </td>
                    <td className="mono"><ExplorerLink type="tx" value={event.txHash}>{shortHex(event.txHash)}</ExplorerLink></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : <p className="ledger-none">{report ? isMarket ? '这个窗口还没有成交。' : '这个窗口还没有事件。' : '等待读取事件。'}</p>}
      </section>
      <section className="sheet ledger" aria-labelledby="addresses-title">
        <header className="ledger-head">
          <div><p className="micro report-index"><span>03</span> / PARTICIPANTS</p><h2 id="addresses-title" className="section-title">活跃地址</h2></div>
          <span className="ledger-sub">按参与事件数</span>
        </header>
        {report?.addresses.length ? (
          <table>
            <thead><tr><th scope="col" className="rank-cell">#</th><th scope="col">地址</th><th scope="col" className="num">事件数</th></tr></thead>
            <tbody>
              {report.addresses.map((row, index) => (
                <tr key={row.address}>
                  <td className="rank-cell mono">{String(index + 1).padStart(2, '0')}</td>
                  <td className="mono"><ExplorerLink type="address" value={row.address}>{shortHex(row.address)}</ExplorerLink></td>
                  <td className="num mono">{integer.format(row.eventCount)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : <p className="ledger-none">{report ? '没有参与事件的地址。' : '等待读取地址。'}</p>}
      </section>
    </div>
  )
}

function App() {
  const [filters, setFilters] = useState(initialFilters)
  const [revision, setRevision] = useState(0)
  const catalog = useRequest<Catalog>('/api/projects', revision)
  const projects = catalog.data?.projects
  const project = projects?.find(item => item.id === filters.project)
    ?? (filters.project === 'gondi' ? projects?.find(item => item.id === 'opensea') : undefined)
    ?? projects?.[0]
  const metric = filters.metric ?? (usesAssetFilter(project) ? 'events' : 'volume')
  const query = project ? new URLSearchParams({
    project: project.id,
    hours: String(filters.hours),
    metric,
    interval: filters.interval,
    asset: filters.asset,
    dimension: filters.dimension,
  }).toString() : ''
  const dashboard = useRequest<Dashboard>(query ? `/api/dashboard?${query}` : null, revision)
  const data = dashboard.data
  const error = catalog.error ?? dashboard.error
  const busy = catalog.loading || dashboard.loading
  const refresh = () => setRevision(value => value + 1)

  useEffect(() => {
    if (query) history.replaceState(null, '', `?${query}${location.hash}`)
  }, [query])

  const assetOptions = usesAssetFilter(project) ? Array.from(new Set([
    ...(project?.category === 'nft_marketplace' ? ['ETH', 'WETH'] : []),
    ...(catalog.data?.assets?.map(asset => asset.symbol) ?? []),
    ...(data?.stats.referenceUnits ?? []).filter(value => !value.startsWith('UNKNOWN-')),
    ...(filters.asset ? [filters.asset] : []),
  ])) : []
  const exportHref = project && data?.window.until && data.stats.eventCount ? `/api/events/export.csv?${new URLSearchParams({
    project: project.id, hours: String(filters.hours), until: String(data.window.until),
    asset: filters.asset, limit: '10000',
  })}` : undefined
  const update = (changes: Partial<Filters>) => setFilters(value => ({ ...value, ...changes }))

  return (
    <>
      <Header indexer={dashboard.stale?.indexer} chainId={catalog.data?.chainId} loading={busy} error={error} />
      <main className="frame main-frame" id="main" tabIndex={-1}>
        {project && (
          <div className="query-bar" aria-label="数据筛选">
            <nav className="projects" aria-label="索引项目">
              {catalog.data?.projects.map(item => (
                <button type="button" key={item.id} aria-pressed={item.id === project.id} onClick={() => {
                  if (item.id !== project.id) update({ project: item.id, asset: '', metric: undefined, interval: 'auto' })
                }}>
                  <Mark id={item.id} size={32} /><span>{projectLabel(item)}</span>
                </button>
              ))}
            </nav>
            <div className="window-controls">
              <Segments items={rangeChoices} value={filters.hours} onChange={hours => update({ hours, interval: 'auto' })}
                label="时间窗口" className="range-switch mono" />
              <div className="flex shrink-0 items-center gap-2">
                <button type="button" className="icon-button" aria-label="刷新数据" title="刷新数据"
                  aria-disabled={busy} onClick={() => { if (!busy) refresh() }}>
                  <Icon name="refresh" size={19} />
                </button>
                <a className="csv-button" href={exportHref} aria-disabled={!exportHref}
                  title={exportHref ? '按当前筛选导出，最多 10,000 条' : '没有可导出的事件'}
                  aria-label="导出 CSV" download><Icon name="download" size={16} /><span>导出 <b>CSV</b></span></a>
              </div>
            </div>
          </div>
        )}
        {error && (
          <div className="request-error" role="alert">
            <div><strong>无法读取索引数据</strong><p>{error}。请检查 WSL 中的 Compose 服务后重试。</p></div>
            <button type="button" className="retry" onClick={refresh}>重试</button>
          </div>
        )}
        {project ? (
          <>
            <div className="report-layout">
              <Trend project={project} filters={filters} metric={metric} report={data} onChange={update}
                options={assetOptions} loading={busy} />
              <SideReport project={project} report={data} dimension={filters.dimension}
                setDimension={dimension => update({ dimension })} />
            </div>
            <Ledgers report={data} isMarket={project.category === 'nft_marketplace'} />
          </>
        ) : !error && <div className="sheet"><Empty title={busy ? '正在读取索引项目' : '没有可用的索引项目'} /></div>}
        <footer className="footer">
          <span className="micro">BLOCKLINE / ETHEREUM</span>
          <p>代币量不是美元估值。地址数对收发双方去重，不等于真实用户数。Uniswap 仅覆盖配置的交易池。</p>
        </footer>
      </main>
    </>
  )
}

const gasPage = new URLSearchParams(location.search).get('view') === 'gas'
if (gasPage) document.title = 'Blockline · Ethereum Gas 费率'
createRoot(document.getElementById('root')!).render(
  <StrictMode>
    {gasPage ? <><SiteHeader gasPage /><Suspense fallback={<main className="frame" id="main"><Empty title="正在载入 Gas 工作台" /></main>}>
      <GasView />
    </Suspense></> : <App />}
  </StrictMode>,
)
