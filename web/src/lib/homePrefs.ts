// Kleine Vorlieben der Startseite, je Konto in diesem Browser gemerkt.
import { useCallback, useSyncExternalStore } from 'react'
import type { AppSort } from './appSort'

const SORT = 'oraos.appSort.'
const STATS = 'oraos.appStats.'
const DEFAULT_SORT: AppSort = { key: 'name', desc: false }

const listeners = new Set<() => void>()
// Ohne lokalen Speicher gilt die Wahl bis zum Neuladen.
const memory = new Map<string, string>()

function read(key: string): string | null {
  try {
    return localStorage.getItem(key) ?? memory.get(key) ?? null
  } catch {
    return memory.get(key) ?? null
  }
}

function write(key: string, value: string) {
  memory.set(key, value)
  try {
    localStorage.setItem(key, value)
  } catch {
    // Privater Modus oder voller Speicher
  }
  listeners.forEach((fn) => fn())
}

function subscribe(fn: () => void) {
  listeners.add(fn)
  window.addEventListener('storage', fn) // anderer Tab
  return () => {
    listeners.delete(fn)
    window.removeEventListener('storage', fn)
  }
}

/** Gespeicherte Sortierung, z. B. „cpuPercent:desc“; Unbekanntes zählt als „nach Name“. */
export function parseSort(v: string | null): AppSort {
  const [key, dir] = (v ?? '').split(':')
  if ((key !== 'name' && key !== 'cpuPercent' && key !== 'memoryBytes') || (dir !== 'asc' && dir !== 'desc')) return DEFAULT_SORT
  return { key, desc: dir === 'desc' }
}

export const sortValue = (s: AppSort) => `${s.key}:${s.desc ? 'desc' : 'asc'}`

function usePref(key: string): [string | null, (v: string) => void] {
  const value = useSyncExternalStore(subscribe, () => read(key))
  return [value, useCallback((v: string) => write(key, v), [key])]
}

export function useAppSort(userId: number | string): [AppSort, (s: AppSort) => void] {
  const [value, set] = usePref(SORT + userId)
  return [parseSort(value), (s) => set(sortValue(s))]
}

/** CPU und RAM unter den App-Symbolen; ab Werk aus. */
export function useAppStats(userId: number | string): [boolean, (on: boolean) => void] {
  const [value, set] = usePref(STATS + userId)
  return [value === '1', (on) => set(on ? '1' : '0')]
}
