import { Personalization } from './Personalization'
// Die Desktop-Oberfläche von oraOS: obere Leiste, Dock, Fenster und Startmenü.
// Jeder Bereich (Speicher, Freigaben, …) öffnet sich als eigenes Fenster;
// geöffnete Fenster bleiben erhalten, bis man sie schließt.
import { useEffect, useId, useMemo, useRef, useState, type MouseEvent, type ReactNode, type RefObject, type ToggleEvent } from 'react'
import type { S } from '../api/client'
import { appForPath, type SystemApp } from '../lib/apps'
import { dockMenu, sysKey, useDock, type Dock as DockModel, type DockEntry } from '../lib/dock'
import { useEvents } from '../lib/events'
import { useMarkerMotion, useWindowMotion } from '../lib/motion'
import { usePrefs, type Theme, type Wallpaper as WallpaperName } from '../lib/prefs'
import { Link, navigate, useHref } from '../lib/router'
import { useSession } from '../lib/session'
import { useApi } from '../lib/useApi'
import { useLongPress, type LongPressBind } from '../lib/useLongPress'
import { reloadUi, useUiStale, useUiWatch } from '../lib/uiVersion'
import { clock, longDate, shortDate, useNow } from '../lib/useNow'
import { dateTime } from '../lib/format'
import { levelTone } from '../lib/labels'
import { useHomePools, useLiveHealth } from '../lib/liveStats'
import { useWebApp } from '../lib/webApp'
import { UploadActivity, WindowActive } from '../lib/windowActive'
import { DashboardPage } from '../pages/Dashboard'
import { AppTile } from './AppIcon'
import { Icon, type IconName } from './icons'
import { LauncherBar, QuickList, bestCls, fold, quickHits, rank, type QuickAction } from './LauncherSearch'
import { PowerHost, openPower } from './Power'
import { PulseDot, healthLabel } from './Pulse'
import { Logo, Wallpaper } from './Screen'
import { TileMenu } from './TileMenu'
import { Button, cx } from './ui'

type Win = { key: string; path: string; href: string }
type WinApp = Pick<SystemApp, 'path' | 'icon' | 'de' | 'en' | 'tile' | 'bleed'>

const desktopApp: WinApp = {
  path: '/',
  icon: 'home',
  de: 'Schreibtisch',
  en: 'Desktop',
  tile: 'brand',
}

function notFoundApp(path: string): WinApp {
  return {
    path,
    icon: 'info',
    de: 'Nicht gefunden',
    en: 'Not found',
    tile: 'stone',
  }
}

function normalise(p: string): string {
  return p.replace(/\/+$/, '') || '/'
}

export function Shell({ render }: { render: (path: string, apps?: S['App'][]) => ReactNode }) {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  const here = useHref()
  const cut = here.indexOf('?')
  const path = normalise(cut < 0 ? here : here.slice(0, cut))
  const href = cut < 0 ? path : path + here.slice(cut)
  const current: WinApp | undefined = path === '/' ? undefined : (appForPath(path, isAdmin) ?? notFoundApp(path))

  const [uploading, setUploading] = useState(false)
  const [wins, setWins] = useState<Win[]>([])
  const [maxed, setMaxed] = useState<Record<string, boolean>>({})
  const [launcher, setLauncher] = useState<false | 'tap' | 'key'>(false)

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
      setLauncher((v) => (v ? false : 'key'))
    }
    window.addEventListener('keydown', on)
    return () => window.removeEventListener('keydown', on)
  }, [])

  const appFor = (key: string): WinApp => appForPath(key, isAdmin) ?? notFoundApp(key)
  const close = (key: string) => {
    if (current?.path === key) navigate('/')
    if (key === '/files' && uploading) return
    setWins((ws) => ws.filter((w) => w.key !== key))
    setMaxed((m) => ({ ...m, [key]: false }))
  }
  const openPaths = new Map(list.map((w) => [w.key, w.href]))

  const pools = useHomePools(isAdmin)
  // Dock und Schreibtisch teilen sich eine App-Liste, auch nach Änderungen.
  const installed = useApi<{ apps: S['App'][] }>(isAdmin ? '/apps' : null)
  useEvents(['apps.changed'], () => void installed.reload())

  // Konfigurierbares Dock mit Kontextmenü (Rechtsklick bzw. lange drücken).
  const dock = useDock(installed.data?.apps)
  const [menu, setMenu] = useState<DockMenuState | null>(null)
  const runDock = (e: DockEntry, id: string) => {
    const p = e.app?.path
    if (id === 'open') {
      if (e.href) window.open(e.href, '_blank', 'noopener,noreferrer')
      else navigate((p && openPaths.get(p)) ?? e.to ?? '/')
    } else if (id === 'close' && p) close(p)
    else if (id === 'left') dock.shift(e.key, -1)
    else if (id === 'right') dock.shift(e.key, 1)
    else if (id === 'pin') dock.pin(e.key)
    else if (id === 'unpin') dock.unpin(e.key)
    else if (id === 'reset') dock.reset()
  }
  const sel = menu ? dock.all.get(menu.key) : undefined
  const selPath = sel?.app?.path

  return (
    <Wallpaper fixed className="ora-desktop flex flex-col pt-[env(safe-area-inset-top)] pr-[env(safe-area-inset-right)] pl-[env(safe-area-inset-left)]">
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

      <TopBar title={title} pools={pools.data?.pools} onLauncher={() => setLauncher('tap')} />
      <UpdateBanner />

      <main className="relative min-h-0 flex-1">
        <Desktop active={!current}>
          <WindowActive.Provider value={!current}>
            <DashboardPage apps={installed} pools={pools} active={!current} />
          </WindowActive.Provider>
        </Desktop>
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
              <WindowActive.Provider value={current?.path === w.key}>
                <UploadActivity.Provider value={setUploading}>{render(w.path, installed.data?.apps)}</UploadActivity.Provider>
              </WindowActive.Provider>
            </Window>
          )
        })}
      </main>

      {dock.err && (
        <div
          role="alert"
          className="fixed inset-x-3 bottom-20 z-50 mx-auto flex max-w-md animate-fade-in items-start gap-3 rounded-lg bg-white/95 p-3 text-sm shadow-xl ring-1 ring-red-500/40 backdrop-blur-xl md:bottom-24 dark:bg-ink/95"
        >
          <Icon name="alert" className="mt-0.5 size-5 shrink-0 text-red-600 dark:text-red-400" />
          <p className="min-w-0 flex-1 wrap-break-word">
            {t('Dock konnte nicht gespeichert werden:', 'Could not save the Dock:')} {dock.err}
          </p>
          <button type="button" onClick={dock.clearErr} aria-label={t('Schließen', 'Close')} className="ora-press -m-1 grid size-9 shrink-0 place-items-center rounded-md">
            <Icon name="x" className="size-4" />
          </button>
        </div>
      )}
      <Dock dock={dock} current={current?.path} open={openPaths} onLauncher={() => setLauncher('tap')} onMenu={setMenu} />
      <MobileDock dock={dock} current={current?.path} open={openPaths} onLauncher={() => setLauncher('tap')} onMenu={setMenu} />
      <PowerHost />
      <Launcher open={!!launcher} typing={launcher === 'key'} onClose={() => setLauncher(false)} dock={dock} running={openPaths} onAction={runDock} />
      {menu && sel && (
        <TileMenu
          x={menu.x}
          y={menu.y}
          title={sel.label}
          subtitle={selPath && openPaths.has(selPath) ? t('Geöffnet', 'Open') : undefined}
          items={dockMenu(t, dock, sel, {
            running: !!selPath && openPaths.has(selPath),
            where: 'dock',
          })}
          onSelect={(id) => runDock(sel, id)}
          onClose={(refocus) => {
            const el = menu.el
            setMenu(null)
            if (refocus && el.isConnected) el.focus()
          }}
        />
      )}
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
    <div ref={ref} id={active ? 'content' : undefined} tabIndex={-1} hidden={!active} className="scroll-thin absolute inset-0 animate-fade-in overflow-y-auto outline-none focus-visible:shadow-none">
      <div className="px-3 py-3 sm:px-4 sm:py-6 md:py-8 lg:px-6 2xl:px-8">{children}</div>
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
  const captureSize = useWindowMotion(ref, active, maxed)
  const resize = () => {
    captureSize()
    onMax()
  }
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
      data-app={app.path}
      hidden={!active}
      className={cx(
        'glass-strong absolute inset-0 flex flex-col overflow-hidden outline-none',
        maxed ? 'md:rounded-none' : 'md:inset-x-4 md:top-3 md:bottom-1 md:mx-auto md:max-w-6xl md:rounded-2xl',
      )}
    >
      <div className="ora-fill-3 h-0.5 shrink-0 opacity-65" aria-hidden="true" />
      <header onDoubleClick={resize} className="flex h-13 shrink-0 items-center gap-2 border-b border-stone-900/5 px-2 select-none md:px-3 dark:border-white/10 dark:bg-white/[0.025]">
        <button
          type="button"
          onClick={onMin}
          className="ora-press flex h-10 items-center gap-0.5 rounded-md pr-3 pl-1 text-sm font-semibold text-brand-700 hover:bg-stone-900/5 md:hidden dark:text-brand-300 dark:hover:bg-ora-purple/15"
        >
          <Icon name="back" />
          {t('Start', 'Home')}
        </button>
        <div data-window-label className="flex min-w-0 flex-1 origin-left items-center gap-2">
          <span className="hidden md:block">
            <AppTile app={app} size="sm" />
          </span>
          <p id={titleId} className="min-w-0 flex-1 truncate text-center text-sm font-semibold md:text-left">
            {title}
          </p>
        </div>
        <div data-window-label className="flex origin-right items-center gap-0.5">
          <WinButton icon="minus" label={t('Minimieren', 'Minimise')} onClick={onMin} desktopOnly />
          <WinButton icon={maxed ? 'restore' : 'maximize'} label={maxed ? t('Verkleinern', 'Restore') : t('Maximieren', 'Maximise')} onClick={resize} desktopOnly />
          <WinButton icon="x" label={t('Schließen', 'Close')} onClick={onClose} danger />
        </div>
      </header>
      {app.bleed ? (
        <div id={active ? 'content' : undefined} tabIndex={-1} className="flex min-h-0 flex-1 flex-col overflow-hidden bg-stone-100/70 outline-none dark:bg-ink/55">
          {children}
        </div>
      ) : (
        <div id={active ? 'content' : undefined} tabIndex={-1} className="scroll-thin min-h-0 flex-1 overflow-y-auto bg-stone-100/70 outline-none dark:bg-ink/55">
          <div data-window-page className="mx-auto max-w-5xl px-4 py-6 sm:px-8 sm:py-8">{children}</div>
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
        'ora-press size-10 items-center justify-center rounded-md text-stone-600 pointer-coarse:min-h-11 pointer-coarse:min-w-11 dark:text-stone-300',
        danger ? 'hover:bg-brand-500 hover:text-white hover:shadow-[0_0_14px_rgb(255_0_110/0.6)]' : 'hover:bg-stone-900/5 dark:hover:bg-ora-purple/15 dark:hover:text-white',
      )}
    >
      <Icon name={icon} className="size-[18px]" />
    </button>
  )
}

/* ---------------------------------------------------------------- Obere Leiste */

const barButton = 'ora-press inline-flex h-9 items-center justify-center gap-2 rounded-md px-2 hover:bg-white/60 pointer-coarse:min-h-11 pointer-coarse:min-w-11 dark:hover:bg-ora-purple/15'

function TopBar({ title, pools, onLauncher }: { title: string; pools?: S['Pool'][]; onLauncher: () => void }) {
  const { t, lang } = usePrefs()
  const { isAdmin } = useSession()
  const now = useNow()
  const [offline, setOffline] = useState(false)
  useEvents(['ws.open', 'ws.closed'], (m) => setOffline(m.type === 'ws.closed'))
  const health = useLiveHealth(pools)

  return (
    <header className="relative z-30 flex h-12 shrink-0 items-center gap-1 border-b border-white/50 bg-white/45 px-2 backdrop-blur-2xl backdrop-saturate-150 sm:px-3 dark:border-white/10 dark:bg-ink/70">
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

      <div className="ml-auto flex items-center gap-1">
        <div role="status" className="flex items-center">
          {health && !offline && (
            <span title={healthLabel(health, t)} className="inline-flex h-8 items-center gap-2 rounded-full px-2.5 text-xs font-medium text-stone-700 dark:text-stone-300">
              <PulseDot level={health.level} />
              <span className={health.level === 'ok' ? 'sr-only lg:not-sr-only' : 'sr-only sm:not-sr-only'}>{healthLabel(health, t)}</span>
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
      <button type="button" popoverTarget={id} aria-label={label} title={label} className={cx(barButton, 'relative w-9 px-0')}>
        <Icon name="bell" className="size-[18px]" />
        {unseen > 0 && (
          <span
            aria-hidden="true"
            className="absolute top-0.5 right-0.5 grid h-4 min-w-4 place-items-center rounded-full bg-brand-500 px-1 text-[10px] leading-none font-bold text-white shadow-[0_0_8px_rgb(255_0_110/0.8)]"
          >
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
  const bar = useRef<HTMLDivElement>(null)
  useMarkerMotion(bar, value, '[aria-pressed="true"]')
  return (
    <div ref={bar} role="group" aria-label={label} className="isolate grid auto-cols-fr grid-flow-col gap-1 rounded-xl bg-stone-900/5 p-1 ring-1 ring-stone-900/5 dark:bg-black/20 dark:ring-white/10">
      {options.map((o) => (
        <button
          key={o.id}
          type="button"
          aria-pressed={value === o.id}
          onClick={() => onChange(o.id)}
          className={cx(
            'relative flex min-h-11 items-center justify-center gap-1.5 rounded-lg text-sm font-semibold max-[360px]:gap-1 max-[360px]:text-xs',
            value === o.id
              ? 'text-stone-950 dark:text-white'
              : 'text-stone-600 hover:bg-white/50 dark:text-stone-300 dark:hover:bg-white/5',
          )}
        >
          {value === o.id && (
            <span aria-hidden="true" data-ora-marker className="absolute inset-0 -z-10 rounded-[inherit] bg-white shadow-sm ring-1 ring-stone-900/5 dark:bg-white/12 dark:ring-white/15" />
          )}
          {o.icon && <Icon name={o.icon} className={cx('size-4 shrink-0', value === o.id && 'text-brand-700 dark:text-brand-300')} />}
          {o.label}
        </button>
      ))}
    </div>
  )
}

function ControlCenter() {
  const { t, lang, setLang, theme, setTheme } = usePrefs()
  const { user, isAdmin, logout } = useSession()
  const id = useId()
  const panel = useRef<HTMLDivElement>(null)
  const initial = (user.name.trim()[0] ?? '?').toUpperCase()
  const hide = () => panel.current?.hidePopover()
  const actionClass =
    'ora-press flex min-h-11 flex-1 items-center justify-center gap-2 rounded-md px-2 text-sm font-semibold whitespace-nowrap hover:bg-stone-900/5 dark:hover:bg-ora-purple/15'
  const homeActionClass = cx(actionClass, 'max-[380px]:flex-col max-[380px]:gap-1 max-[380px]:px-1 max-[380px]:text-xs')

  const themes: { id: Theme; label: string; icon: IconName }[] = [
    { id: 'light', label: t('Hell', 'Light'), icon: 'sun' },
    { id: 'dark', label: t('Dunkel', 'Dark'), icon: 'moon' },
    { id: 'system', label: t('Auto', 'Auto'), icon: 'monitor' },
  ]

  return (
    <>
      <button
        type="button"
        popoverTarget={id}
        aria-label={t(`Kontrollzentrum – angemeldet als ${user.name}`, `Control centre – signed in as ${user.name}`)}
        title={t('Kontrollzentrum', 'Control centre')}
        className={cx(barButton, 'px-1')}
      >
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
          <Personalization key={user.id} account={user.id} names={wallpaperNames} />
        </div>

        <div className="flex flex-wrap gap-1 border-t border-stone-900/5 px-3 py-1.5 dark:border-ora-purple/15">
          <button
            type="button"
            aria-haspopup="dialog"
            onClick={() => {
              hide()
              navigate('/?edit=home', location.pathname === '/')
            }}
            className={homeActionClass}
          >
            <Icon name="edit" className="size-4" />
            {t('Home anpassen', 'Customize Home')}
          </button>
          {isAdmin && (
            <Link to="/tasks" onClick={hide} className={homeActionClass}>
              <Icon name="cpu" className="size-4" />
              {t('Aufgabenmanager', 'Task manager')}
            </Link>
          )}
        </div>

        <div className="flex flex-wrap gap-2 border-t border-stone-900/5 p-3 dark:border-ora-purple/15">
          <Link to="/me" onClick={hide} className={actionClass}>
            <Icon name="key" className="size-4" />
            {t('Mein Konto', 'My account')}
          </Link>
          <button
            type="button"
            onClick={() => {
              hide()
              void logout()
            }}
            className="ora-press flex min-h-11 flex-1 items-center justify-center gap-2 rounded-md px-2 text-sm font-semibold whitespace-nowrap text-brand-700 hover:bg-brand-500/10 dark:text-brand-300"
          >
            <Icon name="logout" className="size-4" />
            {t('Abmelden', 'Sign out')}
          </button>
          {isAdmin && (
            <button
              type="button"
              onClick={() => {
                hide()
                openPower()
              }}
              className={actionClass}
            >
              <Icon name="power" className="size-4" />
              {t('Ein/Aus', 'Power')}
            </button>
          )}
        </div>
      </div>
    </>
  )
}

/* ---------------------------------------------------------------- Dock */

type DockMenuState = { key: string; x: number; y: number; el: HTMLElement }

function DockItem({
  tile,
  img,
  label,
  active,
  running,
  to,
  href,
  onClick,
  bind,
}: {
  tile?: Pick<SystemApp, 'icon' | 'tile'>
  img?: string
  label: string
  active?: boolean
  running?: boolean
  to?: string
  href?: string
  onClick?: () => void
  bind?: LongPressBind
}) {
  const { t } = usePrefs()
  const cls = 'group relative flex flex-col items-center rounded-lg select-none [-webkit-touch-callout:none]'
  const lift = 'transition-transform duration-200 ease-out motion-safe:group-hover:-translate-y-1 motion-safe:group-hover:scale-110 motion-safe:group-active:scale-95'
  const inner = (
    <>
      {img ? <img src={img} alt="" draggable={false} className={cx('app-tile size-12 shrink-0', lift)} /> : <AppTile app={tile ?? { icon: 'apps', tile: 'violet' }} className={lift} />}
      <span
        aria-hidden="true"
        data-ora-marker
        className={cx(
          'absolute -bottom-1.5 h-1 w-5 rounded-full',
          active ? 'bg-brand-600 dark:bg-brand-400' : running ? 'scale-x-25 bg-stone-500 dark:bg-stone-400' : 'scale-x-0 bg-transparent',
        )}
      />
      <span
        aria-hidden="true"
        className="pointer-events-none absolute -top-11 left-1/2 -translate-x-1/2 rounded-sm bg-stone-900/90 px-2.5 py-1 text-xs font-semibold whitespace-nowrap text-white opacity-0 shadow-lg ring-1 ring-white/10 transition-opacity group-hover:opacity-100 group-focus-visible:opacity-100 dark:bg-stone-800/95"
      >
        {label}
      </span>
    </>
  )
  const name = running && !active ? `${label} – ${t('geöffnet', 'open')}` : label
  if (href)
    return (
      <a href={href} target="_blank" rel="noopener noreferrer" aria-label={`${label} (${t('neuer Tab', 'new tab')})`} draggable={false} className={cls} {...bind}>
        {inner}
      </a>
    )
  if (to)
    return (
      <Link to={to} aria-label={name} data-running={running || undefined} aria-current={active ? 'page' : undefined} draggable={false} className={cls} {...bind}>
        {inner}
      </Link>
    )
  return (
    <button type="button" onClick={onClick} aria-label={name} aria-haspopup="dialog" className={cls}>
      {inner}
    </button>
  )
}

// Offene Fenster, die nicht angeheftet sind, stehen hinten im Dock (wie bei macOS).
function dockEntries(dock: DockModel, open: Map<string, string>) {
  const extra = [...open.keys()].filter((p) => !dock.isPinned(sysKey(p))).flatMap((p) => dock.all.get(sysKey(p)) ?? [])
  return { pinned: dock.pinned, extra }
}

function Dock({ dock, current, open, onLauncher, onMenu }: { dock: DockModel; current?: string; open: Map<string, string>; onLauncher: () => void; onMenu: (m: DockMenuState) => void }) {
  const { t } = usePrefs()
  const list = useRef<HTMLUListElement>(null)
  useMarkerMotion(list, current)
  const press = useLongPress({
    onLong: (key, x, y, el) => onMenu({ key, x, y, el }),
  })
  const { pinned, extra } = dockEntries(dock, open)
  const item = (e: DockEntry) => {
    const path = e.app?.path
    return (
      <li key={e.key}>
        <DockItem
          tile={e.app}
          img={e.img}
          label={e.label}
          href={e.href}
          to={path ? (open.get(path) ?? path) : e.to}
          active={!!path && current === path}
          running={!!path && open.has(path)}
          bind={press.bind(e.key)}
        />
      </li>
    )
  }
  return (
    // Rollt bei vielen Einträgen waagerecht. Der Rollbereich reicht oben über das
    // Dock hinaus, sonst schneidet er die Namen beim Überfahren ab.
    <nav
      aria-label={t('Dock', 'Dock')}
      // Einen nur angeschnittenen Eintrag rollt der Browser bei Tastaturfokus nicht selbst ganz ins Bild.
      onFocus={(e) => e.target.matches(':focus-visible') && e.target.scrollIntoView({ block: 'nearest', inline: 'nearest' })}
      className="pointer-events-none relative z-20 -mt-12 hidden shrink-0 scroll-px-3 overflow-x-auto px-3 pt-14 pb-3 [scrollbar-width:none] md:flex"
    >
      <ul ref={list} className="ora-dock glass pointer-events-auto mx-auto flex w-max shrink-0 items-end gap-1.5 rounded-3xl p-2.5">
        <li>
          <DockItem tile={{ icon: 'grid', tile: 'graphite' }} label={t('Alle Programme', 'All programs')} onClick={onLauncher} />
        </li>
        <li>
          <DockItem tile={desktopApp} label={t('Schreibtisch', 'Desktop')} to="/" active={!current} />
        </li>
        {pinned.length > 0 && <li aria-hidden="true" className="mx-1 h-10 w-px shrink-0 self-center bg-stone-900/15 dark:bg-white/15" />}
        {pinned.map(item)}
        {extra.length > 0 && <li aria-hidden="true" className="mx-1 h-10 w-px shrink-0 self-center bg-stone-900/15 dark:bg-white/15" />}
        {extra.map(item)}
      </ul>
    </nav>
  )
}

// Auf dem Handy: feste Leiste unten mit den wichtigsten Bereichen und „Mehr“.
// Daumengerecht (mind. 56 px hoch) und mit Platz für die Home-Leiste von iOS.
// Ist das Dock angepasst, erscheinen hier seine ersten drei Einträge.
function MobileDock({ dock, current, open, onLauncher, onMenu }: { dock: DockModel; current?: string; open: Map<string, string>; onLauncher: () => void; onMenu: (m: DockMenuState) => void }) {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  const list = useRef<HTMLUListElement>(null)
  useMarkerMotion(list, current)
  const press = useLongPress({
    onLong: (key, x, y, el) => onMenu({ key, x, y, el }),
  })
  const pick = isAdmin ? ['/files', '/apps', '/storage'] : ['/shares', '/me']
  const entries = dock.custom ? dock.pinned.slice(0, 3) : pick.flatMap((p) => dock.all.get(sysKey(p)) ?? [])
  const item = 'ora-press relative flex min-h-14 min-w-0 flex-1 flex-col items-center justify-center gap-0.5 px-1 text-[11px] font-medium select-none [-webkit-touch-callout:none]'
  const on = 'text-brand-600 dark:text-brand-300'
  const off = 'text-stone-600 dark:text-stone-400'
  const mark = <span aria-hidden="true" data-ora-marker className="absolute top-0 h-[3px] w-8 rounded-full bg-current" />
  return (
    <nav
      aria-label={t('Hauptnavigation', 'Main navigation')}
      className="ora-tabs relative z-20 shrink-0 border-t border-white/50 bg-white/85 pb-[env(safe-area-inset-bottom)] backdrop-blur-2xl backdrop-saturate-150 md:hidden dark:border-white/10 dark:bg-card/95"
    >
      <ul ref={list} className="flex">
        <li className="flex min-w-0 flex-1">
          <Link to="/" aria-current={!current ? 'page' : undefined} className={cx(item, !current ? on : off)}>
            {!current && mark}
            <Icon name="home" className="size-6" />
            <span className="max-w-full truncate">{t('Start', 'Home')}</span>
          </Link>
        </li>
        {entries.map((e) => {
          const path = e.app?.path
          const active = !!path && current === path
          const body = (
            <>
              {active && mark}
              {e.app ? <Icon name={e.app.icon} className="size-6" /> : e.img ? <img src={e.img} alt="" draggable={false} className="size-6 rounded-md" /> : <Icon name="apps" className="size-6" />}
              <span className="max-w-full truncate">{e.label}</span>
            </>
          )
          return (
            <li key={e.key} className="flex min-w-0 flex-1">
              {e.href ? (
                <a href={e.href} target="_blank" rel="noopener noreferrer" draggable={false} className={cx(item, off)} {...press.bind(e.key)}>
                  {body}
                </a>
              ) : (
                <Link to={path ? (open.get(path) ?? path) : (e.to ?? '/')} aria-current={active ? 'page' : undefined} draggable={false} className={cx(item, active ? on : off)} {...press.bind(e.key)}>
                  {body}
                </Link>
              )}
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

function Launcher({ open, typing, onClose, dock, running, onAction }: { open: boolean; typing: boolean; onClose: () => void; dock: DockModel; running: Map<string, string>; onAction: (e: DockEntry, id: string) => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  // Klick daneben schließt erst das Kontextmenü – nicht gleich das ganze Startmenü.
  const swallow = useRef(0)
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) {
      // Auf dem Handy bekommt die Suche beim Öffnen keinen Fokus, sonst verdeckt
      // die Bildschirmtastatur sofort die Programme. Mit Strg/⌘ + K schon.
      const input = d.querySelector('input')
      const quiet = !typing && matchMedia('(pointer: coarse)').matches
      if (input) input.disabled = quiet
      d.showModal()
      if (input) input.disabled = false
    }
    if (!open && d.open) d.close()
  }, [open, typing])

  // Die Bildschirmtastatur verkleinert nur den sichtbaren Ausschnitt, nicht die
  // Seite. Das Startmenü folgt ihm, damit Suche und Treffer darüber bleiben.
  useEffect(() => {
    const d = ref.current
    const view = window.visualViewport
    if (!open || !d || !view) return
    const fit = () => {
      const keys = view.scale < 1.01 && window.innerHeight - view.height > 80
      d.style.height = keys ? `${view.height}px` : ''
      d.style.top = keys ? `${view.offsetTop}px` : ''
      d.toggleAttribute('data-keys', keys)
    }
    fit()
    view.addEventListener('resize', fit)
    view.addEventListener('scroll', fit)
    return () => {
      view.removeEventListener('resize', fit)
      view.removeEventListener('scroll', fit)
    }
  }, [open])
  const { t } = usePrefs()

  return (
    <dialog
      ref={ref}
      className="launcher"
      aria-label={t('Alle Programme', 'All programs')}
      // „close“ kommt erst mit dem nächsten Bild. Wer das Startmenü so schnell
      // wieder öffnet, dem darf das späte Ereignis es nicht gleich schließen.
      onCancel={(e) => {
        if (e.target !== e.currentTarget) return
        e.preventDefault()
        onClose()
      }}
      onClose={(e) => {
        if (e.target === e.currentTarget && !e.currentTarget.open) onClose()
      }}
      onClick={(e: MouseEvent<HTMLDialogElement>) => {
        if (Date.now() - swallow.current < 700) return
        const el = e.target as HTMLElement
        if (el === e.currentTarget || el.dataset.close !== undefined) onClose()
      }}
    >
      {open && (
        <LauncherBody
          dialog={ref}
          onClose={onClose}
          dock={dock}
          running={running}
          onAction={onAction}
          onMenuDismiss={() => {
            swallow.current = Date.now()
          }}
        />
      )}
    </dialog>
  )
}

function LauncherBody({
  dialog,
  onClose,
  dock,
  running,
  onAction,
  onMenuDismiss,
}: {
  dialog: RefObject<HTMLDialogElement | null>
  onClose: () => void
  dock: DockModel
  running: Map<string, string>
  onAction: (e: DockEntry, id: string) => void
  onMenuDismiss: () => void
}) {
  const { t, lang } = usePrefs()
  const { logout, isAdmin } = useSession()
  const webApp = useWebApp()
  const [q, setQ] = useState('')
  const [menu, setMenu] = useState<DockMenuState | null>(null)
  const now = useNow()
  const input = useRef<HTMLInputElement>(null)
  const area = useRef<HTMLDivElement>(null)
  const press = useLongPress({
    onLong: (key, x, y, el) => setMenu({ key, x, y, el }),
  })

  const done = () => {
    dialog.current?.close()
    onClose()
  }
  const signOut = () => {
    done()
    void logout()
  }
  const power = () => {
    done()
    openPower()
  }

  const needle = fold(q)
  const ranked = [...dock.all.values()]
    .map((e) => ({ e, score: needle ? rank(needle, e.label, e.desc) : 0 }))
    .filter((x) => x.score < Infinity)
    .sort((a, b) => a.score - b.score)
  const sys = ranked.filter((x) => x.e.app)
  const ext = ranked.filter((x) => !x.e.app)
  const actions: QuickAction[] = [{ icon: 'logout', label: ['Abmelden', 'Sign out'], words: 'ausloggen logout log out', where: t('Dein Konto', 'Your account'), run: signOut }]
  if (isAdmin) actions.push({ icon: 'power', label: ['Neu starten oder herunterfahren', 'Restart or shut down'], words: 'neustart neustarten reboot ausschalten power off', where: t('Ein/Aus', 'Power'), run: power })
  const quick = quickHits(needle, t, dock.all, actions, webApp === 'installed')

  // Oben steht, was am besten passt. Genau diesen Treffer öffnet die Eingabetaste.
  const sections = [
    { id: 'sys' as const, score: sys[0]?.score },
    { id: 'ext' as const, score: ext[0]?.score },
    { id: 'quick' as const, score: quick[0]?.score },
  ].flatMap(({ id, score }) => (score === undefined ? [] : { id, score }))
  sections.sort((a, b) => a.score - b.score)
  const top = needle ? sections[0]?.id : undefined
  const count = sys.length + ext.length + quick.length

  const onEnter = () => {
    if (top === 'quick') {
      const hit = quick[0]
      done()
      hit.run()
      if (hit.to) navigate(hit.to)
      return true
    }
    const first = (top === 'ext' ? ext : top === 'sys' ? sys : ranked)[0]?.e
    if (!first) return false
    if (first.href) window.open(first.href, '_blank', 'noopener')
    else if (first.to) navigate(first.to)
    done()
    return true
  }

  const sel = menu ? dock.all.get(menu.key) : undefined
  const selPath = sel?.app?.path
  const onSelect = (id: string) => {
    if (!sel) return
    if (id === 'open' || id === 'close') done()
    onAction(sel, id)
  }

  return (
    <div
      data-close
      className="flex h-full flex-col items-center pt-[max(0.75rem,env(safe-area-inset-top))] pr-[max(0.75rem,env(safe-area-inset-right))] pb-[max(0.5rem,env(safe-area-inset-bottom))] pl-[max(0.75rem,env(safe-area-inset-left))] in-data-keys:pb-2 md:h-auto md:min-h-full md:py-6 md:[@media(min-height:900px)]:py-12 md:[@media(max-height:500px)]:pt-4"
    >
      <div data-close className={cx('flex w-full shrink-0 items-baseline justify-between gap-3 px-3 pb-2 md:flex-col md:items-center md:gap-2 md:pb-6 [@media(max-height:500px)]:hidden', needle && 'max-md:hidden')}>
        <p data-close className="ora-kicker">
          {longDate(now, lang)}
        </p>
        <p data-close className="font-display text-2xl font-semibold tracking-tight text-stone-900 tabular-nums md:text-5xl dark:text-stone-100">
          {clock(now, lang)}
        </p>
      </div>
      <LauncherBar
        input={input}
        value={q}
        onChange={(v) => {
          setQ(v)
          area.current?.scrollTo(0, 0)
        }}
        onEnter={onEnter}
        onClose={done}
      />
      <p role="status" className="sr-only">
        {needle && (count === 1 ? t('1 Treffer', '1 result') : t(`${count} Treffer`, `${count} results`))}
      </p>

      {/* Auf dem Handy rollt nur dieser Teil; kurze Trefferlisten liegen unten beim Daumen. */}
      <div ref={area} data-close data-browse={!needle || undefined} className="scroll-thin flex min-h-0 w-full max-w-4xl flex-1 flex-col overflow-y-auto overscroll-contain pb-3 md:mt-6 md:flex-none md:overflow-visible md:pb-0 min-[74rem]:max-w-6xl">
        <div data-close className="mt-auto space-y-5 pt-1 md:mt-0 md:pt-0 md:[@media(min-height:900px)]:space-y-8">
          {sections.map(({ id }) =>
            id === 'quick' ? (
              <QuickList key={id} hits={quick} best={top === id ? quick[0] : undefined} onPick={done} />
            ) : (
              <HitGrid
                key={id}
                title={id === 'sys' ? t('Programme', 'Programs') : t('Deine Apps', 'Your apps')}
                hits={(id === 'sys' ? sys : ext).map((x) => x.e)}
                best={top === id ? (id === 'sys' ? sys : ext)[0].e.key : undefined}
                onPick={done}
                dock={dock}
                bind={press.bind}
              />
            ),
          )}
          {count === 0 && <p className="py-10 text-center text-stone-600 dark:text-stone-300">{t('Nichts gefunden. Versuch es mit einem anderen Wort.', 'Nothing found. Try another word.')}</p>}
          <p data-close className={cx('text-center text-xs text-stone-600 dark:text-stone-400', needle && 'max-md:hidden')}>
            <span className="pointer-coarse:hidden">{t('Tipp: Rechtsklick oder lange drücken – zum Anheften im Dock.', 'Tip: right-click or long-press to keep a program in the Dock.')}</span>
            <span className="hidden pointer-coarse:inline">{t('Tipp: Programm lange drücken – zum Anheften im Dock.', 'Tip: long-press a program to keep it in the Dock.')}</span>
          </p>
          <div data-close className={cx('flex flex-wrap justify-center gap-2 pt-2', needle && 'max-md:hidden')}>
            <Link to="/" onClick={done} className="glass ora-press inline-flex min-h-11 items-center gap-2 rounded-md px-4 text-sm font-semibold hover:ring-ora-purple/60">
              <Icon name="home" className="size-4" />
              {t('Schreibtisch zeigen', 'Show desktop')}
            </Link>
            {dock.custom && (
              <button type="button" onClick={() => dock.reset()} className="glass ora-press inline-flex min-h-11 items-center gap-2 rounded-md px-4 text-sm font-semibold">
                <Icon name="undo" className="size-4" />
                {t('Dock zurücksetzen', 'Reset Dock')}
              </button>
            )}
            <button
              type="button"
              onClick={signOut}
              className="glass ora-press inline-flex min-h-11 items-center gap-2 rounded-md px-4 text-sm font-semibold text-brand-700 dark:text-brand-300"
            >
              <Icon name="logout" className="size-4" />
              {t('Abmelden', 'Sign out')}
            </button>
            {isAdmin && (
              <button
                type="button"
                onClick={power}
                className="glass ora-press inline-flex min-h-11 items-center gap-2 rounded-md px-4 text-sm font-semibold"
              >
                <Icon name="power" className="size-4" />
                {t('Ein/Aus', 'Power')}
              </button>
            )}
          </div>
        </div>
      </div>
      {menu && sel && (
        <TileMenu
          x={menu.x}
          y={menu.y}
          title={sel.label}
          subtitle={dock.isPinned(sel.key) ? t('Im Dock', 'In the Dock') : undefined}
          items={dockMenu(t, dock, sel, {
            running: !!selPath && running.has(selPath),
            where: 'launcher',
          })}
          onSelect={onSelect}
          container={menu.el.closest('dialog')}
          onClose={(refocus) => {
            const el = menu.el
            setMenu(null)
            if (refocus && el.isConnected) el.focus()
            else if (!refocus) onMenuDismiss()
          }}
        />
      )}
    </div>
  )
}

function HitGrid({ title, hits, best, onPick, dock, bind }: { title: string; hits: DockEntry[]; best?: string; onPick: () => void; dock: DockModel; bind: (key: string) => LongPressBind }) {
  const { t } = usePrefs()
  const tileCls =
    'ora-press group relative flex flex-col items-center gap-2 rounded-lg px-1.5 py-2.5 text-center ring-1 select-none md:py-3 [-webkit-touch-callout:none] hover:bg-white/50 focus-visible:bg-white/50 dark:hover:bg-ora-purple/10 dark:hover:ring-ora-purple/30 dark:focus-visible:bg-ora-purple/10'
  return (
    <section>
      <h2 className="ora-kicker mb-2 px-3">{title}</h2>
      <ul className="ora-hits grid grid-cols-3 gap-1 sm:grid-cols-4 md:grid-cols-5 min-[74rem]:grid-cols-7">
        {hits.map((h) => {
          const icon = h.img ? (
            <img src={h.img} alt="" draggable={false} className="app-tile size-16 shrink-0 transition-transform motion-safe:group-hover:scale-105" />
          ) : (
            <AppTile app={h.app ?? { icon: 'apps', tile: 'violet' }} size="lg" className="transition-transform motion-safe:group-hover:scale-105" />
          )
          const pinned = dock.isPinned(h.key)
          const cls = cx(tileCls, h.key === best ? bestCls : 'ring-transparent')
          const body = (
            <>
              {icon}
              {pinned && <span aria-hidden="true" className="absolute top-2 right-2 size-1.5 rounded-full bg-stone-500 dark:bg-stone-400" />}
              <span className="line-clamp-3 w-full text-sm leading-tight font-semibold wrap-break-word text-balance hyphens-auto md:line-clamp-2">{h.label}</span>
              {pinned && <span className="sr-only"> ({t('im Dock', 'in the Dock')})</span>}
            </>
          )
          return (
            <li key={h.key}>
              {h.href ? (
                <a href={h.href} target="_blank" rel="noopener noreferrer" onClick={onPick} title={h.desc} draggable={false} className={cls} {...bind(h.key)}>
                  {body}
                  <span className="sr-only"> ({h.desc})</span>
                </a>
              ) : (
                <Link to={h.to ?? '/'} onClick={onPick} title={h.desc} draggable={false} className={cls} {...bind(h.key)}>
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
