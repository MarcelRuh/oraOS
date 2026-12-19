// Die Desktop-Oberfläche von oraOS: obere Leiste, Dock, Fenster und Startmenü.
// Jeder Bereich (Speicher, Freigaben, …) öffnet sich als eigenes Fenster;
// geöffnete Fenster bleiben erhalten, bis man sie schließt.
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent, type ReactNode, type RefObject, type ToggleEvent } from 'react'
import type { S } from '../api/client'
import { appForPath, appsFor, type SystemApp } from '../lib/apps'
import { appIconUrl } from '../lib/appIcon'
import { useEvents } from '../lib/events'
import { usePrefs, wallpapers, type Theme, type Wallpaper as WallpaperName } from '../lib/prefs'
import { Link, navigate, useHref } from '../lib/router'
import { useSession } from '../lib/session'
import { useApi } from '../lib/useApi'
import { reloadUi, useUiStale, useUiWatch } from '../lib/uiVersion'
import { clock, longDate, shortDate, useNow } from '../lib/useNow'
import { dateTime } from '../lib/format'
import { levelTone } from '../lib/labels'
import { useLiveStats, type Level } from '../lib/liveStats'
import { AppTile } from './AppIcon'
import { Icon, type IconName } from './icons'
import { PulseDot, healthLabel } from './Pulse'
import { Logo, Wallpaper } from './Screen'
import { Button, cx } from './ui'

type Win = { key: string; path: string; href: string }
type WinApp = Pick<SystemApp, 'path' | 'icon' | 'de' | 'en' | 'tile' | 'bleed'>

const desktopApp: WinApp = { path: '/', icon: 'home', de: 'Schreibtisch', en: 'Desktop', tile: 'brand' }

function notFoundApp(path: string): WinApp {
  return { path, icon: 'info', de: 'Nicht gefunden', en: 'Not found', tile: 'stone' }
}

function normalise(p: string): string {
  return p.replace(/\/+$/, '') || '/'
}

export function Shell({ render }: { render: (path: string) => ReactNode }) {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  const here = useHref()
  const cut = here.indexOf('?')
  const path = normalise(cut < 0 ? here : here.slice(0, cut))
  const href = cut < 0 ? path : path + here.slice(cut)
  const current: WinApp | undefined = path === '/' ? undefined : (appForPath(path, isAdmin) ?? notFoundApp(path))

  const [wins, setWins] = useState<Win[]>([])
  const [maxed, setMaxed] = useState<Record<string, boolean>>({})
  const [launcher, setLauncher] = useState(false)

  // Fenster zum aktuellen Pfad öffnen bzw. dessen Unterseite merken
  // (bewusst während des Renderns – so erscheint das Fenster ohne Flackern).
  let list = wins
  if (current) {
    const i = wins.findIndex((w) => w.key === current.path)
    if (i < 0) list = [...wins, { key: current.path, path, href }]
    else if (wins[i].href !== href) list = wins.map((w, j) => (j === i ? { ...w, path, href } : w))
    if (list !== wins) setWins(list)
  }

  const title = current ? t(current.de, current.en) : t(desktopApp.de, desktopApp.en)
  useEffect(() => {
    document.title = `${title} – oraOS`
  }, [title])

  // Strg/⌘ + K öffnet das Startmenü (nicht, solange ein anderer Dialog offen ist)
  useEffect(() => {
    const on = (e: globalThis.KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== 'k') return
      if (document.querySelector('dialog[open]:not(.launcher)')) return
      e.preventDefault()
      setLauncher((v) => !v)
    }
    window.addEventListener('keydown', on)
    return () => window.removeEventListener('keydown', on)
  }, [])

  const appFor = (key: string): WinApp => appForPath(key, isAdmin) ?? notFoundApp(key)
  const close = (key: string) => {
    if (current?.path === key) navigate('/')
    setWins((ws) => ws.filter((w) => w.key !== key))
    setMaxed((m) => ({ ...m, [key]: false }))
  }
  const openPaths = new Map(list.map((w) => [w.key, w.href]))

  return (
    <Wallpaper fixed className="flex flex-col pt-[env(safe-area-inset-top)] pr-[env(safe-area-inset-right)] pl-[env(safe-area-inset-left)]">
      <a
        href="#content"
        onClick={(e) => {
          e.preventDefault()
          document.getElementById('content')?.focus()
        }}
        className="sr-only z-50 rounded-md bg-white px-4 py-2 font-semibold text-stone-900 shadow-lg focus:not-sr-only focus:absolute focus:top-2 focus:left-2"
      >
        {t('Zum Inhalt springen', 'Skip to content')}
      </a>

      <TopBar title={title} onLauncher={() => setLauncher(true)} />
      <UpdateBanner />

      <main className="relative min-h-0 flex-1">
        <Desktop active={!current}>{render('/')}</Desktop>
        {list.map((w) => {
          const app = appFor(w.key)
          return (
            <Window
              key={w.key}
              app={app}
              active={current?.path === w.key}
              maxed={!!maxed[w.key]}
              onMin={() => navigate('/')}
              onMax={() => setMaxed((m) => ({ ...m, [w.key]: !m[w.key] }))}
              onClose={() => close(w.key)}
            >
              {render(w.path)}
            </Window>
          )
        })}
      </main>

      <Dock current={current?.path} open={openPaths} onLauncher={() => setLauncher(true)} />
      <MobileDock current={current?.path} open={openPaths} onLauncher={() => setLauncher(true)} />
      <Launcher open={launcher} onClose={() => setLauncher(false)} />
    </Wallpaper>
  )
}

/* ---------------------------------------------------------------- Neue Version */

// Nach einem Update läuft im Tab noch die alte Oberfläche – Hinweis mit „Neu laden“.
function UpdateBanner() {
  const { t } = usePrefs()
  useUiWatch()
  const stale = useUiStale()
  return (
    <div role="status" className="relative z-20 shrink-0">
      {stale && (
        <div className="flex animate-fade-in flex-wrap items-center justify-center gap-x-4 gap-y-2 border-b border-ora-purple/25 bg-white/70 px-3 py-2 text-sm backdrop-blur-2xl dark:bg-ink/80">
          <span className="ora-fill-3 hidden size-7 shrink-0 place-items-center rounded-full sm:grid text-white shadow-[0_0_12px_rgb(255_0_110/0.55)]">
            <Icon name="download" className="size-4" />
          </span>
          <p className="min-w-0">
            <strong className="font-semibold">{t('oraOS wurde aktualisiert.', 'oraOS has been updated.')}</strong>{' '}
            <span className="hidden text-stone-600 sm:inline dark:text-stone-300">{t('Lade die Oberfläche neu, um die neue Version zu nutzen.', 'Reload the interface to use the new version.')}</span>
          </p>
          <Button variant="primary" size="sm" icon="refresh" onClick={reloadUi}>
            {t('Neu laden', 'Reload')}
          </Button>
        </div>
      )}
    </div>
  )
}

/* ---------------------------------------------------------------- Schreibtisch */

function Desktop({ active, children }: { active: boolean; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (active) ref.current?.focus({ preventScroll: true })
  }, [active])
  return (
    <div ref={ref} id={active ? 'content' : undefined} tabIndex={-1} hidden={!active} className="scroll-thin absolute inset-0 animate-fade-in overflow-y-auto outline-none">
      <div className="mx-auto max-w-7xl px-3 py-3 sm:px-4 sm:py-6 md:py-8">{children}</div>
    </div>
  )
}

/* ---------------------------------------------------------------- Fenster */

function Window({
  app,
  active,
  maxed,
  onMin,
  onMax,
  onClose,
  children,
}: {
  app: WinApp
  active: boolean
  maxed: boolean
  onMin: () => void
  onMax: () => void
  onClose: () => void
  children: ReactNode
}) {
  const { t } = usePrefs()
  const ref = useRef<HTMLElement>(null)
  const titleId = useId()
  useEffect(() => {
    if (active) ref.current?.focus({ preventScroll: true })
  }, [active])
  const title = t(app.de, app.en)

  return (
    <section
      ref={ref}
      aria-labelledby={titleId}
      tabIndex={-1}
      hidden={!active}
      className={cx(
        'glass-strong absolute inset-0 flex animate-window-in flex-col overflow-hidden outline-none',
        maxed ? 'md:rounded-none' : 'md:inset-x-4 md:top-3 md:bottom-1 md:mx-auto md:max-w-6xl md:rounded-xl',
      )}
    >
      <div className="ora-fill-3 h-0.5 shrink-0 opacity-80 shadow-[0_0_12px_rgb(255_0_110/0.6)]" aria-hidden="true" />
      <header onDoubleClick={onMax} className="flex h-13 shrink-0 items-center gap-2 border-b border-stone-900/5 px-2 select-none md:px-3 dark:border-ora-purple/15 dark:bg-black/20">
        <button
          type="button"
          onClick={onMin}
          className="ora-press flex h-10 items-center gap-0.5 rounded-md pr-3 pl-1 text-sm font-semibold text-brand-700 hover:bg-stone-900/5 md:hidden dark:text-brand-300 dark:hover:bg-ora-purple/15"
        >
          <Icon name="back" />
          {t('Start', 'Home')}
        </button>
        <span className="hidden md:block">
          <AppTile app={app} size="sm" />
        </span>
        <p id={titleId} className="min-w-0 flex-1 truncate text-center text-sm font-semibold md:text-left">
          {title}
        </p>
        <div className="flex items-center gap-0.5">
          <WinButton icon="minus" label={t('Minimieren', 'Minimise')} onClick={onMin} desktopOnly />
          <WinButton
            icon={maxed ? 'restore' : 'maximize'}
            label={maxed ? t('Verkleinern', 'Restore') : t('Maximieren', 'Maximise')}
            onClick={onMax}
            desktopOnly
          />
          <WinButton icon="x" label={t('Schließen', 'Close')} onClick={onClose} danger />
        </div>
      </header>
      {app.bleed ? (
        <div id={active ? 'content' : undefined} tabIndex={-1} className="flex min-h-0 flex-1 flex-col overflow-hidden bg-stone-100/70 outline-none dark:bg-ink/55">
          {children}
        </div>
      ) : (
        <div id={active ? 'content' : undefined} tabIndex={-1} className="scroll-thin min-h-0 flex-1 overflow-y-auto bg-stone-100/70 outline-none dark:bg-ink/55">
          <div className="mx-auto max-w-5xl px-4 py-6 sm:px-8 sm:py-8">{children}</div>
        </div>
      )}
    </section>
  )
}

function WinButton({ icon, label, onClick, desktopOnly, danger }: { icon: IconName; label: string; onClick: () => void; desktopOnly?: boolean; danger?: boolean }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      onClick={onClick}
      onDoubleClick={(e) => e.stopPropagation()}
      className={cx(
        // Auf dem Handy gibt es nur „Zurück" und „Schließen" – Fenster füllen dort immer den Bildschirm.
        desktopOnly ? 'hidden md:inline-flex' : 'inline-flex',
        'ora-press size-10 items-center justify-center rounded-md text-stone-600 dark:text-stone-300',
        danger ? 'hover:bg-brand-500 hover:text-white hover:shadow-[0_0_14px_rgb(255_0_110/0.6)]' : 'hover:bg-stone-900/5 dark:hover:bg-ora-purple/15 dark:hover:text-white',
      )}
    >
      <Icon name={icon} className="size-[18px]" />
    </button>
  )
}

/* ---------------------------------------------------------------- Obere Leiste */

const barButton = 'ora-press inline-flex h-9 items-center gap-2 rounded-md px-2 hover:bg-white/60 dark:hover:bg-ora-purple/15'

function TopBar({ title, onLauncher }: { title: string; onLauncher: () => void }) {
  const { t, lang } = usePrefs()
  const { isAdmin } = useSession()
  const now = useNow()
  const [offline, setOffline] = useState(false)
  useEvents(['ws.open', 'ws.closed'], (m) => setOffline(m.type === 'ws.closed'))
  const live = useLiveStats()
  const level: Level = live.health.level

  return (
    <header className="relative z-30 flex h-12 shrink-0 items-center gap-1 border-b border-white/50 bg-white/45 px-2 backdrop-blur-2xl backdrop-saturate-150 sm:px-3 dark:border-ora-purple/20 dark:bg-ink/70 dark:shadow-[0_1px_24px_-12px_rgb(131_56_236/0.6)]">
      <button
        type="button"
        onClick={onLauncher}
        aria-haspopup="dialog"
        aria-keyshortcuts="Control+K Meta+K"
        aria-label={t('oraOS – Start: alle Programme', 'oraOS – Start: all programs')}
        title={t('Alle Programme (Strg+K)', 'All programs (Ctrl+K)')}
        className={cx(barButton, 'pr-2.5')}
      >
        <Logo className="size-6 drop-shadow-[0_0_6px_rgb(255_0_110/0.5)]" />
        <span className="ora-logo hidden text-sm sm:inline">oraOS</span>
      </button>
      <span aria-hidden="true" className="hidden h-4 w-px bg-stone-900/15 md:block dark:bg-ora-purple/40" />
      <span className="hidden min-w-0 truncate px-2 text-sm font-medium text-stone-700 md:block dark:text-stone-200">{title}</span>

      {/* Der Ora-Puls in der Leiste: ein Lichtimpuls je Messung (alle 2 s). */}
      <span aria-hidden="true" className="pointer-events-none absolute inset-x-0 -bottom-px h-0.5 overflow-hidden">
        {live.s && !offline && <span key={live.beat} className={cx('ora-sweep absolute inset-y-0 left-0 w-1/3 bg-linear-to-r from-transparent to-transparent', sweep[level])} />}
      </span>

      <div className="ml-auto flex items-center gap-1">
        <div role="status" className="flex items-center">
          {live.s && !offline && (
            <span title={healthLabel(live.health, t)} className="inline-flex h-8 items-center gap-2 rounded-full px-2.5 text-xs font-medium text-stone-700 dark:text-stone-300">
              <PulseDot level={level} beat={live.beat} />
              <span className={level === 'ok' ? 'sr-only lg:not-sr-only' : 'sr-only sm:not-sr-only'}>{healthLabel(live.health, t)}</span>
            </span>
          )}
          {offline && (
            <span className="inline-flex h-8 items-center gap-1.5 rounded-sm bg-amber-400/15 px-3 text-xs font-semibold text-amber-900 ring-1 ring-amber-400/40 dark:text-amber-200">
              <Icon name="wifiOff" className="size-4" />
              <span className="hidden sm:inline">{t('Verbindung unterbrochen – wird wiederhergestellt …', 'Connection lost – reconnecting …')}</span>
              <span className="sm:hidden">{t('Offline', 'Offline')}</span>
            </span>
          )}
        </div>
        {isAdmin && <NotificationCenter />}
        <ControlCenter />
        <time dateTime={now.toISOString()} className="px-2 text-sm font-semibold whitespace-nowrap tabular-nums" aria-label={`${longDate(now, lang)}, ${clock(now, lang)}`}>
          <span className="hidden text-stone-600 sm:inline dark:text-stone-300">{shortDate(now, lang)}&nbsp;&nbsp;</span>
          {clock(now, lang)}
        </time>
      </div>
    </header>
  )
}

const sweep: Record<Level, string> = { ok: 'via-brand-500', warn: 'via-[#ffb000]', crit: 'via-ora-orange' }

/* ---------------------------------------------------------------- Mitteilungen */

const SEEN_KEY = 'oraos.notifySeen'

function readSeen(): number {
  try {
    return Number(localStorage.getItem(SEEN_KEY)) || 0
  } catch {
    return 0
  }
}

function toneClasses(level: string) {
  const tone = levelTone(level)
  if (tone === 'crit') return 'bg-brand-500/15 text-brand-700 ring-1 ring-brand-500/40 dark:text-brand-300'
  if (tone === 'warn') return 'bg-amber-400/15 text-amber-800 ring-1 ring-amber-400/40 dark:text-amber-300'
  return 'bg-sky-500/15 text-sky-700 ring-1 ring-sky-500/35 dark:text-sky-300'
}

function NotificationCenter() {
  const { t, lang } = usePrefs()
  const id = useId()
  const panel = useRef<HTMLDivElement>(null)
  const log = useApi<{ notifications: S['Notification'][] }>('/notify/log?limit=8')
  useEvents(['notification'], () => void log.reload())
  const [seen, setSeen] = useState(readSeen)
  const list = useMemo(() => log.data?.notifications ?? [], [log.data])
  const unseen = list.filter((n) => Date.parse(n.at) > seen).length

  const onToggle = (e: ToggleEvent<HTMLDivElement>) => {
    if (e.newState !== 'open' || list.length === 0) return
    const latest = Math.max(...list.map((n) => Date.parse(n.at) || 0))
    try {
      localStorage.setItem(SEEN_KEY, String(latest))
    } catch {
      // ignorieren
    }
    setSeen(latest)
  }
  const label = unseen > 0 ? t(`Mitteilungen – ${unseen} neu`, `Notifications – ${unseen} new`) : t('Mitteilungen', 'Notifications')

  return (
    <>
      <button type="button" popoverTarget={id} aria-label={label} title={label} className={cx(barButton, 'relative w-9 justify-center px-0')}>
        <Icon name="bell" className="size-[18px]" />
        {unseen > 0 && (
          <span aria-hidden="true" className="absolute top-0.5 right-0.5 grid h-4 min-w-4 place-items-center rounded-full bg-brand-500 px-1 text-[10px] leading-none font-bold text-white shadow-[0_0_8px_rgb(255_0_110/0.8)]">
            {unseen > 9 ? '9+' : unseen}
          </span>
        )}
      </button>
      <div ref={panel} id={id} popover="auto" onToggle={onToggle} aria-labelledby={`${id}-h`} className="menu-panel glass-strong scroll-thin">
        <div className="flex items-center justify-between gap-3 px-5 pt-5 pb-3">
          <h2 id={`${id}-h`} className="ora-kicker">
            {t('Mitteilungen', 'Notifications')}
          </h2>
          <Link
            to="/notifications"
            onClick={() => panel.current?.hidePopover()}
            className="ora-press rounded-sm px-2 py-1 text-sm font-semibold text-brand-700 hover:bg-stone-900/5 dark:text-brand-300 dark:hover:bg-ora-purple/15"
          >
            {t('Alle anzeigen', 'Show all')}
          </Link>
        </div>
        {log.error && <p className="px-5 pb-5 text-sm text-red-700 dark:text-red-300">{log.error}</p>}
        {log.data && list.length === 0 && (
          <div className="flex flex-col items-center gap-2 px-5 pt-4 pb-8 text-center text-stone-600 dark:text-stone-300">
            <Icon name="check" className="size-8 text-brand-600 dark:text-brand-400" />
            {t('Alles ruhig – keine Mitteilungen.', 'All quiet – no notifications.')}
          </div>
        )}
        {list.length > 0 && (
          <ul className="space-y-1 px-2 pb-3">
            {list.map((n) => (
              <li key={n.id} className="flex gap-3 rounded-md px-3 py-2.5 hover:bg-stone-900/5 dark:hover:bg-ora-purple/10">
                <span className={cx('mt-0.5 grid size-8 shrink-0 place-items-center rounded-md', toneClasses(n.level))}>
                  <Icon name={levelTone(n.level) === 'info' ? 'info' : 'alert'} className="size-4" />
                </span>
                <div className="min-w-0">
                  <p className="text-sm font-semibold">{n.title}</p>
                  <p className="line-clamp-2 text-sm text-stone-600 dark:text-stone-300">{n.message}</p>
                  <p className="mt-0.5 text-xs text-stone-500 dark:text-stone-400">{dateTime(n.at, lang)}</p>
                </div>
              </li>
            ))}
          </ul>
        )}
      </div>
    </>
  )
}

/* ---------------------------------------------------------------- Kontrollzentrum */

const wallpaperNames: Record<WallpaperName, [string, string]> = {
  nebula: ['Nebel', 'Nebula'],
  synth: ['Synthwave', 'Synthwave'],
  abyss: ['Tiefsee', 'Abyss'],
  void: ['Leere', 'Void'],
}

function Segmented<T extends string>({ label, value, options, onChange }: { label: string; value: T; options: { id: T; label: string; icon?: IconName }[]; onChange: (v: T) => void }) {
  return (
    <div role="group" aria-label={label} className="grid auto-cols-fr grid-flow-col gap-1 rounded-md bg-stone-900/5 p-1 ring-1 ring-stone-900/5 dark:bg-white/[0.03] dark:ring-ora-purple/20">
      {options.map((o) => (
        <button
          key={o.id}
          type="button"
          aria-pressed={value === o.id}
          onClick={() => onChange(o.id)}
          className={cx(
            'ora-press flex min-h-10 items-center justify-center gap-1.5 rounded-sm px-2 text-sm font-semibold',
            value === o.id
              ? 'bg-white text-stone-900 shadow-[inset_0_-2px_0_#ff006e] dark:bg-brand-500/12 dark:text-white dark:shadow-[inset_0_-2px_0_#ff006e,0_0_14px_-6px_rgb(255_0_110/0.7)]'
              : 'text-stone-600 hover:bg-white/60 dark:text-stone-300 dark:hover:bg-white/[0.06]',
          )}
        >
          {o.icon && <Icon name={o.icon} className="size-4" />}
          {o.label}
        </button>
      ))}
    </div>
  )
}

function ControlCenter() {
  const { t, lang, setLang, theme, setTheme, wallpaper, setWallpaper } = usePrefs()
  const { user, isAdmin, logout } = useSession()
  const id = useId()
  const panel = useRef<HTMLDivElement>(null)
  const initial = (user.name.trim()[0] ?? '?').toUpperCase()
  const hide = () => panel.current?.hidePopover()

  const themes: { id: Theme; label: string; icon: IconName }[] = [
    { id: 'light', label: t('Hell', 'Light'), icon: 'sun' },
    { id: 'dark', label: t('Dunkel', 'Dark'), icon: 'moon' },
    { id: 'system', label: t('Auto', 'Auto'), icon: 'monitor' },
  ]

  return (
    <>
      <button type="button" popoverTarget={id} aria-label={t(`Kontrollzentrum – angemeldet als ${user.name}`, `Control centre – signed in as ${user.name}`)} title={t('Kontrollzentrum', 'Control centre')} className={cx(barButton, 'px-1')}>
        <span aria-hidden="true" className="ora-fill-3 grid size-7 place-items-center rounded-full font-display text-xs font-bold text-white shadow-[0_0_10px_-2px_rgb(255_0_110/0.7)]">
          {initial}
        </span>
      </button>
      <div ref={panel} id={id} popover="auto" aria-labelledby={`${id}-h`} className="menu-panel glass-strong scroll-thin">
        <div className="flex items-center gap-3 px-5 pt-5 pb-4">
          <span aria-hidden="true" className="ora-fill-3 grid size-12 place-items-center rounded-full font-display text-lg font-bold text-white shadow-[0_0_18px_-4px_rgb(255_0_110/0.7)]">
            {initial}
          </span>
          <div className="min-w-0">
            <h2 id={`${id}-h`} className="truncate text-base font-bold">
              {user.name}
            </h2>
            <p className="text-sm text-stone-600 dark:text-stone-300">{isAdmin ? t('Verwaltung', 'Administrator') : t('Benutzer', 'User')}</p>
          </div>
        </div>

        <div className="space-y-4 px-5 pb-4">
          <div className="space-y-1.5">
            <p className="ora-kicker text-[0.65rem]">{t('Darstellung', 'Appearance')}</p>
            <Segmented label={t('Darstellung', 'Appearance')} value={theme} options={themes} onChange={setTheme} />
          </div>
          <div className="space-y-1.5">
            <p className="ora-kicker text-[0.65rem]">{t('Sprache', 'Language')}</p>
            <Segmented
              label={t('Sprache', 'Language')}
              value={lang}
              options={[
                { id: 'de', label: 'Deutsch' },
                { id: 'en', label: 'English' },
              ]}
              onChange={setLang}
            />
          </div>
          <div className="space-y-1.5">
            <p className="ora-kicker text-[0.65rem]">{t('Hintergrund', 'Wallpaper')}</p>
            <div role="group" aria-label={t('Hintergrund', 'Wallpaper')} className="flex gap-3">
              {wallpapers.map((w) => {
                const name = t(...wallpaperNames[w])
                return (
                  <button
                    key={w}
                    type="button"
                    aria-pressed={wallpaper === w}
                    aria-label={name}
                    title={name}
                    onClick={() => setWallpaper(w)}
                    className={cx(
                      `swatch-${w}`,
                      'ora-press size-11 rounded-md shadow-inner ring-offset-2 ring-offset-white dark:ring-offset-card',
                      wallpaper === w ? 'ring-2 ring-brand-500 shadow-[0_0_14px_rgb(255_0_110/0.6)]' : 'ring-1 ring-stone-900/10 hover:ring-ora-purple/60 dark:ring-ora-purple/30',
                    )}
                  />
                )
              })}
            </div>
          </div>
        </div>

        <div className="flex gap-2 border-t border-stone-900/5 p-3 dark:border-ora-purple/15">
          <Link to="/me" onClick={hide} className="ora-press flex min-h-11 flex-1 items-center justify-center gap-2 rounded-md text-sm font-semibold hover:bg-stone-900/5 dark:hover:bg-ora-purple/15">
            <Icon name="key" className="size-4" />
            {t('Mein Konto', 'My account')}
          </Link>
          <button
            type="button"
            onClick={() => {
              hide()
              void logout()
            }}
            className="ora-press flex min-h-11 flex-1 items-center justify-center gap-2 rounded-md text-sm font-semibold text-brand-700 hover:bg-brand-500/10 dark:text-brand-300"
          >
            <Icon name="logout" className="size-4" />
            {t('Abmelden', 'Sign out')}
          </button>
        </div>
      </div>
    </>
  )
}

/* ---------------------------------------------------------------- Dock */

function DockItem({
  tile,
  label,
  active,
  running,
  to,
  onClick,
}: {
  tile: Pick<SystemApp, 'icon' | 'tile'>
  label: string
  active?: boolean
  running?: boolean
  to?: string
  onClick?: () => void
}) {
  const { t } = usePrefs()
  const cls = 'group relative flex flex-col items-center rounded-lg'
  const inner = (
    <>
      <AppTile app={tile} className="transition-transform duration-200 ease-out motion-safe:group-hover:-translate-y-1 motion-safe:group-hover:scale-110 motion-safe:group-active:scale-95" />
      <span
        aria-hidden="true"
        className={cx(
          'absolute -bottom-1.5 h-0.5 rounded-full transition-[width,background-color,box-shadow] duration-300',
          active ? 'ora-fill w-5 shadow-[0_0_8px_rgb(255_0_110/0.9)]' : running ? 'w-1.5 bg-ora-cyan shadow-[0_0_6px_rgb(0_180_216/0.9)]' : 'w-0 bg-transparent',
        )}
      />
      <span
        aria-hidden="true"
        className="pointer-events-none absolute -top-11 left-1/2 -translate-x-1/2 rounded-sm bg-stone-900/90 px-2.5 py-1 text-xs font-semibold whitespace-nowrap text-white opacity-0 shadow-lg ring-1 ring-ora-purple/40 transition-opacity group-hover:opacity-100 group-focus-visible:opacity-100 dark:bg-card/95 dark:shadow-[0_0_16px_-4px_rgb(131_56_236/0.6)]"
      >
        {label}
      </span>
    </>
  )
  const name = running && !active ? `${label} – ${t('geöffnet', 'open')}` : label
  if (to)
    return (
      <Link to={to} aria-label={name} aria-current={active ? 'page' : undefined} className={cls}>
        {inner}
      </Link>
    )
  return (
    <button type="button" onClick={onClick} aria-label={name} aria-haspopup="dialog" className={cls}>
      {inner}
    </button>
  )
}

function Dock({ current, open, onLauncher }: { current?: string; open: Map<string, string>; onLauncher: () => void }) {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  return (
    <nav aria-label={t('Dock', 'Dock')} className="relative z-20 hidden shrink-0 justify-center px-3 pt-2 pb-3 md:flex">
      <ul className="glass flex items-end gap-1.5 rounded-xl p-2 dark:shadow-[0_0_40px_-12px_rgb(131_56_236/0.55)]">
        <li>
          <DockItem tile={{ icon: 'grid', tile: 'graphite' }} label={t('Alle Programme', 'All programs')} onClick={onLauncher} />
        </li>
        <li>
          <DockItem tile={desktopApp} label={t('Schreibtisch', 'Desktop')} to="/" active={!current} />
        </li>
        <li aria-hidden="true" className="mx-1 h-10 w-px self-center bg-stone-900/15 dark:bg-linear-to-b dark:from-transparent dark:via-ora-purple/60 dark:to-transparent" />
        {appsFor(isAdmin).map((a) => (
          <li key={a.path}>
            <DockItem tile={a} label={t(a.de, a.en)} to={open.get(a.path) ?? a.path} active={current === a.path} running={open.has(a.path)} />
          </li>
        ))}
      </ul>
    </nav>
  )
}

// Auf dem Handy: feste Leiste unten mit den wichtigsten Bereichen und „Mehr“.
// Daumengerecht (mind. 56 px hoch) und mit Platz für die Home-Leiste von iOS.
function MobileDock({ current, open, onLauncher }: { current?: string; open: Map<string, string>; onLauncher: () => void }) {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  const pick = isAdmin ? ['/files', '/apps', '/storage'] : ['/shares', '/me']
  const apps = pick.flatMap((p) => appsFor(isAdmin).filter((a) => a.path === p))
  const item = 'ora-press relative flex min-h-14 min-w-0 flex-1 flex-col items-center justify-center gap-0.5 px-1 text-[11px] font-medium'
  const on = 'text-brand-600 dark:text-brand-300'
  const off = 'text-stone-600 dark:text-stone-400'
  const mark = <span aria-hidden="true" className="ora-fill absolute top-0 h-0.5 w-8 rounded-full shadow-[0_0_10px_rgb(255_0_110/0.9)]" />
  return (
    <nav aria-label={t('Hauptnavigation', 'Main navigation')} className="relative z-20 shrink-0 border-t border-white/50 bg-white/70 pb-[env(safe-area-inset-bottom)] backdrop-blur-2xl backdrop-saturate-150 md:hidden dark:border-ora-purple/20 dark:bg-ink/85">
      <ul className="flex">
        <li className="flex min-w-0 flex-1">
          <Link to="/" aria-current={!current ? 'page' : undefined} className={cx(item, !current ? on : off)}>
            {!current && mark}
            <Icon name="home" className="size-6" />
            <span className="max-w-full truncate">{t('Start', 'Home')}</span>
          </Link>
        </li>
        {apps.map((a) => {
          const active = current === a.path
          return (
            <li key={a.path} className="flex min-w-0 flex-1">
              <Link to={open.get(a.path) ?? a.path} aria-current={active ? 'page' : undefined} className={cx(item, active ? on : off)}>
                {active && mark}
                <Icon name={a.icon} className="size-6" />
                <span className="max-w-full truncate">{t(a.de, a.en)}</span>
              </Link>
            </li>
          )
        })}
        <li className="flex min-w-0 flex-1">
          <button type="button" onClick={onLauncher} aria-haspopup="dialog" className={cx(item, off)}>
            <Icon name="grid" className="size-6" />
            <span className="max-w-full truncate">{t('Mehr', 'More')}</span>
          </button>
        </li>
      </ul>
    </nav>
  )
}

/* ---------------------------------------------------------------- Startmenü */

function Launcher({ open, onClose }: { open: boolean; onClose: () => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) d.showModal()
    if (!open && d.open) d.close()
  }, [open])
  const { t } = usePrefs()

  return (
    <dialog
      ref={ref}
      className="launcher"
      aria-label={t('Alle Programme', 'All programs')}
      onClose={onClose}
      onClick={(e: MouseEvent<HTMLDialogElement>) => {
        const el = e.target as HTMLElement
        if (el === e.currentTarget || el.dataset.close !== undefined) onClose()
      }}
    >
      {open && <LauncherBody dialog={ref} onClose={onClose} />}
    </dialog>
  )
}

type Hit = { key: string; label: string; desc: string; tile?: Pick<SystemApp, 'icon' | 'tile'>; img?: string; to?: string; href?: string }

function LauncherBody({ dialog, onClose }: { dialog: RefObject<HTMLDialogElement | null>; onClose: () => void }) {
  const { t } = usePrefs()
  const { isAdmin, logout } = useSession()
  const [q, setQ] = useState('')
  const now = useNow()
  const { lang } = usePrefs()
  const installed = useApi<{ apps: S['App'][] }>(isAdmin ? '/apps' : null)

  const sys: Hit[] = appsFor(isAdmin).map((a) => ({ key: a.path, label: t(a.de, a.en), desc: t(a.descDe, a.descEn), tile: a, to: a.path }))
  const ext: Hit[] = (installed.data?.apps ?? []).map((a) => {
    const web = a.state === 'running' && a.webUrl ? a.webUrl : undefined
    return {
      key: `app-${a.id}`,
      label: a.name,
      desc: web ? t('Öffnet in neuem Tab', 'Opens in a new tab') : t('Verwalten unter „Apps“', 'Manage in “Apps”'),
      img: appIconUrl(a),
      tile: appIconUrl(a) ? undefined : { icon: 'apps', tile: 'violet' },
      href: web,
      to: web ? undefined : '/apps?view=installed',
    }
  })
  const needle = q.trim().toLowerCase()
  const match = (h: Hit) => !needle || h.label.toLowerCase().includes(needle) || h.desc.toLowerCase().includes(needle)
  const sysHits = sys.filter(match)
  const extHits = ext.filter(match)

  const done = () => {
    dialog.current?.close()
    onClose()
  }
  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key !== 'Enter') return
    const first = sysHits[0] ?? extHits[0]
    if (!first) return
    e.preventDefault()
    if (first.href) window.open(first.href, '_blank', 'noopener')
    else if (first.to) navigate(first.to)
    done()
  }

  return (
    <div data-close className="flex min-h-full flex-col items-center px-4 pt-8 pb-12 sm:pt-14">
      <p data-close className="ora-kicker mb-2">
        {longDate(now, lang)}
      </p>
      <p data-close className="ora-gradient-text mb-6 font-display text-5xl font-semibold tracking-wider tabular-nums">
        {clock(now, lang)}
      </p>
      <label className="glass-strong flex h-14 w-full max-w-xl animate-window-in items-center gap-3 rounded-lg px-4 focus-within:shadow-[0_0_0_4px_rgb(255_0_110/0.15),0_0_30px_-6px_rgb(255_0_110/0.5)] focus-within:ring-2 focus-within:ring-brand-500">
        <Icon name="search" className="size-5 shrink-0 text-brand-500 dark:text-brand-400" />
        <span className="sr-only">{t('Programme durchsuchen', 'Search programs')}</span>
        <input
          type="search"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onKeyDown={onKey}
          placeholder={t('Suchen … z. B. „Freigaben“', 'Search … e.g. “Shares”')}
          className="h-full min-w-0 flex-1 bg-transparent text-lg outline-none placeholder:text-stone-500 dark:placeholder:text-stone-400"
          autoComplete="off"
          enterKeyHint="go"
        />
        <kbd className="hidden rounded-sm bg-stone-900/5 px-1.5 py-0.5 font-mono text-xs text-stone-500 ring-1 ring-stone-900/10 sm:inline dark:bg-white/[0.04] dark:text-stone-400 dark:ring-ora-purple/30">Esc</kbd>
      </label>

      <div data-close className="mt-8 w-full max-w-3xl animate-fade-in space-y-8">
        {sysHits.length > 0 && <HitGrid title={t('Programme', 'Programs')} hits={sysHits} onPick={done} />}
        {extHits.length > 0 && <HitGrid title={t('Deine Apps', 'Your apps')} hits={extHits} onPick={done} />}
        {sysHits.length === 0 && extHits.length === 0 && (
          <p className="py-10 text-center text-stone-600 dark:text-stone-300">{t('Nichts gefunden. Versuch es mit einem anderen Wort.', 'Nothing found. Try another word.')}</p>
        )}
        <div data-close className="flex flex-wrap justify-center gap-2 pt-2">
          <Link to="/" onClick={done} className="glass ora-press inline-flex min-h-11 items-center gap-2 rounded-md px-4 text-sm font-semibold hover:ring-ora-purple/60">
            <Icon name="home" className="size-4" />
            {t('Schreibtisch zeigen', 'Show desktop')}
          </Link>
          <button
            type="button"
            onClick={() => {
              done()
              void logout()
            }}
            className="glass ora-press inline-flex min-h-11 items-center gap-2 rounded-md px-4 text-sm font-semibold text-brand-700 dark:text-brand-300"
          >
            <Icon name="logout" className="size-4" />
            {t('Abmelden', 'Sign out')}
          </button>
        </div>
      </div>
    </div>
  )
}

function HitGrid({ title, hits, onPick }: { title: string; hits: Hit[]; onPick: () => void }) {
  const tileCls =
    'ora-press group flex flex-col items-center gap-2 rounded-lg p-3 text-center ring-1 ring-transparent hover:bg-white/50 focus-visible:bg-white/50 dark:hover:bg-ora-purple/10 dark:hover:ring-ora-purple/30 dark:focus-visible:bg-ora-purple/10'
  return (
    <section>
      <h2 className="ora-kicker mb-2 px-3">{title}</h2>
      <ul className="grid grid-cols-3 gap-1 sm:grid-cols-4 md:grid-cols-5">
        {hits.map((h) => {
          const icon = h.img ? (
            <img src={h.img} alt="" className="app-tile size-16 shrink-0 transition-transform motion-safe:group-hover:scale-105" />
          ) : (
            <AppTile app={h.tile ?? { icon: 'apps', tile: 'stone' }} size="lg" className="transition-transform motion-safe:group-hover:scale-105" />
          )
          const body = (
            <>
              {icon}
              <span className="line-clamp-2 w-full text-sm leading-tight font-semibold wrap-break-word hyphens-auto">{h.label}</span>
            </>
          )
          return (
            <li key={h.key}>
              {h.href ? (
                <a href={h.href} target="_blank" rel="noopener noreferrer" onClick={onPick} title={h.desc} className={tileCls}>
                  {body}
                  <span className="sr-only"> ({h.desc})</span>
                </a>
              ) : (
                <Link to={h.to ?? '/'} onClick={onPick} title={h.desc} className={tileCls}>
                  {body}
                </Link>
              )}
            </li>
          )
        })}
      </ul>
    </section>
  )
}
