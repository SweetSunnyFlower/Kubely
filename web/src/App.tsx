import { lazy, Suspense } from 'react'
import { BrowserRouter, Route, Routes } from 'react-router-dom'
import AppLayout from '@/components/app-layout'
import { Toaster } from '@/components/ui/sonner'
import { AuthProvider } from '@/lib/auth'
import LoginPage from '@/pages/login'

// Route-level code splitting: each page (and its heavy deps like xterm, charts) loads on demand.
const ProjectsPage = lazy(() => import('@/pages/projects'))
const ProjectDetailPage = lazy(() => import('@/pages/project-detail'))
const AppDetailPage = lazy(() => import('@/pages/app-detail'))
const ClustersPage = lazy(() => import('@/pages/clusters'))
const IntegrationsPage = lazy(() => import('@/pages/integrations'))
const AuditPage = lazy(() => import('@/pages/audit'))

function Placeholder({ title }: { title: string }) {
  return (
    <div>
      <h1 className="text-xl font-semibold">{title}</h1>
      <p className="mt-2 text-sm text-muted-foreground">待实现</p>
    </div>
  )
}

const fallback = <div className="text-sm text-muted-foreground">加载中…</div>

export default function App() {
  return (
    <AuthProvider>
      <BrowserRouter>
        <Suspense fallback={fallback}>
          <Routes>
            <Route path="/login" element={<LoginPage />} />
            <Route element={<AppLayout />}>
              <Route index element={<Placeholder title="概览" />} />
              <Route path="projects" element={<ProjectsPage />} />
              <Route path="projects/:project" element={<ProjectDetailPage />} />
              <Route path="projects/:project/apps/:app" element={<AppDetailPage />} />
              <Route path="builds" element={<Placeholder title="构建" />} />
              <Route path="releases" element={<Placeholder title="发布" />} />
              <Route path="clusters" element={<ClustersPage />} />
              <Route path="integrations" element={<IntegrationsPage />} />
              <Route path="audit" element={<AuditPage />} />
            </Route>
          </Routes>
        </Suspense>
      </BrowserRouter>
      <Toaster />
    </AuthProvider>
  )
}
