import { useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { toast } from 'sonner'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { BuildsPanel, releaseImage } from './builds-panel'
import { EventsPanel, PodsPanel } from './observe-panel'
import { MetricsPanel } from './metrics-panel'
import { useCan } from './project-detail'
import { Field, FormDialog, PageHeader } from '@/components/page'
import { api, json, type Application, type AppLiveStatus, type Environment, type Project, type Release, type RolloutAction } from '@/lib/api'
import { useFetch } from '@/lib/use-fetch'

const phaseVariant = { Available: 'secondary', Progressing: 'outline', Degraded: 'destructive', Paused: 'default' } as const
const phaseLabel = { Available: '可用', Progressing: '发布中', Degraded: '异常', Paused: '等待推进' } as const
const strategyLabel = { BlueGreen: '蓝绿', Canary: '金丝雀' } as const

const actionText: Record<RolloutAction, string> = {
  promote: '推进到下一步', 'promote-full': '跳过剩余步骤，全量发布', abort: '中止并切回稳定版本', retry: '重试',
}

function RolloutControls({ base, st, onDone }: {
  base: string; st: Extract<AppLiveStatus, { deployed: true }>['status']; onDone: () => void
}) {
  const run = async (a: RolloutAction) => {
    if (!window.confirm(`${actionText[a]}？`)) return
    try {
      await api(`${base}/rollout/${a}`, json('POST'))
      toast.success('已执行')
      onDone()
    } catch (e) { toast.error(e instanceof Error ? e.message : String(e)) }
  }
  const aborted = st.phase === 'Degraded' && /abort/i.test(st.message ?? '')
  const inFlight = st.phase === 'Paused' || st.phase === 'Progressing'
  return (
    <div className="flex gap-2">
      {st.phase === 'Paused' && <Button size="sm" onClick={() => run('promote')}>
        {st.strategy === 'BlueGreen' ? '切换流量' : '推进'}</Button>}
      {inFlight && st.strategy === 'Canary' &&
        <Button size="sm" variant="outline" onClick={() => run('promote-full')}>全量</Button>}
      {inFlight && <Button size="sm" variant="destructive" onClick={() => run('abort')}>中止</Button>}
      {aborted && <Button size="sm" variant="outline" onClick={() => run('retry')}>重试</Button>}
    </div>
  )
}

function LiveStatus({ path, base }: { path: string; base: string }) {
  const { data, error, reload } = useFetch<AppLiveStatus>(path)
  useEffect(() => {
    const t = setInterval(reload, 5000)
    return () => clearInterval(t)
  }, [reload])
  if (error) return <p className="text-sm text-destructive">{error}</p>
  if (!data) return null
  if (!data.deployed) return <p className="text-sm text-muted-foreground">尚未部署</p>
  const st = data.status
  return (
    <div className="grid gap-1 text-sm">
      <div className="flex items-center gap-2">
        {st.phase && <Badge variant={phaseVariant[st.phase]}>{phaseLabel[st.phase]}</Badge>}
        {st.strategy && <Badge variant="outline">{strategyLabel[st.strategy]}</Badge>}
        <span>就绪 {st.readyReplicas ?? 0}/{st.replicas ?? 0}，已更新 {st.updatedReplicas ?? 0}</span>
        <span className="text-muted-foreground">发布 #{st.release}</span>
        {st.strategy && <div className="ml-auto"><RolloutControls base={base} st={st} onDone={reload} /></div>}
      </div>
      {st.strategy === 'Canary' && st.phase !== 'Available' && (
        <div className="flex items-center gap-2">
          <div className="h-2 w-64 overflow-hidden rounded bg-muted">
            <div className="h-full bg-primary transition-all" style={{ width: `${st.weight ?? 0}%` }} />
          </div>
          <span className="text-xs text-muted-foreground">新版本流量 {st.weight ?? 0}% · 步骤 {(st.step ?? 0) + 1}/{st.stepCount}</span>
        </div>
      )}
      {st.strategy === 'BlueGreen' && st.phase === 'Paused' &&
        <div className="text-xs text-muted-foreground">新版本已在预览 Service（-preview）就绪，确认后切换流量。</div>}
      <div className="font-mono text-xs">{data.image}</div>
      {st.message && st.phase !== 'Paused' && <div className="text-destructive">{st.message}</div>}
    </div>
  )
}

const configExample = JSON.stringify({
  replicas: 2, port: 8080,
  env: [{ name: 'LOG_LEVEL', value: 'info' }],
  resources: { requests: { cpu: '100m', memory: '128Mi' }, limits: { memory: '512Mi' } },
  ingress: { host: 'app.example.com', className: 'nginx' },
  strategy: { type: 'Canary', steps: [{ setWeight: 20 }, { pause: {} }, { setWeight: 50 }, { pause: { duration: '60s' } }, { setWeight: 100 }] },
}, null, 2)

function ConfigDialog({ path }: { path: string }) {
  const [text, setText] = useState('')
  return (
    <span onClick={() => api<object>(path).then((c) =>
      setText(Object.keys(c).length ? JSON.stringify(c, null, 2) : configExample)).catch(() => {})}>
      <FormDialog title="环境部署配置" trigger={<Button variant="outline" size="sm">部署配置</Button>}
        onSubmit={async () => {
          let body: unknown
          try { body = JSON.parse(text) } catch { throw new Error('不是合法 JSON') }
          await api(path, json('PUT', body))
        }}>
        <Field label="配置 (JSON)" hint="副本数、端口、环境变量、资源、Ingress 和发布策略。strategy.type 可选 RollingUpdate / BlueGreen（autoPromote 控制是否自动切流）/ Canary（steps 为 setWeight 或 pause，pause 不填 duration 表示等待手动推进；trafficRouting.provider 设为 nginx（需配置 ingress）或 istio（可填 gateways/hosts）可按权重精确切流，否则按 Pod 数近似）。蓝绿和金丝雀需要目标集群安装 Argo Rollouts。镜像在发布时指定，修改在下次发布时生效。">
          <Textarea className="h-72 font-mono text-xs" value={text} onChange={(e) => setText(e.target.value)} />
        </Field>
      </FormDialog>
    </span>
  )
}

function ReleaseDialog({ path, imageRepo, onDone }: { path: string; imageRepo: string; onDone: () => void }) {
  const [image, setImage] = useState('')
  return (
    <FormDialog title="发布" submitLabel="发布" trigger={<Button size="sm">发布</Button>}
      onSubmit={async () => { await api(path, json('POST', { image })); onDone() }}>
      <Field label="镜像" hint={imageRepo ? `填完整镜像地址，或只填标签（自动拼接 ${imageRepo}）` : '完整镜像地址，需包含标签或摘要'}>
        <Input value={image} onChange={(e) => setImage(e.target.value)} placeholder={imageRepo ? '1.0.0' : 'harbor.example.com/proj/app:1.0.0'} required />
      </Field>
    </FormDialog>
  )
}

const statusLabel: Record<string, string> = { pending: '进行中', applied: '已下发', failed: '失败' }

export default function AppDetailPage() {
  const { project = '', app = '' } = useParams()
  const base = `/projects/${encodeURIComponent(project)}`
  const appBase = `${base}/apps/${encodeURIComponent(app)}`
  const { data: a } = useFetch<Application>(appBase)
  const { data: envs } = useFetch<Environment[]>(`${base}/environments`)
  const { data: proj } = useFetch<Project>(base)
  const can = useCan(proj)
  const [envId, setEnvId] = useState<string>('')
  useEffect(() => { if (!envId && envs?.length) setEnvId(String(envs[0].id)) }, [envs, envId])

  const env = envs?.find((e) => String(e.id) === envId)
  // Terminal follows release permission: owners only on protected environments.
  const canExec = !!env && can(env.protected ? 'owner' : 'developer')
  const envBase = env ? `${appBase}/environments/${env.id}` : null
  const { data: releases, reload } = useFetch<Release[]>(env ? `${appBase}/releases?env=${env.id}` : null)
  const [statusKey, setStatusKey] = useState(0)
  const done = () => { reload(); setStatusKey((k) => k + 1) }

  async function rollback(r: Release) {
    if (!envBase || !window.confirm(`回滚到 v${r.version}（${r.image}）？`)) return
    try {
      await api(`${envBase}/releases/${r.id}/rollback`, json('POST'))
      toast.success('已回滚')
    } catch (e) { toast.error(e instanceof Error ? e.message : String(e)) }
    done()
  }

  if (!a) return null
  return (
    <>
      <PageHeader title={a.name} description={a.description}
        actions={<Button variant="ghost" size="sm" render={<Link to={`/projects/${project}`} />}>返回项目</Button>} />
      <Tabs defaultValue="deploy">
        <TabsList>
          <TabsTrigger value="deploy">部署</TabsTrigger>
          <TabsTrigger value="builds">构建</TabsTrigger>
        </TabsList>
        <TabsContent value="builds">
          <BuildsPanel appBase={appBase} canBuild
            onRelease={(image) => envBase ? releaseImage(`${envBase}/releases`, image, done) : toast.error('请先创建环境')} />
          {env && <p className="mt-2 text-xs text-muted-foreground">“发布”会发到当前选中的环境：{env.name}</p>}
        </TabsContent>
        <TabsContent value="deploy">
      {envs?.length === 0 && <p className="text-sm text-muted-foreground">项目还没有环境，请先在项目页创建。</p>}
      {env && envBase && (
        <div className="grid gap-4">
          <div className="flex items-center gap-2">
            <Select value={envId} onValueChange={(v) => setEnvId(v ?? '')}>
              <SelectTrigger className="w-56"><SelectValue /></SelectTrigger>
              <SelectContent>{envs?.map((e) => <SelectItem key={e.id} value={String(e.id)}>
                {e.name}{e.protected ? '（受保护）' : ''}</SelectItem>)}</SelectContent>
            </Select>
            <span className="text-sm text-muted-foreground">{env.clusterName} / {env.namespace}</span>
            <div className="ml-auto flex gap-2">
              <ConfigDialog key={env.id} path={`${envBase}/config`} />
              <ReleaseDialog path={`${envBase}/releases`} imageRepo={a.imageRepo} onDone={done} />
            </div>
          </div>
          <Card>
            <CardHeader><CardTitle className="text-base">运行状态</CardTitle></CardHeader>
            <CardContent><LiveStatus key={`${env.id}-${statusKey}`} path={`${envBase}/status`} base={envBase} /></CardContent>
          </Card>
          <Tabs defaultValue="pods">
            <TabsList>
              <TabsTrigger value="pods">Pods</TabsTrigger>
              <TabsTrigger value="events">事件</TabsTrigger>
              <TabsTrigger value="metrics">监控</TabsTrigger>
            </TabsList>
            <TabsContent value="pods"><PodsPanel key={env.id} envBase={envBase} canExec={canExec} /></TabsContent>
            <TabsContent value="events"><EventsPanel key={env.id} envBase={envBase} /></TabsContent>
            <TabsContent value="metrics"><MetricsPanel key={env.id} envBase={envBase} /></TabsContent>
          </Tabs>
          <Card>
            <CardHeader><CardTitle className="text-base">发布历史</CardTitle></CardHeader>
            <CardContent>
              <Table>
                <TableHeader><TableRow>
                  <TableHead>版本</TableHead><TableHead>镜像</TableHead><TableHead>状态</TableHead>
                  <TableHead>操作人</TableHead><TableHead>时间</TableHead><TableHead />
                </TableRow></TableHeader>
                <TableBody>
                  {releases?.map((r, i) => (
                    <TableRow key={r.id}>
                      <TableCell>v{r.version}{r.rollbackOf && <span className="text-xs text-muted-foreground"> 回滚</span>}</TableCell>
                      <TableCell className="font-mono text-xs">{r.image}</TableCell>
                      <TableCell><Badge variant={r.status === 'failed' ? 'destructive' : 'secondary'} title={r.message}>
                        {statusLabel[r.status] ?? r.status}</Badge></TableCell>
                      <TableCell>{r.createdByName}</TableCell>
                      <TableCell className="text-xs">{new Date(r.createdAt).toLocaleString()}</TableCell>
                      <TableCell className="text-right">{i > 0 && r.status === 'applied' &&
                        <Button variant="ghost" size="sm" onClick={() => rollback(r)}>回滚到此版本</Button>}</TableCell>
                    </TableRow>
                  ))}
                  {releases?.length === 0 && <TableRow><TableCell colSpan={6} className="text-center text-muted-foreground">暂无发布</TableCell></TableRow>}
                </TableBody>
              </Table>
            </CardContent>
          </Card>
        </div>
      )}
        </TabsContent>
      </Tabs>
    </>
  )
}
