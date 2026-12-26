// Automatischer Sparmodus: Auf kleinen Geräten fragt der Schreibtisch den Verbrauch
// von Apps, VMs und Containern seltener ab und zeichnet seltener. Es zählt die
// Größe des Geräts, nicht die Prozessor-Architektur. Eine eigene Wahl unter
// „Mein Konto“ geht immer vor.
import { useEffect } from 'react'
import type { S } from '../api/client'
import { getEnergy, setEnergy } from './liveStats'

type Host = Pick<S['SystemInfo'], 'cpuCores' | 'memTotalBytes'>

const KEY = 'oraos.energy'
export const SMALL_CORES = 2
// Geräte mit 4 GB melden etwas weniger, mit 8 GB deutlich mehr.
export const SMALL_MEMORY = 4.5 * 1024 ** 3

/** Klein ist ein Gerät mit höchstens zwei Kernen oder bis zu 4 GB RAM. Fehlende Angaben (0) zählen nicht. */
export function isSmallHost({ cpuCores, memTotalBytes }: Host): boolean {
  return (cpuCores > 0 && cpuCores <= SMALL_CORES) || (memTotalBytes > 0 && memTotalBytes < SMALL_MEMORY)
}

function hasChoice(): boolean {
  try {
    if (localStorage.getItem(KEY) !== null) return true
  } catch {
    // Ohne lokalen Speicher zählt nur, was seit dem Laden gewählt wurde.
  }
  return getEnergy() !== 'balanced'
}

let checked = false
let auto = false

/** Schaltet einmal je Seitenaufruf auf „Sparsam“, wenn das Gerät klein ist und noch nichts gewählt wurde. */
export function autoEco(host: Host): void {
  if (checked) return
  checked = true
  if (!isSmallHost(host) || hasChoice()) return
  setEnergy('eco')
  // Nicht als eigene Wahl merken: Bekommt das Gerät mehr Leistung, endet der Sparmodus von selbst.
  try {
    localStorage.removeItem(KEY)
  } catch {
    // Dann wurde auch nichts gespeichert.
  }
  auto = true
  document.addEventListener('oraos:energy', () => { auto = false }, { once: true })
}

/** Wahr, solange „Sparsam“ von selbst gilt und nicht gewählt wurde. */
export const isAutoEco = () => auto

export function useAutoEco(host?: Host): void {
  useEffect(() => {
    if (host) autoEco(host)
  }, [host])
}
