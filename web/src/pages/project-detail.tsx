import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { toast } from 'sonner'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { AuditTable } from '@/pages/audit'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { confirmDelete, Field, FormDialog, PageHeader } from '@/components/page'
import {
  api, json, type Application, type Cluster, type Environment, type Integration,
  type Member, type Project, type Role, type User,
} from '@/lib/api'
import { useAuth } from '@/lib/auth'
import { useFetch } from '@/lib/use-fetch'
import { roleLabel } from './projects'

const rank: Record<Role, number> = { viewer: 1, developer: 2, owner: 3 }
const NONE = '__none__'

export function useCan(project?: Project) {
  const { user } = useAuth()
  return (min: Role) => !!user?.isAdmin || (!!project?.myRole && rank[project.myRole] >= rank[min])
}

function Empty({ cols, text }: { cols: number; text: string }) {
  return <TableRow><TableCell colSpan={cols} className="text-center text-muted-foreground">{text}</TableCell></TableRow>
}

// ---------- Applications ----------

function AppForm({ base, initial, onSaved }: { base: string; initial?: Application; onSaved: () => void }) {
  const { data: integrations } = useFetch<Integration[]>('/integrations')
  const [f, setF] = useState({
    name: initial?.name ?? '', description: initial?.description ?? '',
    gitIntegrationId: initial?.gitIntegrationId ?? null, gitRepo: initial?.gitRepo ?? '',
    registryIntegrationId: initial?.registryIntegrationId ?? null, imageRepo: initial?.imageRepo ?? '',
  })
  const [dockerfile, setDockerfile] = useState(initial?.buildSpec?.dockerfile ?? '')
  const [context, setContext] = useState(initial?.buildSpec?.context ?? '')
  const [branches, setBranches] = useState((initial?.buildSpec?.autoBuildBranches ?? []).join(', '))
  const set = (k: keyof typeof f) => (v: string | number | null) => setF({ ...f, [k]: v })

  const pick = (kind: 'git' | 'registry', k: 'gitIntegrationId' | 'registryIntegrationId') => (
    <Select value={f[k] ? String(f[k]) : NONE} onValueChange={(v) => set(k)(v === NONE ? null : Number(v))}>
      <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
      <SelectContent>
        <SelectItem value={NONE}>不关联</SelectItem>
        {integrations?.filter((i) => i.kind === kind).map((i) =>
          <SelectItem key={i.id} value={String(i.id)}>{i.name} ({i.provider})</SelectItem>)}
      </SelectContent>
    </Select>
  )

  return (
    <FormDialog title={initial ? `编辑应用 ${initial.name}` : '新建应用'}
      trigger={initial ? <Button variant="ghost" size="sm">编辑</Button> : <Button size="sm">新建应用</Button>}
      onSubmit={async () => {
        const body = { ...f, buildSpec: { dockerfile, context,
          autoBuildBranches: branches.split(',').map((b) => b.trim()).filter(Boolean) } }
        if (initial) await api(`${base}/apps/${initial.name}`, json('PUT', body))
        else await api(`${base}/apps`, json('POST', body))
        onSaved()
      }}>
      {!initial && <Field label="名称" hint="小写字母、数字和 -">
        <Input value={f.name} onChange={(e) => set('name')(e.target.value)} required /></Field>}
      <Field label="描述"><Input value={f.description} onChange={(e) => set('description')(e.target.value)} /></Field>
      <div className="grid grid-cols-2 gap-4">
        <Field label="代码仓库集成">{pick('git', 'gitIntegrationId')}</Field>
        <Field label="仓库路径"><Input placeholder="group/repo" value={f.gitRepo}
          onChange={(e) => set('gitRepo')(e.target.value)} /></Field>
        <Field label="镜像仓库集成">{pick('registry', 'registryIntegrationId')}</Field>
        <Field label="镜像路径"><Input placeholder="project/app" value={f.imageRepo}
          onChange={(e) => set('imageRepo')(e.target.value)} /></Field>
        <Field label="Dockerfile"><Input placeholder="Dockerfile" value={dockerfile}
          onChange={(e) => setDockerfile(e.target.value)} /></Field>
        <Field label="构建目录"><Input placeholder="." value={context}
          onChange={(e) => setContext(e.target.value)} /></Field>
      </div>
      <Field label="自动构建分支" hint="逗号分隔；推送到这些分支时由 Webhook 自动触发构建">
        <Input placeholder="main, release" value={branches} onChange={(e) => setBranches(e.target.value)} /></Field>
    </FormDialog>
  )
}

function AppsTab({ base, project, can }: { base: string; project: string; can: (r: Role) => boolean }) {
  const { data, reload } = useFetch<Application[]>(`${base}/apps`)
  const { data: integrations } = useFetch<Integration[]>('/integrations')
  const iname = (id: number | null) => integrations?.find((i) => i.id === id)?.name
  return (
    <>
      {can('developer') && <div className="mb-3 flex justify-end"><AppForm base={base} onSaved={reload} /></div>}
      <Table>
        <TableHeader><TableRow>
          <TableHead>名称</TableHead><TableHead>代码仓库</TableHead><TableHead>镜像</TableHead><TableHead />
        </TableRow></TableHeader>
        <TableBody>
          {data?.map((a) => (
            <TableRow key={a.id}>
              <TableCell><Link to={`/projects/${encodeURIComponent(project)}/apps/${a.name}`} className="font-medium hover:underline">{a.name}</Link>
                <div className="text-xs text-muted-foreground">{a.description}</div></TableCell>
              <TableCell className="text-sm">{a.gitRepo && <>{iname(a.gitIntegrationId)}: <span className="font-mono">{a.gitRepo}</span></>}</TableCell>
              <TableCell className="text-sm">{a.imageRepo && <>{iname(a.registryIntegrationId)}: <span className="font-mono">{a.imageRepo}</span></>}</TableCell>
              <TableCell className="text-right">
                {can('developer') && <AppForm base={base} initial={a} onSaved={reload} />}
                {can('owner') && <Button variant="ghost" size="sm" className="text-destructive"
                  onClick={() => confirmDelete(a.name, () => api(`${base}/apps/${a.name}`, json('DELETE')), reload)}>删除</Button>}
              </TableCell>
            </TableRow>
          ))}
          {data?.length === 0 && <Empty cols={4} text="暂无应用" />}
        </TableBody>
      </Table>
    </>
  )
}

// ---------- Environments ----------

function EnvForm({ base, onSaved }: { base: string; onSaved: () => void }) {
  const { data: clusters } = useFetch<Cluster[]>('/clusters')
  const [name, setName] = useState('')
  const [clusterId, setClusterId] = useState('')
  const [namespace, setNamespace] = useState('')
  const [prot, setProt] = useState(false)
  return (
    <FormDialog title="新建环境" trigger={<Button size="sm">新建环境</Button>}
      onSubmit={async () => {
        await api(`${base}/environments`, json('POST', { name, clusterId: Number(clusterId), namespace, protected: prot }))
        onSaved()
      }}>
      <Field label="名称" hint="如 dev / test / prod"><Input value={name} onChange={(e) => setName(e.target.value)} required /></Field>
      <Field label="集群">
        <Select value={clusterId} onValueChange={(v) => setClusterId(v ?? '')}>
          <SelectTrigger className="w-full"><SelectValue placeholder="选择集群" /></SelectTrigger>
          <SelectContent>{clusters?.map((c) => <SelectItem key={c.id} value={String(c.id)}>{c.name}</SelectItem>)}</SelectContent>
        </Select>
      </Field>
      <Field label="命名空间" hint="留空则使用 <项目>-<环境>">
        <Input value={namespace} onChange={(e) => setNamespace(e.target.value)} /></Field>
      <label className="flex items-center gap-2 text-sm"><Switch checked={prot} onCheckedChange={setProt} />受保护（仅负责人可发布）</label>
    </FormDialog>
  )
}

function EnvsTab({ base, can }: { base: string; can: (r: Role) => boolean }) {
  const { data, reload } = useFetch<Environment[]>(`${base}/environments`)
  const toggle = (e: Environment, v: boolean) =>
    api(`${base}/environments/${e.id}`, json('PUT', { protected: v })).then(reload).catch((err) => toast.error(err.message))
  return (
    <>
      {can('owner') && <div className="mb-3 flex justify-end"><EnvForm base={base} onSaved={reload} /></div>}
      <Table>
        <TableHeader><TableRow>
          <TableHead>名称</TableHead><TableHead>集群</TableHead><TableHead>命名空间</TableHead><TableHead>受保护</TableHead><TableHead />
        </TableRow></TableHeader>
        <TableBody>
          {data?.map((e) => (
            <TableRow key={e.id}>
              <TableCell className="font-medium">{e.name}</TableCell>
              <TableCell>{e.clusterName}</TableCell>
              <TableCell className="font-mono text-xs">{e.namespace}</TableCell>
              <TableCell><Switch checked={e.protected} disabled={!can('owner')} onCheckedChange={(v) => toggle(e, v)} /></TableCell>
              <TableCell className="text-right">{can('owner') && <Button variant="ghost" size="sm" className="text-destructive"
                onClick={() => confirmDelete(e.name, () => api(`${base}/environments/${e.id}`, json('DELETE')), reload)}>删除</Button>}</TableCell>
            </TableRow>
          ))}
          {data?.length === 0 && <Empty cols={5} text="暂无环境" />}
        </TableBody>
      </Table>
    </>
  )
}

// ---------- Members ----------

function RoleSelect({ value, onChange, disabled }: { value: Role; onChange: (r: Role) => void; disabled?: boolean }) {
  return (
    <Select value={value} onValueChange={(v) => onChange(v as Role)} disabled={disabled}>
      <SelectTrigger className="w-32"><SelectValue /></SelectTrigger>
      <SelectContent>{(Object.keys(roleLabel) as Role[]).map((r) =>
        <SelectItem key={r} value={r}>{roleLabel[r]}</SelectItem>)}</SelectContent>
    </Select>
  )
}

function MembersTab({ base, can }: { base: string; can: (r: Role) => boolean }) {
  const { data, reload } = useFetch<Member[]>(`${base}/members`)
  const { data: users } = useFetch<User[]>(can('owner') ? '/users' : null)
  const [userId, setUserId] = useState('')
  const [role, setRole] = useState<Role>('developer')
  const put = (uid: number, r: Role) =>
    api(`${base}/members`, json('PUT', { userId: uid, role: r })).then(reload).catch((e) => toast.error(e.message))
  const candidates = users?.filter((u) => !data?.some((m) => m.userId === u.id))

  return (
    <>
      {can('owner') && (
        <div className="mb-3 flex justify-end gap-2">
          <Select value={userId} onValueChange={(v) => setUserId(v ?? '')}>
            <SelectTrigger className="w-48"><SelectValue placeholder="选择用户" /></SelectTrigger>
            <SelectContent>{candidates?.map((u) =>
              <SelectItem key={u.id} value={String(u.id)}>{u.displayName || u.username}</SelectItem>)}</SelectContent>
          </Select>
          <RoleSelect value={role} onChange={setRole} />
          <Button size="sm" disabled={!userId} onClick={() => put(Number(userId), role).then(() => setUserId(''))}>添加</Button>
        </div>
      )}
      <Table>
        <TableHeader><TableRow><TableHead>用户</TableHead><TableHead>角色</TableHead><TableHead /></TableRow></TableHeader>
        <TableBody>
          {data?.map((m) => (
            <TableRow key={m.userId}>
              <TableCell>{m.displayName || m.username} <span className="text-xs text-muted-foreground">{m.username}</span></TableCell>
              <TableCell>{can('owner')
                ? <RoleSelect value={m.role} onChange={(r) => put(m.userId, r)} />
                : <Badge variant="secondary">{roleLabel[m.role]}</Badge>}</TableCell>
              <TableCell className="text-right">{can('owner') && <Button variant="ghost" size="sm" className="text-destructive"
                onClick={() => confirmDelete(m.username, () => api(`${base}/members/${m.userId}`, json('DELETE')), reload)}>移除</Button>}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </>
  )
}

export default function ProjectDetailPage() {
  const { project = '' } = useParams()
  const base = `/projects/${encodeURIComponent(project)}`
  const { data: p, error } = useFetch<Project>(base)
  const can = useCan(p)

  if (error) return <p className="text-sm text-destructive">{error}</p>
  if (!p) return null
  return (
    <>
      <PageHeader title={p.displayName || p.name} description={p.description} />
      <Tabs defaultValue="apps">
        <TabsList>
          <TabsTrigger value="apps">应用</TabsTrigger>
          <TabsTrigger value="envs">环境</TabsTrigger>
          <TabsTrigger value="members">成员</TabsTrigger>
          {can('owner') && <TabsTrigger value="audit">审计</TabsTrigger>}
        </TabsList>
        <TabsContent value="apps"><AppsTab base={base} project={project} can={can} /></TabsContent>
        <TabsContent value="envs"><EnvsTab base={base} can={can} /></TabsContent>
        <TabsContent value="members"><MembersTab base={base} can={can} /></TabsContent>
        {can('owner') && <TabsContent value="audit"><AuditTable base={base} /></TabsContent>}
      </Tabs>
    </>
  )
}
