import { Suspense } from 'react'
import { NavLink, Navigate, Outlet, useLocation } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import { useAuth } from '@/lib/auth'
import { cn } from '@/lib/utils'

const nav = [
  { to: '/', label: '概览', end: true },
  { to: '/projects', label: '项目' },
  { to: '/builds', label: '构建' },
  { to: '/releases', label: '发布' },
  { to: '/clusters', label: '集群' },
  { to: '/integrations', label: '集成' },
  { to: '/audit', label: '审计', admin: true },
]

export default function AppLayout() {
  const { user, loading, logout } = useAuth()
  const location = useLocation()

  if (loading) return <div className="p-8 text-muted-foreground">加载中…</div>
  if (!user) return <Navigate to="/login" replace state={{ from: location.pathname }} />

  return (
    <div className="flex min-h-svh">
      <aside className="flex w-56 flex-col border-r bg-sidebar p-4">
        <div className="mb-6 px-2 text-lg font-semibold">Kubely</div>
        <nav className="flex flex-col gap-1">
          {nav.filter((n) => !n.admin || user.isAdmin).map((n) => (
            <NavLink key={n.to} to={n.to} end={n.end}
              className={({ isActive }) => cn(
                'rounded-md px-2 py-1.5 text-sm hover:bg-sidebar-accent',
                isActive && 'bg-sidebar-accent font-medium',
              )}>
              {n.label}
            </NavLink>
          ))}
        </nav>
      </aside>
      <div className="flex flex-1 flex-col">
        <header className="flex h-14 items-center justify-end gap-3 border-b px-6">
          <span className="text-sm text-muted-foreground">{user.displayName || user.username}</span>
          <Button variant="outline" size="sm" onClick={logout}>退出</Button>
        </header>
        <main className="flex-1 p-6"><Suspense fallback={<div className="text-sm text-muted-foreground">加载中…</div>}><Outlet /></Suspense></main>
      </div>
    </div>
  )
}
