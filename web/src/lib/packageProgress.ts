// Macht aus dem gemeldeten Stand eines Paketlaufs lesbare Texte. Prozente gelten
// nur für den genannten Schritt. Was nicht live ist, wird auch nicht so benannt.
import { dateTime, percent } from './format'
import { packagesBusy, type PackageChange, type PackageStatus } from './packageUpdates'
import type { Lang } from './prefs'

type T = (de: string, en: string) => string
type Progress = NonNullable<PackageStatus['progress']>
type Pair = readonly [de: string, en: string]

const STAGES: Record<Progress['stage'], { live: Pair; step: Pair }> = {
  refresh: {
    live: ['Paketlisten werden geladen', 'Loading package lists'],
    step: ['Paketlisten laden', 'Load package lists'],
  },
  resolve: {
    live: ['Passende Versionen werden ermittelt', 'Working out package versions'],
    step: ['Passende Versionen ermitteln', 'Work out package versions'],
  },
  download: {
    live: ['Pakete werden heruntergeladen', 'Downloading packages'],
    step: ['Pakete herunterladen', 'Download packages'],
  },
  install: {
    live: ['Pakete werden entpackt und eingerichtet', 'Unpacking and setting up packages'],
    step: ['Pakete entpacken und einrichten', 'Unpack and set up packages'],
  },
  verify: {
    live: ['Ergebnis wird geprüft', 'Checking the result'],
    step: ['Ergebnis prüfen', 'Check the result'],
  },
  modules: {
    live: ['ZFS-Kernelmodule werden geprüft', 'Checking ZFS kernel modules'],
    step: ['ZFS-Kernelmodule prüfen', 'Check ZFS kernel modules'],
  },
}

const ACTIONS: Record<NonNullable<Progress['action']>, Pair> = {
  prepare: ['Vorbereiten', 'Preparing'],
  unpack: ['Entpacken', 'Unpacking'],
  configure: ['Einrichten', 'Setting up'],
  installed: ['Fertig', 'Done'],
}

export interface PackageProgressView {
  mode: 'live' | 'offline' | 'failed'
  stage: Progress['stage']
  /** Ordnet den Schritt ein, sobald er nicht mehr live ist. */
  context?: string
  title: string
  percent?: number
  percentText?: string
  package?: { label: string; name: string; change?: PackageChange }
  kernel?: string
  time?: string
}

const withoutArch = (name: string) => name.replace(/:[a-z0-9-]+$/, '')

/** dpkg meldet teils „libc6:amd64“, im Paketplan steht dann nur „libc6“. */
export function findChange(list: readonly PackageChange[], name: string): PackageChange | undefined {
  const exact = list.find((p) => p.name === name)
  if (exact) return exact
  const base = withoutArch(name)
  const matches = list.filter((p) => withoutArch(p.name) === base && (p.name === base || name === base))
  return matches.length === 1 ? matches[0] : undefined
}

/** Heute reicht die Uhrzeit, bei älteren Ständen gehört das Datum dazu. */
export function reportedAt(iso: string, lang: Lang, now = new Date()): string | undefined {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return undefined
  if (d.toDateString() !== now.toDateString()) return dateTime(iso, lang)
  return d.toLocaleTimeString(lang === 'en' ? 'en-GB' : 'de-DE', { timeStyle: 'medium' })
}

export function packageProgress(data: PackageStatus, offline: boolean, t: T, now?: Date): PackageProgressView | undefined {
  const p = data.progress
  const failed = data.state === 'failed'
  if (!p || (!failed && !packagesBusy(data))) return undefined
  const stage = STAGES[p.stage]
  if (!Object.hasOwn(STAGES, p.stage)) return undefined

  const lang: Lang = t('de', 'en') === 'en' ? 'en' : 'de'
  const mode = failed ? 'failed' : offline ? 'offline' : 'live'
  const view: PackageProgressView = {
    mode,
    stage: p.stage,
    title: t(...(mode === 'live' ? stage.live : stage.step)),
    time: reportedAt(p.updatedAt, lang, now),
  }
  if (mode === 'failed') view.context = t('Letzter Schritt vor dem Fehler', 'Last step before the error')
  if (mode === 'offline') view.context = t('Letzter bekannter Schritt', 'Last known step')

  if (typeof p.percent === 'number' && Number.isFinite(p.percent)) {
    // Abrunden: 100 % erst, wenn der Schritt wirklich durch ist.
    view.percent = Math.floor(Math.min(100, Math.max(0, p.percent)))
    view.percentText = percent(view.percent, lang)
  }
  if (p.package) {
    const action = p.action && Object.hasOwn(ACTIONS, p.action) ? ACTIONS[p.action] : undefined
    view.package = {
      label: action ? t(...action) : t('Paket', 'Package'),
      name: p.package,
      change: findChange(data.packages, p.package),
    }
  }
  if (p.stage === 'modules' && p.kernel) view.kernel = p.kernel
  return view
}
