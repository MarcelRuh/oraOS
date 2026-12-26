import { useLayoutEffect, useState } from 'react'
import { usePrefs, wallpapers, type Wallpaper } from '../lib/prefs'
import { Icon } from './icons'
import { cx } from './ui'

const palettes = {
  pink: ['#ff7ab3', '#ff3d8f', '#ff006e', '#e0005f', '#b8004e', '#8338ec'],
  blue: ['#93c5fd', '#60a5fa', '#3b82f6', '#2563eb', '#1d4ed8', '#4338ca'],
  green: ['#5eead4', '#2dd4bf', '#14b8a6', '#0f766e', '#115e59', '#036a85'],
  orange: ['#fdba74', '#fb923c', '#f97316', '#c2410c', '#9a3412', '#be123c'],
  purple: ['#d8b4fe', '#c084fc', '#a855f7', '#9333ea', '#7e22ce', '#4f46e5'],
}
type Accent = keyof typeof palettes
type Choice = Accent | `#${string}`
function accentColors(choice: Choice) {
  if (choice[0] !== '#') return palettes[choice as Accent]
  // Die Textfarben bleiben im hellen und dunklen Design lesbar.
  const blend = (withColor: string, percent: number) => `color-mix(in srgb, ${choice} ${percent}%, ${withColor})`
  return [blend('white', 40), blend('white', 55), choice, blend('black', 46), blend('black', 36), blend('#5330a2', 38)]
}
const variables = ['brand-300', 'brand-400', 'brand-500', 'brand-600', 'brand-700', 'ora-purple', 'ora-pink']
function read(key: string) {
  try {
    return localStorage.getItem(key) ?? ''
  } catch {
    return ''
  }
}

// Neu kodieren begrenzt die Größe und entfernt Metadaten wie GPS-Koordinaten.
async function picture(file: File) {
  if (file.size > 20 * 1024 * 1024 || !/^image\/(jpeg|png|webp)$/.test(file.type)) throw new Error()
  const image = await createImageBitmap(file)
  const canvas = document.createElement('canvas')
  try {
    const scale = Math.min(1, 1920 / Math.max(image.width, image.height))
    canvas.width = Math.max(1, Math.round(image.width * scale))
    canvas.height = Math.max(1, Math.round(image.height * scale))
    const context = canvas.getContext('2d')
    if (!context) throw new Error()
    context.drawImage(image, 0, 0, canvas.width, canvas.height)
    const result = canvas.toDataURL('image/jpeg', 0.79)
    if (result.length > 1600000 || !result.startsWith('data:image/jpeg;base64,')) throw new Error()
    return result
  } finally {
    image.close()
  }
}

export function Personalization({ account, names }: { account: number; names: Record<Wallpaper, [string, string]> }) {
  const { t, wallpaper, setWallpaper } = usePrefs()
  const key = 'ora.desktop.' + account
  const [accent, setAccent] = useState<Choice>(() => {
    const a = read(key + '.accent')
    return Object.hasOwn(palettes, a) || /^#[0-9a-f]{6}$/.test(a) ? (a as Choice) : 'pink'
  })
  const [photo, setPhoto] = useState(() => {
    const s = read(key + '.image')
    return /^data:image\/jpeg;base64,[a-zA-Z0-9+/]+=*$/.test(s) ? s : ''
  })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(false)
  const labels = {
    pink: 'oraOS',
    blue: t('Blau', 'Blue'),
    green: t('Türkis', 'Teal'),
    orange: 'Orange',
    purple: t('Violett', 'Purple'),
  }
  useLayoutEffect(() => {
    const root = document.documentElement
    const colors = accentColors(accent)
    if (accent !== 'pink') variables.forEach((v, i) => root.style.setProperty('--color-' + v, colors[i] ?? colors[2]))
    return () => {
      variables.forEach((v) => root.style.removeProperty('--color-' + v))
    }
  }, [accent])
  useLayoutEffect(() => {
    const desktop = document.querySelector<HTMLElement>('.wallpaper.ora-desktop')
    if (!desktop || !photo) return
    desktop.style.setProperty('--desktop-photo', 'url("' + photo + '")')
    desktop.classList.add('with-photo')
    return () => {
      desktop.style.removeProperty('--desktop-photo')
      desktop.classList.remove('with-photo')
    }
  }, [photo])
  function persist(field: string, value: string) {
    try {
      if (value) localStorage.setItem(key + field, value)
      else localStorage.removeItem(key + field)
      setError(false)
    } catch {
      setError(true)
    }
  }
  async function choose(file: File) {
    setBusy(true)
    try {
      const data = await picture(file)
      persist('.image', data)
      setPhoto(data)
    } catch {
      setError(true)
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="space-y-2">
      <p className="ora-kicker text-[0.65rem]">{t('Hintergrund', 'Wallpaper')}</p>
      <div role="group" aria-label={t('Hintergrund', 'Wallpaper')} className="grid grid-cols-4 gap-2.5">
        {wallpapers.map((w) => {
          const name = t(...names[w])
          return (
            <button
              key={w}
              type="button"
              disabled={busy}
              aria-pressed={!photo && wallpaper === w}
              aria-label={name}
              title={name}
              onClick={() => {
                persist('.image', '')
                setPhoto('')
                setWallpaper(w)
              }}
              className={cx(
                'swatch-' + w,
                'ora-press relative h-12 rounded-lg shadow-inner ring-offset-2 ring-offset-white dark:ring-offset-card',
                !photo && wallpaper === w
                  ? 'ring-2 ring-brand-500'
                  : 'ring-1 ring-stone-900/10 hover:ring-ora-purple/60 dark:ring-ora-purple/30',
              )}
            >
              {!photo && wallpaper === w && (
                <span aria-hidden="true" className="ora-picked absolute right-1.5 bottom-1.5 grid size-5 place-items-center rounded-full bg-white text-stone-950 shadow-sm">
                  <Icon name="check" className="size-3.5" />
                </span>
              )}
            </button>
          )
        })}
      </div>
      <label className="ora-press relative flex min-h-11 cursor-pointer items-center justify-center gap-2 rounded-lg bg-stone-900/5 text-sm font-medium hover:bg-stone-900/10 focus-within:outline-2 focus-within:outline-brand-500 dark:bg-white/5 dark:hover:bg-white/10">
        {photo ? <img alt="" className="size-8 rounded object-cover" src={photo} /> : <Icon name="image" className="size-4" />}
        {busy
          ? t('Bild wird geladen …', 'Loading image …')
          : photo
            ? t('Bild wechseln', 'Change photo')
            : t('Eigenes Bild wählen', 'Choose a photo')}
        <input
          type="file"
          className="absolute inset-0 w-full cursor-pointer opacity-0"
          disabled={busy}
          accept="image/png,image/jpeg,image/webp"
          onChange={(e) => {
            const f = e.target.files?.[0]
            e.target.value = ''
            if (f) void choose(f)
          }}
        />
      </label>
      <p className="text-xs text-pretty text-stone-600 dark:text-stone-300">
        {t('Nur in diesem Browser · JPG, PNG oder WebP bis 20\u00a0MB', 'Only in this browser · JPG, PNG or WebP up to 20\u00a0MB')}
      </p>
      <p className="ora-kicker pt-2 text-[0.65rem]">{t('Akzentfarbe', 'Accent colour')}</p>
      <div role="group" aria-label={t('Akzentfarbe', 'Accent colour')} className="grid grid-cols-6 justify-items-center">
        {(Object.keys(labels) as Accent[]).map((a) => (
          <button
            key={a}
            type="button"
            className="ora-press grid h-11 w-full max-w-11 place-items-center rounded-full hover:bg-stone-900/5 dark:hover:bg-white/10"
            aria-label={labels[a]}
            title={labels[a]}
            aria-pressed={a === accent}
            onClick={() => {
              persist('.accent', a)
              setAccent(a)
            }}
          >
            <span
              aria-hidden
              className="grid size-8 place-items-center rounded-full font-bold text-white"
              style={{ backgroundColor: palettes[a][3] }}
            >
              {a === accent && <Icon name="check" className="ora-picked size-5" />}
            </span>
          </button>
        ))}
        <label
          className="relative grid h-11 w-full max-w-11 place-items-center rounded-full focus-within:outline-2 focus-within:outline-brand-500"
          title={t('Eigene Farbe', 'Custom colour')}
        >
          <span aria-hidden="true" className="grid size-8 place-items-center rounded-full bg-conic from-pink-500 via-cyan-400 via-55% to-pink-500">
            <span className="grid size-6 place-items-center rounded-full bg-white text-stone-900 dark:bg-card dark:text-white">
              {accent.startsWith('#')
                ? <span className="ora-picked size-5 rounded-full" style={{ backgroundColor: accent }} />
                : <Icon name="plus" className="size-4" />}
            </span>
          </span>
          <input
            type="color"
            className="absolute inset-0 size-full cursor-pointer opacity-0"
            value={accent.startsWith('#') ? accent : palettes[accent as Accent][2]}
            onChange={(e) => {
              const color = e.target.value
              if (!/^#[0-9a-f]{6}$/.test(color)) return
              persist('.accent', color)
              setAccent(color as Choice)
            }}
          />
          <span className="sr-only">{t('Eigene Farbe', 'Custom colour')}</span>
        </label>
      </div>
      {error && (
        <p role="alert" className="text-sm">
          {t(
            'Speichern fehlgeschlagen. Prüfe Bildgröße und Browserspeicher.',
            'Could not save. Check the image size and browser storage.',
          )}
        </p>
      )}
    </div>
  )
}
