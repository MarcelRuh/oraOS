// Eigene Kachelbilder (Apps und Links) für die Startseite und das Dock.
// Ein Store auf Modulebene, damit Startseite und Dock dieselben Bilder sehen.
// Schlüssel wie auf der Startseite: "app:<id>" oder "link:<id>".
import { useSyncExternalStore } from 'react'
import { api, sessionEnd, type S } from '../api/client'
import { onEvent } from './events'

type Icons = Record<string, string>

const empty: Icons = {}
let icons = empty
let owner: AbortSignal | undefined
let revision = 0
const listeners = new Set<() => void>()
let off: (() => void) | null = null

function set(next: Icons) {
  owner = sessionEnd()
  icons = next
  revision++
  for (const fn of listeners) fn()
}

function load() {
  const signal = sessionEnd()
  const request = ++revision
  api
    .get<S['HomeIcons']>('/home/icons', signal)
    .then((r) => {
      if (!signal.aborted && request === revision) set(r.icons ?? empty)
    })
    .catch(() => {
      // ohne eigene Bilder weiter – die Standardbilder bleiben sichtbar
    })
}

function subscribe(fn: () => void) {
  listeners.add(fn)
  if (listeners.size === 1) {
    load()
    off = onEvent(['ws.reconnected'], load)
  }
  return () => {
    listeners.delete(fn)
    if (listeners.size === 0) {
      off?.()
      off = null
      icons = empty
      owner = undefined
      revision++
    }
  }
}

const snapshot = () => owner?.aborted ? empty : icons

// useHomeIcons liefert alle eigenen Bilder (Schlüssel → data:-Adresse).
export function useHomeIcons(): Icons {
  return useSyncExternalStore(subscribe, snapshot)
}

// setHomeIcon speichert ein Bild (data:-Adresse) oder entfernt es (null).
export async function setHomeIcon(key: string, image: string | null): Promise<void> {
  const signal = sessionEnd()
  const r = await api.put<S['HomeIcons']>('/home/icons', { key, image: image ?? '' })
  if (!signal.aborted) set(r.icons ?? empty)
}

const MAX_BYTES = 38_000

type T = (de: string, en: string) => string

function readAsDataUrl(file: File, t: T): Promise<string> {
  return new Promise((resolve, reject) => {
    const fr = new FileReader()
    fr.onload = () => resolve(String(fr.result))
    fr.onerror = () => reject(new Error(t('Die Datei konnte nicht gelesen werden.', 'The file could not be read.')))
    fr.readAsDataURL(file)
  })
}

function loadImage(src: string, t: T): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image()
    img.onload = () => resolve(img)
    img.onerror = () => reject(new Error(t('Das ist kein Bild, das der Browser lesen kann.', 'This is not an image the browser can read.')))
    img.src = src
  })
}

function render(img: HTMLImageElement, size: number, type: string, quality: number, t: T): string {
  const c = document.createElement('canvas')
  c.width = size
  c.height = size
  const ctx = c.getContext('2d')
  if (!ctx) throw new Error(t('Das Bild konnte nicht verkleinert werden.', 'The image could not be resized.'))
  const w = img.naturalWidth || size
  const h = img.naturalHeight || size
  const scale = Math.min(size / w, size / h)
  const dw = w * scale
  const dh = h * scale
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(img, (size - dw) / 2, (size - dh) / 2, dw, dh)
  return c.toDataURL(type, quality)
}

// Ungefähre Größe nach dem Dekodieren.
const bytesOf = (dataUrl: string) => Math.floor(((dataUrl.length - dataUrl.indexOf(',') - 1) * 3) / 4)

// prepareIcon verkleinert ein gewähltes Bild auf eine quadratische Kachel
// (transparenter Rand, kein Zuschnitt) und liefert eine data:-Adresse.
export async function prepareIcon(file: File, t: T): Promise<string> {
  if (!file.type.startsWith('image/')) throw new Error(t('Bitte eine Bilddatei wählen (PNG, JPEG, WebP, SVG …).', 'Please choose an image file (PNG, JPEG, WebP, SVG …).'))
  if (file.size > 20 << 20) throw new Error(t('Die Datei ist zu groß (höchstens 20 MB).', 'The file is too large (20 MB at most).'))
  const img = await loadImage(await readAsDataUrl(file, t), t)
  const tries: [number, string, number][] = [
    [128, 'image/webp', 0.9],
    [128, 'image/png', 1],
    [128, 'image/webp', 0.7],
    [96, 'image/webp', 0.7],
    [96, 'image/jpeg', 0.8],
  ]
  for (const [size, type, q] of tries) {
    const out = render(img, size, type, q, t)
    // Manche Browser können kein WebP schreiben und liefern dann PNG.
    if (!/^data:image\/(png|jpeg|webp);base64,/.test(out)) continue
    if (bytesOf(out) <= MAX_BYTES) return out
  }
  throw new Error(t('Das Bild lässt sich nicht klein genug speichern.', 'The image cannot be saved small enough.'))
}
