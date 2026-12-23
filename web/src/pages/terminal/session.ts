// Eine Terminal-Sitzung: xterm auf dem Bildschirm, WebSocket zum Gerät. Wird
// erst beim Verbinden geladen. Tastatur und Ausgabe laufen als rohe Bytes; Text
// schickt der Browser für die Größe und den Empfang der Ausgabe. Nichts davon wird gespeichert.
import { Terminal, type ITheme } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { adoptStyles } from './styles'

export type Session = { focus: () => void; input: (text: string) => void; close: () => void }
export type SessionOptions = {
  path?: string // Adresse der Sitzung, sonst das Terminal des Geräts
  screenReader: boolean
  label: string // Name des Eingabefelds für Screenreader
  tooMuch: string // Ansage, wenn die Ausgabe zu schnell läuft
  describedBy: string
  onOpen: () => void
  onEnd: (opened: boolean) => void // nicht nach close()
  onLeave: () => void // Strg+Umschalt+Leertaste
}

const CHUNK = 16 * 1024 // so groß ist eine Nachricht höchstens, etwa beim Einfügen
const clamp = (n: number, min: number, max: number) => Math.max(min, Math.min(max, n))

const theme: ITheme = {
  background: '#0a0a0f',
  foreground: '#efeff6',
  cursor: '#ff3d8f',
  cursorAccent: '#0a0a0f',
  selectionBackground: '#8338ec99',
  selectionInactiveBackground: '#8338ec55',
  scrollbarSliderBackground: '#a0a0b84d',
  scrollbarSliderHoverBackground: '#a0a0b880',
  scrollbarSliderActiveBackground: '#a0a0b8b3',
  black: '#2a2a3a',
  red: '#ff6a3d',
  green: '#06d6a0',
  yellow: '#ffd60a',
  blue: '#6ea8ff',
  magenta: '#ff3d8f',
  cyan: '#00b4d8',
  white: '#d9d9e6',
  brightBlack: '#8585a0',
  brightRed: '#ff8f6b',
  brightGreen: '#4fe8bf',
  brightYellow: '#ffe45c',
  brightBlue: '#9cc4ff',
  brightMagenta: '#ff7ab2',
  brightCyan: '#5cd3ec',
  brightWhite: '#ffffff',
}

export function openSession(host: HTMLElement, o: SessionOptions): Session {
  Terminal.strings.promptLabel = o.label
  Terminal.strings.tooMuchOutput = o.tooMuch
  const term = new Terminal({
    theme,
    fontFamily: '"JetBrains Mono Variable", ui-monospace, monospace',
    fontSize: 14,
    lineHeight: 1.2,
    scrollback: 5000,
    minimumContrastRatio: 4.5,
    cursorBlink: !matchMedia('(prefers-reduced-motion: reduce)').matches,
    screenReaderMode: o.screenReader,
  })
  const fit = new FitAddon()
  term.loadAddon(fit)
  term.parser.registerOscHandler(8, () => true) // Links aus der Ausgabe bleiben einfacher Text
  term.attachCustomKeyEventHandler((e) => {
    if (e.code !== 'Space' || !e.ctrlKey || !e.shiftKey) return true
    e.preventDefault()
    if (e.type === 'keydown') o.onLeave()
    return false
  })
  const dropStyles = adoptStyles(() => term.open(host))
  term.textarea?.setAttribute('aria-describedby', o.describedBy)

  const url = new URL(o.path ?? '/api/v1/terminal', location.href)
  url.protocol = 'wss:' // nie unverschlüsselt
  const ws = new WebSocket(url)
  ws.binaryType = 'arraybuffer'
  let opened = false
  let closed = false
  let sent = ''

  // Größe an das Fenster anpassen und dem Gerät melden, wenn sie sich ändert.
  // Minimiert ist das Feld 0 × 0 groß – dann bleibt die letzte Größe.
  const resize = () => {
    if (host.clientWidth > 0 && host.clientHeight > 0) {
      const d = fit.proposeDimensions()
      if (d && Number.isFinite(d.cols) && Number.isFinite(d.rows)) term.resize(clamp(d.cols, 2, 500), clamp(d.rows, 2, 200))
    }
    const size = JSON.stringify({ cols: term.cols, rows: term.rows })
    if (ws.readyState !== WebSocket.OPEN || size === sent) return
    sent = size
    ws.send(size)
  }
  let timer = 0
  const observer = new ResizeObserver(() => {
    clearTimeout(timer)
    timer = window.setTimeout(resize, 100)
  })
  observer.observe(host)

  const send = (bytes: Uint8Array<ArrayBuffer>) => {
    if (ws.readyState !== WebSocket.OPEN) return
    for (let i = 0; i < bytes.length; i += CHUNK) ws.send(bytes.subarray(i, i + CHUNK))
  }
  const encoder = new TextEncoder()
  term.onData((s) => send(encoder.encode(s)))
  term.onBinary((s) => send(Uint8Array.from(s, (c) => c.charCodeAt(0) & 255)))

  const close = () => {
    if (closed) return
    closed = true
    clearTimeout(timer)
    observer.disconnect()
    ws.close()
    term.dispose()
    dropStyles()
    host.replaceChildren()
  }

  ws.onopen = () => {
    if (closed) return
    opened = true
    resize()
    o.onOpen()
  }
  ws.onmessage = (e: MessageEvent<unknown>) => {
    if (closed || !(e.data instanceof ArrayBuffer)) return
    // Erst bestätigen, wenn xterm die Ausgabe tatsächlich verarbeitet hat.
    term.write(new Uint8Array(e.data), () => {
      if (!closed && ws.readyState === WebSocket.OPEN) ws.send('ack')
    })
  }
  ws.onclose = () => {
    if (closed) return
    close()
    o.onEnd(opened)
  }

  return { focus: () => term.focus(), input: (text) => term.input(text), close }
}
