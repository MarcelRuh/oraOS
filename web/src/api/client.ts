// Schlanker API-Client: Cookies + CSRF-Header, verständliche Fehlermeldungen.
import type { components } from './schema'

export type S = components['schemas']

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

const BASE = '/api/v1'
let csrf = ''
let onUnauthorized: (() => void) | null = null

export function setCsrf(token: string) {
  csrf = token
}

export function setUnauthorizedHandler(fn: (() => void) | null) {
  onUnauthorized = fn
}

async function ensureCsrf(): Promise<string> {
  if (!csrf) {
    const r = await fetch(BASE + '/auth/csrf', { credentials: 'same-origin' })
    if (r.ok) csrf = ((await r.json()) as S['CSRFToken']).csrfToken
  }
  return csrf
}

const NETWORK_MSG = 'oraOS ist gerade nicht erreichbar. Bitte kurz warten und erneut versuchen.'

async function toError(r: Response): Promise<ApiError> {
  let code = 'http_' + r.status
  let msg = ''
  try {
    const body = (await r.json()) as Partial<S['Error']>
    if (body.error) {
      code = body.error.code
      msg = body.error.message
    }
  } catch {
    // kein JSON – Standardtext unten
  }
  if (!msg) {
    if (r.status === 401) msg = 'Bitte melde dich erneut an.'
    else if (r.status === 403) msg = 'Dafür fehlen dir die Rechte.'
    else if (r.status === 404) msg = 'Nicht gefunden.'
    else if (r.status === 413) msg = 'Die Datei ist zu groß.'
    else if (r.status === 429) msg = 'Zu viele Versuche. Bitte einen Moment warten.'
    else if (r.status >= 500) msg = 'Auf dem Server ist ein Fehler passiert. Details stehen im Protokoll.'
    else msg = 'Die Anfrage hat nicht geklappt.'
  }
  return new ApiError(r.status, code, msg)
}

type Body = object | FormData | undefined

async function send(method: string, path: string, body?: Body, retry = true): Promise<Response> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  let payload: BodyInit | undefined
  if (body instanceof FormData) payload = body
  else if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
    payload = JSON.stringify(body)
  }
  if (method !== 'GET' && method !== 'HEAD') headers['X-CSRF-Token'] = await ensureCsrf()
  let r: Response
  try {
    r = await fetch(BASE + path, { method, headers, body: payload, credentials: 'same-origin' })
  } catch {
    throw new ApiError(0, 'network', NETWORK_MSG)
  }
  if (r.ok) return r
  const err = await toError(r)
  if (err.code === 'csrf_failed' && retry) {
    csrf = ''
    return send(method, path, body, false)
  }
  if (r.status === 401 && path !== '/auth/login' && path !== '/auth/session') onUnauthorized?.()
  throw err
}

async function json<T>(method: string, path: string, body?: Body): Promise<T> {
  const r = await send(method, path, body)
  if (r.status === 204) return undefined as T
  const text = await r.text()
  return (text ? JSON.parse(text) : undefined) as T
}

export const api = {
  get: <T>(path: string) => json<T>('GET', path),
  post: <T>(path: string, body?: Body) => json<T>('POST', path, body ?? {}),
  put: <T>(path: string, body?: Body) => json<T>('PUT', path, body ?? {}),
  patch: <T>(path: string, body?: Body) => json<T>('PATCH', path, body ?? {}),
  del: <T>(path: string) => json<T>('DELETE', path),
  raw: send,
}

export function enc(s: string): string {
  return encodeURIComponent(s)
}

export function errorText(e: unknown): string {
  if (e instanceof ApiError) return e.message
  return 'Etwas ist schiefgelaufen. Bitte die Seite neu laden.'
}
