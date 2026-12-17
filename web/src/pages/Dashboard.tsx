// Schreibtisch: Begrüßung, Programme (am Handy) und Widgets für Speicher, Live-Werte, Apps und Meldungen.
import { useState } from 'react'
import type { S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { useSession } from '../lib/session'
import { Link } from '../lib/router'
import { bytes, dateTime, duration, percent, rate } from '../lib/format'
import { appState, levelTone, poolHealth } from '../lib/labels'
import { appIconUrl } from '../lib/appIcon'
import { longDate, useNow } from '../lib/useNow'
import { Alert, Badge, Bar, Card, Empty } from '../components/ui'
import { HomeGrid } from '../components/AppIcon'
import { Icon } from '../components/icons'

function Stat({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div>
      <p className="text-sm text-stone-500 dark:text-stone-400">{label}</p>
      <p className="text-2xl font-bold tabular-nums">{value}</p>
      {sub && <p className="text-xs text-stone-500 dark:text-stone-400">{sub}</p>}
    </div>
  )
}

export function LiveStats({ glass }: { glass?: boolean }) {
  const { t, lang } = usePrefs()
  const initial = useApi<S['SystemStats']>('/system/stats')
  const [live, setLive] = useState<S['SystemStats']>()
  useEvents(['stats'], (m) => setLive(m.data as S['SystemStats']))
  const s = live ?? initial.data
  if (!s)
    return (
      <Card title={t('System live', 'System live')} icon="cpu" glass={glass}>
        {initial.error || '…'}
      </Card>
    )
  const memPct = s.memTotalBytes > 0 ? (s.memUsedBytes / s.memTotalBytes) * 100 : 0
  const nets = s.net.filter((n) => n.name !== 'lo')
  return (
    <Card title={t('System live', 'System live')} icon="cpu" glass={glass}>
      <div className="grid grid-cols-2 gap-5 sm:grid-cols-4">
        <div className="space-y-2">
          <Stat label={t('Prozessor', 'CPU')} value={percent(s.cpuPercent, lang)} />
          <Bar value={s.cpuPercent} label={t('Prozessorlast', 'CPU load')} />
        </div>
        <div className="space-y-2">
          <Stat label={t('Arbeitsspeicher', 'Memory')} value={percent(memPct, lang)} sub={`${bytes(s.memUsedBytes, lang)} / ${bytes(s.memTotalBytes, lang)}`} />
          <Bar value={memPct} label={t('Arbeitsspeicher', 'Memory')} />
        </div>
        <Stat label={t('Läuft seit', 'Uptime')} value={duration(s.uptimeSeconds, lang)} />
        {s.temps.length > 0 ? (
          <Stat
            label={t('Temperatur', 'Temperature')}
            value={`${Math.round(Math.max(...s.temps.map((x) => x.celsius)))} °C`}
            sub={t('wärmster Sensor', 'hottest sensor')}
          />
        ) : (
          <Stat label={t('Last (1 Min.)', 'Load (1 min)')} value={(s.load[0] ?? 0).toFixed(2)} />
        )}
      </div>
      {nets.length > 0 && (
        <ul className="mt-5 divide-y divide-stone-900/10 border-t border-stone-900/10 text-sm dark:divide-white/10 dark:border-white/10">
          {nets.map((n) => (
            <li key={n.name} className="flex flex-wrap items-center justify-between gap-2 py-2">
              <span className="font-medium">
                {n.name}
                {n.addresses?.length ? <span className="ml-2 font-normal text-stone-500">{n.addresses.join(', ')}</span> : null}
              </span>
              <span className="tabular-nums text-stone-600 dark:text-stone-400">
                ↓ {rate(n.rxBytesPerSec, lang)} · ↑ {rate(n.txBytesPerSec, lang)}
              </span>
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
}

function PoolsTile() {
  const { t, lang } = usePrefs()
  const pools = useApi<{ pools: S['Pool'][]; zfsAvailable: boolean }>('/pools')
  useEvents(['pool.changed'], () => void pools.reload())
  const list = pools.data?.pools ?? []
  return (
    <Card glass title={t('Speicher', 'Storage')} icon="storage" actions={<Link to="/storage" className="text-sm font-medium text-brand-700 hover:underline dark:text-brand-400">{t('Verwalten', 'Manage')}</Link>}>
      {pools.error && <Alert tone="crit">{pools.error}</Alert>}
      {pools.data && list.length === 0 && (
        <Empty icon="storage" title={t('Noch kein Speicher', 'No storage yet')}>
          <Link to="/storage" className="font-medium text-brand-700 hover:underline dark:text-brand-400">
            {t('Jetzt Festplatten einrichten', 'Set up disks now')}
          </Link>
        </Empty>
      )}
      <ul className="space-y-4">
        {list.map((p) => {
          const h = poolHealth(p.health, t)
          return (
            <li key={p.name} className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-lg font-semibold">{p.name}</span>
                <Badge tone={h.tone}>{h.text}</Badge>
              </div>
              <Bar value={p.capacityPercent} label={t('Belegung', 'Usage')} />
              <p className="text-sm text-stone-600 dark:text-stone-400">
                {t(`${bytes(p.freeBytes, lang)} frei von ${bytes(p.sizeBytes, lang)}`, `${bytes(p.freeBytes, lang)} free of ${bytes(p.sizeBytes, lang)}`)}
                {p.scan?.state === 'scanning' && ` · ${p.scan.function === 'scrub' ? t('Prüfung läuft', 'Scrub running') : t('Wiederherstellung läuft', 'Resilver running')} ${percent(p.scan.progress * 100, lang)}`}
              </p>
            </li>
          )
        })}
      </ul>
    </Card>
  )
}

function AppsTile() {
  const { t } = usePrefs()
  const apps = useApi<{ apps: S['App'][] }>('/apps')
  useEvents(['apps.changed'], () => void apps.reload())
  const list = apps.data?.apps ?? []
  return (
    <Card glass title={t('Apps', 'Apps')} icon="apps" actions={<Link to="/apps" className="text-sm font-medium text-brand-700 hover:underline dark:text-brand-400">{t('Alle Apps', 'All apps')}</Link>}>
      {apps.error && <Alert tone="crit">{apps.error}</Alert>}
      {apps.data && list.length === 0 && <p className="text-stone-600 dark:text-stone-400">{t('Noch keine Apps installiert.', 'No apps installed yet.')}</p>}
      <ul className="grid gap-2 sm:grid-cols-2">
        {list.map((a) => {
          const st = appState(a.state, t)
          const img = appIconUrl(a)
          return (
            <li key={a.id} className="flex items-center justify-between gap-2 rounded-md bg-white/60 px-3 py-2.5 ring-1 ring-stone-900/5 dark:bg-ink/60 dark:ring-ora-purple/15">
              <span className="flex min-w-0 items-center gap-2">
                {img ? <img src={img} alt="" className="size-6 shrink-0 rounded object-contain" /> : <Icon name="apps" className="size-6" />}
                <span className="truncate font-medium">{a.name}</span>
              </span>
              {a.webUrl && a.state === 'running' ? (
                <a href={a.webUrl} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-sm font-medium text-brand-700 hover:underline dark:text-brand-400">
                  {t('Öffnen', 'Open')} <Icon name="external" className="size-4" />
                </a>
              ) : (
                <Badge tone={st.tone}>{st.text}</Badge>
              )}
            </li>
          )
        })}
      </ul>
    </Card>
  )
}

function NotificationsTile() {
  const { t, lang } = usePrefs()
  const log = useApi<{ notifications: S['Notification'][] }>('/notify/log?limit=5')
  useEvents(['notification'], () => void log.reload())
  const list = log.data?.notifications ?? []
  return (
    <Card glass title={t('Letzte Meldungen', 'Recent messages')} icon="bell" actions={<Link to="/notifications" className="text-sm font-medium text-brand-700 hover:underline dark:text-brand-400">{t('Alle', 'All')}</Link>}>
      {log.data && list.length === 0 && <p className="text-stone-600 dark:text-stone-400">{t('Alles ruhig – keine Meldungen.', 'All quiet – no messages.')}</p>}
      <ul className="space-y-3">
        {list.map((n) => (
          <li key={n.id} className="flex gap-3">
            <Icon name={levelTone(n.level) === 'info' ? 'info' : 'alert'} className={`mt-0.5 size-5 shrink-0 ${levelTone(n.level) === 'crit' ? 'text-red-600' : levelTone(n.level) === 'warn' ? 'text-amber-600' : 'text-sky-600'}`} />
            <div className="min-w-0">
              <p className="font-medium">{n.title}</p>
              <p className="line-clamp-3 text-sm text-stone-600 dark:text-stone-400">{n.message}</p>
              <p className="text-xs text-stone-500">{dateTime(n.at, lang)}</p>
            </div>
          </li>
        ))}
      </ul>
    </Card>
  )
}

function UpdateBanner() {
  const { t } = usePrefs()
  const up = useApi<S['UpdateStatus']>('/system/update')
  useEvents(['update'], () => void up.reload())
  if (!up.data?.available) return null
  return (
    <Alert tone="info" title={t(`Neue Version ${up.data.latest ?? ''} verfügbar`, `New version ${up.data.latest ?? ''} available`)} className="mb-6">
      <Link to="/system" className="font-medium underline">
        {t('Zum Update', 'Go to update')}
      </Link>
    </Alert>
  )
}

function MyShares() {
  const { t } = usePrefs()
  const shares = useApi<{ shares: S['Share'][] }>('/shares')
  const list = shares.data?.shares ?? []
  return (
    <Card glass title={t('Meine Freigaben', 'My shares')} icon="share">
      {shares.error && <Alert tone="crit">{shares.error}</Alert>}
      {shares.data && list.length === 0 && <p className="text-stone-600 dark:text-stone-400">{t('Dir wurden noch keine Ordner freigegeben.', 'No folders have been shared with you yet.')}</p>}
      <ul className="space-y-2">
        {list.map((s) => (
          <li key={s.id} className="rounded-md bg-white/60 px-4 py-3 ring-1 ring-stone-900/5 dark:bg-ink/60 dark:ring-ora-purple/15">
            <p className="font-semibold">{s.name}</p>
            <p className="font-mono text-sm text-stone-600 dark:text-stone-400">{s.windowsPath || s.url}</p>
          </li>
        ))}
      </ul>
    </Card>
  )
}

function greeting(h: number, t: (de: string, en: string) => string): string {
  if (h >= 5 && h < 11) return t('Guten Morgen', 'Good morning')
  if (h >= 11 && h < 18) return t('Hallo', 'Hello')
  return t('Guten Abend', 'Good evening')
}

export function DashboardPage() {
  const { t, lang } = usePrefs()
  const { user, isAdmin } = useSession()
  const now = useNow()
  return (
    <>
      <header className="mb-6 md:mb-10">
        <p className="text-sm font-semibold text-stone-700 dark:text-stone-300">{longDate(now, lang)}</p>
        <h1 className="mt-1 text-3xl font-bold tracking-tight text-balance sm:text-4xl md:text-5xl">
          {greeting(now.getHours(), t)}, {user.name}
        </h1>
        <p className="mt-2 max-w-xl text-stone-700 dark:text-stone-300">
          {isAdmin
            ? t('Hier siehst du auf einen Blick, wie es deinem Server geht.', 'See at a glance how your server is doing.')
            : t('Hier findest du deine Ordner und dein Konto.', 'Here you find your folders and your account.')}
        </p>
      </header>
      <HomeGrid className="glass mb-6 rounded-xl px-2 py-5 md:hidden" />
      {isAdmin && <UpdateBanner />}
      <div className="grid gap-5 xl:grid-cols-2">
        {isAdmin ? <PoolsTile /> : <MyShares />}
        <LiveStats glass />
        {isAdmin && <AppsTile />}
        {isAdmin && <NotificationsTile />}
      </div>
    </>
  )
}
