// Vollbild-Flächen auf dem Hintergrundbild: Start, Anmeldung, Fehler.
import type { ReactNode } from 'react'
import { usePrefs } from '../lib/prefs'
import { Icon } from './icons'
import { cx } from './ui'

export function Wallpaper({ children, className, fixed }: { children?: ReactNode; className?: string; fixed?: boolean }) {
  const { wallpaper } = usePrefs()
  return <div className={cx('wallpaper', `wp-${wallpaper}`, fixed ? 'fixed inset-0' : 'relative min-h-dvh', className)}>{children}</div>
}

export function Logo({ className = 'size-8' }: { className?: string }) {
  return <img src="/favicon.svg" alt="" className={className} />
}

// Startbildschirm, solange die Verbindung zum Gerät aufgebaut wird.
export function BootScreen() {
  const { t } = usePrefs()
  return (
    <Wallpaper className="flex flex-col items-center justify-center gap-5 p-6">
      <div className="relative grid size-28 place-items-center">
        <div className="absolute inset-2 animate-glow rounded-full bg-ora-purple/30 blur-2xl" aria-hidden="true" />
        <Logo className="relative size-20 drop-shadow-[0_0_18px_rgb(255_0_110/0.45)]" />
      </div>
      <p className="ora-logo text-4xl">oraOS</p>
      <p className="ora-kicker -mt-3">{t('NAS-Betriebssystem', 'NAS operating system')}</p>
      <div className="h-1 w-52 overflow-hidden rounded-full bg-stone-900/10 dark:bg-white/[0.06]" role="status">
        <div className="ora-fill-3 h-full w-2/5 animate-boot rounded-full shadow-[0_0_12px_rgb(255_0_110/0.7)]" />
        <span className="sr-only">{t('Wird gestartet …', 'Starting …')}</span>
      </div>
    </Wallpaper>
  )
}

// Hinweis-Fläche, z. B. wenn das Gerät nicht erreichbar ist.
export function MessageScreen({ title, children, actions }: { title: string; children?: ReactNode; actions?: ReactNode }) {
  return (
    <Wallpaper className="flex items-center justify-center p-4">
      <main className="glass-strong w-full max-w-md animate-window-in overflow-hidden rounded-xl p-8 text-center">
        <div className="mx-auto mb-5 grid size-16 place-items-center rounded-lg bg-amber-400/15 text-amber-700 ring-1 ring-amber-400/40 shadow-[0_0_24px_-6px_rgb(255_214_10/0.6)] dark:text-amber-300">
          <Icon name="wifiOff" className="size-8" />
        </div>
        <h1 className="text-xl font-bold tracking-tight">{title}</h1>
        {children && <div className="mt-2 text-stone-600 dark:text-stone-300">{children}</div>}
        {actions && <div className="mt-6 flex justify-center gap-2">{actions}</div>}
      </main>
    </Wallpaper>
  )
}
