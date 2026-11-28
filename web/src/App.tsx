import { BrowserRouter, Route, Routes } from 'react-router-dom'
import AppLayout from '@/components/app-layout'
import AppDetailPage from '@/pages/app-detail'
import { Toaster } from '@/components/ui/sonner'
import { AuthProvider } from '@/lib/auth'
import ClustersPage from '@/pages/clusters'
import IntegrationsPage from '@/pages/integrations'
import LoginPage from '@/pages/login'
import ProjectDetailPage from '@/pages/project-detail'
import ProjectsPage from '@/pages/projects'

function Placeholder({ title }: { title: string }) {
  return (
    <div>
      <h1 className="text-xl font-semibold">{title}</h1>
      <p className="mt-2 text-sm text-muted-foreground">待实现</p>
    </div>
  )
}

export default function App() {
  return (
    <AuthProvider>
      <BrowserRouter>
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
          </Route>
        </Routes>
      </BrowserRouter>
      <Toaster />
    </AuthProvider>
  )
}
