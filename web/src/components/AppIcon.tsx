// App-Kacheln im oraOS-Stil: Glas-Kachel (Squircle) – halbtransparent, mit Lichtkante,
// zartem Schimmer oben links und einem Hauch der App-Farbe. Darauf ein Symbol im
// ora-Farbverlauf (je App ein eigener Ausschnitt des ora-Spektrums Pink → Lila → Blau → Cyan).
// Details sind echte Aussparungen (SVG-Maske), durch die man das Glas sieht.
// Kein Neon, kein Leuchten. Reines SVG mit Präsentationsattributen und Klassen – keine Inline-Styles (strenge CSP).
import { useId } from 'react'
import type { SystemApp } from '../lib/apps'
import { type IconName, IconShapes } from './icons'
import { cx } from './ui'

// Symbolfarben: [oben links, unten rechts] – kräftig, auf hellem wie dunklem Glas lesbar
const palette = {
  brand: ['#FF3D8F', '#8338EC'],
  teal: ['#2CCFE6', '#0089B0'],
  slate: ['#7FA2FF', '#3F5FD6'],
  amber: ['#FFB52E', '#DC760A'],
  violet: ['#B57BFF', '#7429EA'],
  blue: ['#4CBFFF', '#3767EE'],
  rose: ['#FF5C9A', '#E6005F'],
  stone: ['#A9A5C2', '#625E7C'],
  graphite: ['#8F8CFF', '#5350D0'],
  fuchsia: ['#F06EE0', '#A818C4'],
  orange: ['#FF9F57', '#F0502E'],
  green: ['#36DB9C', '#0C9C6B'],
} as const

export type TileColor = keyof typeof palette

// Akzent (z. B. Hinweis-Punkt der Glocke) – das Cyan aus dem ora-Logo
const ACCENT = '#00B4D8'

// Squircle über die ganze Kachel (64 × 64) und leicht eingerückt für die Lichtkante
const SQ = 'M32 0C59 0 64 5 64 32S59 64 32 64 0 59 0 32 5 0 32 0Z'
const SQ_IN = 'M32 .75C58.3 .75 63.25 5.7 63.25 32S58.3 63.25 32 63.25 .75 58.3 .75 32 5.7 .75 32 .75Z'

// Bausteine für die Symbole
const rr = (x: number, y: number, w: number, h: number, r: number) =>
  `M${x + r} ${y}H${x + w - r}Q${x + w} ${y} ${x + w} ${y + r}V${y + h - r}Q${x + w} ${y + h} ${x + w - r} ${y + h}H${x + r}Q${x} ${y + h} ${x} ${y + h - r}V${y + r}Q${x} ${y} ${x + r} ${y}Z`
const circ = (cx: number, cy: number, r: number) => `M${cx - r} ${cy}a${r} ${r} 0 1 0 ${2 * r} 0a${r} ${r} 0 1 0 ${-2 * r} 0Z`

// Töne: w = voller Verlauf, s = gedämpft, t = zart, d = Aussparung (schneidet frühere Ebenen aus), a = Akzent
type Tone = 'w' | 's' | 't' | 'd' | 'a'
type Layer = [Tone, string]

const glyphs: Partial<Record<IconName, Layer[]>> = {
  // Alle Programme: vier Felder
  grid: [
    ['w', rr(14, 14, 15, 15, 4.5)],
    ['s', rr(35, 14, 15, 15, 4.5)],
    ['s', rr(14, 35, 15, 15, 4.5)],
    ['w', rr(35, 35, 15, 15, 4.5)],
  ],
  cpu: [
    ['s', rr(12, 31, 8, 19, 3)],
    ['w', rr(23, 14, 8, 36, 3)],
    ['s', rr(34, 24, 8, 26, 3)],
    ['w', rr(45, 19, 8, 31, 3)],
  ],
  // Virtuelle Maschinen: zwei Bildschirme hintereinander, vorn mit Startpfeil
  vm: [
    ['t', rr(12, 14, 30, 23, 4.5)],
    ['w', rr(21, 23, 31, 23, 4.5)],
    ['d', 'M33 29.5V39.5L41.5 34.5Z'],
    ['s', rr(29, 49, 15, 3, 1.5)],
  ],
  // Terminal: Fenster mit Eingabezeile
  terminal: [
    ['w', rr(12, 14, 40, 36, 6)],
    ['d', 'M20.5 26.6L23.3 23.8L31.5 32L23.3 40.2L20.5 37.4L25.9 32Z'],
    ['d', rr(33, 36.6, 11, 4, 1.6)],
  ],
  // Schreibtisch: Haus mit Dach, Schornstein und Tür
  home: [
    ['s', 'M41 17H46V26L41 22Z'],
    ['s', 'M17 31 32 18.5 47 31V47Q47 51 43 51H21Q17 51 17 47Z'],
    ['w', 'M9.6 30.4 29.4 13.9Q32 11.8 34.6 13.9L54.4 30.4Q56 32 54.3 33.5Q52.7 34.8 51.1 33.5L32 17.6 12.9 33.5Q11.3 34.8 9.7 33.5Q8 32 9.6 30.4Z'],
    ['w', 'M28 37H36Q38 37 38 39V51H26V39Q26 37 28 37Z'],
    ['d', circ(35, 44.5, 1.1)],
  ],
  // Speicher: Datenbank-Stapel mit Statuspunkten
  storage: [
    ['s', 'M16 24C16 32 48 32 48 24V32C48 40 16 40 16 32Z'],
    ['s', 'M16 36C16 44 48 44 48 36V44C48 52 16 52 16 44Z'],
    ['w', 'M16 20a16 6.5 0 1 0 32 0a16 6.5 0 1 0-32 0Z'],
    ['w', circ(41, 34, 1.8)],
    ['w', circ(41, 46, 1.8)],
  ],
  // Festplatten: Laufwerk mit Scheibe und Lesearm
  disk: [
    ['w', rr(16, 11, 32, 42, 5)],
    ['d', circ(32, 27, 11)],
    ['t', circ(32, 27, 7.5)],
    ['w', circ(32, 27, 2.8)],
    ['w', 'M44.3 40.2 42.2 42.3 34.3 34.4 36.4 32.3Z'],
    ['d', circ(43.5, 41.5, 3)],
    ['w', circ(43.5, 41.5, 1.2)],
    ['d', rr(21, 45.5, 13, 2.4, 1.2)],
  ],
  // Dateien: Ordner mit Rückwand und Vorderklappe
  folder: [
    ['s', 'M12 20Q12 16 16 16H25.5Q27.5 16 29 17.5L32.5 21H48Q52 21 52 25V44H12Z'],
    ['t', rr(16, 23, 32, 10, 2)],
    ['w', 'M12 29Q12 27 14 27H50Q52 27 52 29V45Q52 49 48 49H16Q12 49 12 45Z'],
    ['d', rr(26, 34, 12, 2.6, 1.3)],
  ],
  // Freigaben: Netzwerk-Baum
  share: [
    ['s', 'M30.5 25H33.5V30H46V39H43V33H33.5V39H30.5V33H21V39H18V30H30.5Z'],
    ['w', rr(23, 12, 18, 14, 3)],
    ['d', rr(27, 17.5, 7, 2.4, 1.2)],
    ['d', circ(37, 18.7, 1.3)],
    ['w', rr(13.5, 39, 12, 11, 2.5)],
    ['w', rr(26, 39, 12, 11, 2.5)],
    ['w', rr(38.5, 39, 12, 11, 2.5)],
  ],
  // Apps: Paket in drei Lichtstufen mit Klebeband
  apps: [
    ['t', 'M51 25 33.5 33.8V52.5L49.4 44.4Q51 43.6 51 41.8Z'],
    ['s', 'M13 25 30.5 33.8V52.5L14.6 44.4Q13 43.6 13 41.8Z'],
    ['w', 'M32 12 50 21 32 30 14 21Z'],
    ['d', 'M21.6 17.2 24.6 15.7 42.4 24.8 39.4 26.3Z'],
  ],
  // Benutzer: zwei Personen, die vordere hell
  users: [
    ['s', circ(41, 21, 6.5)],
    ['s', 'M33 47Q33.5 33.5 41 33.5Q52 33.5 52.5 45Q52.5 47 50.5 47Z'],
    ['w', circ(25.5, 24, 8)],
    ['w', 'M11 49.5Q11.5 37 25.5 37Q39.5 37 40 49.5Q40 52 37.5 52H13.5Q11 52 11 49.5Z'],
  ],
  // Benachrichtigungen: Glocke mit Klöppel und Hinweis-Punkt
  bell: [
    ['s', 'M26.5 46.5H37.5Q37 53 32 53Q27 53 26.5 46.5Z'],
    ['w', 'M32 11.5Q34 11.5 34 13.5V15.2Q44.5 17.5 44.5 30V36.5L48.8 41.6Q50.2 44 47.5 44H16.5Q13.8 44 15.2 41.6L19.5 36.5V30Q19.5 17.5 30 15.2V13.5Q30 11.5 32 11.5Z'],
    ['t', rr(22.5, 38.5, 19, 2.4, 1.2)],
    ['d', circ(46.5, 16, 7)],
    ['a', circ(46.5, 16, 4.6)],
  ],
  // System: drei Regler
  settings: [
    ['s', rr(13, 18.5, 38, 3, 1.5)],
    ['s', rr(13, 30.5, 38, 3, 1.5)],
    ['s', rr(13, 42.5, 38, 3, 1.5)],
    ['w', circ(23, 20, 5.2)],
    ['w', circ(41, 32, 5.2)],
    ['w', circ(29, 44, 5.2)],
    ['d', circ(23, 20, 1.8)],
    ['d', circ(41, 32, 1.8)],
    ['d', circ(29, 44, 1.8)],
  ],
  // Mein Konto: Person im Kreis
  key: [
    ['t', circ(32, 32, 20)],
    ['w', circ(32, 26.5, 7.5)],
    ['w', 'M18.5 45Q21.5 37 32 37Q42.5 37 45.5 45Q40 51 32 51Q24 51 18.5 45Z'],
  ],
  // Sicherung: Archivbox mit Deckel und Griffmulde
  backup: [
    ['s', 'M15 27H49V45Q49 50 44 50H20Q15 50 15 45Z'],
    ['w', rr(11.5, 14, 41, 10.5, 3)],
    ['t', rr(15, 24.5, 34, 2.5, 0)],
    ['w', rr(25, 32, 14, 4.6, 2.3)],
  ],
  // Anmelden: Schloss
  lock: [
    ['s', 'M21.5 29V22Q21.5 11.5 32 11.5Q42.5 11.5 42.5 22V29H37V22Q37 17 32 17Q27 17 27 22V29Z'],
    ['w', rr(15.5, 27, 33, 25, 5.5)],
    ['d', circ(32, 37, 3.6)],
    ['d', 'M30.4 38.5H33.6V45Q33.6 46.2 32.4 46.2H31.6Q30.4 46.2 30.4 45Z'],
  ],
}

const sizes = { sm: 'size-7', md: 'size-12', lg: 'size-16' } as const

const opacityOf: Record<Exclude<Tone, 'd'>, number> = { w: 1, s: 0.62, t: 0.3, a: 1 }

export function AppTile({ app, size = 'md', className }: { app: Pick<SystemApp, 'icon' | 'tile'>; size?: keyof typeof sizes; className?: string }) {
  // eindeutige Kennungen für Verläufe/Filter/Masken (React liefert Sonderzeichen – für url(#…) entfernen)
  const uid = 't' + useId().replace(/[^a-zA-Z0-9_-]/g, '')
  const [c1, c2] = palette[app.tile]
  const layers = glyphs[app.icon]
  // Jede Ebene wird von allen später folgenden Aussparungen (d) maskiert.
  const masks: { id: string; cuts: string[] }[] = []
  const shapes = (layers ?? []).flatMap(([tone, d], i) => {
    if (tone === 'd') return []
    const cuts = layers!.slice(i + 1).flatMap(([t2, d2]) => (t2 === 'd' ? [d2] : []))
    let mask: string | undefined
    if (cuts.length) {
      const key = cuts.join('|')
      let m = masks.find((x) => x.cuts.join('|') === key)
      if (!m) masks.push((m = { id: `${uid}m${masks.length}`, cuts }))
      mask = `url(#${m.id})`
    }
    return [<path key={i} d={d} fill={tone === 'a' ? ACCENT : `url(#${uid}c)`} fillOpacity={opacityOf[tone]} mask={mask} />]
  })
  return (
    <svg viewBox="0 0 64 64" aria-hidden="true" focusable="false" className={cx('app-tile shrink-0', sizes[size], className)}>
      <defs>
        {/* Symbol-Verlauf (diagonal wie im ora-Logo) */}
        <linearGradient id={`${uid}c`} gradientUnits="userSpaceOnUse" x1="12" y1="10" x2="52" y2="54">
          <stop offset="0" stopColor={c1} />
          <stop offset="1" stopColor={c2} />
        </linearGradient>
        <linearGradient id={`${uid}f`} gradientUnits="userSpaceOnUse" x1="2" y1="2" x2="22" y2="22">
          <stop offset="0" stopColor={c1} />
          <stop offset="1" stopColor={c2} />
        </linearGradient>
        {/* Glas: Hauch der App-Farbe */}
        <linearGradient id={`${uid}g`} x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor={c1} />
          <stop offset="1" stopColor={c2} />
        </linearGradient>
        {/* Schimmer von links oben */}
        <radialGradient id={`${uid}l`} cx="0.22" cy="0" r="0.95">
          <stop offset="0" stopColor="#fff" stopOpacity="0.6" />
          <stop offset="0.55" stopColor="#fff" stopOpacity="0.08" />
          <stop offset="1" stopColor="#fff" stopOpacity="0" />
        </radialGradient>
        {/* Lichtkante: oben hell, unten mit Farbe der App */}
        <linearGradient id={`${uid}r`} x1="0" y1="0" x2="0.35" y2="1">
          <stop offset="0" stopColor="#fff" stopOpacity="0.95" />
          <stop offset="0.45" stopColor="#fff" stopOpacity="0.18" />
          <stop offset="1" stopColor={c2} stopOpacity="0.45" />
        </linearGradient>
        <filter id={`${uid}s`} x="-20%" y="-20%" width="140%" height="150%" colorInterpolationFilters="sRGB">
          <feDropShadow dx="0" dy="1.2" stdDeviation="1.1" floodColor="#1A0B33" floodOpacity="0.22" />
        </filter>
        {masks.map((m) => (
          <mask key={m.id} id={m.id} maskUnits="userSpaceOnUse" x="0" y="0" width="64" height="64">
            <rect width="64" height="64" fill="#fff" />
            {m.cuts.map((d, j) => (
              <path key={j} d={d} fill="#000" />
            ))}
          </mask>
        ))}
      </defs>
      <path d={SQ} fill="#fff" className="opacity-55 dark:opacity-[0.07]" />
      <path d={SQ} fill={`url(#${uid}g)`} className="opacity-[0.13] dark:opacity-[0.2]" />
      <path d={SQ} fill={`url(#${uid}l)`} className="dark:opacity-45" />
      <path d={SQ_IN} fill="none" stroke={`url(#${uid}r)`} strokeWidth={1.3} className="dark:opacity-70" />
      <g filter={`url(#${uid}s)`}>
        {layers ? (
          shapes
        ) : (
          <svg x="16" y="16" width="32" height="32" viewBox="0 0 24 24" fill="none" stroke={`url(#${uid}f)`} strokeWidth={2.2} strokeLinecap="round" strokeLinejoin="round">
            <IconShapes name={app.icon} tint={`url(#${uid}f)`} />
          </svg>
        )}
      </g>
    </svg>
  )
}
