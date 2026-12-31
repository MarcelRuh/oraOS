import { useId, useLayoutEffect, useRef, type ReactNode } from 'react'
import { HISTORY, getEnergy, type Health, type Level, type Sample } from '../lib/liveStats'
import { usePrefs } from '../lib/prefs'
import { Link } from '../lib/router'
import { useSession } from '../lib/session'
import { Icon } from './icons'
import { cx } from './ui'

// Der Ora-Puls zeigt den CPU-Verlauf in der Farbe der aktuellen Systemlast.
const tone: Record<Level, string> = {
  ok: 'text-brand-600 dark:text-brand-400',
  warn: 'text-amber-700 dark:text-amber-300',
  crit: 'text-red-700 dark:text-red-400',
}
// Anfangsfarbe des Strichs (läuft nach rechts in die Zustandsfarbe über)
const tail: Record<Level, string> = { ok: '#8338ec', warn: '#ff5400', crit: '#ff006e' }

const W = 100
const STEP = W / (HISTORY - 1)
const clamp = (v: number) => Math.min(100, Math.max(0, Number.isFinite(v) ? v : 0))

/* ---------------------------------------------------------------- Bewegung bei neuen Messwerten */

const LIVE = 'ora-live'
const reduced = typeof matchMedia === 'function' ? matchMedia('(prefers-reduced-motion: reduce)') : undefined
// Die CSS-Regel für „weniger Bewegung“ erreicht Skript-Animationen nicht, auch nicht laufende.
reduced?.addEventListener?.('change', () => {
  if (reduced.matches) for (const a of document.getAnimations?.() ?? []) if (a.id === LIVE) a.cancel()
})
export const lessMotion = () => !!reduced?.matches

// Karten unterhalb des sichtbaren Ausschnitts zeigen neue Werte ohne Bewegung.
function onScreen(el: Element): boolean {
  const box = el.getBoundingClientRect?.()
  return !box || (box.bottom >= 0 && box.top <= innerHeight)
}

/** Einmalige Bewegung zu einem neuen Messwert. Entfällt bei „weniger Bewegung“, im Sparmodus, verdeckt und außerhalb des Bildschirms. */
export function play(el: Element | null, frames: Keyframe[], duration: number, easing: string): Animation | undefined {
  if (!el || lessMotion() || getEnergy() === 'eco' || el.checkVisibility?.() === false || !onScreen(el)) return undefined
  return el.animate?.(frames, { id: LIVE, duration, easing })
}

/** u = Messschritte bis zum neuesten Wert, top = Maßstab an dieser Stelle */
export type Stop = { u: number; top: number }
const PARTS = 8 // Teilstücke je Messschritt, damit Punkt und Linie auch beim Maßstabswechsel zusammenbleiben
const MAX_STEPS = 10

/** Weg der Kurve von `back` Messschritten Rückstand bis zum neuesten Wert, Schritt für Schritt über die echten Messpunkte. */
export function glide(back: number, from: number, topAt: (u: number) => number): Stop[] {
  const stops: Stop[] = [{ u: back, top: from }]
  for (let u = Math.ceil(back) - 1; u >= 0; u--) {
    const a = stops[stops.length - 1]
    const top = topAt(u)
    for (let i = 1; i <= PARTS; i++) stops.push({ u: a.u + ((u - a.u) * i) / PARTS, top: a.top + ((top - a.top) * i) / PARTS })
  }
  return stops
}

/** Stelle auf dem Weg bei Fortschritt p (0 bis 1). */
export function stopAt(stops: Stop[], p: number): Stop {
  const u = stops[0].u * (1 - p)
  const i = Math.max(1, stops.findIndex((s) => s.u <= u))
  const [a, b] = [stops[i - 1], stops[i]]
  const f = a.u === b.u ? 1 : (a.u - u) / (a.u - b.u)
  return { u, top: a.top + (b.top - a.top) * f }
}

/**
 * Schiebt einen Verlauf bei neuen Messwerten von rechts herein, statt ihn springen zu lassen.
 * Gezeichnet ist immer schon der neue Stand, bewegt wird nur seine Lage. topOf liefert den Maßstab,
 * base die Grundlinie, headAt die Höhe der Linie am rechten Rand (für den Messpunkt).
 */
export function useGlide(hist: Sample[], topOf: (hist: Sample[]) => number, base: number, headAt?: (s: Stop) => number) {
  const line = useRef<SVGGElement>(null)
  const dot = useRef<SVGGElement>(null)
  const shown = useRef<{ last: Sample; top: number; stops: Stop[]; runs: (Animation | undefined)[] }>(undefined)
  useLayoutEffect(() => {
    const last = hist.at(-1)
    const prev = shown.current
    if (!last || prev?.last === last) return
    const top = topOf(hist)
    const next = { last, top, stops: [] as Stop[], runs: [] as (Animation | undefined)[] }
    shown.current = next
    if (!prev) return
    // Kommt ein Wert mitten in der Bewegung, geht es von der gerade sichtbaren Stelle weiter.
    const p = prev.runs[0]?.effect?.getComputedTiming().progress
    const now = typeof p === 'number' ? stopAt(prev.stops, p) : { u: 0, top: prev.top }
    for (const a of prev.runs) a?.cancel()
    const seen = hist.lastIndexOf(prev.last)
    const steps = hist.length - 1 - seen
    if (seen < 0 || steps > MAX_STEPS) return // zu lange weg: den neuen Stand direkt zeigen
    const back = now.u + steps
    next.stops = glide(back, now.top, (u) => topOf(hist.slice(0, hist.length - u)))
    const frames = (transform: (s: Stop) => string) => next.stops.map((s) => ({ offset: 1 - s.u / back, transform: transform(s) }))
    const run = (el: Element | null, transform: (s: Stop) => string) => play(el, frames(transform), 760, 'cubic-bezier(0.35, 0, 0.2, 1)')
    next.runs.push(
      run(line.current, (s) => {
        const k = top / s.top
        return `matrix(1, 0, 0, ${k}, ${s.u * STEP}, ${base * (1 - k)})`
      }),
    )
    if (headAt) next.runs.push(run(dot.current, (s) => `translateY(${headAt(s) - headAt({ u: 0, top })}px)`))
  })
  return { line, dot }
}

/** Blendet einen Verlauf am linken Rand aus und schneidet ihn rechts am Messpunkt ab. */
export function CurveMask({ id }: { id: string }) {
  return (
    <>
      <linearGradient id={`${id}f`} gradientUnits="userSpaceOnUse" x1="0" y1="0" x2={W} y2="0">
        <stop offset="0.03" stopColor="white" stopOpacity="0" />
        <stop offset="0.14" stopColor="white" />
      </linearGradient>
      <mask id={id} maskUnits="userSpaceOnUse" x="-2" y="0" width={W + 2} height="32">
        <rect x="-2" width={W + 2} height="32" fill={`url(#${id}f)`} />
      </mask>
    </>
  )
}

/* ---------------------------------------------------------------- Puls */

const cpuOf = (hist: Sample[]) => hist.slice(-HISTORY).map((h) => clamp(h.cpu))
// Maßstab passt sich an (mind. 20 %), damit auch ein ruhiges System sichtbar „atmet“.
const cpuTop = (hist: Sample[]) => Math.min(100, Math.max(20, ...cpuOf(hist)) * 1.25)
const cpuY = (v: number, top: number) => 30 - (Math.min(v, top) / top) * 24

export function Pulse({ hist, level, className }: { hist: Sample[]; level: Level; className?: string }) {
  const id = 'p' + useId().replace(/[^a-zA-Z0-9_-]/g, '')
  const vals = cpuOf(hist)
  const n = vals.length
  const { line, dot } = useGlide(hist, cpuTop, 30, ({ u, top }) => {
    const i = Math.max(0, n - 1 - u)
    const a = vals[Math.floor(i)]
    return cpuY(a + (vals[Math.ceil(i)] - a) * (i % 1), top)
  })
  // Nur echte Messwerte zeichnen. Beim ersten Wert steht der Messpunkt allein.
  if (!n) return null
  const top = cpuTop(hist)
  const pts = vals.map((v, i) => `${(W - (n - 1 - i) * STEP).toFixed(2)},${cpuY(v, top).toFixed(2)}`)
  const firstX = (W - (n - 1) * STEP).toFixed(2)
  const head = cpuY(vals[n - 1], top).toFixed(2)

  return (
    <svg
      viewBox="-2 0 104 32"
      preserveAspectRatio="none"
      aria-hidden="true"
      focusable="false"
      className={cx('ora-pulse', tone[level], className)}
    >
      <defs>
        <linearGradient id={`${id}a`} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="currentColor" stopOpacity="0.28" />
          <stop offset="1" stopColor="currentColor" stopOpacity="0" />
        </linearGradient>
        <linearGradient id={`${id}s`} gradientUnits="userSpaceOnUse" x1="0" y1="0" x2={W} y2="0">
          <stop offset="0" stopColor={tail[level]} stopOpacity="0.7" />
          <stop offset="0.45" stopColor={tail[level]} stopOpacity="0.8" />
          <stop offset="1" stopColor="currentColor" />
        </linearGradient>
        <CurveMask id={`${id}m`} />
      </defs>
      {n > 1 && (
        <g mask={`url(#${id}m)`}>
          <g ref={line}>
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
        </g>
      )}
      <g ref={dot}>
        <path d={`M${W} ${head}h0`} stroke="currentColor" strokeOpacity=".2" strokeWidth="14" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
        <path d={`M${W} ${head}h0`} stroke="currentColor" strokeWidth="7" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
        <path d={`M${W} ${head}h0`} stroke="white" strokeWidth="3" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
      </g>
    </svg>
  )
}

const dotTone: Record<Level, string> = {
  ok: 'bg-emerald-500 text-emerald-500',
  warn: 'bg-[#ffb000] text-[#ffb000]',
  crit: 'bg-ora-orange text-ora-orange',
}

export function PulseDot({ level, className }: { level: Level; className?: string }) {
  return (
    <span aria-hidden="true" className={cx('inline-flex size-2 shrink-0 rounded-full shadow-[0_0_8px_currentColor]', dotTone[level], className)} />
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

/** Kurzform für schmale Leisten – immer ein Teil von healthLabel, damit Sprachsteuerung sie findet. */
export function healthShort(h: Health, t: T): string {
  const crit = h.level === 'crit'
  switch (h.reason) {
    case 'pool':
      return t('Speicher', 'Pool')
    case 'mem':
      return t('Arbeitsspeicher', 'Memory')
    case 'temp':
      return crit ? t('Zu heiß', 'Too hot') : t('Wird warm', 'Running warm')
    default:
      return 'CPU'
  }
}

/** Seite, auf der sich eine Störung klären lässt; ohne Störung keine. */
export function healthTarget(h: Health): string | undefined {
  if (h.level === 'ok') return undefined
  return h.reason === 'pool' ? '/storage' : '/tasks'
}

/** Status-Pille: Bei einer Störung führt sie Admins direkt zur passenden Seite. */
export function HealthPill({ health, className, children }: { health: Health; className?: string; children: ReactNode }) {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  const to = isAdmin ? healthTarget(health) : undefined
  if (!to) return <span title={healthLabel(health, t)} className={className}>{children}</span>
  return (
    <Link to={to} title={healthLabel(health, t)} className={cx('ora-press', className)}>
      {children}
      <Icon name="chevron" className="size-3.5 shrink-0" />
    </Link>
  )
}

/** Textfarbe für Status-Pillen (lesbar auf hell und dunkel). */
export const healthText: Record<Level, string> = {
  ok: 'text-emerald-700 dark:text-emerald-300',
  warn: 'text-amber-800 dark:text-amber-200',
  crit: 'text-red-700 dark:text-red-300',
}
