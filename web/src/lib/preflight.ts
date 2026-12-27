// Vorprüfung vor einer Installation: wann sie blockiert, warnt oder entfällt.
// Die Installation prüft auf dem Server noch einmal selbst.
import type { S } from '../api/client'

export type Preflight = S['AppPreflight']
/** Ergebnis zu genau dem Stand (key), der geprüft wurde. */
export type PreflightDone = { key: string; result?: Preflight; error?: string; status?: number }
export type PreflightState =
  | { state: 'idle' }
  | { state: 'checking' }
  | { state: 'ok' | 'warn'; freeBytes?: number; warnings: Preflight['warnings'] }
  | { state: 'error' | 'skipped'; error: string }

/** Nur ein klares Nein des Servers hält die Installation auf. */
const refused = (status: number | undefined) => status !== undefined && status >= 400 && status < 500 && ![401, 404, 405, 408, 429].includes(status)

/** key = geprüfter Stand; null, solange das Formular unvollständig ist. */
export function preflightState(key: string | null, done: PreflightDone | undefined): PreflightState {
  if (key === null) return { state: 'idle' }
  // Nach jeder Änderung gilt das alte Ergebnis nicht mehr.
  if (!done || done.key !== key) return { state: 'checking' }
  if (done.result) {
    const warnings = done.result.warnings ?? []
    return { state: warnings.length ? 'warn' : 'ok', freeBytes: done.result.freeBytes, warnings }
  }
  return { state: refused(done.status) ? 'error' : 'skipped', error: done.error ?? '' }
}

export const preflightBlocks = (s: PreflightState) => s.state === 'checking' || s.state === 'error'
