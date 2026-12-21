// App-Kacheln im ruhigen, flachen oraOS-Stil: abgerundete Kachel (Squircle) in gedeckter
// Farbe, darauf ein schlichtes weißes Symbol. Kein Neon, kein Glühen, keine Verläufe.
// Alles ist reines SVG mit Präsentationsattributen – keine Inline-Styles (strenge CSP).
import type { SystemApp } from '../lib/apps'
import { type IconName, IconShapes } from './icons'
import { cx } from './ui'

// gedeckte Kachelfarben (helles und dunkles Design)
const palette = {
  brand: '#496FA0',
  teal: '#347C77',
  slate: '#576D80',
  amber: '#9D762E',
  violet: '#76629B',
  blue: '#42769A',
  rose: '#AF5665',
  stone: '#686763',
  graphite: '#526179',
  fuchsia: '#925C82',
  orange: '#B66A3D',
  green: '#4E8460',
} as const

export type TileColor = keyof typeof palette

// Squircle über die ganze Kachel (64 × 64)
const SQ = 'M32 0C59 0 64 5 64 32S59 64 32 64 0 59 0 32 5 0 32 0Z'

// flache Symbole, eine Fläche je Symbol (evenodd spart Aussparungen aus)
const glyphs: Partial<Record<IconName, string>> = {
  // Sicherung: Archivbox mit Griffmulde
  backup: 'M15 15H49Q52 15 52 18V23Q52 26 49 26H15Q12 26 12 23V18Q12 15 15 15ZM16 29H48V45Q48 50 43 50H21Q16 50 16 45ZM26 34H38V38H26Z',
  // Alle Programme: vier Felder
  grid: 'M15 19q0-4 4-4h10v14H15ZM35 15h10q4 0 4 4v10H35ZM15 35h14v14H19q-4 0-4-4ZM35 35h14v10q0 4-4 4H35Z',
  // Schreibtisch: Haus
  home: 'M13 30 28 16Q32 12 36 16L51 30Q53 33 49 33H47V46Q47 50 43 50H37V37H27V50H21Q17 50 17 46V33H15Q11 33 13 30Z',
  // Speicher: Datenbank-Stapel
  storage: 'M15 22a17 7 0 1 0 34 0a17 7 0 1 0-34 0M15 28Q32 39 49 28V36Q32 47 15 36ZM15 41Q32 52 49 41V44C49 54 15 54 15 44Z',
  // Festplatten: Laufwerk mit Scheibe
  disk: 'M21 13H43Q48 13 48 18V46Q48 51 43 51H21Q16 51 16 46V18Q16 13 21 13ZM32 18a11 11 0 1 0 0 22a11 11 0 1 0 0-22M32 25a4 4 0 1 0 0 8a4 4 0 1 0 0-8M22 43H35V47H22Z',
  // Dateien: Ordner
  folder: 'M12 25V21Q12 17 16 17H26L32 22H48Q52 22 52 26V27H12ZM12 31H52V43Q52 48 47 48H17Q12 48 12 43Z',
  // Freigaben: Netzwerk-Baum
  share: 'M25 13H39V26H35V30H47V38H52V51H38V38H42V35H22V38H26V51H12V38H17V30H29V26H25Z',
  // Apps: Paket
  apps: 'M15 22 32 13 49 22 32 31ZM13 27 29.5 35.5V53L15 45Q13 44 13 42ZM51 27 34.5 35.5V53L49 45Q51 44 51 42Z',
  // Benutzer: zwei Personen
  users: 'M26 16a8 8 0 1 0 0 16a8 8 0 1 0 0-16M11 48Q11 36 26 36T41 48ZM37 18C51 13 54 34 38 32Q43 25 37 18M40 36Q53 36 54 48H46Q46 41 40 36Z',
  // Benachrichtigungen: Glocke
  bell: 'M28 17C28 11 36 11 36 17Q45 20 45 31Q45 37 50 42Q52 45 48 45H16Q12 45 14 42Q19 37 19 31Q19 20 28 17M26 49H38C37 56 27 56 26 49Z',
  // System: Regler
  settings: 'M14 19H22V15H30V19H50V24H30V28H22V24H14ZM14 40H34V36H42V40H50V45H42V49H34V45H14Z',
  // Mein Konto: Person im Kreis
  key: 'M32 12a20 20 0 1 0 0 40a20 20 0 1 0 0-40M32 19a7 7 0 1 0 0 14a7 7 0 1 0 0-14M20 41C23 34 41 34 44 41Q32 54 20 41Z',
}

const sizes = { sm: 'size-7', md: 'size-12', lg: 'size-16' } as const

export function AppTile({ app, size = 'md', className }: { app: Pick<SystemApp, 'icon' | 'tile'>; size?: keyof typeof sizes; className?: string }) {
  const glyph = glyphs[app.icon]
  return (
    <svg viewBox="0 0 64 64" aria-hidden="true" focusable="false" className={cx('app-tile shrink-0', sizes[size], className)}>
      <path d={SQ} fill={palette[app.tile]} />
      {glyph ? (
        <path fill="#fff" fillRule="evenodd" d={glyph} />
      ) : (
        <svg x="16" y="16" width="32" height="32" viewBox="0 0 24 24" fill="none" stroke="#fff" strokeWidth={2.2} strokeLinecap="round" strokeLinejoin="round">
          <IconShapes name={app.icon} tint="#fff" />
        </svg>
      )}
    </svg>
  )
}
