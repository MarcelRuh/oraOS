// Zweifarbige Strich-Icons (24×24, currentColor): Kontur plus zart gefüllte Fläche.
// Lokal, nichts wird nachgeladen, keine Inline-Styles.
import type { SVGProps } from 'react'

// Abgerundetes Rechteck und Kreis als Pfad-Bausteine
const rr = (x: number, y: number, w: number, h: number, r: number) =>
  `M${x + r} ${y}h${w - 2 * r}a${r} ${r} 0 0 1 ${r} ${r}v${h - 2 * r}a${r} ${r} 0 0 1 ${-r} ${r}h${2 * r - w}a${r} ${r} 0 0 1 ${-r} ${-r}v${2 * r - h}a${r} ${r} 0 0 1 ${r} ${-r}z`
const circ = (cx: number, cy: number, r: number) => `M${cx - r} ${cy}a${r} ${r} 0 1 0 ${2 * r} 0a${r} ${r} 0 1 0 ${-2 * r} 0z`

// d = Kontur, f = Fläche (optional), e = Fläche mit Loch (evenodd)
type Shape = { d: string; f?: string; e?: true }

const GEAR =
  'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68 1.65 1.65 0 0 0 10 3.17V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z'
const BELL = 'M6 8.5a6 6 0 1 1 12 0c0 6.5 2.5 8.5 2.5 8.5h-17S6 15 6 8.5z'
const CAMERA = 'M21 19.5H3a1.5 1.5 0 0 1-1.5-1.5V8.5A1.5 1.5 0 0 1 3 7h3.5l2-3h7l2 3H21a1.5 1.5 0 0 1 1.5 1.5V18a1.5 1.5 0 0 1-1.5 1.5z' + circ(12, 13, 3.75)
const SHIELD = 'M12 21.5s7.5-3.6 7.5-9.5V5.6L12 3 4.5 5.6V12c0 5.9 7.5 9.5 7.5 9.5z'
const TRASH_BODY = 'M5 6.5h14l-.9 12.6A2 2 0 0 1 16.1 21H7.9a2 2 0 0 1-2-1.9z'
const PLAY = 'M7 5.2v13.6a1.2 1.2 0 0 0 1.8 1l10.9-6.8a1.2 1.2 0 0 0 0-2L8.8 4.2A1.2 1.2 0 0 0 7 5.2z'
const FOLDER = 'M3 7a2 2 0 0 1 2-2h3.6a1.5 1.5 0 0 1 1.06.44L11.2 7H19a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z'
const FILE = 'M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z'
const MOON = 'M20.5 13.2A8.5 8.5 0 1 1 10.8 3.5a6.6 6.6 0 0 0 9.7 9.7z'

const icons = {
  home: { d: 'M3.5 10.8 12 4l8.5 6.8M6 9.3V19a1.5 1.5 0 0 0 1.5 1.5h9A1.5 1.5 0 0 0 18 19V9.3M10 20.5V15h4v5.5', f: 'M6 9.3 12 4.6l6 4.7V19a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 6 19z' },
  disk: { d: rr(4, 4, 16, 16, 2.5) + 'M4 14h16M16.5 17h.01', f: 'M4 14h16v3.5a2.5 2.5 0 0 1-2.5 2.5h-11A2.5 2.5 0 0 1 4 17.5z' },
  storage: {
    d: 'M4 6c0-1.66 3.58-3 8-3s8 1.34 8 3-3.58 3-8 3-8-1.34-8-3zm0 0v6c0 1.66 3.58 3 8 3s8-1.34 8-3V6M4 12v6c0 1.66 3.58 3 8 3s8-1.34 8-3v-6',
    f: 'M4 6c0-1.66 3.58-3 8-3s8 1.34 8 3-3.58 3-8 3-8-1.34-8-3z',
  },
  share: {
    d: 'M3 7a2 2 0 0 1 2-2h3.6a1.5 1.5 0 0 1 1.06.44L11.2 7H19a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zM9 13h6m-3-3v6',
    f: 'M3 7a2 2 0 0 1 2-2h3.6a1.5 1.5 0 0 1 1.06.44L11.2 7H19a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z',
  },
  users: {
    d: 'M16 19.5v-1a4 4 0 0 0-4-4H7a4 4 0 0 0-4 4v1M9.5 10.5a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7zM21 19.5v-1a4 4 0 0 0-3-3.87M15.5 3.63a3.5 3.5 0 0 1 0 6.75',
    f: circ(9.5, 7, 3.5) + 'M3 19.5v-1a4 4 0 0 1 4-4h5a4 4 0 0 1 4 4v1z',
  },
  apps: {
    d: rr(4, 4, 6.5, 6.5, 1.8) + rr(13.5, 4, 6.5, 6.5, 1.8) + rr(4, 13.5, 6.5, 6.5, 1.8) + rr(13.5, 13.5, 6.5, 6.5, 1.8),
    f: rr(13.5, 4, 6.5, 6.5, 1.8),
  },
  bell: { d: BELL + 'M10.3 20.5a1.94 1.94 0 0 0 3.4 0', f: BELL },
  settings: { d: GEAR, f: GEAR, e: true },
  sun: {
    d: circ(12, 12, 4) + 'M12 2.5v2m0 15v2M5.28 5.28l1.41 1.41m10.62 10.62 1.41 1.41M2.5 12h2m15 0h2M5.28 18.72l1.41-1.41M17.31 6.69l1.41-1.41',
    f: circ(12, 12, 4),
  },
  moon: { d: MOON, f: MOON },
  // Virtuelle Maschine: Bildschirm im Bildschirm
  vm: { d: rr(7, 7, 14, 11, 2) + 'M17 7V5a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2M11 21h6', f: rr(7, 7, 14, 11, 2) },
  terminal: { d: rr(3, 4, 18, 16, 2.5) + 'm7 9 3 3-3 3M12.5 15H17', f: rr(3, 4, 18, 16, 2.5) },
  eject: { d: 'M12 5 5 14h14zM5 19h14', f: 'M12 5 5 14h14z' },
  keyboard: { d: rr(2, 6, 20, 12, 2) + 'M6 10h.01M10 10h.01M14 10h.01M18 10h.01M8 14h8', f: rr(2, 6, 20, 12, 2) },
  monitor: { d: rr(3, 4, 18, 12, 2) + 'M8 20.5h8M12 16v4.5', f: rr(3, 4, 18, 12, 2) },
  logout: { d: 'M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4m7 14 5-5-5-5m5 5H9', f: 'M9 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h4z' },
  plus: { d: 'M12 5v14M5 12h14' },
  refresh: { d: 'M21 12a9 9 0 1 1-2.64-6.36L21 8M21 3v5h-5' },
  trash: { d: 'M3.5 6.5h17M8.5 6.5V4.5a2 2 0 0 1 2-2h3a2 2 0 0 1 2 2v2M19 6.5l-.9 12.6A2 2 0 0 1 16.1 21H7.9a2 2 0 0 1-2-1.9L5 6.5M10 11v5.5m4-5.5v5.5', f: TRASH_BODY },
  play: { d: PLAY, f: PLAY },
  stop: { d: rr(6, 6, 12, 12, 2.5), f: rr(6, 6, 12, 12, 2.5) },
  external: { d: 'M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6m4-3h6v6m-11 5L21 3' },
  cut: { d: 'M8.2 8.2 21 21M8.2 15.8 21 3M9 6a3 3 0 1 1-6 0 3 3 0 0 1 6 0ZM9 18a3 3 0 1 1-6 0 3 3 0 0 1 6 0Z' },
  copy: { d: rr(9, 9, 12, 12, 2) + 'M5 15H4.5A1.5 1.5 0 0 1 3 13.5v-9A1.5 1.5 0 0 1 4.5 3h9A1.5 1.5 0 0 1 15 4.5V5', f: rr(9, 9, 12, 12, 2) },
  check: { d: 'M20 6 9 17l-5-5' },
  alert: {
    d: 'M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0zM12 9v4m0 4h.01',
    f: 'M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z',
  },
  info: { d: circ(12, 12, 10) + 'M12 16v-4m0-4h.01', f: circ(12, 12, 10) },
  menu: { d: 'M3.5 6h17M3.5 12h17M3.5 18h17' },
  x: { d: 'M18 6 6 18M6 6l12 12' },
  edit: { d: 'M12 20h9M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4z', f: 'M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4z' },
  log: { d: rr(4, 3, 16, 18, 2.5) + 'M8 8h8M8 12h8M8 16h5', f: rr(4, 3, 16, 18, 2.5) },
  power: { d: 'M18.36 6.64a9 9 0 1 1-12.73 0M12 2v10' },
  bolt: { d: 'M14 2 4.5 13h7L10 22l9.5-11h-7z', f: 'M14 2 4.5 13h7L10 22l9.5-11h-7z' },
  download: { d: 'M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4m4-5 5 5 5-5m-5 5V3' },
  more: { d: circ(5, 12, 1) + circ(12, 12, 1) + circ(19, 12, 1) },
  upload: { d: 'M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4m14-7-5-5-5 5m5-5v12' },
  shield: { d: SHIELD, f: SHIELD },
  camera: { d: CAMERA, f: CAMERA, e: true },
  memory: { d: rr(2, 5, 20, 12, 2) + 'M6 9v4m4-4v4m4-4v4m4-4v4M5 17v2m4-2v2m6-2v2m4-2v2' },
  temperature: { d: 'M9 13.1V5a3 3 0 0 1 6 0v8.1a5 5 0 1 1-6 0zM12 9v8m5-11h2m-2 4h2', f: circ(12, 17, 1.75) },
  clock: { d: circ(12, 12, 9.5) + 'M12 6v6l4 2' },
  cpu: {
    d: rr(6, 6, 12, 12, 2.5) + rr(9.5, 9.5, 5, 5, 1) + 'M9 2.5V6m6-3.5V6M9 18v3.5m6-3.5v3.5M18 9h3.5M18 15h3.5M2.5 9H6m-3.5 6H6',
    f: rr(9.5, 9.5, 5, 5, 1),
  },
  chevron: { d: 'm9 18 6-6-6-6' },
  globe: {
    d: circ(12, 12, 10) + 'M2 12h20M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z',
    f: circ(12, 12, 10),
  },
  key: { d: 'M21 2l-2 2m-7.61 7.61a5.5 5.5 0 1 1-7.78 7.78 5.5 5.5 0 0 1 7.78-7.78zm0 0L15.5 7.5m0 0 3 3L22 7l-3-3m-3.5 3.5L19 4', f: circ(7.5, 15.5, 5.5) },
  back: { d: 'm15 18-6-6 6-6' },
  minus: { d: 'M5 12h14' },
  maximize: { d: 'M4 9V5a1 1 0 0 1 1-1h4m6 0h4a1 1 0 0 1 1 1v4m0 6v4a1 1 0 0 1-1 1h-4m-6 0H5a1 1 0 0 1-1-1v-4' },
  restore: { d: 'M9 4v4a1 1 0 0 1-1 1H4m11-5v4a1 1 0 0 0 1 1h4M9 20v-4a1 1 0 0 0-1-1H4m11 5v-4a1 1 0 0 1 1-1h4' },
  folder: { d: FOLDER, f: FOLDER },
  folderPlus: { d: FOLDER + 'M9 13h6m-3-3v6', f: FOLDER },
  file: { d: FILE + 'M14 3v5h5M9 13h6M9 17h4', f: FILE },
  link: { d: 'M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71' },
  up: { d: 'M12 19V5M5.5 11.5 12 5l6.5 6.5' },
  arrow: { d: 'M5 12h14m-6-6 6 6-6 6' },
  search: { d: circ(11, 11, 7) + 'M20 20l-4-4', f: circ(11, 11, 7) },
  grid: {
    d: [4, 10, 16].flatMap((y) => [4, 10, 16].map((x) => rr(x, y, 4, 4, 1.2))).join(''),
    f: rr(10, 10, 4, 4, 1.2),
  },
  lock: { d: rr(4.5, 10.5, 15, 10.5, 2.5) + 'M8 10.5V7a4 4 0 1 1 8 0v3.5M12 15v2', f: rr(4.5, 10.5, 15, 10.5, 2.5) },
  wifiOff: {
    d: 'M2 2l20 20M8.5 16.5a5 5 0 0 1 7 0M5 13a10 10 0 0 1 5.17-2.69M19 13a10 10 0 0 0-2.3-1.6M2 8.82a15 15 0 0 1 4.17-2.65M10.66 5c4.01-.36 8.14.9 11.34 3.76M12 20h.01',
  },
  sort: { d: 'M3 5h12M3 11h8M3 17h4M18 5v15m-4-4 4 4 4-4' },
  list: { d: 'M9 6h11.5M9 12h11.5M9 18h11.5M4 6h.01M4 12h.01M4 18h.01' },
  image: { d: rr(3, 3, 18, 18, 2.5) + circ(9, 9, 2) + 'M21 15.5 16 10.5 5.5 21', f: rr(3, 3, 18, 18, 2.5) },
  media: { d: circ(12, 12, 9.5) + 'M10 8.6v6.8a.6.6 0 0 0 .9.5l5.4-3.4a.6.6 0 0 0 0-1l-5.4-3.4a.6.6 0 0 0-.9.5z', f: circ(12, 12, 9.5) },
  backup: { d: 'M3.5 12a8.5 8.5 0 1 0 2.5-6L3.5 8.5M3.5 3.5v5h5M12 7.5V12l3 2' },
  star: {
    d: 'm12 3 2.78 5.63 6.22.9-4.5 4.39 1.06 6.2L12 17.2l-5.56 2.92 1.06-6.2L3 9.53l6.22-.9z',
    f: 'm12 3 2.78 5.63 6.22.9-4.5 4.39 1.06 6.2L12 17.2l-5.56 2.92 1.06-6.2L3 9.53l6.22-.9z',
  },
  network: { d: circ(18, 5.5, 2.75) + circ(6, 12, 2.75) + circ(18, 18.5, 2.75) + 'm8.4 13.4 7.2 3.7m0-10.2-7.2 3.7', f: circ(6, 12, 2.75) },
  server: { d: rr(3.5, 4, 17, 7, 2) + rr(3.5, 13, 17, 7, 2) + 'M7.5 7.5h.01M7.5 16.5h.01M11 7.5h5.5M11 16.5h5.5', f: rr(3.5, 4, 17, 7, 2) },
  undo: { d: 'M9 14 4 9l5-5M4 9h10.5a5.5 5.5 0 0 1 0 11H11' },
  sparkle: {
    d: 'M12 3.5c.5 4.3 2.2 6 6.5 6.5-4.3.5-6 2.2-6.5 6.5-.5-4.3-2.2-6-6.5-6.5 4.3-.5 6-2.2 6.5-6.5zM18.5 15.5c.2 1.6.9 2.3 2.5 2.5-1.6.2-2.3.9-2.5 2.5-.2-1.6-.9-2.3-2.5-2.5 1.6-.2 2.3-.9 2.5-2.5z',
    f: 'M12 3.5c.5 4.3 2.2 6 6.5 6.5-4.3.5-6 2.2-6.5 6.5-.5-4.3-2.2-6-6.5-6.5 4.3-.5 6-2.2 6.5-6.5z',
  },
} satisfies Record<string, Shape>

export type IconName = keyof typeof icons

// Nur die Formen – für eigene <svg>-Rahmen (z. B. als Ersatz-Symbol in App-Kacheln).
export function IconShapes({ name, tint = 'currentColor' }: { name: IconName; tint?: string }) {
  const s: Shape = icons[name]
  return (
    <>
      {s.f && <path d={s.f} fill={tint} fillOpacity={0.2} stroke="none" fillRule={s.e ? 'evenodd' : undefined} />}
      <path d={s.d} />
    </>
  )
}

export function Icon({ name, className = 'size-5', ...rest }: { name: IconName } & SVGProps<SVGSVGElement>) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className={className}
      {...rest}
    >
      <IconShapes name={name} />
    </svg>
  )
}
