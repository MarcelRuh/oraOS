// Zwischenablage von „Dateien“: Sie merkt sich nur Pfade und nur, solange das Fenster
// offen ist. Kopiert wird auf dem Server, nichts davon geht durch den Browser.
import type { S } from '../api/client'

// canCopy: Verknüpfungen, Spezialdateien und von oraOS verwaltete Ordner lehnt der Server ab.
export const canCopy = (e: Pick<S['FileEntry'], 'kind' | 'link' | 'protected'>) => e.kind !== 'other' && !e.link && !(e.protected && e.kind === 'dir')

const FIELD = 'input:not([type="checkbox"]), textarea, select, [contenteditable]:not([contenteditable="false"])'
const KEYS: Record<string, 'all' | 'copy' | 'cut' | 'paste'> = { a: 'all', c: 'copy', x: 'cut', v: 'paste' }

type Keys = Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'altKey' | 'shiftKey' | 'defaultPrevented' | 'target'>

// clipKey sagt, was eine Taste in „Dateien“ tut. Texteingaben behalten ihre eigenen Tasten.
export function clipKey(e: Keys): 'all' | 'copy' | 'cut' | 'paste' | 'clear' | undefined {
  if (e.defaultPrevented || e.altKey || e.shiftKey || (e.target as Element | null)?.closest?.(FIELD)) return
  const mod = e.ctrlKey || e.metaKey
  if (e.key === 'Escape') return mod ? undefined : 'clear'
  return mod ? KEYS[e.key.toLowerCase()] : undefined
}
