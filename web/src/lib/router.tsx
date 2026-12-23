// Minimaler Router über die History-API (orad liefert für unbekannte Pfade
// index.html aus).
import { createContext, useContext, useEffect, useState, type AnchorHTMLAttributes, type MouseEvent } from 'react'

const EVENT = 'oraos:navigate'

export function navigate(to: string, replace = false) {
  if (to === location.pathname + location.search) return
  if (replace) history.replaceState(null, '', to)
  else history.pushState(null, '', to)
  window.dispatchEvent(new Event(EVENT))
  window.scrollTo(0, 0)
}

export function usePath(): string {
  const [path, setPath] = useState(location.pathname)
  useEffect(() => {
    const on = () => setPath(location.pathname)
    window.addEventListener('popstate', on)
    window.addEventListener(EVENT, on)
    return () => {
      window.removeEventListener('popstate', on)
      window.removeEventListener(EVENT, on)
    }
  }, [])
  return path
}

// useHref liefert Pfad samt Suchteil (/files?path=…) und folgt jeder Navigation.
export function useHref(): string {
  const [href, setHref] = useState(location.pathname + location.search)
  useEffect(() => {
    const on = () => setHref(location.pathname + location.search)
    window.addEventListener('popstate', on)
    window.addEventListener(EVENT, on)
    return () => {
      window.removeEventListener('popstate', on)
      window.removeEventListener(EVENT, on)
    }
  }, [])
  return href
}

const readQuery = (name: string) => new URLSearchParams(location.search).get(name) ?? ''

// useQuery liefert einen Wert aus der Adresszeile (?name=…) und folgt
// navigate() sowie Vor/Zurück im Browser – aber nur, solange die Seite vorne
// ist: Ein Fenster im Hintergrund behält seinen Stand.
export function useQuery(name: string): string {
  const [scope] = useState(() => location.pathname)
  const [value, setValue] = useState(() => readQuery(name))
  useEffect(() => {
    const on = () => {
      if (location.pathname === scope) setValue(readQuery(name))
    }
    window.addEventListener('popstate', on)
    window.addEventListener(EVENT, on)
    return () => {
      window.removeEventListener('popstate', on)
      window.removeEventListener(EVENT, on)
    }
  }, [name, scope])
  return value
}

// Ein geteiltes Fenster kann seine internen Links unabhängig öffnen.
export const LocalNavigation = createContext<((to: string) => void) | null>(null)

type LinkProps = AnchorHTMLAttributes<HTMLAnchorElement> & { to: string }

export function Link({ to, onClick, ...rest }: LinkProps) {
  const local = useContext(LocalNavigation)
  const handle = (e: MouseEvent<HTMLAnchorElement>) => {
    onClick?.(e)
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    e.preventDefault()
    if (local) local(to)
    else navigate(to)
  }
  return <a href={to} onClick={handle} {...rest} />
}
