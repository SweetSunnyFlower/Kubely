import { useEffect, useRef, useState } from 'react'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { tokenStore, type KubeEvent, type Pod } from '@/lib/api'
import { useFetch } from '@/lib/use-fetch'

function age(iso: string) {
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000)
  if (s < 60) return `${Math.floor(s)}s`
  if (s < 3600) return `${Math.floor(s / 60)}m`
  if (s < 86400) return `${Math.floor(s / 3600)}h`
  return `${Math.floor(s / 86400)}d`
}

function usePolling(reload: () => void, ms = 5000) {
  useEffect(() => {
    const t = setInterval(reload, ms)
    return () => clearInterval(t)
  }, [reload, ms])
}

function PodLogs({ path, container }: { path: string; container: string }) {
  const [follow, setFollow] = useState(true)
  const [previous, setPrevious] = useState(false)
  const [text, setText] = useState('')
  const ref = useRef<HTMLPreElement>(null)
  useEffect(() => {
    const ctl = new AbortController()
    setText('')
    const q = new URLSearchParams({ container, follow: String(follow && !previous), previous: String(previous), tail: '1000' })
    ;(async () => {
      const res = await fetch(`/api/v1${path}?${q}`, { headers: { Authorization: `Bearer ${tokenStore.get()}` }, signal: ctl.signal })
      if (!res.ok) { setText(`(${res.status}) ${(await res.json().catch(() => ({}))).error ?? ''}`); return }
      if (!res.body) return
      const rd = res.body.pipeThrough(new TextDecoderStream()).getReader()
      for (;;) {
        const { value, done } = await rd.read()
        if (done) break
        // Keep the view bounded.
        setText((t) => (t + value).slice(-500_000))
      }
    })().catch(() => {})
    return () => ctl.abort()
  }, [path, container, follow, previous])
  useEffect(() => { if (follow) ref.current?.scrollTo(0, ref.current.scrollHeight) }, [text, follow])
  return (
    <div className="grid gap-2">
      <div className="flex items-center gap-4 text-sm">
        <label className="flex items-center gap-2"><Switch checked={follow} onCheckedChange={setFollow} />实时跟踪</label>
        <label className="flex items-center gap-2"><Switch checked={previous} onCheckedChange={setPrevious} />上一次容器（重启前）</label>
      </div>
      <pre ref={ref} className="h-96 overflow-auto whitespace-pre-wrap rounded-md bg-zinc-950 p-3 text-xs text-zinc-100">{text || '等待日志…'}</pre>
    </div>
  )
}

function PodTerminal({ path }: { path: string }) {
  const el = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!el.current) return
    const term = new Terminal({ fontSize: 13, cursorBlink: true, convertEol: false })
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(el.current)
    fit.fit()
    const proto = location.protocol === 'https:' ? 'wss' : 'ws'
    const ws = new WebSocket(`${proto}://${location.host}/api/v1${path}`, ['kubely', `bearer.${tokenStore.get()}`])
    ws.binaryType = 'arraybuffer'
    const send = (m: object) => ws.readyState === WebSocket.OPEN && ws.send(JSON.stringify(m))
    const resize = () => { fit.fit(); send({ type: 'resize', cols: term.cols, rows: term.rows }) }
    ws.onopen = () => { resize(); term.focus() }
    ws.onmessage = (e) => term.write(new Uint8Array(e.data as ArrayBuffer))
    ws.onclose = () => term.write('\r\n\x1b[90m[连接已断开]\x1b[0m\r\n')
    const sub = term.onData((d) => send({ type: 'stdin', data: d }))
    const ro = new ResizeObserver(resize)
    ro.observe(el.current)
    return () => { ro.disconnect(); sub.dispose(); ws.close(); term.dispose() }
  }, [path])
  return <div ref={el} className="h-96 rounded-md bg-black p-2" />
}

type View = { pod: string; container: string; mode: 'logs' | 'exec' }

const stateVariant = { running: 'secondary', waiting: 'outline', terminated: 'destructive', unknown: 'outline' } as const

export function PodsPanel({ envBase, canExec }: { envBase: string; canExec: boolean }) {
  const { data: pods, error, reload } = useFetch<Pod[]>(`${envBase}/pods`)
  usePolling(reload)
  const [view, setView] = useState<View>()
  const podBase = (v: View) => `${envBase}/pods/${encodeURIComponent(v.pod)}`
  const q = (v: View) => `container=${encodeURIComponent(v.container)}`

  return (
    <div className="grid gap-4">
      {error && <p className="text-sm text-destructive">{error}</p>}
      <Table>
        <TableHeader><TableRow>
          <TableHead>Pod</TableHead><TableHead>状态</TableHead><TableHead>容器</TableHead><TableHead>重启</TableHead>
          <TableHead>CPU / 内存</TableHead><TableHead>发布</TableHead><TableHead>节点</TableHead><TableHead>存活</TableHead><TableHead />
        </TableRow></TableHeader>
        <TableBody>
          {pods?.map((p) => p.containers.map((c, i) => (
            <TableRow key={`${p.name}/${c.name}`} className={view?.pod === p.name && view.container === c.name ? 'bg-muted' : ''}>
              <TableCell className="font-mono text-xs">{i === 0 && p.name}</TableCell>
              <TableCell>{i === 0 && <Badge variant={p.ready ? 'secondary' : 'outline'}>{p.phase}{p.ready ? '' : ' · 未就绪'}</Badge>}</TableCell>
              <TableCell className="text-xs"><Badge variant={stateVariant[c.state]} title={c.image}>{c.name}</Badge>
                {c.reason && <span className="ml-1 text-destructive">{c.reason}</span>}</TableCell>
              <TableCell>{c.restarts}</TableCell>
              <TableCell className="text-xs">{c.cpu ? `${c.cpu} / ${c.memory}` : '-'}</TableCell>
              <TableCell className="text-xs">{i === 0 && (p.release ? `#${p.release}` : '')}{i === 0 && p.revision &&
                <span className="text-muted-foreground"> {p.revision.slice(0, 6)}</span>}</TableCell>
              <TableCell className="text-xs">{i === 0 && p.node}</TableCell>
              <TableCell className="text-xs">{i === 0 && age(p.createdAt)}</TableCell>
              <TableCell className="text-right whitespace-nowrap">
                <Button variant="ghost" size="sm" onClick={() => setView({ pod: p.name, container: c.name, mode: 'logs' })}>日志</Button>
                {canExec && c.state === 'running' &&
                  <Button variant="ghost" size="sm" onClick={() => setView({ pod: p.name, container: c.name, mode: 'exec' })}>终端</Button>}
              </TableCell>
            </TableRow>
          )))}
          {pods?.length === 0 && <TableRow><TableCell colSpan={9} className="text-center text-muted-foreground">没有运行中的 Pod</TableCell></TableRow>}
        </TableBody>
      </Table>
      {view && (
        <div className="grid gap-2">
          <div className="flex items-center gap-2 text-sm">
            <span className="font-medium">{view.mode === 'logs' ? '日志' : '终端'}</span>
            <span className="font-mono text-xs text-muted-foreground">{view.pod} / {view.container}</span>
            <Button className="ml-auto" variant="ghost" size="sm" onClick={() => setView(undefined)}>关闭</Button>
          </div>
          {view.mode === 'logs'
            ? <PodLogs key={`${view.pod}/${view.container}`} path={`${podBase(view)}/logs`} container={view.container} />
            : <PodTerminal key={`${view.pod}/${view.container}`} path={`${podBase(view)}/exec?${q(view)}`} />}
        </div>
      )}
    </div>
  )
}

export function EventsPanel({ envBase }: { envBase: string }) {
  const { data, error, reload } = useFetch<KubeEvent[]>(`${envBase}/events`)
  usePolling(reload, 10000)
  return (
    <>
      {error && <p className="text-sm text-destructive">{error}</p>}
      <Table>
        <TableHeader><TableRow>
          <TableHead>类型</TableHead><TableHead>原因</TableHead><TableHead>对象</TableHead>
          <TableHead>消息</TableHead><TableHead>次数</TableHead><TableHead>最近</TableHead>
        </TableRow></TableHeader>
        <TableBody>
          {data?.map((e, i) => (
            <TableRow key={i}>
              <TableCell><Badge variant={e.type === 'Warning' ? 'destructive' : 'secondary'}>{e.type}</Badge></TableCell>
              <TableCell className="text-xs">{e.reason}</TableCell>
              <TableCell className="font-mono text-xs">{e.object}</TableCell>
              <TableCell className="max-w-xl text-xs whitespace-normal">{e.message}</TableCell>
              <TableCell>{e.count || 1}</TableCell>
              <TableCell className="text-xs">{age(e.lastAt)}</TableCell>
            </TableRow>
          ))}
          {data?.length === 0 && <TableRow><TableCell colSpan={6} className="text-center text-muted-foreground">最近没有事件（K8s 默认保留约 1 小时）</TableCell></TableRow>}
        </TableBody>
      </Table>
    </>
  )
}
