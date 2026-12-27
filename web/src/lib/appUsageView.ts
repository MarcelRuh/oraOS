// Welche Zeilen der App-Verbrauch in welcher Reihenfolge zeigt. Nur Logik, keine Oberfläche.
import type { S } from '../api/client'
import { sortApps, type AppSort } from './appSort'

type Usage = S['AppUsage']

/** Sortierte Apps, angeheftete zuerst; Gestoppte fehlen auf Wunsch. */
export function usageOrder(items: readonly Usage[], { sort, favorites, hideStopped }: { sort: AppSort; favorites: readonly string[]; hideStopped: boolean }, lang: string): string[] {
  const pinned = new Set(favorites)
  const rows = sortApps(items, sort, lang).filter((app) => !hideStopped || app.state !== 'stopped')
  return [...rows.filter((app) => pinned.has(app.id)), ...rows.filter((app) => !pinned.has(app.id))].map((app) => app.id)
}

/**
 * Festgehaltene Reihenfolge, solange jemand die Liste bedient: Bekannte Zeilen bleiben
 * an ihrem Platz, neue kommen ans Ende, entfernte Apps fallen weg.
 */
export function steadyOrder(kept: readonly string[], fresh: readonly string[], items: readonly Usage[]): string[] {
  const exists = new Set(items.map((app) => app.id))
  const known = new Set(kept)
  return [...kept.filter((id) => exists.has(id)), ...fresh.filter((id) => !known.has(id))]
}

const MiB = 1024 * 1024

/** Erreichte Warnwerte einer App; 0 heißt „keine Warnung“. */
export function overLimit(usage: Pick<Usage, 'cpuPercent' | 'memoryBytes'>, care: Pick<S['AppCare'], 'cpu' | 'ramMiB'> | undefined): { cpu: boolean; ram: boolean } {
  return {
    cpu: !!care && care.cpu > 0 && (usage.cpuPercent ?? 0) >= care.cpu,
    ram: !!care && care.ramMiB > 0 && (usage.memoryBytes ?? 0) >= care.ramMiB * MiB,
  }
}
