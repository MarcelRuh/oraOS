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
  let text = ''
  try {
    text = await r.text()
  } catch {
    // Antwort nicht lesbar – Standardtext unten
  }
  return errorFrom(r.status, text)
}

function errorFrom(status: number, text: string): ApiError {
  let code = 'http_' + status
  let msg = ''
  try {
    const body = JSON.parse(text) as Partial<S['Error']>
    if (body.error) {
      code = body.error.code
      msg = body.error.message
    }
  } catch {
    // kein JSON – Standardtext unten
  }
  if (!msg) {
    if (status === 401) msg = 'Bitte melde dich erneut an.'
    else if (status === 403) msg = 'Dafür fehlen dir die Rechte.'
    else if (status === 404) msg = 'Nicht gefunden.'
    else if (status === 413) msg = 'Die Datei ist zu groß.'
    else if (status === 429) msg = 'Zu viele Versuche. Bitte einen Moment warten.'
    else if (status >= 500) msg = 'Auf dem Server ist ein Fehler passiert. Details stehen im Protokoll.'
    else msg = 'Die Anfrage hat nicht geklappt.'
  }
  return new ApiError(status, code, msg)
}

type Body = object | FormData | undefined

// Hier heißt 401 „Anmeldung abgelehnt“ und nicht „Sitzung abgelaufen“.
const SIGN_IN_PATHS = ['/auth/session', '/auth/login', '/auth/passkeys/login/begin', '/auth/passkeys/login/finish']

async function send(method: string, path: string, body?: Body, retry = true, signal?: AbortSignal): Promise<Response> {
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
    r = await fetch(BASE + path, { method, headers, body: payload, credentials: 'same-origin', signal })
  } catch {
    signal?.throwIfAborted()
    throw new ApiError(0, 'network', NETWORK_MSG)
  }
  if (r.ok) return r
  const err = await toError(r)
  signal?.throwIfAborted()
  if (err.code === 'csrf_failed' && retry) {
    csrf = ''
    return send(method, path, body, false, signal)
  }
  if (r.status === 401 && !SIGN_IN_PATHS.includes(path)) onUnauthorized?.()
  throw err
}

async function json<T>(method: string, path: string, body?: Body, signal?: AbortSignal): Promise<T> {
  const r = await send(method, path, body, true, signal)
  if (r.status === 204) return undefined as T
  const text = await r.text()
  return (text ? JSON.parse(text) : undefined) as T
}

export const api = {
  get: <T>(path: string, signal?: AbortSignal) => json<T>('GET', path, undefined, signal),
  post: <T>(path: string, body?: Body) => json<T>('POST', path, body ?? {}),
  put: <T>(path: string, body?: Body) => json<T>('PUT', path, body ?? {}),
  patch: <T>(path: string, body?: Body) => json<T>('PATCH', path, body ?? {}),
  del: <T>(path: string) => json<T>('DELETE', path),
  raw: send,
}

// upload schickt Formulardaten per XHR, damit der Fortschritt sichtbar ist
// (fetch kann das beim Hochladen nicht). Abbruch über signal.
export function upload<T>(path: string, form: FormData | Blob, onProgress?: (loaded: number, total: number) => void, signal?: AbortSignal): Promise<T> {
  const once = async (retry: boolean): Promise<T> => {
    if (signal?.aborted) throw new ApiError(0, 'aborted', 'Abgebrochen.')
    const token = await ensureCsrf()
    if (signal?.aborted) throw new ApiError(0, 'aborted', 'Abgebrochen.')
    const res = await new Promise<{ status: number; text: string }>((resolve, reject) => {
      const x = new XMLHttpRequest()
      const stop = () => x.abort()
      x.open('POST', BASE + path)
      x.setRequestHeader('Accept', 'application/json')
      x.setRequestHeader('X-CSRF-Token', token)
      x.upload.onprogress = (e) => {
        if (e.lengthComputable) onProgress?.(e.loaded, e.total)
      }
      x.onload = () => resolve({ status: x.status, text: x.responseText })
      x.onerror = () => reject(new ApiError(0, 'network', NETWORK_MSG))
      x.onabort = () => reject(new ApiError(0, 'aborted', 'Abgebrochen.'))
      x.onloadend = () => signal?.removeEventListener('abort', stop)
      signal?.addEventListener('abort', stop, { once: true })
      x.send(form)
    })
    if (res.status >= 200 && res.status < 300) return (res.text ? JSON.parse(res.text) : undefined) as T
    const err = errorFrom(res.status, res.text)
    if (err.code === 'csrf_failed' && retry) {
      csrf = ''
      return once(false)
    }
    if (res.status === 401) onUnauthorized?.()
    throw err
  }
  return once(true)
}

export function enc(s: string): string {
  return encodeURIComponent(s)
}

export function errorText(e: unknown): string {
  if (e instanceof ApiError) return e.message
  return 'Etwas ist schiefgelaufen. Bitte die Seite neu laden.'
}
