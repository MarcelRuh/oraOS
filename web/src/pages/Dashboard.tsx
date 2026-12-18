// Startseite: links Widgets (Uhr, System, Speicher, Netzwerk), rechts Suche und
// alle Programme samt installierter Apps – darunter die letzten Meldungen.
import { useId, useState, type ReactNode } from 'react'
import type { S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { useSession } from '../lib/session'
import { Link, navigate } from '../lib/router'
import { bytes, dateTime, duration, percent, rate } from '../lib/format'
import { appState, levelTone, poolHealth } from '../lib/labels'
import { appIconUrl } from '../lib/appIcon'
import { appsFor } from '../lib/apps'
import { clock, longDate, useNow } from '../lib/useNow'
import { Alert, Badge, Bar, Input, cx } from '../components/ui'
import { AppTile } from '../components/AppIcon'
import { Icon, type IconName } from '../components/icons'

type T = (de: string, en: string) => string
type Stats = S['SystemStats']
type Sample = { rx: number; tx: number }
type Live = { s?: Stats; hist: Sample[]; error: string }

// so viele Messpunkte zeigt der Netzwerk-Verlauf
const HISTORY = 40

// virtuelle Netzwerkkarten (Docker, VPN …) zählen nicht mit
const virtualNic = /^(lo|veth|docker|br-|virbr|tap|tun)/
const nics = (s: Stats) => s.net.filter((n) => !virtualNic.test(n.name))

function sample(s: Stats): Sample {
  return nics(s).reduce((a, n) => ({ rx: a.rx + n.rxBytesPerSec, tx: a.tx + n.txBytesPerSec }), { rx: 0, tx: 0 })
}

// Live-Werte einmal für alle Widgets: erster Stand per API, danach über den Ereignis-Kanal.
function useLiveStats(): Live {
  const initial = useApi<Stats>('/system/stats')
  const [live, setLive] = useState<Stats>()
  const [hist, setHist] = useState<Sample[]>([])
  useEvents(['stats'], (m) => {
    const s = m.data as Stats
    setLive(s)
    setHist((h) => [...h.slice(-(HISTORY - 1)), sample(s)])
  })
  const s = live ?? initial.data
  return { s, hist: hist.length || !s ? hist : [sample(s)], error: initial.error }
}

/* ---------------------------------------------------------------- Bausteine */

function Widget({ title, icon, action, children, className }: { title: string; icon: IconName; action?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <section className={cx('glass rounded-xl p-4 sm:p-5', className)}>
      <header className="mb-4 flex items-center justify-between gap-2">
        <h2 className="flex items-center gap-2 text-sm font-semibold tracking-tight">
          <Icon name={icon} className="size-4 text-brand-600 drop-shadow-[0_0_6px_rgb(255_0_110/0.5)] dark:text-brand-400" />
          {title}
        </h2>
        {action}
      </header>
      {children}
    </section>
  )
}

function WidgetLink({ to, children }: { to: string; children: ReactNode }) {
  return (
    <Link to={to} className="rounded text-xs font-semibold text-brand-700 hover:underline dark:text-brand-400">
      {children}
    </Link>
  )
}

function Fact({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-lg bg-stone-900/[0.04] px-3 py-2 dark:bg-white/[0.04]">
      <dt className="text-xs text-stone-500 dark:text-stone-400">{label}</dt>
      <dd className="truncate font-semibold tabular-nums">{value}</dd>
    </div>
  )
}

// Ringanzeige 0–100 % mit Verlauf; ab 80 % gelb, ab 90 % rot.
function Ring({ value, label, sub }: { value: number; label: string; sub?: string }) {
  const id = 'r' + useId().replace(/[^a-zA-Z0-9_-]/g, '')
  const v = Math.max(0, Math.min(100, value))
  const r = 30
  const c = 2 * Math.PI * r
  const [from, to] = v >= 90 ? ['#ff5400', '#ff006e'] : v >= 80 ? ['#ffd60a', '#ff5400'] : ['#ff006e', '#8338ec']
  return (
    <div className="flex min-w-0 flex-col items-center gap-1.5 text-center">
      <div className="relative size-24">
        <svg viewBox="0 0 72 72" className="size-full -rotate-90" role="img" aria-label={`${label}: ${Math.round(v)} %`}>
          <defs>
            <linearGradient id={id} x1="0" y1="0" x2="1" y2="1">
              <stop offset="0" stopColor={from} />
              <stop offset="1" stopColor={to} />
            </linearGradient>
          </defs>
          <circle cx="36" cy="36" r={r} fill="none" strokeWidth="6" className="stroke-stone-900/10 dark:stroke-white/[0.07]" />
          {v > 0 && (
            <circle
              cx="36"
              cy="36"
              r={r}
              fill="none"
              strokeWidth="6"
              strokeLinecap="round"
              stroke={`url(#${id})`}
              strokeDasharray={`${((c * v) / 100).toFixed(2)} ${c.toFixed(2)}`}
              className="drop-shadow-[0_0_5px_rgb(255_0_110/0.55)] transition-[stroke-dasharray] duration-700"
            />
          )}
        </svg>
        <span className="absolute inset-0 grid place-items-center font-display text-xl font-bold tabular-nums" aria-hidden="true">
          <span>
            {Math.round(v)}
            <span className="text-xs">%</span>
          </span>
        </span>
      </div>
      <p className="text-sm font-semibold">{label}</p>
      {sub && <p className="w-full truncate text-xs text-stone-500 tabular-nums dark:text-stone-400">{sub}</p>}
    </div>
  )
}

// Linie über die letzten Messpunkte, neuester rechts.
function points(vals: number[], max: number): string {
  const step = 100 / (HISTORY - 1)
  const off = 100 - (vals.length - 1) * step
  return vals.map((v, i) => `${(off + i * step).toFixed(2)},${(31 - (v / max) * 27).toFixed(2)}`).join(' ')
}

function NetChart({ hist }: { hist: Sample[] }) {
  const max = Math.max(64 * 1024, ...hist.map((h) => Math.max(h.rx, h.tx)))
  const rx = hist.map((h) => h.rx)
  const tx = hist.map((h) => h.tx)
  const start = (100 - (hist.length - 1) * (100 / (HISTORY - 1))).toFixed(2)
  return (
    <svg viewBox="0 0 100 32" preserveAspectRatio="none" className="h-16 w-full" aria-hidden="true">
      {[8, 16, 24].map((y) => (
        <line key={y} x1="0" x2="100" y1={y} y2={y} strokeWidth="1" strokeDasharray="2 3" vectorEffect="non-scaling-stroke" className="stroke-stone-900/10 dark:stroke-white/[0.07]" />
      ))}
      {hist.length > 1 && (
        <>
          <polygon points={`${start},32 ${points(rx, max)} 100,32`} className="fill-ora-cyan/15" />
          <polyline points={points(rx, max)} fill="none" strokeWidth="1.75" strokeLinejoin="round" vectorEffect="non-scaling-stroke" className="stroke-ora-cyan" />
          <polyline points={points(tx, max)} fill="none" strokeWidth="1.75" strokeLinejoin="round" vectorEffect="non-scaling-stroke" className="stroke-brand-500" />
        </>
      )}
    </svg>
  )
}

/* ---------------------------------------------------------------- Widgets */

function greeting(h: number, t: T): string {
  if (h >= 5 && h < 11) return t('Guten Morgen', 'Good morning')
  if (h >= 11 && h < 18) return t('Hallo', 'Hello')
  return t('Guten Abend', 'Good evening')
}

function ClockWidget() {
  const { t, lang } = usePrefs()
  const { user } = useSession()
  const now = useNow()
  const info = useApi<S['SystemInfo']>('/system/info')
  return (
    <section className="glass relative overflow-hidden rounded-xl p-5">
      <span aria-hidden="true" className="pointer-events-none absolute -top-20 -right-16 size-48 rounded-full bg-ora-purple/30 blur-3xl" />
      <span aria-hidden="true" className="pointer-events-none absolute -bottom-24 -left-10 size-40 rounded-full bg-brand-500/20 blur-3xl" />
      <div className="relative">
        <p className="font-display text-5xl font-bold tracking-wide tabular-nums">
          <time dateTime={now.toISOString()}>{clock(now, lang)}</time>
        </p>
        <p className="mt-1 text-sm font-semibold text-stone-700 dark:text-stone-300">{longDate(now, lang)}</p>
        <h1 className="mt-5 text-xl font-bold tracking-tight text-balance">
          {greeting(now.getHours(), t)}, {user.name}
        </h1>
        {info.data && (
          <p className="mt-1 flex items-center gap-1.5 text-xs text-stone-500 dark:text-stone-400">
            <Icon name="server" className="size-3.5" />
            <span className="truncate">
              {info.data.hostname} · oraOS {info.data.version}
            </span>
          </p>
        )}
      </div>
    </section>
  )
}

function SystemWidget({ live }: { live: Live }) {
  const { t, lang } = usePrefs()
  const { isAdmin } = useSession()
  const { s } = live
  const title = t('System', 'System')
  const action = isAdmin ? <WidgetLink to="/system">{t('Details', 'Details')}</WidgetLink> : undefined
  if (!s)
    return (
      <Widget title={title} icon="cpu" action={action}>
        <p className="text-sm text-stone-500">{live.error || '…'}</p>
      </Widget>
    )
  const memPct = s.memTotalBytes > 0 ? (s.memUsedBytes / s.memTotalBytes) * 100 : 0
  const hottest = s.temps.length > 0 ? Math.round(Math.max(...s.temps.map((x) => x.celsius))) : undefined
  return (
    <Widget title={title} icon="cpu" action={action}>
      <div className="grid grid-cols-2 gap-3">
        <Ring value={s.cpuPercent} label={t('Prozessor', 'CPU')} sub={`${t('Last', 'Load')} ${(s.load[0] ?? 0).toFixed(2)}`} />
        <Ring value={memPct} label={t('Arbeitsspeicher', 'Memory')} sub={`${bytes(s.memUsedBytes, lang)} / ${bytes(s.memTotalBytes, lang)}`} />
      </div>
      <dl className="mt-4 grid grid-cols-2 gap-2 text-sm">
        <Fact label={t('Läuft seit', 'Uptime')} value={duration(s.uptimeSeconds, lang)} />
        {hottest !== undefined ? (
          <Fact label={t('Temperatur', 'Temperature')} value={`${hottest} °C`} />
        ) : (
          <Fact label={t('Last (15 Min.)', 'Load (15 min)')} value={(s.load[2] ?? 0).toFixed(2)} />
        )}
      </dl>
    </Widget>
  )
}

function StorageRow({ icon, name, used, size, free, badge, note }: { icon: IconName; name: string; used: number; size: number; free: number; badge?: ReactNode; note?: string }) {
  const { t, lang } = usePrefs()
  return (
    <li className="space-y-1.5">
      <div className="flex items-center justify-between gap-2">
        <span className="flex min-w-0 items-center gap-2 font-medium">
          <Icon name={icon} className="size-4 shrink-0 text-stone-500 dark:text-stone-400" />
          <span className="truncate">{name}</span>
        </span>
        {badge}
      </div>
      <Bar value={used} max={size} label={t(`Belegung ${name}`, `Usage ${name}`)} />
      <p className="text-xs text-stone-500 tabular-nums dark:text-stone-400">
        {t(`${bytes(free, lang)} frei von ${bytes(size, lang)}`, `${bytes(free, lang)} free of ${bytes(size, lang)}`)}
        {note && ` · ${note}`}
      </p>
    </li>
  )
}

function StorageWidget() {
  const { t, lang } = usePrefs()
  const pools = useApi<{ pools: S['Pool'][]; zfsAvailable: boolean }>('/pools')
  const roots = useApi<{ roots: S['FileRoot'][] }>('/files/roots')
  useEvents(['pool.changed'], () => {
    void pools.reload()
    void roots.reload()
  })
  const list = pools.data?.pools ?? []
  const sys = roots.data?.roots.find((r) => r.kind === 'system' && r.totalBytes > 0)
  const size = list.reduce((a, p) => a + p.sizeBytes, 0) + (sys?.totalBytes ?? 0)
  const free = list.reduce((a, p) => a + p.freeBytes, 0) + (sys?.availableBytes ?? 0)
  return (
    <Widget title={t('Speicher', 'Storage')} icon="storage" action={<WidgetLink to="/storage">{t('Verwalten', 'Manage')}</WidgetLink>}>
      {(pools.error || roots.error) && <Alert tone="crit">{pools.error || roots.error}</Alert>}
      {size > 0 && (
        <p className="mb-4 flex flex-wrap items-baseline gap-x-1.5">
          <span className="font-display text-2xl font-bold tabular-nums">{bytes(size - free, lang)}</span>
          <span className="text-sm text-stone-500 dark:text-stone-400">
            {t(`von ${bytes(size, lang)} belegt`, `of ${bytes(size, lang)} used`)}
          </span>
        </p>
      )}
      <ul className="space-y-4">
        {sys && <StorageRow icon="disk" name={t('Systemplatte', 'System disk')} used={sys.totalBytes - sys.availableBytes} size={sys.totalBytes} free={sys.availableBytes} />}
        {list.map((p) => {
          const h = poolHealth(p.health, t)
          const scan =
            p.scan?.state === 'scanning'
              ? `${p.scan.function === 'scrub' ? t('Prüfung', 'Scrub') : t('Wiederherstellung', 'Resilver')} ${percent(p.scan.progress * 100, lang)}`
              : undefined
          return (
            <StorageRow
              key={p.name}
              icon="storage"
              name={p.name}
              used={p.capacityPercent}
              size={100}
              free={p.freeBytes}
              note={scan}
              badge={h.tone === 'ok' ? undefined : <Badge tone={h.tone}>{h.text}</Badge>}
            />
          )
        })}
      </ul>
      {pools.data && list.length === 0 && (
        <Link
          to="/storage"
          className="mt-4 flex items-center gap-2 rounded-lg border border-dashed border-ora-purple/40 px-3 py-2.5 text-sm font-medium text-brand-700 hover:bg-ora-purple/10 dark:text-brand-400"
        >
          <Icon name="plus" className="size-4" />
          {t('Speicherbereich für Daten einrichten', 'Set up a storage pool for data')}
        </Link>
      )}
    </Widget>
  )
}

function NetworkWidget({ live }: { live: Live }) {
  const { t, lang } = usePrefs()
  const { s, hist } = live
  if (!s) return null
  const list = nics(s)
  const now = hist[hist.length - 1] ?? { rx: 0, tx: 0 }
  return (
    <Widget title={t('Netzwerk', 'Network')} icon="network">
      <div className="grid grid-cols-2 gap-2">
        <div>
          <p className="flex items-center gap-1.5 text-xs text-stone-500 dark:text-stone-400">
            <span className="size-2 rounded-full bg-ora-cyan shadow-[0_0_6px_rgb(58_134_255/0.8)]" />
            {t('Empfangen', 'Received')}
          </p>
          <p className="font-semibold tabular-nums">↓ {rate(now.rx, lang)}</p>
        </div>
        <div>
          <p className="flex items-center gap-1.5 text-xs text-stone-500 dark:text-stone-400">
            <span className="size-2 rounded-full bg-brand-500 shadow-[0_0_6px_rgb(255_0_110/0.8)]" />
            {t('Gesendet', 'Sent')}
          </p>
          <p className="font-semibold tabular-nums">↑ {rate(now.tx, lang)}</p>
        </div>
      </div>
      <div className="mt-3">
        <NetChart hist={hist} />
      </div>
      {list.length > 0 && (
        <ul className="mt-3 space-y-1 border-t border-stone-900/10 pt-3 text-xs dark:border-white/10">
          {list.map((n) => (
            <li key={n.name} className="flex items-center justify-between gap-3">
              <span className="font-semibold">{n.name}</span>
              <span className="truncate font-mono text-stone-500 dark:text-stone-400">{n.addresses?.find((a) => a.includes('.')) ?? n.addresses?.[0] ?? '–'}</span>
            </li>
          ))}
        </ul>
      )}
    </Widget>
  )
}

/* ---------------------------------------------------------------- Programme */

const tileCls =
  'ora-press flex h-full flex-col items-center gap-2 rounded-xl px-0 py-2 text-center @md:px-1 transition-colors hover:bg-white/60 focus-visible:outline-2 focus-visible:outline-brand-500 dark:hover:bg-white/[0.05]'
const labelCls = 'line-clamp-2 w-full text-[11px] leading-tight font-semibold hyphens-auto @md:text-xs @xl:text-sm'

const stateDot: Record<S['App']['state'], string> = {
  running: 'bg-ora-green shadow-[0_0_6px_rgb(6_214_160/0.9)]',
  stopped: 'bg-stone-400',
  error: 'bg-red-500',
  partial: 'bg-ora-yellow',
  installing: 'bg-ora-yellow animate-pulse',
  updating: 'bg-ora-yellow animate-pulse',
  removing: 'bg-ora-yellow animate-pulse',
}

function InstalledTile({ app }: { app: S['App'] }) {
  const { t } = usePrefs()
  const img = appIconUrl(app)
  const st = appState(app.state, t)
  const open = app.state === 'running' && app.webUrl
  const body = (
    <>
      <span className="relative grid size-16 shrink-0 place-items-center rounded-[22%] bg-white p-2.5 shadow-[0_8px_20px_-10px_rgb(40_20_80/0.5)] ring-1 ring-stone-900/10 @3xl:size-18 dark:bg-[#14141f] dark:ring-ora-purple/30">
        {img ? <img src={img} alt="" loading="lazy" className="size-full object-contain" /> : <span className="font-display text-2xl font-bold text-brand-500">{app.name.slice(0, 1).toUpperCase()}</span>}
        <span className={cx('absolute -right-1 -bottom-1 size-3.5 rounded-full ring-2 ring-white dark:ring-ink', stateDot[app.state])} />
      </span>
      <span className={labelCls}>{app.name}</span>
      {app.state !== 'running' && <span className="-mt-1.5 text-[11px] text-stone-500 dark:text-stone-400">{st.text}</span>}
    </>
  )
  const hint = open ? t(`${app.name} öffnen (neuer Tab)`, `Open ${app.name} (new tab)`) : `${app.name} – ${st.text}`
  return open ? (
    <a href={app.webUrl} target="_blank" rel="noreferrer" className={tileCls} title={hint}>
      {body}
    </a>
  ) : (
    <Link to="/apps?view=installed" className={tileCls} title={hint}>
      {body}
    </Link>
  )
}

function Launchpad() {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  const [search, setSearch] = useState('')
  const apps = useApi<{ apps: S['App'][] }>(isAdmin ? '/apps' : null)
  useEvents(['apps.changed'], () => void apps.reload())
  const q = search.trim().toLocaleLowerCase()
  const hit = (...xs: string[]) => !q || xs.some((x) => x.toLocaleLowerCase().includes(q))
  const sys = appsFor(isAdmin).filter((a) => hit(a.de, a.en, a.descDe, a.descEn))
  const installed = (apps.data?.apps ?? []).filter((a) => hit(a.name, a.catalogId ?? ''))
  const count = sys.length + installed.length

  // Enter öffnet den einzigen Treffer
  const openOnly = () => {
    if (count !== 1) return
    if (sys[0]) navigate(sys[0].path)
    else if (installed[0].state === 'running' && installed[0].webUrl) window.open(installed[0].webUrl, '_blank', 'noopener')
    else navigate('/apps?view=installed')
  }

  return (
    <section aria-labelledby="home-apps" className="@container space-y-4">
      <div className="glass relative rounded-xl">
        <Icon name="search" className="pointer-events-none absolute top-1/2 left-4 size-5 -translate-y-1/2 text-stone-400" />
        <Input
          type="search"
          className="min-h-12! rounded-xl! border-transparent! bg-transparent! pl-12 text-base"
          placeholder={t('Programme und Apps durchsuchen …', 'Search programs and apps …')}
          aria-label={t('Programme und Apps durchsuchen', 'Search programs and apps')}
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Escape' && search) {
              e.preventDefault()
              setSearch('')
            } else if (e.key === 'Enter') openOnly()
          }}
        />
      </div>

      <div className="glass rounded-xl px-2 py-4 @md:p-4 @xl:p-6">
        <div className="mb-4 flex items-center justify-between gap-3 px-2 @md:px-0">
          <h2 id="home-apps" className="text-sm font-semibold tracking-tight">
            {q ? t('Suchergebnisse', 'Search results') : t('Programme & Apps', 'Programs & apps')}
          </h2>
          {isAdmin && (
            <Link to="/apps" className="inline-flex items-center gap-1.5 rounded text-xs font-semibold text-brand-700 hover:underline dark:text-brand-400">
              <Icon name="apps" className="size-4" />
              {t('App-Store', 'App Store')}
            </Link>
          )}
        </div>
        {apps.error && (
          <Alert tone="crit" className="mb-4">
            {apps.error}
          </Alert>
        )}
        {count === 0 ? (
          <p className="py-6 text-center text-sm text-stone-500 dark:text-stone-400">{t(`Nichts gefunden für „${search.trim()}“.`, `Nothing found for “${search.trim()}”.`)}</p>
        ) : (
          <ul className="grid grid-cols-4 gap-x-0.5 gap-y-3 @md:grid-cols-5 @2xl:grid-cols-6 @3xl:grid-cols-7">
            {sys.map((a) => (
              <li key={a.path}>
                <Link to={a.path} className={tileCls} title={t(a.descDe, a.descEn)}>
                  <AppTile app={a} size="lg" className="@3xl:size-18" />
                  <span className={labelCls}>{t(a.de, a.en)}</span>
                </Link>
              </li>
            ))}
            {installed.map((a) => (
              <li key={a.id}>
                <InstalledTile app={a} />
              </li>
            ))}
            {isAdmin && !q && (
              <li>
                <Link to="/apps" className={tileCls} title={t('Neue Apps im App-Store finden', 'Find new apps in the App Store')}>
                  <span className="grid size-16 place-items-center rounded-[22%] border-2 border-dashed border-ora-purple/40 text-ora-purple @3xl:size-18 dark:text-brand-400">
                    <Icon name="plus" className="size-7" />
                  </span>
                  <span className={labelCls}>{t('App hinzufügen', 'Add app')}</span>
                </Link>
              </li>
            )}
          </ul>
        )}
      </div>
    </section>
  )
}

/* ---------------------------------------------------------------- Rechte Spalte unten */

function NotificationsWidget() {
  const { t, lang } = usePrefs()
  const log = useApi<{ notifications: S['Notification'][] }>('/notify/log?limit=5')
  useEvents(['notification'], () => void log.reload())
  const list = log.data?.notifications ?? []
  return (
    <Widget title={t('Letzte Meldungen', 'Recent messages')} icon="bell" action={<WidgetLink to="/notifications">{t('Alle', 'All')}</WidgetLink>}>
      {log.error && <Alert tone="crit">{log.error}</Alert>}
      {log.data && list.length === 0 && <p className="text-sm text-stone-600 dark:text-stone-400">{t('Alles ruhig – keine Meldungen.', 'All quiet – no messages.')}</p>}
      <ul className="divide-y divide-stone-900/10 dark:divide-white/[0.07]">
        {list.map((n) => {
          const tone = levelTone(n.level)
          return (
            <li key={n.id} className="flex gap-3 py-2.5 first:pt-0 last:pb-0">
              <Icon name={tone === 'info' ? 'info' : 'alert'} className={cx('mt-0.5 size-5 shrink-0', tone === 'crit' ? 'text-red-600' : tone === 'warn' ? 'text-amber-600' : 'text-sky-600')} />
              <div className="min-w-0 flex-1">
                <p className="flex flex-wrap items-baseline justify-between gap-x-3">
                  <span className="font-medium">{n.title}</span>
                  <span className="text-xs text-stone-500">{dateTime(n.at, lang)}</span>
                </p>
                <p className="line-clamp-2 text-sm text-stone-600 dark:text-stone-400">{n.message}</p>
              </div>
            </li>
          )
        })}
      </ul>
    </Widget>
  )
}

function MyShares() {
  const { t } = usePrefs()
  const shares = useApi<{ shares: S['Share'][] }>('/shares')
  const list = shares.data?.shares ?? []
  return (
    <Widget title={t('Meine Freigaben', 'My shares')} icon="share">
      {shares.error && <Alert tone="crit">{shares.error}</Alert>}
      {shares.data && list.length === 0 && <p className="text-sm text-stone-600 dark:text-stone-400">{t('Dir wurden noch keine Ordner freigegeben.', 'No folders have been shared with you yet.')}</p>}
      <ul className="grid gap-2 @2xl:grid-cols-2">
        {list.map((s) => (
          <li key={s.id} className="rounded-lg bg-stone-900/[0.04] px-4 py-3 dark:bg-white/[0.04]">
            <p className="font-semibold">{s.name}</p>
            <p className="truncate font-mono text-sm text-stone-600 dark:text-stone-400">{s.windowsPath || s.url}</p>
          </li>
        ))}
      </ul>
    </Widget>
  )
}

function UpdateBanner() {
  const { t } = usePrefs()
  const up = useApi<S['UpdateStatus']>('/system/update')
  useEvents(['update'], () => void up.reload())
  if (!up.data?.available) return null
  return (
    <Alert tone="info" title={t(`Neue Version ${up.data.latest ?? ''} verfügbar`, `New version ${up.data.latest ?? ''} available`)}>
      <Link to="/system" className="font-medium underline">
        {t('Zum Update', 'Go to update')}
      </Link>
    </Alert>
  )
}

/* ---------------------------------------------------------------- Seite */

export function DashboardPage() {
  const { isAdmin } = useSession()
  const live = useLiveStats()
  return (
    <div className="grid items-start gap-5 lg:grid-cols-[19rem_minmax(0,1fr)] lg:grid-rows-[auto_1fr] xl:grid-cols-[21rem_minmax(0,1fr)]">
      <ClockWidget />
      <div className="@container min-w-0 space-y-5 lg:col-start-2 lg:row-span-2 lg:row-start-1">
        {isAdmin && <UpdateBanner />}
        <Launchpad />
        {isAdmin ? <NotificationsWidget /> : <MyShares />}
      </div>
      <div className="space-y-5 lg:col-start-1 lg:row-start-2">
        <SystemWidget live={live} />
        {isAdmin && <StorageWidget />}
        <NetworkWidget live={live} />
      </div>
    </div>
  )
}
