const TOKEN_KEY = 'kubely.token'

export const tokenStore = {
  get: () => localStorage.getItem(TOKEN_KEY),
  set: (t: string) => localStorage.setItem(TOKEN_KEY, t),
  clear: () => localStorage.removeItem(TOKEN_KEY),
}

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

export async function api<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers)
  if (init.body && !headers.has('Content-Type')) headers.set('Content-Type', 'application/json')
  const token = tokenStore.get()
  if (token) headers.set('Authorization', `Bearer ${token}`)

  const res = await fetch(`/api/v1${path}`, { ...init, headers })
  if (res.status === 401 && token) {
    tokenStore.clear()
    window.dispatchEvent(new Event('kubely:unauthorized'))
  }
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new ApiError(res.status, body.error ?? res.statusText)
  }
  return res.status === 204 ? (undefined as T) : res.json()
}

export interface User {
  id: number
  username: string
  displayName: string
  isAdmin: boolean
  authSource?: 'local' | 'ldap' | 'oidc'
  email?: string
  createdAt: string
}

export interface AuthMethods {
  local: boolean
  ldap: boolean
  oidc?: { name: string }
}

export interface AuditLog {
  id: number
  userId?: number
  username: string
  projectId?: number
  projectName?: string
  action: string
  target: string
  detail?: Record<string, unknown>
  status: number
  ip: string
  createdAt: string
}

export type Role = 'owner' | 'developer' | 'viewer'

export interface Cluster {
  id: number
  name: string
  description: string
  apiServer: string
  isBuildCluster: boolean
  prometheusUrl?: string
  createdAt: string
}

export interface ClusterStatus {
  reachable: boolean
  version?: string
  nodes?: number
  error?: string
}

export interface Integration {
  id: number
  name: string
  kind: 'git' | 'registry'
  provider: string
  createdAt: string
}

export interface Project {
  id: number
  name: string
  displayName: string
  description: string
  myRole?: Role
}

export interface Member {
  userId: number
  username: string
  displayName: string
  role: Role
}

export interface Environment {
  id: number
  name: string
  clusterId: number
  clusterName: string
  namespace: string
  protected: boolean
}

export interface Application {
  id: number
  name: string
  description: string
  gitIntegrationId: number | null
  gitRepo: string
  registryIntegrationId: number | null
  imageRepo: string
  buildSpec?: BuildSpec
}

export const json = (method: string, body?: unknown): RequestInit => ({
  method,
  body: body === undefined ? undefined : JSON.stringify(body),
})

export interface Release {
  id: number
  environmentId: number
  version: number
  image: string
  rollbackOf: number | null
  status: 'pending' | 'applied' | 'failed'
  message: string
  createdByName: string
  createdAt: string
}

export type AppLiveStatus =
  | { deployed: false }
  | {
      deployed: true
      image: string
      status: {
        phase?: 'Available' | 'Progressing' | 'Degraded' | 'Paused'
        message?: string
        replicas?: number
        readyReplicas?: number
        updatedReplicas?: number
        release?: number
        strategy?: 'BlueGreen' | 'Canary'
        step?: number
        stepCount?: number
        weight?: number
      }
    }

export type RolloutAction = 'promote' | 'promote-full' | 'abort' | 'retry'

export interface Build {
  id: number
  number: number
  ref: string
  commitSha: string
  commitMessage: string
  image: string
  status: 'pending' | 'running' | 'succeeded' | 'failed'
  message: string
  trigger: 'manual' | 'webhook'
  createdByName: string
  createdAt: string
  finishedAt: string | null
}

export interface BuildSpec {
  dockerfile?: string
  context?: string
  autoBuildBranches?: string[]
}

export interface PodContainer {
  name: string
  image: string
  ready: boolean
  restarts: number
  state: 'running' | 'waiting' | 'terminated' | 'unknown'
  reason: string
  cpu?: string
  memory?: string
}

export interface Pod {
  name: string
  phase: string
  ready: boolean
  node: string
  ip: string
  release: string
  revision: string
  createdAt: string
  containers: PodContainer[]
}

export interface KubeEvent {
  type: 'Normal' | 'Warning'
  reason: string
  object: string
  message: string
  count: number
  lastAt: string
}
