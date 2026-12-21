// Verständliche Bezeichnungen für Zustände aus der API.
import type { S } from '../api/client'
type T = (de: string, en: string) => string
export type Tone = 'ok' | 'warn' | 'crit' | 'info' | 'neutral'

export function poolHealth(h: string, t: T): { tone: Tone; text: string } {
  switch (h.toUpperCase()) {
    case 'ONLINE':
      return { tone: 'ok', text: t('In Ordnung', 'Healthy') }
    case 'DEGRADED':
      return { tone: 'warn', text: t('Eingeschränkt', 'Degraded') }
    case 'FAULTED':
    case 'UNAVAIL':
    case 'REMOVED':
      return { tone: 'crit', text: t('Ausgefallen', 'Failed') }
    case 'OFFLINE':
      return { tone: 'neutral', text: t('Offline', 'Offline') }
    default:
      return { tone: 'neutral', text: h }
  }
}

export function appState(s: string, t: T): { tone: Tone; text: string } {
  switch (s) {
    case 'running':
      return { tone: 'ok', text: t('Läuft', 'Running') }
    case 'stopped':
      return { tone: 'neutral', text: t('Gestoppt', 'Stopped') }
    case 'installing':
      return { tone: 'info', text: t('Wird installiert', 'Installing') }
    case 'updating':
      return { tone: 'info', text: t('Wird aktualisiert', 'Updating') }
    case 'removing':
      return { tone: 'info', text: t('Wird entfernt', 'Removing') }
    case 'partial':
      return { tone: 'warn', text: t('Teilweise gestartet', 'Partly running') }
    case 'error':
      return { tone: 'crit', text: t('Fehler', 'Error') }
    default:
      return { tone: 'neutral', text: s }
  }
}

export function smartHealth(h: string, t: T): { tone: Tone; text: string } {
  switch (h) {
    case 'ok':
      return { tone: 'ok', text: t('Gesund', 'Healthy') }
    case 'warning':
      return { tone: 'warn', text: t('Auffällig', 'Warning') }
    case 'failing':
      return { tone: 'crit', text: t('Fällt bald aus', 'Failing') }
    default:
      return { tone: 'neutral', text: t('Unbekannt', 'Unknown') }
  }
}

export function levelTone(l: string): Tone {
  return l === 'critical' ? 'crit' : l === 'warning' ? 'warn' : 'info'
}

export function levelText(l: string, t: T): string {
  return l === 'critical' ? t('Kritisch', 'Critical') : l === 'warning' ? t('Warnung', 'Warning') : t('Info', 'Info')
}

export function diskRole(r: string, t: T): { tone: Tone; text: string } {
  switch (r) {
    case 'available':
      return { tone: 'ok', text: t('Frei', 'Available') }
    case 'system':
      return { tone: 'info', text: t('Systemplatte', 'System disk') }
    case 'in_use':
      return { tone: 'neutral', text: t('In Benutzung', 'In use') }
    default:
      return { tone: 'warn', text: t('Gesperrt', 'Blocked') }
  }
}

/** Nutzbare Größe eines Pools (ohne Parität/Spiegelkopien), sonst die Rohgröße. */
export function poolSpace(p: S['Pool']): { size: number; free: number; used: number } {
  const size = p.usableBytes || p.sizeBytes
  const free = p.usableBytes ? (p.usableFreeBytes ?? 0) : p.freeBytes
  return { size, free, used: Math.max(0, size - free) }
}
