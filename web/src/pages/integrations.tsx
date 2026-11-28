import { useState } from 'react'
import { toast } from 'sonner'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { confirmDelete, Field, FormDialog, PageHeader } from '@/components/page'
import { api, json, type Integration } from '@/lib/api'
import { useAuth } from '@/lib/auth'
import { useFetch } from '@/lib/use-fetch'

// Config templates shown when picking a provider. Providers without a template get "{}".
const templates: Record<string, object> = {
  harbor: { url: 'https://harbor.example.com', username: 'robot$kubely', password: '' },
  gitlab: { url: 'https://gitlab.example.com', token: '', webhookSecret: '' },
  github: { url: 'https://api.github.com', token: '', webhookSecret: '' }, // GHE: https://<host>/api/v3
  gitea: { url: 'https://gitea.example.com', username: '', token: '', webhookSecret: '' },
  registry: { url: 'https://registry.example.com', username: '', password: '' },
  acr: { url: 'https://myregistry.azurecr.io', username: '', password: '' },
  ecr: { registry: '123456789012.dkr.ecr.us-east-1.amazonaws.com', accessKeyId: '', secretAccessKey: '' },
}
const tmpl = (p: string) => JSON.stringify(templates[p] ?? {}, null, 2)

function IntegrationForm({ initial, providers, onSaved }: {
  initial?: Integration
  providers: { git: string[]; registry: string[] }
  onSaved: () => void
}) {
  const [name, setName] = useState(initial?.name ?? '')
  const [kind, setKind] = useState<'git' | 'registry'>(initial?.kind ?? 'registry')
  const [provider, setProvider] = useState(initial?.provider ?? '')
  // Stored config is secret and never returned; editing requires re-entering it.
  const [config, setConfig] = useState(initial ? tmpl(initial.provider) : '')

  return (
    <FormDialog
      title={initial ? `编辑集成 ${initial.name}` : '添加集成'}
      trigger={initial ? <Button variant="ghost" size="sm">编辑</Button> : <Button>添加集成</Button>}
      onSubmit={async () => {
        let cfg: unknown
        try { cfg = JSON.parse(config) } catch { throw new Error('配置不是合法 JSON') }
        const body = { name, kind, provider, config: cfg }
        if (initial) await api(`/integrations/${initial.id}`, json('PUT', body))
        else await api('/integrations', json('POST', body))
        onSaved()
      }}>
      <Field label="名称"><Input value={name} onChange={(e) => setName(e.target.value)} required /></Field>
      {!initial && (
        <div className="grid grid-cols-2 gap-4">
          <Field label="类型">
            <Select value={kind} onValueChange={(v) => { setKind(v as 'git' | 'registry'); setProvider('') }}>
              <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="git">代码仓库</SelectItem>
                <SelectItem value="registry">镜像仓库</SelectItem>
              </SelectContent>
            </Select>
          </Field>
          <Field label="提供方">
            <Select value={provider} onValueChange={(v) => { setProvider(v ?? ''); setConfig(tmpl(v ?? '')) }}>
              <SelectTrigger className="w-full"><SelectValue placeholder="选择" /></SelectTrigger>
              <SelectContent>
                {providers[kind].map((p) => <SelectItem key={p} value={p}>{p}</SelectItem>)}
              </SelectContent>
            </Select>
          </Field>
        </div>
      )}
      <Field label="配置 (JSON)" hint="保存前会测试连通性；内容加密存储，不会回显。">
        <Textarea className="h-40 font-mono text-xs" value={config}
          onChange={(e) => setConfig(e.target.value)} required />
      </Field>
    </FormDialog>
  )
}

export default function IntegrationsPage() {
  const { user } = useAuth()
  const { data, error, reload } = useFetch<Integration[]>('/integrations')
  const { data: providers } = useFetch<{ git: string[]; registry: string[] }>('/providers')
  const admin = user?.isAdmin

  async function test(id: number) {
    const r = await api<{ ok: boolean; error?: string }>(`/integrations/${id}/test`, json('POST'))
    if (r.ok) toast.success('连接正常')
    else toast.error(r.error)
  }

  return (
    <>
      <PageHeader title="集成" description="代码仓库与镜像仓库"
        actions={admin && providers && <IntegrationForm providers={providers} onSaved={reload} />} />
      {error && <p className="text-sm text-destructive">{error}</p>}
      <Table>
        <TableHeader><TableRow>
          <TableHead>名称</TableHead><TableHead>类型</TableHead><TableHead>提供方</TableHead>
          {admin && <TableHead />}
        </TableRow></TableHeader>
        <TableBody>
          {data?.map((i) => (
            <TableRow key={i.id}>
              <TableCell className="font-medium">{i.name}</TableCell>
              <TableCell><Badge variant="outline">{i.kind === 'git' ? '代码仓库' : '镜像仓库'}</Badge></TableCell>
              <TableCell>{i.provider}
                {i.kind === 'git' && <div className="font-mono text-xs text-muted-foreground">
                  Webhook: {location.origin}/api/v1/webhooks/git/{i.id}</div>}</TableCell>
              {admin && providers && (
                <TableCell className="text-right">
                  <Button variant="ghost" size="sm" onClick={() => test(i.id).catch((e) => toast.error(e.message))}>测试</Button>
                  <IntegrationForm initial={i} providers={providers} onSaved={reload} />
                  <Button variant="ghost" size="sm" className="text-destructive"
                    onClick={() => confirmDelete(i.name, () => api(`/integrations/${i.id}`, json('DELETE')), reload)}>
                    删除</Button>
                </TableCell>
              )}
            </TableRow>
          ))}
          {data?.length === 0 && <TableRow><TableCell colSpan={4} className="text-center text-muted-foreground">暂无集成</TableCell></TableRow>}
        </TableBody>
      </Table>
    </>
  )
}
