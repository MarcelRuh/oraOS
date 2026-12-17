// App-Kacheln im ora-Design (wie Proxora): dunkle, kantige Kachel mit Neon-Kante und Glühen,
// das Symbol als Neon-Verlauf mit Leuchtschatten, Details dunkel ausgespart.
// Alles ist reines SVG mit Präsentationsattributen – keine Inline-Styles (strenge CSP).
import { useId, type ReactNode } from 'react'
import type { SystemApp } from '../lib/apps'
import { appsFor } from '../lib/apps'
import { usePrefs } from '../lib/prefs'
import { Link } from '../lib/router'
import { useSession } from '../lib/session'
import { type IconName, IconShapes } from './icons'
import { cx } from './ui'

// Neon-Verlauf: hell (oben) → kräftig (unten)
const palette = {
  brand: ['#ff4d9a', '#8338ec'],
  teal: ['#5ef2d6', '#06d6a0'],
  slate: ['#a0a0c0', '#5a5a80'],
  amber: ['#ffd60a', '#ff8a00'],
  violet: ['#b388ff', '#8338ec'],
  blue: ['#48cae4', '#0077b6'],
  rose: ['#ff5c8a', '#ff006e'],
  stone: ['#c0c0d0', '#6a6a85'],
  graphite: ['#8a8aa0', '#3a3a50'],
  fuchsia: ['#f15bff', '#b000d8'],
  orange: ['#ffb070', '#ff5400'],
} as const

export type TileColor = keyof typeof palette

// kantiges Rechteck mit kleinem Radius statt „Squircle“
const SQ = 'M14 0h36a14 14 0 0 1 14 14v36a14 14 0 0 1-14 14H14A14 14 0 0 1 0 50V14A14 14 0 0 1 14 0Z'
const DK = '#0a0a0f'
const back = { fill: 'currentColor', fillOpacity: 0.35 }

// fg = Verlauf der vorderen Fläche, dk = Detailfarbe
type Glyph = (fg: string, dk: string) => ReactNode

const GEAR =
  'M29 20.8 29.62 17h4.76l.62 3.8a11.6 11.6 0 0 1 2.8 1.15l3.13-2.25 3.37 3.37-2.25 3.13A11.6 11.6 0 0 1 43.2 29l3.8.62v4.76l-3.8.62a11.6 11.6 0 0 1-1.15 2.8l2.25 3.13-3.37 3.37-3.13-2.25a11.6 11.6 0 0 1-2.8 1.15l-.62 3.8h-4.76L29 43.2a11.6 11.6 0 0 1-2.8-1.15l-3.13 2.25-3.37-3.37 2.25-3.13A11.6 11.6 0 0 1 20.8 35l-3.8-.62v-4.76l3.8-.62a11.6 11.6 0 0 1 1.15-2.8L19.7 23.07l3.37-3.37 3.13 2.25A11.6 11.6 0 0 1 29 20.8ZM32 26.5a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11Z'

const glyphs: Partial<Record<IconName, Glyph>> = {
  // Speicher: Stapel aus drei Scheiben
  storage: (fg, dk) => (
    <>
      <path fill={dk} fillOpacity={0.7} d="M19 20a13 4.5 0 0 1 26 0v24a13 4.5 0 0 1-26 0Z" />
      <path fill={fg} d="M19 20a13 4.5 0 0 1 26 0v5.5a13 4.5 0 0 1-26 0ZM19 29a13 4.5 0 0 0 26 0v5.5a13 4.5 0 0 1-26 0ZM19 38a13 4.5 0 0 0 26 0v5.5a13 4.5 0 0 1-26 0Z" />
      <ellipse cx="32" cy="20" rx="9.5" ry="2.6" fill={dk} fillOpacity={0.22} />
      <circle cx="39.5" cy="26.2" r="1.3" fill={dk} />
      <circle cx="39.5" cy="35.2" r="1.3" fill={dk} />
      <circle cx="39.5" cy="44.2" r="1.3" fill={dk} />
    </>
  ),
  // Festplatten: zwei Laufwerke, vorn mit Scheibe und Lämpchen
  disk: (fg, dk) => (
    <>
      <rect {...back} x="20" y="14.5" width="24" height="12" rx="4" />
      <rect fill={fg} x="16.5" y="19" width="31" height="29" rx="6" />
      <circle cx="32" cy="31.5" r="8" fill="none" stroke={dk} strokeWidth="2.6" />
      <circle cx="32" cy="31.5" r="2.2" fill={dk} />
      <rect x="21" y="42" width="9" height="2.2" rx="1.1" fill={dk} fillOpacity={0.35} />
      <circle cx="42" cy="43.1" r="1.4" fill={dk} />
    </>
  ),
  // Freigaben: Ordner mit Netzwerk-Knoten
  share: (fg, dk) => (
    <>
      <path fill={dk} fillOpacity={0.75} d="M16 21.5a4 4 0 0 1 4-4h6.6a3 3 0 0 1 2.12.88L31 20.6h13a4 4 0 0 1 4 4V42a4 4 0 0 1-4 4H20a4 4 0 0 1-4-4Z" />
      <path fill={fg} d="M16 28a3.5 3.5 0 0 1 3.5-3.5h25A3.5 3.5 0 0 1 48 28v14.5a4 4 0 0 1-4 4H20a4 4 0 0 1-4-4Z" />
      <path d="m27 35.5 9.5-4.6M27 35.5l9.5 4.6" fill="none" stroke={dk} strokeWidth="2" strokeLinecap="round" />
      <circle cx="26.5" cy="35.5" r="2.7" fill={dk} />
      <circle cx="37.5" cy="30.6" r="2.5" fill={dk} />
      <circle cx="37.5" cy="40.4" r="2.5" fill={dk} />
    </>
  ),
  // Dateien: Ordner mit herausschauendem Blatt
  folder: (fg, dk) => (
    <>
      <path fill={dk} fillOpacity={0.75} d="M16 21.5a4 4 0 0 1 4-4h6.6a3 3 0 0 1 2.12.88L31 20.6h13a4 4 0 0 1 4 4V42a4 4 0 0 1-4 4H20a4 4 0 0 1-4-4Z" />
      <rect {...back} x="23" y="14.5" width="20" height="17" rx="2.5" />
      <path fill={fg} d="M16 28a3.5 3.5 0 0 1 3.5-3.5h25A3.5 3.5 0 0 1 48 28v14.5a4 4 0 0 1-4 4H20a4 4 0 0 1-4-4Z" />
      <rect x="21.5" y="38.5" width="12" height="2.6" rx="1.3" fill={dk} fillOpacity={0.55} />
    </>
  ),
  // Apps: Raster mit „Hinzufügen“
  apps: (fg) => (
    <>
      <rect {...back} x="34.5" y="17" width="13" height="13" rx="4" />
      <path fill={fg} d="M21 17h5a4 4 0 0 1 4 4v5a4 4 0 0 1-4 4h-5a4 4 0 0 1-4-4v-5a4 4 0 0 1 4-4ZM21 34.5h5a4 4 0 0 1 4 4v5a4 4 0 0 1-4 4h-5a4 4 0 0 1-4-4v-5a4 4 0 0 1 4-4ZM38.5 34.5h5a4 4 0 0 1 4 4v5a4 4 0 0 1-4 4h-5a4 4 0 0 1-4-4v-5a4 4 0 0 1 4-4ZM39.75 19.5h2.5v3.25h3.25v2.5h-3.25v3.25h-2.5v-3.25H36.5v-2.5h3.25Z" />
    </>
  ),
  // Benutzer: zwei Personen
  users: (fg) => (
    <>
      <circle {...back} cx="39.5" cy="22" r="5.5" />
      <path {...back} d="M30.5 41c0-6 4-10.2 9-10.2s9 4.2 9 10.2v.5a2 2 0 0 1-2 2h-14a2 2 0 0 1-2-2Z" />
      <circle fill={fg} cx="27" cy="24.5" r="6.5" />
      <path fill={fg} d="M15.5 45.2c0-6.8 5.1-12.2 11.5-12.2s11.5 5.4 11.5 12.2v.3a2.5 2.5 0 0 1-2.5 2.5H18a2.5 2.5 0 0 1-2.5-2.5Z" />
    </>
  ),
  // Benachrichtigungen: Glocke (ohne Punkt – der würde wie „ungelesen“ wirken)
  bell: (fg, dk) => (
    <>
      <path {...back} d="M27.2 42.5h9.6a4.8 4.8 0 0 1-9.6 0Z" />
      <rect fill={fg} x="30" y="12.5" width="4" height="5" rx="2" />
      <path fill={fg} d="M32 15.5c-6.3 0-11 5-11 11.3v5.9l-3 4.6a1.8 1.8 0 0 0 1.5 2.8h25a1.8 1.8 0 0 0 1.5-2.8l-3-4.6v-5.9c0-6.3-4.7-11.3-11-11.3Z" />
      <path d="M25.5 27a6.5 6.5 0 0 1 4-5.6" fill="none" stroke={dk} strokeOpacity={0.3} strokeWidth="2" strokeLinecap="round" />
    </>
  ),
  // System: Zahnrad
  settings: (fg, dk) => (
    <>
      <circle {...back} cx="32" cy="32" r="5.5" />
      <path fill={fg} fillRule="evenodd" stroke={fg} strokeWidth="2.4" strokeLinejoin="round" d={GEAR} />
      <circle cx="32" cy="32" r="9" fill="none" stroke={dk} strokeOpacity={0.22} strokeWidth="1.6" />
    </>
  ),
  // Mein Konto: Schlüssel
  key: (fg, dk) => (
    <>
      <circle {...back} cx="25" cy="25" r="10.5" />
      <g transform="rotate(-45 25 25)">
        <circle fill={fg} cx="25" cy="25" r="7.5" />
        <path fill={fg} d="M22.6 30h4.8v19.5a2.4 2.4 0 0 1-4.8 0ZM27 39h4.6a1.6 1.6 0 0 1 1.6 1.6v1.3a1.6 1.6 0 0 1-1.6 1.6H27ZM27 44.5h3.4a1.4 1.4 0 0 1 1.4 1.4v.9a1.4 1.4 0 0 1-1.4 1.4H27Z" />
        <circle cx="25" cy="22.5" r="2.6" fill={dk} />
      </g>
    </>
  ),
  // Schreibtisch: Haus
  home: (fg, dk) => (
    <>
      <path {...back} d="M30 16.2a3.2 3.2 0 0 1 4 0l13 10.4a2 2 0 0 1-1.25 3.6h-27.5a2 2 0 0 1-1.25-3.6Z" />
      <path fill={fg} d="M20.5 29.5 32 20.5l11.5 9V44a4 4 0 0 1-4 4h-15a4 4 0 0 1-4-4Z" />
      <rect x="28.5" y="36.5" width="7" height="11.5" rx="2.5" fill={dk} />
    </>
  ),
  // Alle Programme: Raster
  grid: (fg) => (
    <>
      <path {...back} d="M30 17h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2ZM19 28h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2ZM41 28h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2ZM30 39h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2Z" />
      <path fill={fg} d="M19 17h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2ZM41 17h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2ZM30 28h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2ZM19 39h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2ZM41 39h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2Z" />
    </>
  ),
  // Anmeldung: Schloss
  lock: (fg, dk) => (
    <>
      <path d="M24.5 29.5v-6a7.5 7.5 0 0 1 15 0v6" fill="none" stroke="currentColor" strokeOpacity={0.75} strokeWidth="4.5" strokeLinecap="round" />
      <rect fill={fg} x="17.5" y="28" width="29" height="21" rx="5.5" />
      <path fill={dk} d="M32 33.5a3 3 0 0 1 1.3 5.7v3.3a1.3 1.3 0 0 1-2.6 0v-3.3a3 3 0 0 1 1.3-5.7Z" />
    </>
  ),
  // Nicht gefunden: Info
  info: (fg) => (
    <>
      <circle {...back} cx="32" cy="32" r="15.5" />
      <path fill={fg} d="M32 20.5a2.9 2.9 0 1 1 0 5.8 2.9 2.9 0 0 1 0-5.8ZM29.6 31a2.4 2.4 0 0 1 4.8 0v10.5a2.4 2.4 0 0 1-4.8 0Z" />
    </>
  ),
}

const sizes = { sm: 'size-7', md: 'size-12', lg: 'size-16' } as const

export function AppTile({ app, size = 'md', className }: { app: Pick<SystemApp, 'icon' | 'tile'>; size?: keyof typeof sizes; className?: string }) {
  const id = 't' + useId().replace(/[^a-zA-Z0-9_-]/g, '')
  const [hi, lo] = palette[app.tile]
  const u = (s: string) => `url(#${id}${s})`
  const glyph = glyphs[app.icon]
  return (
    <svg viewBox="0 0 64 64" aria-hidden="true" focusable="false" color={hi} className={cx('app-tile shrink-0', sizes[size], className)}>
      <defs>
        <linearGradient id={id + 'b'} x1="0" y1="0" x2=".6" y2="1">
          <stop offset="0" stopColor="#1c1c2e" />
          <stop offset="1" stopColor="#09090f" />
        </linearGradient>
        <radialGradient id={id + 'g'} cx=".5" cy=".42" r=".62">
          <stop offset="0" stopColor={hi} stopOpacity={0.3} />
          <stop offset="1" stopColor={hi} stopOpacity={0} />
        </radialGradient>
        <linearGradient id={id + 's'} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#fff" stopOpacity={0.1} />
          <stop offset=".45" stopColor="#fff" stopOpacity={0} />
        </linearGradient>
        <linearGradient id={id + 'r'} x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor={hi} />
          <stop offset=".55" stopColor={lo} stopOpacity={0.55} />
          <stop offset="1" stopColor={hi} stopOpacity={0.85} />
        </linearGradient>
        <linearGradient id={id + 'f'} x1="0" y1="0" x2=".35" y2="1">
          <stop offset="0" stopColor={hi} />
          <stop offset="1" stopColor={lo} />
        </linearGradient>
        <clipPath id={id + 'c'}>
          <path d={SQ} />
        </clipPath>
        <filter id={id + 'd'} x="-30%" y="-30%" width="160%" height="160%">
          <feDropShadow dx="0" dy="0" stdDeviation="2.2" floodColor={hi} floodOpacity={0.55} />
        </filter>
      </defs>
      <path d={SQ} fill={u('b')} />
      <path d={SQ} fill={u('g')} />
      <path d={SQ} fill={u('s')} />
      <path d={SQ} fill="none" stroke={u('r')} strokeWidth="3" clipPath={u('c')} />
      <g filter={u('d')}>
        {glyph ? (
          glyph(u('f'), DK)
        ) : (
          <svg x="17" y="17" width="30" height="30" viewBox="0 0 24 24" fill="none" stroke={hi} strokeWidth={2.2} strokeLinecap="round" strokeLinejoin="round">
            <IconShapes name={app.icon} tint={hi} />
          </svg>
        )}
      </g>
    </svg>
  )
}

// Startraster wie auf einem Tablet – nur auf kleinen Bildschirmen sichtbar (dort gibt es kein Dock).
export function HomeGrid({ className }: { className?: string }) {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  return (
    <nav aria-label={t('Programme', 'Programs')} className={className}>
      <ul className="grid grid-cols-4 gap-x-2 gap-y-5">
        {appsFor(isAdmin).map((a) => (
          <li key={a.path}>
            <Link to={a.path} className="ora-press flex flex-col items-center gap-1.5 rounded-lg p-1 text-center">
              <AppTile app={a} size="lg" />
              <span className="line-clamp-2 text-xs leading-tight font-semibold hyphens-auto">{t(a.de, a.en)}</span>
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  )
}
