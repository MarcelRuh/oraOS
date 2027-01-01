// Vorprüfung vor einer Installation: wann sie blockiert, warnt oder entfällt.
// Die Installation prüft auf dem Server noch einmal selbst.
import type { S } from '../api/client'

export type Preflight = S['AppPreflight']
/** Ordner, für den oraOS beim Installieren die Berechtigung setzen darf. */
export type PermissionFolder = NonNullable<Preflight['permissionFolders']>[number]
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

/** Zusatz für die Installation: nur gewählte Ordner aus genau der Prüfung, die für key gilt – sonst kein Feld. */
export function permissionBody(key: string | null, done: PreflightDone | undefined, chosen: readonly string[]): Pick<S['AppInstall'], 'setPermissions'> {
  const offered = key !== null && done?.key === key ? (done.result?.permissionFolders ?? []) : []
  const ids = offered.map((f) => f.id).filter((id) => chosen.includes(id))
  return ids.length > 0 ? { setPermissions: ids } : {}
}

export const preflightBlocks = (s: PreflightState) => s.state === 'checking' || s.state === 'error'
