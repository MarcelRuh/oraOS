// Live-Ereignisse über /api/v1/ws (Jobs, Statistiken, App-Status ...).
// Eine Verbindung für die ganze Oberfläche, mit automatischem Neuaufbau.
import { useEffect, useRef } from 'react'

export type EventMsg = { type: string; data?: unknown }
type Handler = (m: EventMsg) => void

const handlers = new Set<Handler>()
let ws: WebSocket | null = null
let wanted = false
let retry = 0
let timer: number | undefined

function connect() {
  if (!wanted || ws) return
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
  const sock = new WebSocket(`${proto}//${location.host}/api/v1/ws`)
  ws = sock
  // Späte Meldungen einer ersetzten Verbindung gelten nicht mehr.
  sock.onopen = () => {
    if (ws !== sock) return
    const reconnected = retry > 0
    retry = 0
    dispatch({ type: 'ws.open' })
    // Einmalig nach einem Ausfall nachladen, nicht schon beim ersten Öffnen.
    if (reconnected) dispatch({ type: 'ws.reconnected' })
  }
  sock.onmessage = (ev) => {
    if (ws !== sock) return
    try {
      dispatch(JSON.parse(String(ev.data)) as EventMsg)
    } catch {
      // ungültige Nachricht ignorieren
    }
  }
  sock.onclose = () => {
    if (ws !== sock) return
    ws = null
    dispatch({ type: 'ws.closed' })
    retry = Math.min(retry + 1, 6)
    timer = window.setTimeout(connect, 500 * 2 ** retry)
  }
}

function dispatch(m: EventMsg) {
  // Ein einzelner Empfänger darf weder andere Anzeigen noch den Neuaufbau blockieren.
  for (const h of handlers) {
    try {
      h(m)
    } catch (error) {
      console.error('Fehler beim Verarbeiten eines Live-Ereignisses', error)
    }
  }
}

export function startEvents() {
  wanted = true
  connect()
}

export function stopEvents() {
  wanted = false
  retry = 0
  window.clearTimeout(timer)
  const sock = ws
  ws = null
  sock?.close()
}

// onEvent meldet fn außerhalb von React für die angegebenen Typen an
// (z. B. für Stores auf Modulebene) und liefert die Abmeldung zurück.
export function onEvent(types: string[], fn: Handler): () => void {
  const set = new Set(types)
  const h: Handler = (m) => {
    if (set.has(m.type)) fn(m)
  }
  handlers.add(h)
  return () => {
    handlers.delete(h)
  }
}

// useEvents ruft fn für jede Nachricht der angegebenen Typen auf.
export function useEvents(types: string[], fn: (m: EventMsg) => void) {
  const ref = useRef(fn)
  useEffect(() => {
    ref.current = fn
  })
  const key = types.join(',')
  useEffect(() => {
    const set = new Set(key.split(','))
    const h: Handler = (m) => {
      if (set.has(m.type)) ref.current(m)
    }
    handlers.add(h)
    return () => {
      handlers.delete(h)
    }
  }, [key])
}
