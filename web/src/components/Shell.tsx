// Die Desktop-Oberfläche von oraOS: obere Leiste, Dock, Fenster und Startmenü.
// Jeder Bereich (Speicher, Freigaben, …) öffnet sich als eigenes Fenster;
// geöffnete Fenster bleiben erhalten, bis man sie schließt.
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent, type ReactNode, type RefObject, type ToggleEvent } from 'react'
import type { S } from '../api/client'
import { appForPath, type SystemApp } from '../lib/apps'
import { dockMenu, sysKey, useDock, type Dock as DockModel, type DockEntry } from '../lib/dock'
import { useEvents } from '../lib/events'
import { usePrefs, wallpapers, type Theme, type Wallpaper as WallpaperName } from '../lib/prefs'
import { Link, navigate, useHref } from '../lib/router'
import { useSession } from '../lib/session'
import { useApi } from '../lib/useApi'
import { useLongPress, type LongPressBind } from '../lib/useLongPress'
import { reloadUi, useUiStale, useUiWatch } from '../lib/uiVersion'
import { clock, longDate, shortDate, useNow } from '../lib/useNow'
import { dateTime } from '../lib/format'
import { levelTone } from '../lib/labels'
import { useHomePools, useLiveStats, type Level } from '../lib/liveStats'
import { DashboardPage } from '../pages/Dashboard'
import { AppTile } from './AppIcon'
import { Icon, type IconName } from './icons'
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

      <TopBar title={title} pools={pools.data?.pools} onLauncher={() => setLauncher(true)} />
      <UpdateBanner />

      <main className="relative min-h-0 flex-1">
        <Desktop active={!current}>
          <DashboardPage apps={installed} pools={pools} />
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
              {render(w.path, installed.data?.apps)}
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
      <Dock dock={dock} current={current?.path} open={openPaths} onLauncher={() => setLauncher(true)} onMenu={setMenu} />
      <MobileDock dock={dock} current={current?.path} open={openPaths} onLauncher={() => setLauncher(true)} onMenu={setMenu} />
      <PowerHost />
      <Launcher open={launcher} onClose={() => setLauncher(false)} dock={dock} running={openPaths} onAction={runDock} />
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
    <div ref={ref} id={active ? 'content' : undefined} tabIndex={-1} hidden={!active} className="scroll-thin absolute inset-0 animate-fade-in overflow-y-auto outline-none">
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
          <WinButton icon={maxed ? 'restore' : 'maximize'} label={maxed ? t('Verkleinern', 'Restore') : t('Maximieren', 'Maximise')} onClick={onMax} desktopOnly />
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

function TopBar({ title, pools, onLauncher }: { title: string; pools?: S['Pool'][]; onLauncher: () => void }) {
  const { t, lang } = usePrefs()
  const { isAdmin } = useSession()
  const now = useNow()
  const [offline, setOffline] = useState(false)
  useEvents(['ws.open', 'ws.closed'], (m) => setOffline(m.type === 'ws.closed'))
  const live = useLiveStats(pools)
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

const sweep: Record<Level, string> = {
  ok: 'via-brand-500',
  warn: 'via-[#ffb000]',
  crit: 'via-ora-orange',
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
      <button type="button" popoverTarget={id} aria-label={label} title={label} className={cx(barButton, 'relative w-9 justify-center px-0')}>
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
        className={cx(
          'absolute -bottom-1.5 h-1 rounded-full transition-[width,background-color] duration-300',
          active ? 'w-5 bg-stone-700 dark:bg-stone-200' : running ? 'w-1 bg-stone-500 dark:bg-stone-400' : 'w-0 bg-transparent',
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
      <Link to={to} aria-label={name} aria-current={active ? 'page' : undefined} draggable={false} className={cls} {...bind}>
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
    <nav aria-label={t('Dock', 'Dock')} className="relative z-20 hidden shrink-0 justify-center px-3 pt-2 pb-3 md:flex">
      <ul className="glass flex max-w-full items-end gap-1.5 overflow-x-auto rounded-xl p-2 [scrollbar-width:none]">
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
  const press = useLongPress({
    onLong: (key, x, y, el) => onMenu({ key, x, y, el }),
  })
  const pick = isAdmin ? ['/files', '/apps', '/storage'] : ['/shares', '/me']
  const entries = dock.custom ? dock.pinned.slice(0, 3) : pick.flatMap((p) => dock.all.get(sysKey(p)) ?? [])
  const item = 'ora-press relative flex min-h-14 min-w-0 flex-1 flex-col items-center justify-center gap-0.5 px-1 text-[11px] font-medium select-none [-webkit-touch-callout:none]'
  const on = 'text-brand-600 dark:text-brand-300'
  const off = 'text-stone-600 dark:text-stone-400'
  const mark = <span aria-hidden="true" className="absolute top-0 h-0.5 w-8 rounded-full bg-current" />
  return (
    <nav
      aria-label={t('Hauptnavigation', 'Main navigation')}
      className="relative z-20 shrink-0 border-t border-white/50 bg-white/70 pb-[env(safe-area-inset-bottom)] backdrop-blur-2xl backdrop-saturate-150 md:hidden dark:border-ora-purple/20 dark:bg-ink/85"
    >
      <ul className="flex">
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

function Launcher({ open, onClose, dock, running, onAction }: { open: boolean; onClose: () => void; dock: DockModel; running: Map<string, string>; onAction: (e: DockEntry, id: string) => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  // Klick daneben schließt erst das Kontextmenü – nicht gleich das ganze Startmenü.
  const swallow = useRef(0)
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
  const { t } = usePrefs()
  const { logout, isAdmin } = useSession()
  const [q, setQ] = useState('')
  const [menu, setMenu] = useState<DockMenuState | null>(null)
  const now = useNow()
  const { lang } = usePrefs()
  const press = useLongPress({
    onLong: (key, x, y, el) => setMenu({ key, x, y, el }),
  })

  const entries = [...dock.all.values()]
  const needle = q.trim().toLowerCase()
  const match = (h: DockEntry) => !needle || h.label.toLowerCase().includes(needle) || h.desc.toLowerCase().includes(needle)
  const sysHits = entries.filter((e) => e.app && match(e))
  const extHits = entries.filter((e) => !e.app && match(e))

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

  const sel = menu ? dock.all.get(menu.key) : undefined
  const selPath = sel?.app?.path
  const onSelect = (id: string) => {
    if (!sel) return
    if (id === 'open' || id === 'close') done()
    onAction(sel, id)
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
        <kbd className="hidden rounded-sm bg-stone-900/5 px-1.5 py-0.5 font-mono text-xs text-stone-500 ring-1 ring-stone-900/10 sm:inline dark:bg-white/[0.04] dark:text-stone-400 dark:ring-ora-purple/30">
          Esc
        </kbd>
      </label>

      <div data-close className="mt-8 w-full max-w-3xl animate-fade-in space-y-8">
        {sysHits.length > 0 && <HitGrid title={t('Programme', 'Programs')} hits={sysHits} onPick={done} dock={dock} bind={press.bind} />}
        {extHits.length > 0 && <HitGrid title={t('Deine Apps', 'Your apps')} hits={extHits} onPick={done} dock={dock} bind={press.bind} />}
        {sysHits.length === 0 && extHits.length === 0 && (
          <p className="py-10 text-center text-stone-600 dark:text-stone-300">{t('Nichts gefunden. Versuch es mit einem anderen Wort.', 'Nothing found. Try another word.')}</p>
        )}
        <p data-close className="text-center text-xs text-stone-600 dark:text-stone-400">
          {t('Tipp: Rechtsklick oder lange drücken – zum Anheften im Dock.', 'Tip: right-click or long-press to keep a program in the Dock.')}
        </p>
        <div data-close className="flex flex-wrap justify-center gap-2 pt-2">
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
            onClick={() => {
              done()
              void logout()
            }}
            className="glass ora-press inline-flex min-h-11 items-center gap-2 rounded-md px-4 text-sm font-semibold text-brand-700 dark:text-brand-300"
          >
            <Icon name="logout" className="size-4" />
            {t('Abmelden', 'Sign out')}
          </button>
          {isAdmin && (
            <button
              type="button"
              onClick={() => {
                done()
                openPower()
              }}
              className="glass ora-press inline-flex min-h-11 items-center gap-2 rounded-md px-4 text-sm font-semibold"
            >
              <Icon name="power" className="size-4" />
              {t('Ein/Aus', 'Power')}
            </button>
          )}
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

function HitGrid({ title, hits, onPick, dock, bind }: { title: string; hits: DockEntry[]; onPick: () => void; dock: DockModel; bind: (key: string) => LongPressBind }) {
  const { t } = usePrefs()
  const tileCls =
    'ora-press group relative flex flex-col items-center gap-2 rounded-lg p-3 text-center ring-1 ring-transparent select-none [-webkit-touch-callout:none] hover:bg-white/50 focus-visible:bg-white/50 dark:hover:bg-ora-purple/10 dark:hover:ring-ora-purple/30 dark:focus-visible:bg-ora-purple/10'
  return (
    <section>
      <h2 className="ora-kicker mb-2 px-3">{title}</h2>
      <ul className="grid grid-cols-3 gap-1 sm:grid-cols-4 md:grid-cols-5">
        {hits.map((h) => {
          const icon = h.img ? (
            <img src={h.img} alt="" draggable={false} className="app-tile size-16 shrink-0 transition-transform motion-safe:group-hover:scale-105" />
          ) : (
            <AppTile app={h.app ?? { icon: 'apps', tile: 'violet' }} size="lg" className="transition-transform motion-safe:group-hover:scale-105" />
          )
          const pinned = dock.isPinned(h.key)
          const body = (
            <>
              {icon}
              {pinned && <span aria-hidden="true" className="absolute top-2 right-2 size-1.5 rounded-full bg-stone-500 dark:bg-stone-400" />}
              <span className="line-clamp-2 w-full text-sm leading-tight font-semibold wrap-break-word hyphens-auto">{h.label}</span>
              {pinned && <span className="sr-only"> ({t('im Dock', 'in the Dock')})</span>}
            </>
          )
          return (
            <li key={h.key}>
              {h.href ? (
                <a href={h.href} target="_blank" rel="noopener noreferrer" onClick={onPick} title={h.desc} draggable={false} className={tileCls} {...bind(h.key)}>
                  {body}
                  <span className="sr-only"> ({h.desc})</span>
                </a>
              ) : (
                <Link to={h.to ?? '/'} onClick={onPick} title={h.desc} draggable={false} className={tileCls} {...bind(h.key)}>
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
