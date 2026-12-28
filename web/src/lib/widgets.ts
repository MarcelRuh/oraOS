// Freie Anordnung des Schreibtischs: drei Spalten, senkrecht ein Raster aus ROW Pixeln.
// `row` ist die Oberkante, `height` die feste Höhe samt Abstand (ohne: so hoch wie der Inhalt).
export type Cell = { id: string; span: number; column: number; row?: number; height?: number }
type Heights = Record<string, number>
type Box = { id: string; x: number; w: number; top: number; end: number }

export const GAP = 20
export const ROW = 10
export const MIN_ROWS = 12
export const MAX_ROWS = 200
/** Tiefer lässt sich keine Karte ziehen. */
export const LAST_ROW = 2000
/** Ein Tastendruck verschiebt um so viele Zeilen. */
export const NUDGE = 2
const COLUMNS = 3

const clamp = (v: number, min: number, max: number) => Math.min(max, Math.max(min, v))
export const rowsOf = (px: number) => Math.ceil((px + GAP) / ROW)
export const pixels = (rows: number) => rows * ROW - GAP
export const fitRows = (rows: number) => clamp(Math.round(rows), MIN_ROWS, MAX_ROWS)

/** Belegte Zeilen; Karten ohne Inhalt belegen keinen Platz. */
function sizeOf(item: Cell, heights: Heights) {
  const px = heights[item.id]
  if (px === 0) return 0
  return item.height ?? (px ? rowsOf(px) : 0)
}

const boxOf = (item: Cell, top: number, heights: Heights): Box => ({ id: item.id, x: item.column, w: item.span, top, end: top + sizeOf(item, heights) })
const beside = (a: Box, b: Box) => a.x < b.x + b.w && b.x < a.x + a.w
const hits = (a: Box, b: Box) => beside(a, b) && a.top < b.end && b.top < a.end

/** Löst Überschneidungen auf: `first` behält seinen Platz, alle anderen weichen nach unten aus. */
export function settle<T extends Cell>(items: T[], heights: Heights, first?: string): (T & { row: number })[] {
  const order = [...items].sort((a, b) => Number(b.id === first) - Number(a.id === first) || (a.row ?? Infinity) - (b.row ?? Infinity) || 0)
  const placed: Box[] = []
  const out = order.map((item) => {
    // Ohne Zeile kommt eine Karte ans Ende ihrer Spalten.
    const under = placed.filter((p) => beside(p, boxOf(item, 0, heights)))
    let box = boxOf(item, item.row ?? Math.max(0, ...under.map((p) => p.end)), heights)
    for (let hit = under.filter((p) => hits(p, box)); hit.length; hit = under.filter((p) => hits(p, box))) box = boxOf(item, Math.max(...hit.map((p) => p.end)), heights)
    if (box.end > box.top) placed.push(box)
    return { ...item, row: box.top }
  })
  return out.sort((a, b) => a.row - b.row || a.column - b.column)
}

/** Übernimmt die bisherige, automatisch gepackte Anordnung in feste Zeilen. */
export function freeze<T extends Cell>(items: T[], heights: Heights): (T & { row: number })[] {
  if (items.some((w) => w.row !== undefined)) return settle(items, heights)
  const tops = Array<number>(COLUMNS).fill(0)
  const out = items.map((item) => {
    const row = Math.max(...tops.slice(item.column, item.column + item.span))
    const h = sizeOf(item, heights)
    if (h) tops.fill(row + h, item.column, item.column + item.span)
    return { ...item, row }
  })
  return out.sort((a, b) => a.row - b.row || a.column - b.column)
}

/** Setzt `item` nahe an `top` (Pixel): bündig zu Nachbarn, über oder unter eine Karte, nie mitten hinein. */
export function drop<T extends Cell>(items: T[], item: T, top: number, heights: Heights): (T & { row: number })[] {
  const others = settle(items.filter((w) => w.id !== item.id), heights)
  const boxes = others.map((w) => boxOf(w, w.row, heights)).filter((b) => b.end > b.top)
  const edge = boxes.flatMap((b) => [b.top, b.end]).filter((row) => Math.abs(row * ROW - top) <= 12).sort((a, b) => Math.abs(a * ROW - top) - Math.abs(b * ROW - top))[0]
  let row = clamp(edge ?? Math.round(top / ROW), 0, Math.min(LAST_ROW, Math.max(0, ...boxes.map((b) => b.end))))
  const own = boxOf(item, row, heights)
  let up = false
  for (;;) {
    const over = boxes.find((b) => beside(b, own) && b.top < row && row < b.end)
    if (!over) break
    up ||= row * 2 < over.top + over.end
    row = up ? over.top : over.end
  }
  return settle([...others, { ...item, row }], heights, item.id)
}

/** Ein Schritt mit den Pfeiltasten. Liegt eine Karte direkt im Weg, tauschen beide den Platz. */
export function nudge<T extends Cell>(items: T[], id: string, key: string, heights: Heights): (T & { row: number })[] | undefined {
  const all = freeze(items, heights)
  const item = all.find((w) => w.id === id)
  if (!item) return
  if (key === 'ArrowLeft' || key === 'ArrowRight') {
    const column = item.column + (key === 'ArrowLeft' ? -1 : 1)
    return column < 0 || column + item.span > COLUMNS ? undefined : drop(all, { ...item, column }, item.row * ROW, heights)
  }
  const own = boxOf(item, item.row, heights)
  const near = all.filter((w) => w.id !== id).map((w) => boxOf(w, w.row, heights)).filter((b) => b.end > b.top)
  const lane = near.filter((b) => beside(b, own))
  const to = (row: number) => settle(all.map((w) => (w.id === id ? { ...w, row } : w)), heights, id)
  if (key === 'ArrowUp') {
    if (!own.top) return
    const above = lane.filter((b) => b.end <= own.top)
    const touching = above.filter((b) => b.end === own.top)
    if (touching.length) return to(Math.min(...touching.map((b) => b.top)))
    return to(Math.max(0, own.top - NUDGE, ...above.map((b) => b.end)))
  }
  const below = lane.filter((b) => b.top >= own.end)
  const touching = below.filter((b) => b.top === own.end)
  if (touching.length) {
    const size = own.end - own.top
    const moved = new Set(touching.map((b) => b.id))
    const row = Math.max(...touching.map((b) => b.end - size))
    return settle(all.map((w) => (w.id === id ? { ...w, row } : moved.has(w.id) ? { ...w, row: w.row - size } : w)), heights, id)
  }
  const row = Math.min(own.top + NUDGE, LAST_ROW, Math.max(...near.map((b) => b.end), 0), ...below.map((b) => b.top - (own.end - own.top)))
  return row > own.top ? to(row) : undefined
}

/** Auf schmalen Bildschirmen zählt nur die Reihenfolge: Die Karte übernimmt die Zeile ihres Nachfolgers. */
export function reorder<T extends Cell>(items: T[], id: string): T[] {
  if (items.every((w) => w.row === undefined)) return items
  const at = items.findIndex((w) => w.id === id)
  const follower = items.slice(at + 1).find((w) => w.span && w.row !== undefined)
  const row = follower?.row ?? Math.max(...items.filter((w) => w.id !== id).map((w) => (w.row ?? -1) + 1), 0)
  return items.map((w) => (w.id === id ? { ...w, row } : w))
}
