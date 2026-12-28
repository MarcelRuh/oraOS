// Bausteine der Installer-Oberfläche: Rahmen, Fenster, Schrittanzeige, Fernzugriff.
import type { ReactNode } from 'react'
import { usePrefs } from '../lib/prefs'
import { Badge, cx } from '../components/ui'
import { Icon, type IconName } from '../components/icons'
import { AppTile, type TileColor } from '../components/AppIcon'
import { Logo, Wallpaper } from '../components/Screen'
import type { Access } from './api'

// Vollbild-Rahmen: Hintergrundbild, Kopfzeile mit Logo und Sprachwahl.
export function Frame({ children, version, actions }: { children: ReactNode; version?: string; actions?: ReactNode }) {
  const { t, lang, setLang } = usePrefs()
  return (
    <Wallpaper className="flex flex-col pt-[env(safe-area-inset-top)] pr-[env(safe-area-inset-right)] pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)]">
      <header className="flex items-center justify-between gap-3 p-4 sm:px-6">
        <div className="flex min-w-0 items-center gap-2.5">
          <Logo className="size-9 drop-shadow-[0_0_10px_rgb(255_0_110/0.5)]" />
          <span className="ora-logo text-xl">oraOS</span>
          <span className="ora-kicker mt-0.5 hidden sm:inline">{t('Installation', 'Setup')}</span>
          {version && (
            <span className="hidden shrink-0 sm:inline-flex">
              <Badge>v{version}</Badge>
            </span>
          )}
        </div>
        <div className="flex items-center gap-2">
          {actions}
          <button
            type="button"
            onClick={() => setLang(lang === 'de' ? 'en' : 'de')}
            className="glass ora-press inline-flex min-h-10 shrink-0 items-center gap-1.5 rounded-md px-4 text-sm pointer-coarse:min-h-11 font-semibold"
            aria-label={t('Sprache wechseln – English', 'Change language – Deutsch')}
          >
            <Icon name="globe" className="size-4" />
            {lang === 'de' ? 'English' : 'Deutsch'}
          </button>
        </div>
      </header>
      <main className="flex flex-1 flex-col items-center justify-center px-4 pb-10">{children}</main>
    </Wallpaper>
  )
}

// Glas-Fenster mit Kachel, Titel, Inhalt und Fußzeile für die Knöpfe.
export function Window({
  icon,
  tile = 'brand',
  kicker,
  title,
  subtitle,
  children,
  footer,
  wide,
}: {
  icon: IconName
  tile?: TileColor
  kicker: string
  title: string
  subtitle?: ReactNode
  children: ReactNode
  footer?: ReactNode
  wide?: boolean
}) {
  return (
    <section className={cx('glass-strong relative w-full animate-window-in overflow-hidden rounded-xl', wide ? 'max-w-4xl' : 'max-w-2xl')}>
      <div className="ora-fill-3 absolute inset-x-0 top-0 h-0.5" />
      <div className="p-6 sm:p-8">
        <div className="mb-6 flex items-center gap-4">
          <AppTile app={{ icon, tile }} />
          <div className="min-w-0">
            <p className="mb-0.5 text-sm font-medium text-stone-600 dark:text-stone-400">{kicker}</p>
            <h1 className="ora-title text-2xl font-bold">{title}</h1>
            {subtitle && <p className="text-stone-600 dark:text-stone-400">{subtitle}</p>}
          </div>
        </div>
        {children}
      </div>
      {footer && (
        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-stone-900/10 bg-stone-900/[0.02] px-6 py-4 sm:px-8 dark:border-white/[0.06] dark:bg-white/[0.02]">
          {footer}
        </div>
      )}
    </section>
  )
}

// Schrittanzeige des Assistenten.
export function Stepper({ steps, current }: { steps: string[]; current: number }) {
  return (
    <ol className="mb-7 grid grid-cols-4 gap-2">
      {steps.map((s, i) => (
        <li key={s} className="flex min-w-0 flex-col gap-1.5" aria-current={i === current ? 'step' : undefined}>
          <span
            className={cx(
              'h-1 rounded-full transition-colors',
              i < current ? 'ora-fill' : i === current ? 'ora-fill-3 shadow-[0_0_10px_rgb(255_0_110/0.6)]' : 'bg-stone-900/10 dark:bg-white/[0.08]',
            )}
          />
          <span className={cx('truncate text-xs font-semibold', i === current ? 'text-stone-900 dark:text-white' : 'text-stone-500 dark:text-stone-400')}>
            {i + 1}. {s}
          </span>
        </li>
      ))}
    </ol>
  )
}

// Fernzugriff: nur der Kiosk-Browser am Gerät bekommt Adressen und Code.
export function RemoteAccess({ access }: { access: Access }) {
  const { t } = usePrefs()
  return (
    <div className="rounded-lg bg-stone-900/[0.03] p-4 ring-1 ring-stone-900/10 dark:bg-white/[0.03] dark:ring-ora-purple/25">
      <div className="flex items-center gap-2 text-sm font-semibold">
        <Icon name="globe" className="size-4 text-ora-cyan" />
        {t('Lieber vom Laptop aus installieren?', 'Rather install from a laptop?')}
      </div>
      {access.urls.length > 0 ? (
        <>
          <p className="mt-1 text-sm text-stone-600 dark:text-stone-400">
            {t('Öffne im Browser eines anderen Geräts im selben Netz:', 'Open in a browser on another device in the same network:')}
          </p>
          <ul className="mt-2 space-y-0.5 font-mono text-sm">
            {access.urls.map((u) => (
              <li key={u} className="break-all text-sky-700 dark:text-ora-cyan">
                {u}
              </li>
            ))}
          </ul>
          <p className="ora-kicker mt-4">{t('Zugangscode', 'Access code')}</p>
          <p className="mt-1 text-brand-700 dark:text-brand-300 font-mono text-3xl font-bold tracking-[0.18em]">{access.code}</p>
          {access.fingerprint && (
            <p className="mt-3 text-xs text-stone-500 dark:text-stone-400">
              {t(
                'Der Browser warnt vor dem selbst signierten Zertifikat. Vergleiche den Fingerabdruck (SHA-256) und fahre dann fort:',
                'The browser warns about the self-signed certificate. Compare the fingerprint (SHA-256), then continue:',
              )}
              <span className="mt-1 block font-mono break-all text-stone-700 dark:text-stone-300">{access.fingerprint}</span>
            </p>
          )}
        </>
      ) : (
        <p className="mt-1 text-sm text-stone-600 dark:text-stone-400">
          {t(
            'Das Gerät hat noch keine Netzwerkadresse. Prüfe das Netzwerkkabel – die Installation hier am Bildschirm geht trotzdem.',
            'The device has no network address yet. Check the network cable – installing here on the screen still works.',
          )}
        </p>
      )}
    </div>
  )
}

// Ein Eintrag in einer Zusammenfassung.
export function SummaryRow({ icon, label, children }: { icon: IconName; label: string; children: ReactNode }) {
  return (
    <div className="flex items-start gap-3 py-2.5">
      <Icon name={icon} className="mt-0.5 size-5 shrink-0 text-ora-purple dark:text-fuchsia-300" />
      <div className="min-w-0 flex-1">
        <p className="text-xs font-medium text-stone-500 dark:text-stone-400">{label}</p>
        <div className="font-medium break-words">{children}</div>
      </div>
    </div>
  )
}
