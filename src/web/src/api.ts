export interface ApiErrorBody { code: string; message: string; request_id: string; details?: Record<string, unknown> }

import { toastError } from './toast'

export function uuid(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') return crypto.randomUUID()
  return 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, c => {
    const r = (Math.random() * 16) | 0
    return (c === 'x' ? r : (r & 0x3) | 0x8).toString(16)
  })
}

const ACCESS_KEY = 'clothp_access_token'
const REFRESH_KEY = 'clothp_refresh_token'
const token = () => localStorage.getItem(ACCESS_KEY)

/* 登录态失效统一回登录页；并发请求同时 401 时只跳转一次 */
let redirectingToLogin = false
function redirectToLogin() {
  if (redirectingToLogin) return
  redirectingToLogin = true
  localStorage.removeItem(ACCESS_KEY)
  localStorage.removeItem(REFRESH_KEY)
  window.location.href = '/login'
}

/* 从访问令牌（可为已过期令牌）载荷读取原会话终端类型：刷新必须沿用原终端，
 * 否则服务端按 client_scope 校验会返回 403（设计 5.6.1）。 */
function clientTypeOf(jwt: string | null): string {
  if (jwt) {
    try {
      const part = jwt.split('.')[1].replace(/-/g, '+').replace(/_/g, '/')
      const payload = JSON.parse(atob(part + '='.repeat((4 - part.length % 4) % 4)))
      if (payload?.client_type === 'mobile' || payload?.client_type === 'pc') return payload.client_type
    } catch { /* 非法令牌按默认终端处理 */ }
  }
  return 'pc'
}

/* ===== 用户操作上报：点击菜单/按钮、键盘操作、打开页面等均算操作；
 * 服务端按最近操作时间判断会话是否失效（检测窗口默认 30 分钟，窗口内有过操作不注销）。 ===== */
const ACTIVITY_INTERVAL_MS = 10_000
let lastActivitySentAt = 0
let activityTimer: number | undefined

export function reportActivity(): void {
  if (!token()) return
  const wait = ACTIVITY_INTERVAL_MS - (Date.now() - lastActivitySentAt)
  if (wait <= 0) {
    sendActivity()
    return
  }
  /* 节流窗口内的最后一次操作也必须落库（尾沿上报），避免长时间静默后误判无操作 */
  if (activityTimer !== undefined) return
  activityTimer = window.setTimeout(() => {
    activityTimer = undefined
    sendActivity()
  }, wait)
}

function sendActivity(): void {
  const sentToken = token()
  if (!sentToken) return
  lastActivitySentAt = Date.now()
  fetch('/api/v1/auth/activity', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${sentToken}`, 'X-Request-Id': `web-${uuid()}` },
    body: '{}',
  }).catch(() => { /* 网络异常静默，不影响正常请求与登录态 */ })
}

type RefreshResult = { ok: true; token: string } | { ok: false; expired: boolean }
let refreshPromise: Promise<RefreshResult> | null = null

/** 用刷新令牌换新会话（服务端会轮换刷新令牌并吊销旧会话）；并发 401 共享同一次刷新。
 *  expired=true 表示刷新令牌已失效需重新登录；false 表示网络/服务暂时异常，保留登录态。 */
function refreshAccessToken(failedToken: string | null): Promise<RefreshResult> {
  const current = token()
  if (current && current !== failedToken) return Promise.resolve({ ok: true, token: current })
  if (!refreshPromise) {
    refreshPromise = (async (): Promise<RefreshResult> => {
      const refreshToken = localStorage.getItem(REFRESH_KEY)
      if (!refreshToken) return { ok: false, expired: true }
      try {
        const response = await fetch('/api/v1/auth/refresh', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'X-Request-Id': `web-${uuid()}` },
          body: JSON.stringify({ refresh_token: refreshToken, node_id: 'web-local', client_type: clientTypeOf(failedToken) }),
        })
        if (response.status === 401 || response.status === 403 || response.status === 400) return { ok: false, expired: true }
        if (!response.ok) return { ok: false, expired: false }
        const data = await response.json().catch(() => ({})) as { access_token?: string; refresh_token?: string }
        if (!data.access_token) return { ok: false, expired: true }
        localStorage.setItem(ACCESS_KEY, data.access_token)
        if (data.refresh_token) localStorage.setItem(REFRESH_KEY, data.refresh_token)
        else localStorage.removeItem(REFRESH_KEY)
        return { ok: true, token: data.access_token }
      } catch {
        return { ok: false, expired: false }
      }
    })().finally(() => { refreshPromise = null })
  }
  return refreshPromise.then(result => {
    if (result.ok) return result
    /* 刷新期间其他标签页可能已写入新令牌：直接复用，避免误判失效 */
    const latest = token()
    if (result.expired && latest && latest !== failedToken) return { ok: true, token: latest }
    return result
  })
}

export async function api<T>(path: string, options: RequestInit = {}, config: { silent?: boolean } = {}): Promise<T> {
  const skipAuthRedirect = ['/auth/login', '/auth/unified-login', '/auth/account-login', '/platform/auth/login', '/auth/refresh'].includes(path)
    || path.startsWith('/public/trial-auth/') || path.startsWith('/public/trial-enter')
    || path.startsWith('/public/login-qr/') || path.startsWith('/auth/trial/') || path === '/auth/phone-login'
  let requestToken = token()
  for (let attempt = 0; ; attempt++) {
    const headers = new Headers(options.headers)
    if (!headers.has('Content-Type') && options.body) headers.set('Content-Type', 'application/json')
    if (requestToken) headers.set('Authorization', `Bearer ${requestToken}`)
    headers.set('X-Request-Id', `web-${uuid()}`)
    const response = await fetch(`/api/v1${path}`, { ...options, headers })
    /* 令牌过期但 3 分钟内有操作：服务端换发新访问令牌（过期期限延长 30 分钟可配置），前端静默替换 */
    const renewedToken = response.headers.get('X-Access-Token')
    if (renewedToken) localStorage.setItem(ACCESS_KEY, renewedToken)
    const body = await response.json().catch(() => ({}))
    if (response.ok) return body as T
    /* 仅登录态失效才刷新令牌/跳登录；业务 401（验证码失效、观看票据无效等）按普通错误提示 */
    if (response.status === 401 && body.code === 'UNAUTHENTICATED' && !skipAuthRedirect && requestToken) {
      if (attempt === 0) {
        const refreshed = await refreshAccessToken(requestToken)
        if (refreshed.ok) { requestToken = refreshed.token; continue }
        if (!refreshed.expired) break // 网络抖动/服务异常：不清登录态，直接抛错
      }
      redirectToLogin()
    }
    const error = new Error(body.message || `请求失败 (${response.status})`) as Error & { code?: string; details?: unknown }
    error.code = body.code
    error.details = body.details
    console.error('[api]', path, error.code, error.message)
    if (!config.silent) toastError(error.message)
    throw error
  }
  const error = new Error('登录状态刷新失败，请稍后重试') as Error & { code?: string; details?: unknown }
  error.code = 'UNAUTHENTICATED'
  console.error('[api]', path, error.code, error.message)
  if (!config.silent) toastError(error.message)
  throw error
}

/* 产品列表接口默认每页 30 条并按 id 游标分页；下拉/检索等需要全量产品的页面用此函数拉取全部页 */
export async function listAllProducts(config: { silent?: boolean } = {}): Promise<any[]> {
  const items: any[] = []
  let cursor = ''
  for (let page = 0; page < 1000; page++) {
    const query = new URLSearchParams({ limit: '100' })
    if (cursor) query.set('cursor', cursor)
    const data = await api<{ items?: any[]; next_cursor?: string | null; has_more?: boolean }>(`/products?${query.toString()}`, {}, config)
    items.push(...(data.items || []))
    if (!data.has_more || !data.next_cursor) break
    cursor = data.next_cursor
  }
  return items
}

export async function platformApi<T>(path: string, options: RequestInit = {}, config: { silent?: boolean } = {}): Promise<T> {
  const headers = new Headers(options.headers)
  if (!headers.has('Content-Type') && options.body) headers.set('Content-Type', 'application/json')
  const platformToken = localStorage.getItem('clothp_platform_access_token')
  if (platformToken) headers.set('Authorization', `Bearer ${platformToken}`)
  headers.set('X-Request-Id', `platform-web-${uuid()}`)
  const response = await fetch(`/api/v1/platform${path}`, { ...options, headers })
  const renewedPlatformToken = response.headers.get('X-Access-Token')
  if (renewedPlatformToken) localStorage.setItem('clothp_platform_access_token', renewedPlatformToken)
  const body = await response.json().catch(() => ({}))
  if (!response.ok) {
    if (response.status === 401 && path !== '/auth/login') {
      localStorage.removeItem('clothp_platform_access_token')
      window.location.href = '/platform/login'
    }
    const error = new Error(body.message || `请求失败 (${response.status})`) as Error & { code?: string }
    error.code = body.code
    console.error('[platformApi]', path, error.code, error.message)
    if (!config.silent) toastError(error.message)
    throw error
  }
  return body as T
}

export function command<T>(path: string, payload: unknown, method = 'POST'): Promise<T> {
  return api<T>(path, {
    method,
    headers: { 'Idempotency-Key': uuid() },
    body: JSON.stringify(payload),
  })
}

export function formatTime(micros?: number | null) {
  if (!micros) return '—'
  return new Date(micros / 1000).toLocaleString('zh-CN', { hour12: false })
}

export function formatDuration(totalSeconds: number | null | undefined): string {
  if (totalSeconds === null || totalSeconds === undefined || Number.isNaN(Number(totalSeconds))) return '—'
  let seconds = Math.trunc(Number(totalSeconds))
  const sign = seconds < 0 ? '-' : ''
  seconds = Math.abs(seconds)
  const hours = Math.floor(seconds / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  const rest = seconds % 60
  return `${sign}${hours}小时${minutes}分${rest}秒`
}

export const statusText: Record<string, string> = {
  draft: '草稿', active: '启用', disabled: '停用', pending_release: '待下发',
  in_production: '生产中', paused: '暂停中', completed: '已完工', cancelled: '已取消',
  unassigned: '待派工', assigned: '已派工', in_progress: '进行中', pending: '待审批',
  approved: '已通过', rejected: '已驳回', withdrawn: '已撤销', confirmed: '已确认', normal: '正常', reversal: '冲销',
}
