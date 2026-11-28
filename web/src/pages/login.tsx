import { useEffect, useState, type FormEvent } from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useAuth } from '@/lib/auth'
import type { AuthMethods } from '@/lib/api'
import { useFetch } from '@/lib/use-fetch'

export default function LoginPage() {
  const { user, login, loginWithToken } = useAuth()
  const { data: methods } = useFetch<AuthMethods>('/auth/methods')
  const navigate = useNavigate()
  const location = useLocation()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [submitting, setSubmitting] = useState(false)

  const from = (location.state as { from?: string } | null)?.from ?? '/'

  // OIDC callback lands here with #token=... or #error=...; strip it from history at once.
  useEffect(() => {
    const frag = new URLSearchParams(window.location.hash.slice(1))
    if (!frag.has('token') && !frag.has('error')) return
    window.history.replaceState(null, '', window.location.pathname)
    const tok = frag.get('token')
    if (tok) loginWithToken(tok).catch((e: Error) => setError(e.message))
    else setError(frag.get('error') ?? '登录失败')
  }, [loginWithToken])

  if (user) return <Navigate to={from} replace />

  async function onSubmit(e: FormEvent) {
    e.preventDefault()
    setError('')
    setSubmitting(true)
    try {
      await login(username, password)
      navigate(from, { replace: true })
    } catch (err) {
      setError(err instanceof Error ? err.message : '登录失败')
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="flex min-h-svh items-center justify-center bg-muted p-6">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle className="text-2xl">Kubely</CardTitle>
          <CardDescription>登录到应用发布平台</CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={onSubmit} className="flex flex-col gap-4">
            <div className="grid gap-2">
              <Label htmlFor="username">用户名</Label>
              <Input id="username" autoComplete="username" value={username}
                onChange={(e) => setUsername(e.target.value)} required />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="password">密码</Label>
              <Input id="password" type="password" autoComplete="current-password" value={password}
                onChange={(e) => setPassword(e.target.value)} required />
            </div>
            {error && <p className="text-sm text-destructive">{error}</p>}
            <Button type="submit" disabled={submitting}>{submitting ? '登录中…' : '登录'}</Button>
          </form>
          {methods?.ldap && <p className="mt-3 text-xs text-muted-foreground">支持使用企业目录（LDAP）账号登录</p>}
          {methods?.oidc && (
            <>
              <div className="my-4 flex items-center gap-2 text-xs text-muted-foreground">
                <div className="h-px flex-1 bg-border" />或<div className="h-px flex-1 bg-border" />
              </div>
              <Button variant="outline" className="w-full"
                onClick={() => { window.location.href = '/api/v1/auth/oidc/login' }}>
                使用 {methods.oidc.name} 登录
              </Button>
            </>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
