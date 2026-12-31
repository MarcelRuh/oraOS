// Übernahme einer App aus einem Docker-Compose-Ordner: Namen und Prüfergebnis ohne Oberfläche.
import type { S } from '../../api/client'
import { appSlug } from './compose'

// Antwort der Prüfung. mounts[].source ist der Pfad im gewählten Ordner. layout nennt das erkannte
// Format: ein gewöhnlicher Projektordner oder ein Paket von export-compose.py. Ältere Server lassen es weg.
export type ImportPreview = S['ComposeImportPreview']

// Dieselbe Regel wie bei „Eigene App“ (CustomAppInstall.name).
const NAME_RE = /^[a-z][a-z0-9-]{1,30}$/
const NAME_MAX = 31

export function nameProblem(name: string, taken: string[]): '' | 'invalid' | 'taken' {
  if (!NAME_RE.test(name)) return 'invalid'
  return taken.includes(name) ? 'taken' : ''
}

/** /DATA/Import/Nextcloud → nextcloud, bei belegtem Namen nextcloud-2. Leer, wenn der Ordnername keinen hergibt. */
export function suggestName(folder: string, taken: string[]): string {
  const base = appSlug(folder.split('/').filter(Boolean).pop() ?? '')
  if (!base || !taken.includes(base)) return base
  for (let n = 2; ; n++) {
    const name = base.slice(0, NAME_MAX - `-${n}`.length).replace(/-+$/, '') + `-${n}`
    if (!taken.includes(name)) return name
  }
}

/** Ordner je Dienst, in der Reihenfolge der Compose-Datei. */
export function byService({ services, mounts }: Pick<ImportPreview, 'services' | 'mounts'>) {
  return [...new Set([...services, ...mounts.map((m) => m.service)])].map((service) => ({ service, mounts: mounts.filter((m) => m.service === service) }))
}
