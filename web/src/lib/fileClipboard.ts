// Zwischenablage von „Dateien“: Sie merkt sich nur Pfade und nur, solange das Fenster
// offen ist. Kopiert wird auf dem Server, nichts davon geht durch den Browser.
import type { S } from '../api/client'
import { baseName, inside } from './fileRoots'

// canCopy: Verknüpfungen, Spezialdateien und von oraOS verwaltete Ordner lehnt der Server ab.
export const canCopy = (e: Pick<S['FileEntry'], 'kind' | 'link' | 'protected'>) => e.kind !== 'other' && !e.link && !(e.protected && e.kind === 'dir')

const FIELD = 'input:not([type="checkbox"]), textarea, select, [contenteditable]:not([contenteditable="false"])'
const KEYS: Record<string, 'all' | 'copy' | 'paste'> = { a: 'all', c: 'copy', v: 'paste' }

type Keys = Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'altKey' | 'shiftKey' | 'defaultPrevented' | 'target'>

// clipKey sagt, was eine Taste in „Dateien“ tut. Texteingaben behalten ihre eigenen Tasten.
export function clipKey(e: Keys): 'all' | 'copy' | 'paste' | 'clear' | undefined {
  if (e.defaultPrevented || e.altKey || e.shiftKey || (e.target as Element | null)?.closest?.(FIELD)) return
  const mod = e.ctrlKey || e.metaKey
  if (e.key === 'Escape') return mod ? undefined : 'clear'
  return mod ? KEYS[e.key.toLowerCase()] : undefined
}

export type PasteResult = {
  dest: string
  made: string[]
  // Neue Namen, weil der alte im Ziel schon vergeben war
  renamed: string[]
  // Ohne error: Der Ordner sollte in sich selbst.
  failed: { path: string; error?: unknown }[]
  // Nicht mehr versucht, weil Verbindung oder Anmeldung weg ist
  left: string[]
}

// pasteAll kopiert nacheinander. Ein Fehler betrifft nur seinen Eintrag, außer ohne
// Verbindung oder Anmeldung: Dann hätte auch der Rest keinen Erfolg.
export async function pasteAll(
  paths: string[],
  dest: string,
  copy: (path: string, dest: string) => Promise<string>,
  { step, ended }: { step: (done: number) => void; ended: () => boolean },
): Promise<PasteResult> {
  const result: PasteResult = { dest, made: [], renamed: [], failed: [], left: [] }
  for (const [i, path] of paths.entries()) {
    if (ended()) return { ...result, left: paths.slice(i) }
    step(i)
    if (inside(dest, path)) {
      result.failed.push({ path })
      continue
    }
    try {
      const made = await copy(path, dest)
      result.made.push(made)
      if (baseName(made) !== baseName(path)) result.renamed.push(baseName(made))
    } catch (error) {
      result.failed.push({ path, error })
      const status = (error as { status?: number }).status
      if (status === 0 || status === 401) return { ...result, left: paths.slice(i + 1) }
    }
  }
  return result
}
