import { useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Field, FormDialog } from '@/components/page'
import { api, json, tokenStore, type Build } from '@/lib/api'
import { useFetch } from '@/lib/use-fetch'

const statusLabel: Record<Build['status'], string> = { pending: '排队中', running: '构建中', succeeded: '成功', failed: '失败' }
const statusVariant = { pending: 'outline', running: 'outline', succeeded: 'secondary', failed: 'destructive' } as const

function LogView({ path }: { path: string }) {
  const [text, setText] = useState('')
  const ref = useRef<HTMLPreElement>(null)
  useEffect(() => {
    const ctl = new AbortController()
    setText('')
    ;(async () => {
      const res = await fetch(`/api/v1${path}`, { headers: { Authorization: `Bearer ${tokenStore.get()}` }, signal: ctl.signal })
      if (!res.body) return
      const rd = res.body.pipeThrough(new TextDecoderStream()).getReader()
      for (;;) {
        const { value, done } = await rd.read()
        if (done) break
        setText((t) => t + value)
      }
    })().catch(() => {})
    return () => ctl.abort()
  }, [path])
  useEffect(() => { ref.current?.scrollTo(0, ref.current.scrollHeight) }, [text])
  return <pre ref={ref} className="h-96 overflow-auto rounded-md bg-zinc-950 p-3 text-xs text-zinc-100">{text || '等待日志…'}</pre>
}

export function BuildsPanel({ appBase, canBuild, onRelease }: {
  appBase: string; canBuild: boolean; onRelease: (image: string) => void
}) {
  const { data, reload } = useFetch<Build[]>(`${appBase}/builds`)
  const [selected, setSelected] = useState<number>()
  const [ref, setRef] = useState('')
  const active = data?.some((b) => b.status === 'pending' || b.status === 'running')
  useEffect(() => {
    if (!active) return
    const t = setInterval(reload, 5000)
    return () => clearInterval(t)
  }, [active, reload])

  return (
    <div className="grid gap-4">
      {canBuild && <div className="flex justify-end">
        <FormDialog title="触发构建" submitLabel="构建" trigger={<Button size="sm">触发构建</Button>}
          onSubmit={async () => {
            const b = await api<Build>(`${appBase}/builds`, json('POST', { ref }))
            reload(); setSelected(b.id)
          }}>
          <Field label="分支 / 标签 / Commit" hint="留空则使用默认分支">
            <Input value={ref} onChange={(e) => setRef(e.target.value)} placeholder="main" />
          </Field>
        </FormDialog>
      </div>}
      <Table>
        <TableHeader><TableRow>
          <TableHead>#</TableHead><TableHead>提交</TableHead><TableHead>镜像</TableHead><TableHead>状态</TableHead>
          <TableHead>触发</TableHead><TableHead>时间</TableHead><TableHead />
        </TableRow></TableHeader>
        <TableBody>
          {data?.map((b) => (
            <TableRow key={b.id} className={b.id === selected ? 'bg-muted' : ''}>
              <TableCell>{b.number}</TableCell>
              <TableCell className="max-w-64 truncate text-sm" title={b.commitMessage}>
                <span className="font-mono text-xs">{b.ref} @ {b.commitSha.slice(0, 7)}</span> {b.commitMessage}</TableCell>
              <TableCell className="font-mono text-xs">{b.image}</TableCell>
              <TableCell><Badge variant={statusVariant[b.status]} title={b.message}>{statusLabel[b.status]}</Badge></TableCell>
              <TableCell className="text-xs">{b.trigger === 'webhook' ? 'Webhook' : b.createdByName}</TableCell>
              <TableCell className="text-xs">{new Date(b.createdAt).toLocaleString()}</TableCell>
              <TableCell className="text-right">
                <Button variant="ghost" size="sm" onClick={() => setSelected(b.id)}>日志</Button>
                {b.status === 'succeeded' && canBuild &&
                  <Button variant="ghost" size="sm" onClick={() => onRelease(b.image)}>发布</Button>}
              </TableCell>
            </TableRow>
          ))}
          {data?.length === 0 && <TableRow><TableCell colSpan={7} className="text-center text-muted-foreground">暂无构建</TableCell></TableRow>}
        </TableBody>
      </Table>
      {selected && <LogView path={`${appBase}/builds/${selected}/logs`} />}
    </div>
  )
}

export async function releaseImage(path: string, image: string, done: () => void) {
  if (!window.confirm(`发布 ${image}？`)) return
  try {
    await api(path, json('POST', { image }))
    toast.success('已发布')
    done()
  } catch (e) { toast.error(e instanceof Error ? e.message : String(e)) }
}
