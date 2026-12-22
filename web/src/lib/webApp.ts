import { useSyncExternalStore } from 'react'

type InstallPrompt = Event & {
  prompt: () => Promise<unknown>
}

const standalone = window.matchMedia('(display-mode: standalone)')
let installed = (navigator as Navigator & { standalone?: boolean }).standalone === true
let pending: InstallPrompt | null = null
const listeners = new Set<() => void>()

function notify() {
  for (const listener of listeners) listener()
}

// Das Ereignis kommt oft vor dem Öffnen von „Mein Konto“. Ein Angebot
// kann nur einmal und direkt nach einer Benutzeraktion aufgerufen werden.
export function initWebApp() {
  standalone.addEventListener('change', notify)
  window.addEventListener('beforeinstallprompt', (event) => {
    event.preventDefault()
    pending = event as InstallPrompt
    installed = false
    notify()
  })
  window.addEventListener('appinstalled', () => {
    pending = null
    installed = true
    notify()
  })
  if (import.meta.env.PROD && window.isSecureContext && 'serviceWorker' in navigator) {
    // Ohne vertrauenswürdiges Zertifikat funktioniert die Oberfläche auch ohne Worker.
    void navigator.serviceWorker.register('/sw.js').catch(() => undefined)
  }
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export function useWebApp() {
  return useSyncExternalStore(subscribe, () =>
    installed || standalone.matches ? 'installed' : pending ? 'ready' : 'manual',
  )
}

export async function installWebApp() {
  if (!pending) return
  const offer = pending
  pending = null
  notify()
  await offer.prompt()
}
