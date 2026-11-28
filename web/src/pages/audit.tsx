import { useCallback, useEffect, useState } from 'react'
import { PageHeader } from '@/components/page'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, type AuditLog } from '@/lib/api'

const PAGE = 50

/** Audit table. With `base` it shows one project's log (owners); otherwise the global log (admins). */
export function AuditTable({ base }: { base?: string }) {
  const [filters, setFilters] = useState({ action: '', user: '', project: '' })
  const [applied, setApplied] = useState(filters)
  const [rows, setRows] = useState<AuditLog[]>([])
  const [more, setMore] = useState(false)
  const [error, setError] = useState('')

  const load = useCallback(async (before?: number) => {
    const q = new URLSearchParams({ limit: String(PAGE) })
    if (applied.action) q.set('action', applied.action)
    if (applied.user) q.set('user', applied.user)
    if (!base && applied.project) q.set('project', applied.project)
    if (before) q.set('before', String(before))
    try {
      const page = await api<AuditLog[]>(`${base ?? ''}/audit?${q}`)
      setRows((r) => (before ? [...r, ...page] : page))
      setMore(page.length === PAGE)
      setError('')
    } catch (e) {
      setError((e as Error).message)
    }
  }, [applied, base])

  useEffect(() => { load() }, [load])

  return (
    <div className="flex flex-col gap-4">
      <form className="flex flex-wrap gap-2" onSubmit={(e) => { e.preventDefault(); setApplied(filters) }}>
        <Input className="w-48" placeholder="操作前缀，如 release" value={filters.action}
          onChange={(e) => setFilters({ ...filters, action: e.target.value })} />
        <Input className="w-40" placeholder="用户名" value={filters.user}
          onChange={(e) => setFilters({ ...filters, user: e.target.value })} />
        {!base && <Input className="w-40" placeholder="项目" value={filters.project}
          onChange={(e) => setFilters({ ...filters, project: e.target.value })} />}
        <Button type="submit" variant="outline">筛选</Button>
      </form>
      {error && <p className="text-sm text-destructive">{error}</p>}
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>时间</TableHead><TableHead>用户</TableHead><TableHead>操作</TableHead>
            {!base && <TableHead>项目</TableHead>}
            <TableHead>对象</TableHead><TableHead>结果</TableHead><TableHead>IP</TableHead><TableHead>详情</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.length === 0 && (
            <TableRow><TableCell colSpan={8} className="text-center text-muted-foreground">暂无记录</TableCell></TableRow>
          )}
          {rows.map((a) => (
            <TableRow key={a.id}>
              <TableCell className="whitespace-nowrap text-xs">{new Date(a.createdAt).toLocaleString()}</TableCell>
              <TableCell>{a.username || '-'}</TableCell>
              <TableCell className="font-mono text-xs">{a.action}</TableCell>
              {!base && <TableCell>{a.projectName || '-'}</TableCell>}
              <TableCell className="text-xs">{a.target || '-'}</TableCell>
              <TableCell>
                <Badge variant={a.status >= 400 ? 'destructive' : 'secondary'}>{a.status}</Badge>
              </TableCell>
              <TableCell className="text-xs">{a.ip}</TableCell>
              <TableCell className="max-w-xs truncate font-mono text-xs" title={a.detail ? JSON.stringify(a.detail) : ''}>
                {a.detail ? JSON.stringify(a.detail) : ''}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      {more && <Button variant="outline" onClick={() => load(rows[rows.length - 1]?.id)}>加载更多</Button>}
    </div>
  )
}

export default function AuditPage() {
  return (
    <>
      <PageHeader title="审计日志" description="平台内所有变更操作与登录记录" />
      <AuditTable />
    </>
  )
}
