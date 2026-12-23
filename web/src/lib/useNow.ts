// Aktuelle Uhrzeit, die sich pünktlich zur vollen Minute (bzw. stepMs) erneuert.
// Im versteckten Tab steht sie still.
import { useEffect, useState } from 'react'

export function useNow(stepMs = 60_000): Date {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    let timer = 0
    const schedule = () => {
      timer = window.setTimeout(tick, stepMs - (Date.now() % stepMs) + 30)
    }
    const tick = () => {
      setNow(new Date())
      schedule()
    }
    // beim Zurückkehren und nach dem Ruhezustand sofort nachziehen
    const onVisibility = () => {
      window.clearTimeout(timer)
      if (document.visibilityState === 'visible') tick()
    }
    if (document.visibilityState === 'visible') schedule()
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [stepMs])
  return now
}

export function locale(lang: string): string {
  return lang === 'en' ? 'en-GB' : 'de-DE'
}

export function clock(d: Date, lang: string): string {
  return new Intl.DateTimeFormat(locale(lang), { hour: '2-digit', minute: '2-digit' }).format(d)
}

export function longDate(d: Date, lang: string): string {
  return new Intl.DateTimeFormat(locale(lang), { weekday: 'long', day: 'numeric', month: 'long' }).format(d)
}

export function shortDate(d: Date, lang: string): string {
  return new Intl.DateTimeFormat(locale(lang), { weekday: 'short', day: 'numeric', month: 'short' }).format(d)
}
