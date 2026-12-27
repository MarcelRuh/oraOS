import type { S } from '../api/client'

export type AppSort = { key: 'name' | 'cpuPercent' | 'memoryBytes'; desc: boolean }

/** Ein weiterer Klick dreht die Richtung; Verbrauch beginnt mit dem höchsten Wert. */
export function nextSort(now: AppSort, key: AppSort['key']): AppSort {
  return { key, desc: now.key === key ? !now.desc : key !== 'name' }
}

/** Fehlende Messwerte (bei Namen: gestoppte Apps) stehen in beiden Richtungen am Ende. */
export function sortApps(apps: readonly S['AppUsage'][], { key, desc }: AppSort, lang: string): S['AppUsage'][] {
  const collator = new Intl.Collator(lang, { numeric: true, sensitivity: 'base' })
  const rows = apps.map((app) => {
    const value = key === 'name' ? 0 : app[key]
    return { app, value: value ?? NaN, last: key === 'name' ? app.state === 'stopped' : !Number.isFinite(value) }
  })
  rows.sort((a, b) => {
    if (a.last !== b.last) return a.last ? 1 : -1
    const byName = collator.compare(a.app.name, b.app.name)
    const diff = key === 'name' ? byName : a.last ? 0 : a.value - b.value
    return (desc ? -diff : diff) || byName || collator.compare(a.app.id, b.app.id)
  })
  return rows.map((row) => row.app)
}
