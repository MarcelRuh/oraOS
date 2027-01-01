// Vorprüfung vor einer Installation: wann sie blockiert, warnt oder entfällt.
// Die Installation prüft auf dem Server noch einmal selbst.
import type { S } from '../api/client'

export type Preflight = S['AppPreflight']
/** Möglicher Ordner für die Berechtigung. Ob die UID der App passt, prüft erst der Server beim Setzen. */
export type PermissionFolder = S['AppPermissionFolders'][number]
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

/**
 * Zusatz für die Installation: immer automatisch, mit allen Ordnern aus genau der
 * Prüfung, die für key gilt. Ohne sie fehlen die IDs – dann setzt oraOS nichts.
 */
export function installPermissions(key: string | null, done: PreflightDone | undefined): { autoPermissions: true; setPermissions?: string[] } {
  const ids = key !== null && done?.key === key ? (done.result?.permissionFolders ?? []).map((f) => f.id) : []
  return { autoPermissions: true, ...(ids.length > 0 ? { setPermissions: ids } : {}) }
}

/** „Berechtigungen aktualisieren“: alle geladenen Ordner samt Inhalt, null = nichts zu tun. */
export function updatePermissions(folders: readonly PermissionFolder[]): S['AppPermissionInput'] | null {
  const ids = folders.map((f) => f.id)
  return ids.length > 0 ? { setPermissions: ids, recursivePermissions: ids } : null
}

export const preflightBlocks = (s: PreflightState) => s.state === 'checking' || s.state === 'error'
