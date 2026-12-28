// Etiketten für Laufwerke: QR-Code ganz im Browser erzeugt, ohne fremden Dienst.
// Auf dem Etikett stehen nur Name, Bauart, Größe und eine Kurzkennung – keine Seriennummer, Adresse oder Zugangsdaten.
import { driveId, type LookColor, type Rack } from './diskMap'
import { bytes } from './format'
import type { Lang } from './prefs'

type T = (de: string, en: string) => string

export type DiskLabel = { id: string; code: string; title: string; note: string; color: LookColor; text: string }

const SIGNS = '23456789ABCDEFGHJKLMNPQRSTUVWXYZ'

/**
 * Kurzkennung aus der festen Gerätekennung, ohne leicht verwechselbare Zeichen.
 * 30 Bit einer Prüfsumme: genug zum Wiederfinden, die Seriennummer lässt sich daraus nicht ablesen.
 */
export function diskCode(byId: string): string {
  let hash = 0x811c9dc5
  for (const byte of new TextEncoder().encode('oraos-label:' + driveId(byId))) hash = Math.imul(hash ^ byte, 0x01000193)
  // Nachmischen, damit ähnliche Kennungen deutlich verschiedene Codes bekommen.
  hash = Math.imul(hash ^ (hash >>> 16), 0x85ebca6b)
  hash = Math.imul(hash ^ (hash >>> 13), 0xc2b2ae35)
  hash = (hash ^ (hash >>> 16)) >>> 0
  let code = ''
  for (let i = 0; i < 6; i++) code += SIGNS[(hash >>> (i * 5)) & 31]
  return `${code.slice(0, 3)}-${code.slice(3)}`
}

/** Etiketten aller Laufwerke mit fester Kennung in der Reihenfolge der Übersicht. */
export function diskLabels(racks: Rack[], t: T, lang: Lang): DiskLabel[] {
  return racks.flatMap((rack) => rack.bays.flatMap((bay) => bay.tiles)).flatMap(({ drive: { disk }, status }) => {
    if (!disk?.byId) return []
    const code = diskCode(disk.byId)
    const type = disk.rotational ? t('Festplatte', 'Hard drive') : 'SSD'
    const own = status?.look?.name.trim()
    const title = own || type
    const size = bytes(disk.sizeBytes, lang)
    return [{ id: disk.byId, code, title, note: own ? `${type} · ${size}` : size, color: status?.look?.color ?? '', text: `oraOS\n${title}\n${code}` }]
  })
}

/* ------------------------------------------------------------------- QR-Code */
// Nach ISO/IEC 18004: Byte-Modus, Fehlerkorrektur M (15 % dürfen fehlen), Version 1 bis 10 (höchstens 213 Byte).

const ECC = [10, 16, 26, 18, 24, 16, 18, 22, 22, 26]
const BLOCKS = [1, 1, 1, 2, 2, 4, 4, 4, 5, 5]
const WORDS = [26, 44, 70, 100, 134, 172, 196, 242, 292, 346]
const ALIGN = [[], [6, 18], [6, 22], [6, 26], [6, 30], [6, 34], [6, 22, 38], [6, 24, 42], [6, 26, 46], [6, 28, 50]]
const MASKS: ((x: number, y: number) => boolean)[] = [
  (x, y) => (x + y) % 2 === 0,
  (_, y) => y % 2 === 0,
  (x) => x % 3 === 0,
  (x, y) => (x + y) % 3 === 0,
  (x, y) => (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0,
  (x, y) => ((x * y) % 2) + ((x * y) % 3) === 0,
  (x, y) => (((x * y) % 2) + ((x * y) % 3)) % 2 === 0,
  (x, y) => (((x + y) % 2) + ((x * y) % 3)) % 2 === 0,
]

function times(a: number, b: number): number {
  let z = 0
  for (let i = 7; i >= 0; i--) z = (z << 1) ^ ((z >>> 7) * 0x11d) ^ (((b >>> i) & 1) * a)
  return z
}

/** Prüfwörter nach Reed-Solomon. */
function checkWords(data: number[], count: number): number[] {
  const poly: number[] = [...Array<number>(count - 1).fill(0), 1]
  for (let i = 0, root = 1; i < count; i++, root = times(root, 2)) {
    for (let j = 0; j < count; j++) poly[j] = times(poly[j], root) ^ (poly[j + 1] ?? 0)
  }
  const rest = Array<number>(count).fill(0)
  for (const word of data) {
    const factor = word ^ (rest.shift() ?? 0)
    rest.push(0)
    poly.forEach((p, i) => { rest[i] ^= times(p, factor) })
  }
  return rest
}

/** Text samt Prüfwörtern, blockweise verschränkt. */
function codeWords(text: Uint8Array, version: number): number[] {
  const v = version - 1
  const room = WORDS[v] - ECC[v] * BLOCKS[v]
  let bits = '0100' + text.length.toString(2).padStart(version < 10 ? 8 : 16, '0')
  for (const byte of text) bits += byte.toString(2).padStart(8, '0')
  bits += '0'.repeat(Math.min(4, room * 8 - bits.length))
  bits = bits.padEnd(Math.ceil(bits.length / 8) * 8, '0')
  const data = (bits.match(/.{8}/g) ?? []).map((b) => parseInt(b, 2))
  for (let pad = 0xec; data.length < room; pad ^= 0xec ^ 0x11) data.push(pad)

  // Geht es nicht auf, sind die hinteren Blöcke ein Wort länger.
  const short = Math.floor(room / BLOCKS[v])
  const longFrom = BLOCKS[v] - (room % BLOCKS[v])
  const blocks: number[][] = []
  for (let i = 0, at = 0; i < BLOCKS[v]; i++) {
    const next = at + short + (i >= longFrom ? 1 : 0)
    blocks.push(data.slice(at, next))
    at = next
  }
  const checks = blocks.map((b) => checkWords(b, ECC[v]))
  const out: number[] = []
  for (let i = 0; i <= short; i++) for (const b of blocks) if (i < b.length) out.push(b[i])
  for (let i = 0; i < ECC[v]; i++) for (const c of checks) out.push(c[i])
  return out
}

/** Bewertung eines Musters: je kleiner, desto leichter zu lesen. */
function penalty(grid: boolean[][]): number {
  const size = grid.length
  const lines = [...grid, ...grid.map((_, x) => grid.map((row) => row[x]))].map((l) => l.map((dark) => (dark ? '1' : '0')).join(''))
  let sum = 0
  for (const line of lines) {
    for (const run of line.match(/0{5,}|1{5,}/g) ?? []) sum += run.length - 2
    for (const like of ['10111010000', '00001011101']) for (let i = line.indexOf(like); i >= 0; i = line.indexOf(like, i + 1)) sum += 40
  }
  for (let y = 1; y < size; y++) {
    for (let x = 1; x < size; x++) if (grid[y][x] === grid[y - 1][x] && grid[y][x] === grid[y][x - 1] && grid[y][x] === grid[y - 1][x - 1]) sum += 3
  }
  const dark = grid.flat().filter(Boolean).length
  return sum + Math.floor(Math.abs((dark / size ** 2) * 100 - 50) / 5) * 10
}

/** QR-Code als Zeilen dunkler (true) und heller Felder, ohne Rand. `mask` legt das Muster fest, sonst gewinnt das am besten lesbare. */
export function qrCode(text: string, mask?: number): boolean[][] {
  const raw = new TextEncoder().encode(text)
  const version = WORDS.findIndex((w, i) => raw.length + (i < 9 ? 2 : 3) <= w - ECC[i] * BLOCKS[i]) + 1
  if (!version) throw new RangeError('QR: Text zu lang')
  const size = version * 4 + 17
  const grid = Array.from({ length: size }, () => Array<boolean>(size).fill(false))
  const fixed = Array.from({ length: size }, () => Array<boolean>(size).fill(false))
  const set = (x: number, y: number, dark: boolean) => {
    if (x < 0 || y < 0 || x >= size || y >= size) return
    grid[y][x] = dark
    fixed[y][x] = true
  }
  const square = (cx: number, cy: number, reach: number, light: number[]) => {
    for (let y = -reach; y <= reach; y++) for (let x = -reach; x <= reach; x++) set(cx + x, cy + y, !light.includes(Math.max(Math.abs(x), Math.abs(y))))
  }
  const format = (nr: number) => {
    let rest = nr // Stufe M hat die Kennung 00
    for (let i = 0; i < 10; i++) rest = (rest << 1) ^ ((rest >>> 9) * 0x537)
    const bits = ((nr << 10) | rest) ^ 0x5412
    for (let i = 0; i < 15; i++) {
      const dark = ((bits >>> i) & 1) === 1
      if (i < 8) {
        set(8, i < 6 ? i : i + 1, dark)
        set(size - 1 - i, 8, dark)
      } else {
        set(i === 8 ? 7 : 14 - i, 8, dark)
        set(8, size - 15 + i, dark)
      }
    }
    set(8, size - 8, true)
  }

  for (let i = 0; i < size; i++) {
    set(6, i, i % 2 === 0)
    set(i, 6, i % 2 === 0)
  }
  for (const [x, y] of [[3, 3], [size - 4, 3], [3, size - 4]]) square(x, y, 4, [2, 4])
  const align = ALIGN[version - 1]
  const last = align.at(-1)
  for (const x of align) for (const y of align) if (!(x === 6 && y === 6) && !(x === 6 && y === last) && !(x === last && y === 6)) square(x, y, 2, [1])
  format(0)
  if (version >= 7) {
    let rest = version
    for (let i = 0; i < 12; i++) rest = (rest << 1) ^ ((rest >>> 11) * 0x1f25)
    const bits = (version << 12) | rest
    for (let i = 0; i < 18; i++) {
      const dark = ((bits >>> i) & 1) === 1
      set(size - 11 + (i % 3), Math.floor(i / 3), dark)
      set(Math.floor(i / 3), size - 11 + (i % 3), dark)
    }
  }

  const words = codeWords(raw, version)
  let at = 0
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5
    for (let step = 0; step < size; step++) {
      for (const x of [right, right - 1]) {
        const y = ((right + 1) & 2) === 0 ? size - 1 - step : step
        if (fixed[y][x]) continue
        grid[y][x] = (((words[at >>> 3] ?? 0) >>> (7 - (at & 7))) & 1) === 1
        at++
      }
    }
  }

  const flip = (nr: number) => {
    for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) if (!fixed[y][x] && MASKS[nr](x, y)) grid[y][x] = !grid[y][x]
  }
  let best = mask ?? 0
  if (mask === undefined) {
    let least = Infinity
    MASKS.forEach((_, nr) => {
      flip(nr)
      format(nr)
      const points = penalty(grid)
      if (points < least) [best, least] = [nr, points]
      flip(nr)
    })
  }
  flip(best)
  format(best)
  return grid
}

/** Dunkle Felder als SVG-Pfad, versetzt um den vorgeschriebenen hellen Rand. */
export function qrPath(grid: boolean[][], quiet = 4): string {
  return grid.map((row, y) => {
    let path = ''
    for (let x = 0; x < row.length; x++) {
      if (!row[x]) continue
      let end = x
      while (row[end + 1]) end++
      path += `M${x + quiet} ${y + quiet}h${end - x + 1}v1h-${end - x + 1}z`
      x = end
    }
    return path
  }).join('')
}
