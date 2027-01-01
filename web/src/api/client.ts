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
const background = { 'X-OraOS-Background': '1' }
let csrf = ''
let activeUser: S['User'] | null = null
let startedCheck = 0
let appliedCheck = 0
let session = new AbortController()
let onSession: ((s: S['Session'] | null) => void) | null = null

// setSession übernimmt eine An- oder Abmeldung (null). Späte Antworten aus der
// vorigen Sitzung wirken danach nicht mehr auf die neue.
export function setSession(s: S['Session'] | null) {
  csrf = s?.csrfToken ?? ''
  activeUser = s?.user ?? null
  reads.clear()
  session.abort()
  session = new AbortController()
}

// sessionEnd bricht ab, sobald sich jemand ab- oder neu anmeldet.
export function sessionEnd(): AbortSignal {
  return session.signal
}

// Meldet eine abgelaufene Sitzung (null) oder die eines anderen Kontos, wenn
// sich jemand in einem anderen Tab umgemeldet hat.
export function setSessionHandler(fn: ((s: S['Session'] | null) => void) | null) {
  onSession = fn
}

async function ensureCsrf(): Promise<string> {
  if (csrf) return csrf
  const mine = session
  let token = ''
  try {
    const r = await fetch(BASE + '/auth/csrf', { credentials: 'same-origin' })
    if (r.ok) token = ((await r.json()) as S['CSRFToken']).csrfToken
  } catch {
    throw new ApiError(0, 'network', NETWORK_MSG)
  }
  if (mine === session && !csrf) csrf = token
  return csrf
}

// checkSession gleicht die Oberfläche mit der Sitzung im Cookie ab. true heißt:
// dasselbe Konto mit unveränderter Rolle hat ein neues Token.
export async function checkSession(used = csrf, interactive = false): Promise<boolean> {
  if (activeUser === null) return false
  const check = ++startedCheck
  const mine = session
  let next: S['Session'] | null = null
  try {
    const r = await fetch(BASE + '/auth/session', { credentials: 'same-origin', headers: interactive ? {} : background })
    if (r.ok) next = (await r.json()) as S['Session']
    else if (r.status !== 401) return false
  } catch {
    return false
  }
  if (mine !== session) return false
  // Sichtbarkeit, ein anderer Tab und die Live-Verbindung können gleichzeitig
  // prüfen. Eine ältere Antwort darf die neuere Entscheidung nicht zurückdrehen.
  const stale = check < appliedCheck
  if (!stale) appliedCheck = check
  if (!next || next.user.id !== activeUser.id || next.user.role !== activeUser.role || next.user.name !== activeUser.name) {
    if (!stale) onSession?.(next)
    return false
  }
  if (!stale) csrf = next.csrfToken
  return csrf !== used
}

// renewCsrf entscheidet, ob sich ein abgelehnter Schreibzugriff wiederholen lässt.
// /auth/csrf liefert nur das Token vor der Anmeldung.
async function renewCsrf(mine: AbortController, used: string): Promise<boolean> {
  if (mine !== session) return false
  if (activeUser !== null) return checkSession(used)
  csrf = ''
  return true
}

const NETWORK_MSG = 'oraOS ist gerade nicht erreichbar. Bitte kurz warten und erneut versuchen.'

async function toError(r: Response, installing: boolean): Promise<ApiError> {
  let text = ''
  try {
    text = await r.text()
  } catch {
    // Antwort nicht lesbar – Standardtext unten
  }
  return errorFrom(r.status, text, installing)
}

function errorFrom(status: number, text: string, installing = false): ApiError {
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
    else if (status >= 500 && installing) {
      const reason = status === 504 ? 'Die Antwort dauerte zu lange.'
        : status === 503 ? 'Der Dienst ist vorübergehend nicht verfügbar.'
        : status === 502 ? 'Das Gateway erhielt keine gültige Antwort.'
        : 'Der Server meldete einen Fehler ohne weitere Angaben.'
      msg = `${reason} (HTTP ${status}) Prüfe vor einem neuen Versuch den aktuellen Stand im Aktivitätszentrum.`
    } else if (status >= 500) msg = 'Auf dem Server ist ein Fehler passiert. Details stehen im Protokoll.'
    else msg = 'Die Anfrage hat nicht geklappt.'
  }
  return new ApiError(status, code, msg)
}

type Body = object | FormData | undefined

// Hier heißt 401 „Anmeldung abgelehnt“ und nicht „Sitzung abgelaufen“.
const SIGN_IN_PATHS = ['/auth/session', '/auth/login', '/auth/passkeys/login/begin', '/auth/passkeys/login/finish']

async function send(method: string, path: string, body?: Body, retry = true, signal?: AbortSignal): Promise<Response> {
  if (method !== 'GET' && method !== 'HEAD') reads.clear()
  const headers: Record<string, string> = { Accept: 'application/json' }
  // Automatische Messungen dürfen einen verlassenen Schreibtisch nicht
  // angemeldet halten. Echte Eingaben werden in useSessionSync erfasst.
  if (activeUser && (method === 'GET' || method === 'HEAD')) Object.assign(headers, background)
  let payload: BodyInit | undefined
  if (body instanceof FormData) payload = body
  else if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
    payload = JSON.stringify(body)
  }
  const mine = session
  const token = method === 'GET' || method === 'HEAD' ? '' : await ensureCsrf()
  // Während der Token-Abfrage kann das Konto gewechselt haben.
  if (mine !== session) throw new ApiError(0, 'aborted', 'Abgebrochen.')
  if (token) headers['X-CSRF-Token'] = token
  let r: Response
  try {
    r = await fetch(BASE + path, { method, headers, body: payload, credentials: 'same-origin', signal })
  } catch {
    signal?.throwIfAborted()
    throw new ApiError(0, 'network', NETWORK_MSG)
  }
  if (r.ok) return r
  const err = await toError(r, method === 'POST' && (path === '/apps' || path === '/apps/custom'))
  signal?.throwIfAborted()
  if (err.code === 'csrf_failed' && retry && (await renewCsrf(mine, token)) && mine === session) return send(method, path, body, false, signal)
  if (r.status === 401 && !SIGN_IN_PATHS.includes(path)) expired(mine)
  throw err
}

function expired(mine: AbortController) {
  if (mine === session && activeUser !== null) onSession?.(null)
}

// Auch mitten in der Antwort kann die Verbindung abreißen.
async function readText(r: Response, signal?: AbortSignal): Promise<string> {
  try {
    return await r.text()
  } catch {
    signal?.throwIfAborted()
    throw new ApiError(0, 'network', NETWORK_MSG)
  }
}

async function json<T>(method: string, path: string, body?: Body, signal?: AbortSignal): Promise<T> {
  const r = await send(method, path, body, true, signal)
  if (r.status === 204) return undefined as T
  const text = await readText(r, signal)
  return (text ? JSON.parse(text) : undefined) as T
}

// Mehrere Karten und Fenster fragen beim selben Renderdurchlauf dieselben
// Übersichten ab. Nur diesen Durchlauf bündeln, nie spätere Aktualisierungen.
const summaries = new Set([
  '/jobs?limit=20&includeActive=true', '/system/update', '/system/packages', '/system/info', '/backup-checks',
  '/apps', '/files/roots', '/pools', '/datasets', '/storage/single', '/storage/raid', '/shares', '/vms',
  '/file-sync', '/notify/channels', '/file-sync/catalog', '/app-backups/settings', '/vm-backups/settings',
])
type Read = { controller: AbortController; users: number; text: Promise<string> }
const reads = new Map<string, Read>()

async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
  if (!summaries.has(path)) return json<T>('GET', path, undefined, signal)
  signal?.throwIfAborted()
  let entry = reads.get(path)
  if (!entry || entry.controller.signal.aborted) {
    const controller = new AbortController()
    const active = session.signal
    const cancel = () => controller.abort()
    active.addEventListener('abort', cancel, { once: true })
    const text = send('GET', path, undefined, true, controller.signal)
      .then((r) => readText(r, controller.signal))
      .finally(() => active.removeEventListener('abort', cancel))
    entry = { controller, users: 0, text }
    reads.set(path, entry)
    queueMicrotask(() => { if (reads.get(path) === entry) reads.delete(path) })
  }
  const read = entry
  read.users++
  return new Promise<T>((resolve, reject) => {
    const abort = () => {
      if (--read.users === 0) read.controller.abort()
      reject(signal?.reason)
    }
    signal?.addEventListener('abort', abort, { once: true })
    read.text.then((text) => {
      if (signal?.aborted) return
      read.controller.signal.throwIfAborted()
      resolve((text ? JSON.parse(text) : undefined) as T)
    }).catch(reject).finally(() => signal?.removeEventListener('abort', abort))
  })
}

export const api = {
  get,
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
    const mine = session
    const token = await ensureCsrf()
    if (mine !== session || signal?.aborted) throw new ApiError(0, 'aborted', 'Abgebrochen.')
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
    if (err.code === 'csrf_failed' && retry && (await renewCsrf(mine, token)) && mine === session) return once(false)
    if (res.status === 401) expired(mine)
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
