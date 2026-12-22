// Client für die Installer-API (/api/install). Getrennt vom Haupt-Client:
// kein CSRF-Token (der Installer prüft Sec-Fetch-Site/Origin), dafür das
// Feld eines Eingabefehlers, damit die Oberfläche es markieren kann.

export type Choice = { id: string; label: string; group?: string }

export type Defaults = { hostname: string; timezone: string; keyboard: string; user: string }

export type Access = { urls: string[]; code: string; fingerprint?: string }

export type Info = {
  product: string
  version: string
  minDiskBytes: number
  minPassword: number
  timezones: Choice[]
  keyboards: Choice[]
  defaults: Defaults
  local: boolean
  authenticated: boolean
  remoteEnabled: boolean
  access?: Access
}

export type DiskRole = 'available' | 'system' | 'in_use' | 'blocked'

export type Disk = {
  byId: string
  devPath: string
  serial: string
  wwn?: string
  model: string
  vendor?: string
  sizeBytes: number
  rotational: boolean
  transport?: string
  removable: boolean
  role: DiskRole
  reasons?: string[]
  hasData: boolean
  dataHints?: string[]
  pool?: string
  devIdentity?: boolean
  confirm?: string
  eligible: boolean
  why?: string
}

export type DiskList = {
  disks: Disk[]
  failClosed: boolean
  warnings?: string[]
  container?: string
  scannedAt: string
  minBytes: number
}

export type Phase = 'idle' | 'running' | 'done' | 'failed'

export type Status = {
  phase: Phase
  step?: string
  stepIndex: number
  steps: string[]
  percent: number
  error?: string
  disk?: string
  hostname?: string
  user?: string
  startedAt?: string
  finishedAt?: string
  warnings?: string[]
  logSeq: number
  power?: string
}

export type LogLevel = 'info' | 'warn' | 'error' | 'cmd'

export type LogEntry = { seq: number; time: string; level: LogLevel; text: string }

export type LogPage = { entries: LogEntry[]; seq: number }

export type Settings = {
  disk: string
  confirm: string
  hostname: string
  timezone: string
  keyboard: string
  user: string
  password: string
}

export type SettingsField = keyof Settings

export class InstallError extends Error {
  status: number
  code: string
  field?: string
  retryAfter?: number

  constructor(status: number, code: string, message: string, field?: string, retryAfter?: number) {
    super(message)
    this.name = 'InstallError'
    this.status = status
    this.code = code
    this.field = field
    this.retryAfter = retryAfter
  }
}

let unauthorized: (() => void) | null = null

// Wird aufgerufen, wenn die Fernsitzung abgelaufen ist (401 unauthenticated).
export function onUnauthorized(fn: (() => void) | null) {
  unauthorized = fn
}

async function request<T>(method: 'GET' | 'POST', path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  let res: Response
  let text: string
  try {
    res = await fetch(`/api/install${path}`, {
      method,
      signal,
      credentials: 'same-origin',
      cache: 'no-store',
      headers: body === undefined ? { Accept: 'application/json' } : { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    text = await res.text()
  } catch {
    throw new InstallError(0, 'network', '')
  }
  let data: unknown = undefined
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = undefined
    }
  }
  if (!res.ok) {
    const err = (data as { error?: { code?: string; message?: string; field?: string } } | undefined)?.error
    const ra = Number(res.headers.get('Retry-After') ?? '')
    const e = new InstallError(res.status, err?.code ?? 'http_' + res.status, err?.message ?? res.statusText, err?.field, Number.isFinite(ra) && ra > 0 ? ra : undefined)
    if (res.status === 401 && e.code === 'unauthenticated') unauthorized?.()
    throw e
  }
  if (!data || typeof data !== 'object' || Array.isArray(data)) throw new InstallError(res.status, 'invalid_response', '')
  return data as T
}

async function readStatus(method: 'GET' | 'POST', path: string, settings?: Settings, signal?: AbortSignal) {
  const s = await request<Status>(method, path, settings, signal)
  if (!['idle', 'running', 'done', 'failed'].includes(s.phase) || !Array.isArray(s.steps)) {
    throw new InstallError(0, 'invalid_response', '')
  }
  return s
}

export const install = {
  info: () => request<Info>('GET', '/info'),
  login: (code: string) => request<{ authenticated: boolean }>('POST', '/login', { code }),
  logout: () => request<unknown>('POST', '/logout', {}),
  disks: () => request<DiskList>('GET', '/disks'),
  start: (s: Settings) => readStatus('POST', '/start', s),
  status: (signal?: AbortSignal) => readStatus('GET', '/status', undefined, signal),
  log: (since: number, signal?: AbortSignal) => request<LogPage>('GET', `/log?since=${since}`, undefined, signal),
  power: (action: 'reboot' | 'poweroff') => request<{ power: string }>('POST', '/power', { action }),
}

// Fehlertext für die Anzeige. Meldungen des Servers sind deutsch; für
// Netzwerkfehler gibt es eine eigene Übersetzung.
export function installErrorText(err: unknown, t: (de: string, en: string) => string): string {
  if (err instanceof InstallError) {
    if (err.code === 'invalid_response') return t('Der Installer hat eine ungültige Antwort gesendet.', 'The installer sent an invalid response.')
    if (err.code === 'network') return t('Keine Verbindung zum Installer.', 'No connection to the installer.')
    if (err.message) return err.message
    return t(`Fehler ${err.status}`, `Error ${err.status}`)
  }
  return err instanceof Error ? err.message : String(err)
}
