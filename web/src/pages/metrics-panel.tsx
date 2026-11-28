import { useMemo, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { useFetch } from '@/lib/use-fetch'

interface Series { pod: string; points: { t: number; v: number }[] }

// Categorical slots in fixed order (validated reference palette). Lines per pod; >8 pods fold.
const LIGHT = ['#2a78d6', '#eb6834', '#1baf7a', '#eda100', '#e87ba4', '#008300', '#6250d6', '#e34948']
const DARK = ['#3987e5', '#d95926', '#199e70', '#c98500', '#d55181', '#008300', '#9085e9', '#e66767']
const MAX_SERIES = 8

const metrics = [
  { key: 'cpu', title: 'CPU（核）', fmt: (v: number) => v < 0.1 ? `${(v * 1000).toFixed(0)}m` : v.toFixed(2) },
  { key: 'memory', title: '内存', fmt: (v: number) => v >= 1 << 30 ? `${(v / (1 << 30)).toFixed(2)} GiB` : `${(v / (1 << 20)).toFixed(0)} MiB` },
  { key: 'restarts', title: '重启次数（每 5 分钟）', fmt: (v: number) => v.toFixed(0) },
] as const

const ranges = ['1h', '6h', '24h', '168h'] as const
const rangeLabel: Record<string, string> = { '1h': '1 小时', '6h': '6 小时', '24h': '1 天', '168h': '7 天' }

const W = 640, H = 180, PAD = { l: 56, r: 12, t: 10, b: 22 }

function LineChart({ series, fmt }: { series: Series[]; fmt: (v: number) => string }) {
  const ref = useRef<SVGSVGElement>(null)
  const [hover, setHover] = useState<number | null>(null)
  const dark = document.documentElement.classList.contains('dark')
  const colors = dark ? DARK : LIGHT
  const shown = series.slice(0, MAX_SERIES)

  const { xs, x, y, yMax } = useMemo(() => {
    const xs = [...new Set(shown.flatMap((s) => s.points.map((p) => p.t)))].sort((a, b) => a - b)
    const t0 = xs[0] ?? 0, t1 = xs[xs.length - 1] ?? 1
    const yMax = Math.max(...shown.flatMap((s) => s.points.map((p) => p.v)), 0) || 1
    const x = (t: number) => PAD.l + ((t - t0) / (t1 - t0 || 1)) * (W - PAD.l - PAD.r)
    const y = (v: number) => H - PAD.b - (v / yMax) * (H - PAD.t - PAD.b)
    return { xs, x, y, yMax }
  }, [shown])

  if (xs.length === 0) return <p className="py-6 text-center text-sm text-muted-foreground">暂无数据</p>

  function onMove(e: React.PointerEvent) {
    const r = ref.current!.getBoundingClientRect()
    const px = ((e.clientX - r.left) / r.width) * W
    let best = 0
    xs.forEach((t, i) => { if (Math.abs(x(t) - px) < Math.abs(x(xs[best]) - px)) best = i })
    setHover(best)
  }
  const ht = hover != null ? xs[hover] : null
  const time = (t: number) => new Date(t * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })

  return (
    <div className="relative">
      <svg ref={ref} viewBox={`0 0 ${W} ${H}`} className="w-full touch-none" role="img"
        onPointerMove={onMove} onPointerLeave={() => setHover(null)}>
        {[0, 0.5, 1].map((f) => (
          <g key={f}>
            <line x1={PAD.l} x2={W - PAD.r} y1={y(yMax * f)} y2={y(yMax * f)} className="stroke-border" strokeWidth={1} />
            <text x={PAD.l - 6} y={y(yMax * f) + 4} textAnchor="end" className="fill-muted-foreground text-[10px]">{fmt(yMax * f)}</text>
          </g>
        ))}
        {[xs[0], xs[Math.floor(xs.length / 2)], xs[xs.length - 1]].map((t, i) => (
          <text key={i} x={x(t)} y={H - 6} textAnchor={i === 0 ? 'start' : i === 2 ? 'end' : 'middle'}
            className="fill-muted-foreground text-[10px]">{time(t)}</text>
        ))}
        {shown.map((s, i) => (
          <polyline key={s.pod} fill="none" stroke={colors[i]} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round"
            points={s.points.map((p) => `${x(p.t)},${y(p.v)}`).join(' ')} />
        ))}
        {ht != null && (
          <g>
            <line x1={x(ht)} x2={x(ht)} y1={PAD.t} y2={H - PAD.b} className="stroke-muted-foreground" strokeWidth={1} />
            {shown.map((s, i) => {
              const p = s.points.find((p) => p.t === ht)
              return p && <circle key={s.pod} cx={x(p.t)} cy={y(p.v)} r={4} fill={colors[i]} className="stroke-background" strokeWidth={2} />
            })}
          </g>
        )}
      </svg>
      {ht != null && (
        <div className="pointer-events-none absolute top-0 z-10 rounded-md border bg-popover px-2 py-1 text-xs shadow"
          style={{ left: `${(x(ht) / W) * 100}%`, transform: x(ht) > W / 2 ? 'translateX(calc(-100% - 8px))' : 'translateX(8px)' }}>
          <div className="text-muted-foreground">{time(ht)}</div>
          {shown.map((s, i) => {
            const p = s.points.find((p) => p.t === ht)
            return p && (
              <div key={s.pod} className="flex items-center gap-2">
                <span className="inline-block size-2 rounded-full" style={{ background: colors[i] }} />
                <span className="font-medium">{fmt(p.v)}</span>
                <span className="text-muted-foreground">{s.pod}</span>
              </div>
            )
          })}
        </div>
      )}
      {shown.length > 1 && (
        <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
          {shown.map((s, i) => (
            <span key={s.pod} className="flex items-center gap-1.5">
              <span className="inline-block h-0.5 w-3 rounded" style={{ background: colors[i] }} />{s.pod}
            </span>
          ))}
        </div>
      )}
      {series.length > MAX_SERIES && (
        <p className="mt-1 text-xs text-muted-foreground">仅显示前 {MAX_SERIES} 个 Pod（共 {series.length} 个）</p>
      )}
    </div>
  )
}

function SeriesTable({ series, fmt }: { series: Series[]; fmt: (v: number) => string }) {
  return (
    <table className="w-full text-xs">
      <thead><tr className="text-left text-muted-foreground"><th>Pod</th><th>最新</th><th>最大</th><th>平均</th></tr></thead>
      <tbody>
        {series.map((s) => {
          const vs = s.points.map((p) => p.v)
          return (
            <tr key={s.pod}>
              <td>{s.pod}</td>
              <td>{vs.length ? fmt(vs[vs.length - 1]) : '-'}</td>
              <td>{vs.length ? fmt(Math.max(...vs)) : '-'}</td>
              <td>{vs.length ? fmt(vs.reduce((a, b) => a + b, 0) / vs.length) : '-'}</td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}

function MetricCard({ envBase, metric, range, table }: { envBase: string; metric: typeof metrics[number]; range: string; table: boolean }) {
  const { data, error, loading } = useFetch<Series[]>(`${envBase}/metrics?metric=${metric.key}&range=${range}`)
  return (
    <div className="rounded-lg border p-3">
      <div className="mb-2 text-sm font-medium">{metric.title}</div>
      {error ? <p className="text-sm text-destructive">{error}</p>
        : loading && !data ? <p className="py-6 text-center text-sm text-muted-foreground">加载中…</p>
        : table ? <SeriesTable series={data ?? []} fmt={metric.fmt} />
        : <LineChart series={data ?? []} fmt={metric.fmt} />}
    </div>
  )
}

export function MetricsPanel({ envBase }: { envBase: string }) {
  const [range, setRange] = useState<string>('1h')
  const [table, setTable] = useState(false)
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        {ranges.map((r) => (
          <Button key={r} size="sm" variant={r === range ? 'default' : 'outline'} onClick={() => setRange(r)}>{rangeLabel[r]}</Button>
        ))}
        <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setTable(!table)}>{table ? '图表' : '表格'}</Button>
      </div>
      {metrics.map((m) => <MetricCard key={m.key} envBase={envBase} metric={m} range={range} table={table} />)}
    </div>
  )
}
