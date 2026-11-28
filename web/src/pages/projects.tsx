import { useState } from 'react'
import { Link } from 'react-router-dom'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Field, FormDialog, PageHeader } from '@/components/page'
import { api, json, type Project } from '@/lib/api'
import { useFetch } from '@/lib/use-fetch'

export const roleLabel = { owner: '负责人', developer: '开发者', viewer: '观察者' } as const

function CreateProject({ onSaved }: { onSaved: () => void }) {
  const [name, setName] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [description, setDescription] = useState('')
  return (
    <FormDialog title="新建项目" trigger={<Button>新建项目</Button>}
      onSubmit={async () => { await api('/projects', json('POST', { name, displayName, description })); onSaved() }}>
      <Field label="标识" hint="小写字母、数字和 -，创建后不可修改">
        <Input value={name} onChange={(e) => setName(e.target.value)} required />
      </Field>
      <Field label="显示名"><Input value={displayName} onChange={(e) => setDisplayName(e.target.value)} /></Field>
      <Field label="描述"><Input value={description} onChange={(e) => setDescription(e.target.value)} /></Field>
    </FormDialog>
  )
}

export default function ProjectsPage() {
  const { data, error, reload } = useFetch<Project[]>('/projects')
  return (
    <>
      <PageHeader title="项目" description="项目是应用、环境和成员权限的边界" actions={<CreateProject onSaved={reload} />} />
      {error && <p className="text-sm text-destructive">{error}</p>}
      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        {data?.map((p) => (
          <Link key={p.id} to={`/projects/${p.name}`}>
            <Card className="transition-colors hover:bg-muted/50">
              <CardHeader>
                <CardTitle className="flex items-center justify-between">
                  {p.displayName || p.name}
                  {p.myRole && <Badge variant="secondary">{roleLabel[p.myRole]}</Badge>}
                </CardTitle>
                <CardDescription>{p.description || p.name}</CardDescription>
              </CardHeader>
            </Card>
          </Link>
        ))}
      </div>
      {data?.length === 0 && <p className="text-sm text-muted-foreground">还没有项目</p>}
    </>
  )
}
