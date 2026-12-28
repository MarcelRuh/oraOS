// Dateiwerkzeuge: Daten der Schnittstelle und was sich ohne Oberfläche daraus ableiten lässt.
export type ToolFile = { path: string; bytes: number; modified: string; used: string }
export type FolderItem = { name: string; path: string; folder: boolean; bytes: number; files: number }
export type FolderSizes = {
  path: string
  bytes: number
  files: number
  items: FolderItem[]
  restCount: number
  restBytes: number
  skipped: number
  limited: boolean
}
export type LargeFiles = { items: ToolFile[]; count: number; bytes: number; accessTimes: boolean; skipped: number; limited: boolean }
export type DuplicateGroup = { bytes: number; count: number; files: ToolFile[] }
export type Duplicates = { groups: DuplicateGroup[]; wasted: number; files: number; skipped: number; limited: boolean }
export type Comparison = {
  a: ToolFile
  b: ToolFile
  equal: boolean
  sameFile: boolean
  firstDifference: number | null
  line?: number
  textA?: string
  textB?: string
}
export type RenameRule = {
  name: string
  find: string
  replace: string
  ignoreCase: boolean
  case: '' | 'lower' | 'upper'
  prefix: string
  suffix: string
  number: boolean
  start: number
  digits: number
  extension: boolean
}
export type RenameStatus = 'ok' | 'same' | 'invalid' | 'conflict' | 'protected' | 'missing'
export type RenameItem = { path: string; from: string; to: string; folder: boolean; status: RenameStatus; reason?: string }
export type RenamePreview = { items: RenameItem[]; changes: number; problems: number; token: string }

/** So viele Einträge nimmt der Server auf einmal an. */
export const RENAME_MAX = 500
export const EMPTY_RULE: RenameRule = {
  name: '', find: '', replace: '', ignoreCase: false, case: '', prefix: '', suffix: '', number: false, start: 1, digits: 2, extension: false,
}
/** Eine leere Regel ändert nichts, dafür braucht es keine Vorschau. */
export const ruleActive = (r: RenameRule): boolean => !!(r.name || r.find || r.case || r.prefix || r.suffix || r.number)

/** Pfad ab dem durchsuchten Ordner; außerhalb davon der ganze Pfad. */
export function within(path: string, base: string): string {
  const start = base.endsWith('/') ? base : base + '/'
  return path.startsWith(start) ? path.slice(start.length) : path
}

/** Unbekannte Zeiten kommen als Jahr 1. */
export const knownTime = (iso: string): boolean => new Date(iso).getTime() > 0

export type Tile = { x: number; y: number; w: number; h: number }

/**
 * Kacheln, deren Fläche dem Wert entspricht (squarified treemap), in Prozent der
 * Gesamtfläche. `ratio` ist Breite durch Höhe, damit die Kacheln möglichst
 * quadratisch werden. Die Werte müssen absteigend und größer als 0 sein.
 */
export function tiles(values: readonly number[], ratio = 1): Tile[] {
  const total = values.reduce((sum, v) => sum + v, 0)
  if (!(total > 0) || values.some((v) => !(v > 0))) return []
  const out: Tile[] = []
  const area = values.map((v) => (v / total) * ratio)
  let x = 0
  let y = 0
  let w = ratio
  let h = 1
  for (let i = 0; i < area.length; ) {
    const side = Math.min(w, h)
    // Seitenverhältnis der schmalsten und der breitesten Kachel dieser Reihe
    const worst = (sum: number, end: number) => Math.max((side * side * area[i]!) / (sum * sum), (sum * sum) / (side * side * area[end]!))
    let end = i
    let sum = area[i]!
    while (end + 1 < area.length && worst(sum + area[end + 1]!, end + 1) <= worst(sum, end)) sum += area[++end]!
    const depth = sum / side
    for (let at = 0; i <= end; i++) {
      const length = area[i]! / depth
      out.push(w >= h ? { x, y: y + at, w: depth, h: length } : { x: x + at, y, w: length, h: depth })
      at += length
    }
    if (w >= h) {
      x += depth
      w -= depth
    } else {
      y += depth
      h -= depth
    }
  }
  return out.map((r) => ({ x: (r.x / ratio) * 100, y: r.y * 100, w: (r.w / ratio) * 100, h: r.h * 100 }))
}
