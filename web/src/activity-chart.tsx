import { useMemo } from 'react'
import { Area, AreaChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { amount, compactAmount, intervalSeconds, utc, type Dashboard } from './data'

export default function ActivityChart({ report, unit }: { report: Dashboard; unit: string }) {
  const { window, points } = report
  const step = intervalSeconds[window.interval]
  const series = useMemo(() => {
    const values = new Map(points.map(point => [Date.parse(point.bucket) / 1000, point.value]))
    const start = Math.floor(window.coveredSince / step) * step
    const end = Math.floor(window.until / step) * step
    return Array.from({ length: (end - start) / step + 1 }, (_, i) => {
      const time = start + i * step
      return { time, value: values.get(time) ?? 0 }
    })
  }, [points, step, window.coveredSince, window.until])
  const first = series[0].time
  const last = series[series.length - 1].time
  const tickCount = Math.min(series.length, 6)
  const ticks = Array.from({ length: tickCount }, (_, i) => (
    series[tickCount === 1 ? 0 : Math.round(i * (series.length - 1) / (tickCount - 1))].time
  ))
  const spansDays = window.interval === 'day' || last - first > 86400
  const tickText = (ts: number) => spansDays
    ? new Date(ts * 1000).toISOString().slice(5, 10)
    : utc(ts).slice(0, 5)

  return (
    <ResponsiveContainer width="100%" height="100%" minWidth={0}>
      <AreaChart data={series} margin={{ top: 12, right: 10, bottom: 2, left: 2 }} accessibilityLayer>
        <CartesianGrid vertical={false} stroke="var(--chart-line)" />
        <XAxis
          dataKey="time" type="number" domain={first === last ? [first - step, last + step] : [first, last]}
          ticks={ticks} tickFormatter={tickText} tickLine={false} axisLine={false} tickMargin={10}
          minTickGap={20} padding={{ left: 6, right: 14 }} tick={{ fill: 'var(--muted)', fontSize: 11 }}
        />
        <YAxis
          width={56} tickCount={5} tickLine={false} axisLine={false} tickMargin={8}
          tick={{ fill: 'var(--muted)', fontSize: 11 }} tickFormatter={compactAmount}
          domain={[0, 'auto']} allowDecimals={unit !== ''}
        />
        <Tooltip
          isAnimationActive={false} cursor={{ stroke: 'var(--chart-cursor)', strokeDasharray: '3 3' }}
          content={({ active, payload, label }) => active && payload?.length && label !== undefined ? (
            <div className="chart-tooltip">
              <p className="mono">{utc(Number(label), true)} UTC</p>
              <strong className="mono">{amount(Number(payload[0].value))}{unit ? ` ${unit}` : ''}</strong>
            </div>
          ) : null}
        />
        <Area
          name={unit || '数量'} type="linear" dataKey="value" stroke="var(--accent)" strokeWidth={1.75}
          fill="var(--chart-fill)" fillOpacity={1} isAnimationActive={false}
          dot={series.length === 1 ? { r: 4, fill: 'var(--accent)' } : false}
          activeDot={{ r: 4, fill: 'var(--accent)', stroke: 'var(--surface)', strokeWidth: 2 }}
        />
      </AreaChart>
    </ResponsiveContainer>
  )
}
