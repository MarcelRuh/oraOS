// Eigene Kachelbilder (Apps und Links) für die Startseite und das Dock.
// Ein Store auf Modulebene, damit Startseite und Dock dieselben Bilder sehen.
// Schlüssel wie auf der Startseite: "app:<id>" oder "link:<id>".
import { useSyncExternalStore } from 'react'
import { api, ApiError, sessionEnd, type S } from '../api/client'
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

// saveHomeLinks ersetzt die Links und speichert dabei auf Wunsch das Bild eines Links mit.
// Meldet der Server Bilder zurück, sind es alle: Mit einem Link verschwindet auch sein Bild.
export async function saveHomeLinks(body: S['HomeLinksRequest']): Promise<S['HomeLinksSaved']> {
  const signal = sessionEnd()
  const r = await api.put<S['HomeLinksSaved']>('/home/links', body)
  if (!signal.aborted && r.icons) set(r.icons)
  return r
}

const MAX_BYTES = 38_000

type T = (de: string, en: string) => string

function readAsDataUrl(file: File, t: T): Promise<string> {
  return new Promise((resolve, reject) => {
    const fr = new FileReader()
    fr.onload = () => resolve(String(fr.result))
    fr.onerror = () => reject(new ApiError(0, 'image', t('Die Datei konnte nicht gelesen werden.', 'The file could not be read.')))
    fr.readAsDataURL(file)
  })
}

function loadImage(src: string, t: T): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image()
    img.onload = () => resolve(img)
    img.onerror = () => reject(new ApiError(0, 'image', t('Das ist kein Bild, das der Browser lesen kann.', 'This is not an image the browser can read.')))
    img.src = src
  })
}

function render(img: HTMLImageElement, size: number, type: string, quality: number, t: T): string {
  const c = document.createElement('canvas')
  c.width = size
  c.height = size
  const ctx = c.getContext('2d')
  if (!ctx) throw new ApiError(0, 'image', t('Das Bild konnte nicht verkleinert werden.', 'The image could not be resized.'))
  const w = img.naturalWidth || size
  const h = img.naturalHeight || size
  const scale = Math.min(size / w, size / h)
  const dw = w * scale
  const dh = h * scale
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(img, (size - dw) / 2, (size - dh) / 2, dw, dh)
  return c.toDataURL(type, quality)
}

// Bei Base64 zählen die Füllzeichen nicht zur dekodierten Größe.
function bytesOf(dataUrl: string) {
  const padding = dataUrl.endsWith('==') ? 2 : dataUrl.endsWith('=') ? 1 : 0
  return Math.floor(((dataUrl.length - dataUrl.indexOf(',') - 1) * 3) / 4) - padding
}

// prepareIcon verkleinert ein gewähltes Bild auf eine quadratische Kachel
// (transparenter Rand, kein Zuschnitt) und liefert eine data:-Adresse.
export async function prepareIcon(file: File, t: T): Promise<string> {
  if (!file.type.startsWith('image/')) throw new ApiError(0, 'image', t('Bitte eine Bilddatei wählen (PNG, JPEG, WebP, SVG …).', 'Please choose an image file (PNG, JPEG, WebP, SVG …).'))
  if (file.size > 20 << 20) throw new ApiError(0, 'image', t('Die Datei ist zu groß (höchstens 20 MB).', 'The file is too large (20 MB at most).'))
  return shrink(await loadImage(await readAsDataUrl(file, t), t), t)
}

const MAX_URL = 2048
const MAX_FETCHED = 5 << 20

function checkUrl(input: string, t: T): string {
  const u = URL.canParse(input) ? new URL(input) : null
  if (u?.protocol !== 'https:') throw new ApiError(0, 'image', t('Bitte eine vollständige Adresse eingeben, die mit https:// beginnt.', 'Please enter a full address starting with https://.'))
  if (u.username || u.password) throw new ApiError(0, 'image', t('Die Adresse darf keine Zugangsdaten enthalten.', 'The address must not contain credentials.'))
  if (u.port) throw new ApiError(0, 'image', t('Die Adresse darf keinen eigenen Port angeben.', 'The address must not specify a custom port.'))
  u.hash = ''
  if (u.href.length > MAX_URL) throw new ApiError(0, 'image', t(`Die Adresse ist zu lang (höchstens ${MAX_URL} Zeichen).`, `The address is too long (${MAX_URL} characters at most).`))
  return u.href
}

// fetchIcon lässt den Server ein Bild aus dem Internet holen und bereitet es wie eine
// lokale Datei auf. Der Browser ruft die Adresse nie selbst ab: Er zeichnet nur
// eingebettete Rasterbilder aus der Antwort, nie eine Adresse und nie SVG.
export async function fetchIcon(input: string, t: T, signal: AbortSignal): Promise<string> {
  const request: S['HomeIconFetchRequest'] = { url: checkUrl(input, t) }
  let r: Response
  try {
    r = await api.raw('POST', '/home/icons/fetch', request, true, signal)
  } catch (e) {
    if (e instanceof ApiError && e.code === 'bad_request') {
      throw new ApiError(e.status, e.code, t(
        'Bild konnte nicht geladen werden. Prüfe, ob die öffentliche HTTPS-Adresse direkt zu einer Bilddatei führt.',
        'Could not load the image. Check that the public HTTPS address points directly to an image file.',
      ))
    }
    throw e
  }
  const body = (await r.json().catch(() => null)) as S['HomeIconPreview'] | null
  signal.throwIfAborted()
  const image = body?.image
  if (
    typeof image !== 'string' ||
    !/^data:image\/(png|jpeg|gif|webp);base64,./.test(image) ||
    bytesOf(image) > MAX_FETCHED ||
    /[^A-Za-z0-9+/=]/.test(image.slice(image.indexOf(',') + 1))
  ) throw new ApiError(0, 'image', t('Der Server hat kein gültiges Bild geliefert.', 'The server did not return a valid image.'))
  const img = await loadImage(image, t)
  signal.throwIfAborted()
  // Auch eine kleine komprimierte Datei kann beim Zeichnen sehr viel Speicher brauchen.
  if (img.naturalWidth * img.naturalHeight > 4096 * 4096) {
    throw new ApiError(0, 'image', t('Das Bild hat zu viele Pixel. Bitte eine kleinere Version wählen.', 'The image dimensions are too large. Please choose a smaller version.'))
  }
  return shrink(img, t)
}

function shrink(img: HTMLImageElement, t: T): string {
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
  throw new ApiError(0, 'image', t('Das Bild lässt sich nicht klein genug speichern.', 'The image cannot be saved small enough.'))
}
