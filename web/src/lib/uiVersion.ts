// Erkennt, ob nach einem oraOS-Update eine neuere Oberfläche bereitsteht.
// Die Startseite verweist auf das Haupt-Skript mit Inhalts-Hash im Namen
// (/assets/main-<hash>.js). Weicht er vom gerade geladenen ab, ist diese
// Seite veraltet – dann bietet die Oberfläche „Neu laden“ an. Neu geladen
// wird nie von selbst, damit Uploads und offene Formulare nicht verloren gehen.
import { useEffect, useRef, useSyncExternalStore } from 'react'
import { useEvents } from './events'

const MIN_GAP = 30_000 // höchstens alle 30 s von selbst prüfen
const INTERVAL = 10 * 60_000 // und sonst alle 10 min

let stale = false
let running = false
let again = false
let last = 0
const subs = new Set<() => void>()

// Fingerabdruck: Haupt-Skript und Stylesheets der Seite (Namen mit Inhalts-Hash).
function fingerprint(doc: Document): string | null {
  const main = doc.head.querySelector('script[type="module"][src^="/assets/main-"], script[type="module"][src="/src/main.tsx"]')
  if (!main) return null
  const styles = doc.head.querySelectorAll('link[rel="stylesheet"][href^="/assets/"]')
  return [main.getAttribute('src'), ...Array.from(styles, (el) => el.getAttribute('href'))].join(' ')
}

// Einmal vor dem ersten Rendern erfassen. Vite fügt beim Öffnen einzelner
// Fenster (z. B. Speicher) weitere Stylesheets in den Dokumentkopf ein.
const loadedUi = fingerprint(document)

// checkUi lädt die Startseite und vergleicht das Haupt-Skript.
// force übergeht die Mindestpause (z. B. nach dem Neustart von oraOS).
export async function checkUi(force = false): Promise<boolean> {
  if (stale) return true
  if (running) {
    if (force) again = true
    return false
  }
  if (!force && Date.now() - last < MIN_GAP) return false
  if (!loadedUi) return false
  running = true
  last = Date.now()
  try {
    const res = await fetch('/', { cache: 'no-store', credentials: 'same-origin', headers: { Accept: 'text/html' } })
    if (res.ok && (res.headers.get('content-type') ?? '').includes('text/html')) {
      const theirs = fingerprint(new DOMParser().parseFromString(await res.text(), 'text/html'))
      if (theirs && theirs !== loadedUi) {
        stale = true
        for (const f of subs) f()
      }
    }
  } catch {
    // Server gerade nicht erreichbar – beim nächsten Anlass erneut
  } finally {
    running = false
  }
  if (again && !stale) {
    again = false
    return checkUi(true)
  }
  return stale
}

export function reloadUi() {
  location.reload()
}

function subscribe(f: () => void) {
  subs.add(f)
  return () => {
    subs.delete(f)
  }
}

// useUiStale ist true, sobald eine neuere Oberfläche bereitsteht.
export function useUiStale(): boolean {
  return useSyncExternalStore(subscribe, () => stale)
}

// useUiWatch prüft nach einem Neuaufbau der Live-Verbindung (oraOS wurde
// neu gestartet), wenn der Tab wieder sichtbar wird, und regelmäßig.
// Einmal in der Oberfläche einbinden.
export function useUiWatch() {
  const lost = useRef(false)
  useEvents(['ws.open', 'ws.closed'], (m) => {
    if (m.type === 'ws.closed') lost.current = true
    else if (lost.current) {
      lost.current = false
      void checkUi(true)
    }
  })
  useEffect(() => {
    const onShow = () => {
      if (document.visibilityState === 'visible') void checkUi()
    }
    document.addEventListener('visibilitychange', onShow)
    window.addEventListener('focus', onShow)
    const timer = window.setInterval(() => void checkUi(), INTERVAL)
    void checkUi() // z. B. wenn die Anmeldeseite seit dem Update offen stand
    return () => {
      document.removeEventListener('visibilitychange', onShow)
      window.removeEventListener('focus', onShow)
      window.clearInterval(timer)
    }
  }, [])
}
