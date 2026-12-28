import { AuthInfoResponse } from '../gen/neuvoices/v1/auth'
import { HealthResponse, SiteStatsResponse, User } from '../gen/neuvoices/v1/common'
import { CloneVoiceRequest, CloneVoiceResponse, ListVoicesResponse } from '../gen/neuvoices/v1/voice'

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
  ) {
    super(message)
    this.name = 'ApiError'
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  let resp: Response
  try {
    resp = await fetch(path, {
      method,
      credentials: 'include',
      headers: body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    })
  } catch {
    throw new ApiError(0, 'NETWORK_ERROR', '无法连接服务器，请确认后端服务已启动')
  }
  const text = await resp.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = null
    }
  }
  if (!resp.ok) {
    const err = data as { code?: string; message?: string } | null
    throw new ApiError(resp.status, err?.code ?? `HTTP_${resp.status}`, err?.message ?? `请求失败 (${resp.status})`)
  }
  return (data ?? {}) as T
}

export interface AuthInfo {
  enabledProviders: string[]
  devLogin: boolean
}

export const api = {
  health: () => request<unknown>('GET', '/api/v1/health').then((d) => HealthResponse.fromJSON(d)),
  stats: () => request<unknown>('GET', '/api/v1/stats').then((d) => SiteStatsResponse.fromJSON(d)),
  visitPage: () => request<unknown>('POST', '/api/v1/stats/visit').then((d) => SiteStatsResponse.fromJSON(d)),
  me: () => request<unknown>('GET', '/api/v1/auth/me').then((d) => User.fromJSON(d)),
  logout: () => request<unknown>('POST', '/api/v1/auth/logout'),
  authInfo: () => request<unknown>('GET', '/api/v1/auth/providers').then((d) => AuthInfoResponse.fromJSON(d)) as Promise<AuthInfo>,
  devLogin: (email = 'dev@neuvoices.local', name = 'Dev User') =>
    request<unknown>('POST', '/api/v1/auth/dev-login', { email, name }).then((d) => User.fromJSON(d)),
  listVoices: () => request<unknown>('GET', '/api/v1/voices').then((d) => ListVoicesResponse.fromJSON(d)),
  cloneVoice: (req: CloneVoiceRequest) =>
    request<unknown>('POST', '/api/v1/voices/clone', CloneVoiceRequest.toJSON(req)).then((d) =>
      CloneVoiceResponse.fromJSON(d),
    ),
  loginUrl: (provider: string, redirect = '/studio') =>
    `/api/v1/auth/${provider}/login?redirect=${encodeURIComponent(redirect)}`,
}
