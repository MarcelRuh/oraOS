import { useId } from 'react'
import { HISTORY, type Health, type Level, type Sample } from '../lib/liveStats'
import { cx } from './ui'

/*
 * Der Ora-Puls: die Signatur der Oberfläche. Eine leuchtende Linie, die mit
 * jedem Statusereignis des Servers (alle 2 s) einen Schritt nach links rückt
 * und am Kopf einen Herzschlag zeigt. Farbe = Zustand des Systems.
 */

const tone: Record<Level, string> = {
  ok: 'text-brand-500',
  warn: 'text-[#ffb000]',
  crit: 'text-ora-orange',
}
// Anfangsfarbe des Strichs (läuft nach rechts in die Zustandsfarbe über)
const tail: Record<Level, string> = { ok: '#8338ec', warn: '#ff5400', crit: '#ff006e' }

const W = 100
const STEP = W / (HISTORY - 1)
const clamp = (v: number) => Math.min(100, Math.max(0, Number.isFinite(v) ? v : 0))

export function Pulse({ hist, level, beat, className }: { hist: Sample[]; level: Level; beat: number; className?: string }) {
  const id = 'p' + useId().replace(/[^a-zA-Z0-9_-]/g, '')
  const real = hist.map((h) => clamp(h.cpu))
  // Bis genug Messungen da sind, läuft eine ruhige Grundlinie über die volle Breite –
  // wie ein Monitor, der gerade angeschlossen wurde. Neue Schläge kommen von rechts.
  const vals = [...Array<number>(Math.max(0, HISTORY - real.length)).fill(real[0] ?? 0), ...real]
  // Maßstab passt sich an (mind. 20 %), damit auch ein ruhiges System sichtbar „atmet“.
  const top = Math.min(100, Math.max(20, ...vals) * 1.25)
  const y = (v: number) => 30 - (Math.min(v, top) / top) * 24
  const n = vals.length
  const pts = vals.map((v, i) => `${(W - (n - 1 - i) * STEP).toFixed(2)},${y(v).toFixed(2)}`)
  const firstX = (W - (n - 1) * STEP).toFixed(2)
  const head = y(vals[n - 1]).toFixed(2)

  return (
    <svg
      viewBox="0 0 103 32"
      preserveAspectRatio="none"
      aria-hidden="true"
      focusable="false"
      className={cx('ora-pulse drop-shadow-[0_0_6px_currentColor]', tone[level], className)}
    >
      <defs>
        <linearGradient id={`${id}a`} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="currentColor" stopOpacity="0.28" />
          <stop offset="1" stopColor="currentColor" stopOpacity="0" />
        </linearGradient>
        <linearGradient id={`${id}s`} gradientUnits="userSpaceOnUse" x1="0" y1="0" x2={W} y2="0">
          <stop offset="0" stopColor={tail[level]} stopOpacity="0" />
          <stop offset="0.45" stopColor={tail[level]} stopOpacity="0.8" />
          <stop offset="1" stopColor="currentColor" />
        </linearGradient>
      </defs>
      <g key={beat} className="ora-pulse-shift">
        <polygon points={`${pts.join(' ')} ${W},32 ${firstX},32`} fill={`url(#${id}a)`} />
        <polyline
          points={pts.join(' ')}
          fill="none"
          stroke={`url(#${id}s)`}
          strokeWidth="2"
          strokeLinejoin="round"
          strokeLinecap="round"
          vectorEffect="non-scaling-stroke"
        />
      </g>
      <path
        key={`ping${beat}`}
        className="ora-pulse-ping"
        d={`M${W} ${head}h0`}
        stroke="currentColor"
        strokeLinecap="round"
        vectorEffect="non-scaling-stroke"
      />
      <path d={`M${W} ${head}h0`} stroke="currentColor" strokeWidth="7" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
      <path d={`M${W} ${head}h0`} stroke="white" strokeWidth="3" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
    </svg>
  )
}

const dotTone: Record<Level, string> = {
  ok: 'bg-emerald-500 text-emerald-500',
  warn: 'bg-[#ffb000] text-[#ffb000]',
  crit: 'bg-ora-orange text-ora-orange',
}

/** Kleiner Statuspunkt mit Herzschlag – derselbe Takt wie der Ora-Puls. */
export function PulseDot({ level, beat, className }: { level: Level; beat: number; className?: string }) {
  return (
    <span aria-hidden="true" className={cx('relative inline-flex size-2 shrink-0 rounded-full shadow-[0_0_8px_currentColor]', dotTone[level], className)}>
      <span key={beat} className="ora-dot-ping absolute inset-0 rounded-full bg-current" />
    </span>
  )
}

type T = (de: string, en: string) => string

/** Kurzer Text zum Systemzustand für Status-Pillen. */
export function healthLabel(h: Health, t: T): string {
  if (h.level === 'ok') return t('Alles im grünen Bereich', 'All systems normal')
  const crit = h.level === 'crit'
  switch (h.reason) {
    case 'pool':
      return crit ? t(`Speicher „${h.pool}“ ausgefallen`, `Pool “${h.pool}” failed`) : t(`Speicher „${h.pool}“ eingeschränkt`, `Pool “${h.pool}” degraded`)
    case 'mem':
      return crit ? t('Arbeitsspeicher voll', 'Memory full') : t('Arbeitsspeicher fast voll', 'Memory almost full')
    case 'temp':
      return crit ? t('System zu heiß', 'System too hot') : t('System wird warm', 'System running warm')
    default:
      return crit ? t('CPU am Limit', 'CPU maxed out') : t('Hohe CPU-Last', 'High CPU load')
  }
}

/** Textfarbe für Status-Pillen (lesbar auf hell und dunkel). */
export const healthText: Record<Level, string> = {
  ok: 'text-emerald-700 dark:text-emerald-300',
  warn: 'text-amber-800 dark:text-amber-200',
  crit: 'text-red-700 dark:text-red-300',
}
