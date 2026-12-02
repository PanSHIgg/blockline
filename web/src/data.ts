export const ranges = [1, 24, 72, 168, 720] as const
export const metrics = ['volume', 'events', 'txs', 'active_addresses'] as const
export const intervals = ['minute', 'hour', 'day'] as const
export type Range = (typeof ranges)[number]
export type Metric = (typeof metrics)[number]
export type Interval = (typeof intervals)[number]
export type Dimension = 'event_type' | 'reference_asset'

export interface Filters {
  project: string
  hours: Range
  metric?: Metric
  interval: 'auto' | Interval
  asset: string
  dimension: Dimension
}

export interface Project {
  id: string
  name: string
  category: string
  contracts: { address: string; label: string; kind: string }[]
}

export interface Catalog {
  chainId: number
  projects: Project[]
  assets: { address: string; symbol: string }[]
}

export interface Coverage {
  firstIndexedTime: number
  lastIndexedBlock: number
  lastIndexedTime: number
}

export interface DataWindow {
  hours: number
  since: number
  until: number
  coveredSince: number
  interval: Interval
  pending?: boolean
}

export interface ActivityEvent {
  blockNumber: number
  blockTime: number
  eventType: string
  txHash: string
  logIndex: number
  referenceAmount: number
  referenceSymbol: string
  payloadJson: string
}

export interface Dashboard {
  indexer: Coverage
  window: DataWindow
  stats: {
    eventCount: number
    txCount: number
    volume: number
    volumeUnit: string
    activeAddresses: number
    referenceUnits: string[]
  }
  points: { bucket: string; value: number }[]
  breakdown: { label: string; eventCount: number }[]
  addresses: { address: string; eventCount: number }[]
  events: ActivityEvent[]
}

function member<T extends string | number>(values: readonly T[], input: unknown): input is T {
  return values.some(value => value === input)
}

export function initialFilters(): Filters {
  const query = new URLSearchParams(location.search)
  const hours = Number(query.get('hours'))
  const metric = query.get('metric')
  const interval = query.get('interval')
  return {
    project: query.get('project') ?? '',
    hours: member(ranges, hours) ? hours : 24,
    metric: member(metrics, metric) ? metric : undefined,
    interval: member(intervals, interval) ? interval : 'auto',
    asset: query.get('asset') ?? '',
    dimension: query.get('dimension') === 'reference_asset' ? 'reference_asset' : 'event_type',
  }
}

export const integer = new Intl.NumberFormat('en-US')
export const compact = new Intl.NumberFormat('en-US', {
  notation: 'compact',
  maximumFractionDigits: 2,
})
export const decimal = new Intl.NumberFormat('en-US', { maximumFractionDigits: 6 })
export const percent = new Intl.NumberFormat('en-US', {
  style: 'percent',
  maximumFractionDigits: 1,
})

const clock = new Intl.DateTimeFormat('en-GB', {
  timeZone: 'UTC', hour: '2-digit', minute: '2-digit', second: '2-digit',
})

export function utc(unix: number, full = false) {
  if (!unix) return '\u2014'
  const value = clock.format(unix * 1000)
  return full ? `${new Date(unix * 1000).toISOString().slice(0, 10)} ${value}` : value
}

export function amount(value: number) {
  return value !== 0 && Math.abs(value) < 0.000001 ? value.toExponential(2) : decimal.format(value)
}

export function compactAmount(value: number) {
  return Math.abs(value) < 1 ? amount(value) : compact.format(value)
}

export function shortHex(value: string) {
  return value.length > 15 ? `${value.slice(0, 6)}\u2026${value.slice(-5)}` : value
}

export function rangeLabel(hours: number) {
  return hours > 24 ? `${hours / 24}D` : `${hours}H`
}

export const intervalLabel: Record<Interval, string> = { minute: '分钟', hour: '小时', day: '日' }
export const intervalSeconds: Record<Interval, number> = { minute: 60, hour: 3600, day: 86400 }

export function duration(seconds: number) {
  const hours = Math.floor(seconds / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  return [hours ? `${hours} 小时` : '', minutes ? `${minutes} 分钟` : ''].filter(Boolean).join(' ') || '不足 1 分钟'
}

export function assetLabel(value: string) {
  if (!value || value === 'unknown') return '未标记'
  return value.startsWith('UNKNOWN-') ? `未识别 · ${value.slice(8)}` : value
}

export function projectLabel(project: Project) {
  if (project.id === 'usdc' || project.id === 'usdt') return project.id.toUpperCase()
  return project.name
}

export const eventLabels: Record<string, string> = {
  transfer: 'Transfer',
  swap: 'Swap',
  supply: 'Supply',
  withdraw: 'Withdraw',
  borrow: 'Borrow',
  repay: 'Repay',
  liquidation: 'Liquidation',
  liquidation_call: 'Liquidation',
  loan_originated: '新贷款',
  loan_refinanced: '再融资',
  loan_repaid: '还款',
  loan_foreclosed: '收回抵押品',
  loan_liquidated: '清算',
  loan_sent_to_liquidator: '转入清算',
  listing_sale: '挂单成交',
  offer_sale: '报价成交',
}
