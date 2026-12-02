type GlyphName = 'arrow' | 'download' | 'refresh' | 'line' | 'chevron' | 'stack'

const glyphs: Record<GlyphName, React.ReactNode> = {
  arrow: <path d="M5 15 15 5M7 5h8v8" />,
  download: <path d="M10 3v9m-4-4 4 4 4-4M4 13v4h12v-4" />,
  refresh: <path d="M16 7a6.5 6.5 0 1 0 .5 5.6M16 3v4h-4" />,
  line: <path d="M3 16h14M4 12l4-4 3 2 5-6" />,
  chevron: <path d="m5 8 5 5 5-5" />,
  stack: <path d="m10 3 7 4-7 4-7-4 7-4Zm-7 8 7 4 7-4m-14 4 7 4 7-4" />,
}

export function Icon({ name, size = 16 }: { name: GlyphName; size?: number }) {
  return (
    <svg aria-hidden="true" width={size} height={size} viewBox="0 0 20 20"
      fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      {glyphs[name]}
    </svg>
  )
}

const marks = new Set(['ethereum', 'usdt', 'usdc', 'uniswap', 'aave', 'dai', 'wbtc', 'link', 'gondi', 'opensea'])

export function Mark({ id, size = 27 }: { id: string; size?: number }) {
  const symbol = id.toLowerCase()
  const key = symbol === 'eth' || symbol === 'weth' ? 'ethereum' : symbol
  if (!marks.has(key)) return <span className="mark-fallback"><Icon name="stack" size={size} /></span>
  return <img className="mark" src={`/marks/${key}.svg`} alt="" width={size} height={size} />
}

export function ExplorerLink({
  type, value, children,
}: {
  type: 'tx' | 'address' | 'block'
  value: string | number
  children: React.ReactNode
}) {
  const valid = type === 'block' ? /^\d+$/.test(String(value)) : /^0x[0-9a-fA-F]+$/.test(String(value))
  if (!valid) return <span>{children}</span>
  return (
    <a className="explorer-link" href={`https://etherscan.io/${type}/${value}`} target="_blank"
      rel="noreferrer" title={String(value)}>
      {children}<Icon name="arrow" size={12} />
    </a>
  )
}
