import { useState } from 'react'
import { toast } from 'sonner'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { confirmDelete, Field, FormDialog, PageHeader } from '@/components/page'
import { api, json, type Cluster, type ClusterStatus } from '@/lib/api'
import { useAuth } from '@/lib/auth'
import { useFetch } from '@/lib/use-fetch'

function ClusterForm({ initial, onSaved }: { initial?: Cluster; onSaved: () => void }) {
  const [name, setName] = useState(initial?.name ?? '')
  const [description, setDescription] = useState(initial?.description ?? '')
  const [prometheusUrl, setPrometheusUrl] = useState(initial?.prometheusUrl ?? '')
  const [kubeconfig, setKubeconfig] = useState('')

  return (
    <FormDialog
      title={initial ? `编辑集群 ${initial.name}` : '接入集群'}
      trigger={initial ? <Button variant="ghost" size="sm">编辑</Button> : <Button>接入集群</Button>}
      onSubmit={async () => {
        const body = { name, description, kubeconfig, prometheusUrl }
        if (initial) await api(`/clusters/${initial.id}`, json('PUT', body))
        else await api('/clusters', json('POST', body))
        onSaved()
      }}>
      <Field label="名称" hint="小写字母、数字和 -">
        <Input value={name} onChange={(e) => setName(e.target.value)} required />
      </Field>
      <Field label="描述">
        <Input value={description} onChange={(e) => setDescription(e.target.value)} />
      </Field>
      <Field label="Prometheus 地址" hint="可选，kubely-server 可访问的地址，如 http://prometheus.monitoring:9090，用于应用监控图表。">
        <Input value={prometheusUrl} onChange={(e) => setPrometheusUrl(e.target.value)} placeholder="http://..." />
      </Field>
      <Field label="Kubeconfig"
        hint={initial ? '留空则保持不变。' : '仅支持 token 或客户端证书认证；保存前会测试连通性，内容加密存储。'}>
        <Textarea className="h-48 font-mono text-xs" value={kubeconfig}
          onChange={(e) => setKubeconfig(e.target.value)} required={!initial} />
      </Field>
    </FormDialog>
  )
}

function StatusCell({ id }: { id: number }) {
  const [st, setSt] = useState<ClusterStatus>()
  const [busy, setBusy] = useState(false)
  if (!st) {
    return (
      <Button variant="outline" size="sm" disabled={busy} onClick={() => {
        setBusy(true)
        api<ClusterStatus>(`/clusters/${id}/status`).then(setSt)
          .catch((e) => toast.error(e.message)).finally(() => setBusy(false))
      }}>{busy ? '检测中…' : '检测'}</Button>
    )
  }
  return st.reachable
    ? <Badge variant="secondary">{st.version} · {st.nodes} 节点</Badge>
    : <Badge variant="destructive" title={st.error}>不可达</Badge>
}

export default function ClustersPage() {
  const { user } = useAuth()
  const { data, error, reload } = useFetch<Cluster[]>('/clusters')
  const admin = user?.isAdmin

  return (
    <>
      <PageHeader title="集群" description="平台可部署的 Kubernetes 集群"
        actions={admin && <ClusterForm onSaved={reload} />} />
      {error && <p className="text-sm text-destructive">{error}</p>}
      <Table>
        <TableHeader><TableRow>
          <TableHead>名称</TableHead><TableHead>API Server</TableHead><TableHead>描述</TableHead>
          <TableHead>构建集群</TableHead>
          {admin && <><TableHead>状态</TableHead><TableHead /></>}
        </TableRow></TableHeader>
        <TableBody>
          {data?.map((c) => (
            <TableRow key={c.id}>
              <TableCell className="font-medium">{c.name}</TableCell>
              <TableCell className="font-mono text-xs">{c.apiServer}</TableCell>
              <TableCell>{c.description}</TableCell>
              <TableCell><Switch checked={c.isBuildCluster} disabled={!admin} onCheckedChange={(v) =>
                api(`/clusters/${c.id}/build`, json('PUT', { enabled: v })).then(reload).catch((e) => toast.error(e.message))} /></TableCell>
              {admin && <>
                <TableCell><StatusCell id={c.id} /></TableCell>
                <TableCell className="text-right">
                  <ClusterForm initial={c} onSaved={reload} />
                  <Button variant="ghost" size="sm" className="text-destructive"
                    onClick={() => confirmDelete(c.name, () => api(`/clusters/${c.id}`, json('DELETE')), reload)}>
                    删除</Button>
                </TableCell>
              </>}
            </TableRow>
          ))}
          {data?.length === 0 && <TableRow><TableCell colSpan={6} className="text-center text-muted-foreground">暂无集群</TableCell></TableRow>}
        </TableBody>
      </Table>
    </>
  )
}
