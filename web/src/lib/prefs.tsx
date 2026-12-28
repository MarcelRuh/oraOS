// Sprache, Farbschema und Hintergrund – lokal im Browser gespeichert, keine Telemetrie.
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'

export type Lang = 'de' | 'en'
export type Theme = 'light' | 'dark' | 'system'
export const wallpapers = ['nebula', 'synth', 'abyss', 'void'] as const
export type Wallpaper = (typeof wallpapers)[number]

function read<T extends string>(key: string, allowed: readonly T[], fallback: T): T {
  try {
    const v = localStorage.getItem(key)
    if (v && (allowed as readonly string[]).includes(v)) return v as T
  } catch {
    // privater Modus o. ä.
  }
  return fallback
}

function write(key: string, value: string) {
  try {
    localStorage.setItem(key, value)
  } catch {
    // ignorieren
  }
}

type Prefs = {
  lang: Lang
  setLang: (l: Lang) => void
  theme: Theme
  setTheme: (t: Theme) => void
  wallpaper: Wallpaper
  setWallpaper: (w: Wallpaper) => void
  t: (de: string, en: string) => string
}

const Ctx = createContext<Prefs | null>(null)

export function PrefsProvider({ children }: { children: ReactNode }) {
  const [lang, setLangState] = useState<Lang>(() => read('oraos.lang', ['de', 'en'] as const, 'de'))
  const [theme, setThemeState] = useState<Theme>(() => read('oraos.theme', ['light', 'dark', 'system'] as const, 'dark'))
  const [wallpaper, setWallpaperState] = useState<Wallpaper>(() => read('oraos.wallpaper', wallpapers, 'nebula'))

  useEffect(() => {
    document.documentElement.lang = lang
  }, [lang])

  useEffect(() => {
    const mq = window.matchMedia('(prefers-color-scheme: dark)')
    const apply = () => {
      const dark = theme === 'dark' || (theme === 'system' && mq.matches)
      document.documentElement.classList.toggle('dark', dark)
      // Die Leiste des Browsers folgt der gewählten Darstellung, nicht der des Geräts.
      for (const m of document.querySelectorAll('meta[name="theme-color"]')) m.setAttribute('content', dark ? '#090e1b' : '#edf2fb')
    }
    apply()
    mq.addEventListener('change', apply)
    return () => mq.removeEventListener('change', apply)
  }, [theme])

  const setLang = useCallback((l: Lang) => {
    write('oraos.lang', l)
    setLangState(l)
  }, [])
  const setTheme = useCallback((t: Theme) => {
    write('oraos.theme', t)
    setThemeState(t)
  }, [])
  const setWallpaper = useCallback((w: Wallpaper) => {
    write('oraos.wallpaper', w)
    setWallpaperState(w)
  }, [])
  const t = useCallback((de: string, en: string) => (lang === 'en' ? en : de), [lang])

  const value = useMemo(
    () => ({ lang, setLang, theme, setTheme, wallpaper, setWallpaper, t }),
    [lang, setLang, theme, setTheme, wallpaper, setWallpaper, t],
  )
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>
}

export function usePrefs(): Prefs {
  const v = useContext(Ctx)
  if (!v) throw new Error('PrefsProvider fehlt')
  return v
}

export function useT() {
  return usePrefs().t
}
