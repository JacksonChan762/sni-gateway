import axios from 'axios'
import { clearAuth, loadAuth } from '../auth'

const api = axios.create({
  baseURL: '/api',
  headers: { 'Content-Type': 'application/json' },
})

// Attach JWT token on every request
api.interceptors.request.use(config => {
  const auth = loadAuth()
  if (auth) {
    config.headers.Authorization = `Bearer ${auth.token}`
  } else {
    delete config.headers.Authorization
  }
  return config
})

// On 401, clear credentials so the app re-renders to the login screen
api.interceptors.response.use(
  r => r,
  err => {
    if (err.response?.status === 401) {
      clearAuth()
      window.dispatchEvent(new Event('sni:logout'))
    }
    return Promise.reject(err)
  }
)

// ─── Auth ────────────────────────────────────────────────────────────────────

export const loginUser = (username: string, password: string) =>
  axios
    .post<{ token: string; username: string; expires_at?: number }>('/api/auth/login', { username, password })
    .then(r => r.data)

// ─── Types ───────────────────────────────────────────────────────────────────

export interface Exit {
  id: number
  name: string
  runtime: string
  protocol: string
  provider: string
  country: string
  city: string
  status: string
  public_ip: string
  endpoint_ip: string
  enabled: boolean
  created_at: string
  updated_at: string
}

export interface VPNProvider {
  name: string
  openvpn: number
  wireguard: number
  countries: string[]
}

export interface VPNServer {
  id: number
  protocol: 'openvpn' | 'wireguard'
  country: string
  region: string
  city: string
  name: string
  hostname: string
  ip: string
  public_key?: string
  udp: boolean
  tcp: boolean
}

export interface Rule {
  id: number
  pattern: string
  type: 'exact' | 'suffix'
  exit_id: number | null
  exit?: Exit
  folder_id?: number | null
  priority: number
  source: 'manual' | 'subscription'
  enabled: boolean
  created_at: string
  updated_at: string
}

export interface RuleFolder {
  id: number
  name: string
}

export interface Subscription {
  id: number
  name: string
  url: string
  exit_id: number | null
  exit?: Exit
  enabled: boolean
  interval_minutes: number
  last_sync_at: string | null
  last_sync_status: string
  last_error: string
  rule_count: number
  created_at: string
  updated_at: string
}

export interface PublishHistory {
  id: number
  version: string
  status: string
  message: string
  created_at: string
}

export interface Stats {
  rule_count: number
  sub_count: number
  exit_count: number
  running_exit_count: number
  last_publish: PublishHistory
  tls?: {
    active: number
    limit: number
    rejected: number
  }
}

// ─── Stats ───────────────────────────────────────────────────────────────────

export const getStats = () => api.get<Stats>('/stats').then(r => r.data)
export const getPublishStatus = () => api.get<{ pending: boolean }>('/publish/status').then(r => r.data)

// ─── Exits ───────────────────────────────────────────────────────────────────

export const getExits = () => api.get<Exit[]>('/exits').then(r => r.data)
export const getVPNProviders = () => api.get<{ providers: VPNProvider[]; source_commit: string }>('/providers').then(r => r.data)
export const getVPNLocations = (provider: string, protocol: string, country: string) => {
  const params = new URLSearchParams({ provider, protocol, country })
  return api.get<{ source_commit: string; countries: { name: string; count: number }[]; cities: { name: string; count: number }[] }>(`/providers/locations?${params}`).then(r => r.data)
}
export const searchVPNServers = (provider: string, protocol: string, country: string, query: string, offset: number) => {
  const params = new URLSearchParams({ provider, protocol, country, query, offset: String(offset), limit: '50' })
  return api.get<{ source_commit: string; total: number; servers: VPNServer[] }>(`/providers/servers?${params}`).then(r => r.data)
}
export type ProxySettings = { server: string; port: number; username?: string; password?: string }
export type ExitInput = Partial<Exit> & {
  proxy?: ProxySettings
  config_yaml?: string
  auto_server?: boolean
  wireguard_private_key?: string
  wireguard_addresses?: string
  wireguard_preshared_key?: string
  wireguard_dns?: string
  openvpn_user?: string
  openvpn_password?: string
  openvpn_profile?: string
  openvpn_cert?: string
  openvpn_key?: string
  openvpn_key_passphrase?: string
}

export const createExit = (data: ExitInput) =>
  api.post<Exit>('/exits', data).then(r => r.data)
export const updateExit = (id: number, data: ExitInput) =>
  api.put<Exit>(`/exits/${id}`, data).then(r => r.data)
export const deleteExit = (id: number) => api.delete(`/exits/${id}`).then(r => r.data)
export const startExit = (id: number) => api.post<{ status: string; public_ip: string }>(`/exits/${id}/start`).then(r => r.data)
export const stopExit = (id: number) => api.post(`/exits/${id}/stop`).then(r => r.data)
export const restartExit = (id: number) => api.post<{ status: string; public_ip: string }>(`/exits/${id}/restart`).then(r => r.data)
export const testExit = (id: number) => api.post(`/exits/${id}/test`).then(r => r.data)
export const getExitConfig = (id: number) =>
  api.get<{ proxy?: ProxySettings; config_yaml: string; protocol: string; auto_server: boolean; openvpn_profile: string; openvpn_user: string; openvpn_password: string; openvpn_cert: string; openvpn_key: string; openvpn_key_passphrase: string }>(`/exits/${id}/config`).then(r => r.data)
export const getExitLogs = (id: number, tail = 100) =>
  api.get<{ logs: string }>(`/exits/${id}/logs?tail=${tail}`).then(r => r.data)
export const getExitStatus = (id: number) =>
  api.get<{ status: string; public_ip: string }>(`/exits/${id}/status`).then(r => r.data)

// ─── Rules ───────────────────────────────────────────────────────────────────

export const getRules = () => api.get<Rule[]>('/rules?source=manual').then(r => r.data)
export const getRulesPage = (page: number, search: string, folder?: number | 'unfiled', signal?: AbortSignal) => {
  const params = new URLSearchParams({ source: 'manual', page: String(page), limit: '50', q: search })
  if (folder !== undefined) params.set('folder_id', String(folder))
  return api.get<{ rules: Rule[]; total: number; page: number; limit: number }>(`/rules?${params}`, { signal }).then(r => r.data)
}
export const createRule = (data: Partial<Rule>) => api.post<Rule>('/rules', data).then(r => r.data)
export const createRulesBulk = (rules: Partial<Rule>[]) =>
  api.post<{ created_count: number; rules: Rule[] }>('/rules/bulk', { rules }).then(r => r.data)
export const updateRule = (id: number, data: Partial<Rule>) =>
  api.put<Rule>(`/rules/${id}`, data).then(r => r.data)
export const deleteRule = (id: number) => api.delete(`/rules/${id}`).then(r => r.data)
export const getRuleFolders = () => api.get<RuleFolder[]>('/rule-folders').then(r => r.data)
export const createRuleFolder = (name: string) => api.post<RuleFolder>('/rule-folders', { name }).then(r => r.data)
export const renameRuleFolder = (id: number, name: string) =>
  api.put<RuleFolder>(`/rule-folders/${id}`, { name }).then(r => r.data)
export const deleteRuleFolder = (id: number) => api.delete(`/rule-folders/${id}`).then(r => r.data)

// ─── Subscriptions ───────────────────────────────────────────────────────────

export const getSubscriptions = () => api.get<Subscription[]>('/subscriptions').then(r => r.data)
export const createSubscription = (data: Partial<Subscription>) =>
  api.post<Subscription>('/subscriptions', data).then(r => r.data)
export const updateSubscription = (id: number, data: Partial<Subscription>) =>
  api.put<Subscription>(`/subscriptions/${id}`, data).then(r => r.data)
export const deleteSubscription = (id: number) =>
  api.delete(`/subscriptions/${id}`).then(r => r.data)
export const syncSubscription = (id: number, digest?: string) =>
  api.post(`/subscriptions/${id}/sync`, undefined, digest
    ? { headers: { 'X-Confirm-Subscription-SHA256': digest } } : {}).then(r => r.data)

export function syncReview(err: unknown) {
  if (!axios.isAxiosError(err) || err.response?.status !== 409) return
  const data = err.response.data
  if (typeof data?.sha256 === 'string' && /^[0-9a-f]{64}$/.test(data.sha256) &&
      Number.isSafeInteger(data.before) && Number.isSafeInteger(data.after)) {
    return { digest: data.sha256, before: data.before, after: data.after }
  }
}

// ─── Publish ─────────────────────────────────────────────────────────────────

export const previewConfig = () =>
  api.post<{ config: string }>('/publish/preview').then(r => r.data)
export const validateConfig = () =>
  api.post<{ valid: boolean; error?: string }>('/publish/validate').then(r => r.data)
export const applyConfig = () => api.post('/publish/apply').then(r => r.data)
export const rollbackConfig = (revision?: string) =>
  api.post('/publish/rollback', undefined, { params: { revision } }).then(r => r.data)
export const getRevisions = () =>
  api.get<{ id: string; created_at: string }[]>('/publish/revisions').then(r => r.data)
export const getPublishHistory = () =>
  api.get<PublishHistory[]>('/publish/history').then(r => r.data)

// ─── Error helper ─────────────────────────────────────────────────────────────

export function getApiError(error: unknown): string {
  if (axios.isAxiosError(error)) {
    const msg = error.response?.data?.error
    if (typeof msg === 'string' && msg.trim()) return msg
    return error.message
  }
  if (error instanceof Error) return error.message
  return 'Unknown error'
}

export interface ExitStopSummary {
 results: { id: number; name: string; error?: string }[]
 failed_count: number
}
export const stopAllExits = () => api.post<ExitStopSummary>('/exits/stop-all').then(r => r.data)
export interface RouteMatch {
 matched: boolean
 host: string
 rule?: { id: number; pattern: string; type: string; priority: number }
 exit?: { id: number; name: string; status: string }
}
export const testRoute = (host: string) => api.post<RouteMatch>('/rules/test', { host }).then(r => r.data)

export interface AccessSettings {
  enabled: boolean
  manual_ip_allowlist_enabled?: boolean
  manual_ip_allowlist: { network: string; description: string }[]
  country_filter: { enabled: boolean; standalone?: boolean }
  allowed_countries: string[]
}

export interface AccessStatus {
  revision: number
  mode: 'setup_required' | 'protected' | 'unprotected'
  settings: AccessSettings
  counts: { allowed: number; denied: number; exit_dial_failures?: number }
  geoip: {
    state: 'not_configured' | 'unavailable' | 'stale' | 'ready'
    built_at?: string
    age_seconds: number
    auto_update: boolean
  }
}


export interface AccessDecision {
  allowed: boolean
  reason: string
  country?: string
}

export const getAccessStatus = () => api.get<AccessStatus>('/access-control').then(r => r.data)
export const saveAccessSettings = (revision: number, settings: AccessSettings) =>
  api.put<AccessStatus>('/access-control', { revision, settings }).then(r => r.data)
export const getAccessCountries = () => api.get<string[]>('/access-control/countries').then(r => r.data)
export const previewAccess = (ip: string) =>
  api.post<AccessDecision>('/access-control/preview', { ip }).then(r => r.data)
