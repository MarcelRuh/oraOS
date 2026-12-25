import { memo, useMemo, useState, type ReactNode } from 'react'
import type { S } from '../api/client'
import { useApi, type Loaded } from '../lib/useApi'
import { HomeLayout } from './HomeLayout'
import { TemplateIcon } from './vms/TemplateIcon'
import { LxcIcon } from './lxc/LxcIcon'
import { stateView as lxcState } from './lxc/types'
import { stateView, type Vm } from './vms/types'
import { useAppUsage, useUsage } from '../lib/useAppUsage'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { useSession } from '../lib/session'
import { Link } from '../lib/router'
import { bytes, cpuUsage, duration, percent, ramUsage, rate } from '../lib/format'
import { appState, poolHealth, poolSpace } from '../lib/labels'
import { clock, longDate, useNow } from '../lib/useNow'
import { Alert, Badge, Bar, Button, Loading, cx } from '../components/ui'
import { Launchpad } from '../components/Launchpad'
import { AppLogo } from '../components/AppLogo'
import { appIconUrl } from '../lib/appIcon'
import { useHomeIcons } from '../lib/homeIcons'
import { Icon, type IconName } from '../components/icons'
import { Pulse, PulseDot, healthLabel, healthText } from '../components/Pulse'
import { HISTORY, health as sysHealth, hottest, memPercent, nics, useEnergy, useLiveStats, type HomePools, type Sample } from '../lib/liveStats'

type T = (de: string, en: string) => string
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
    // Auf dem Handy 44 px Trefferfläche; der negative Rand hält die Kopfzeile gleich hoch.
    <Link to={to} className="inline-flex items-center justify-end rounded text-xs font-semibold text-brand-700 hover:underline pointer-coarse:-my-3.5 pointer-coarse:min-h-11 pointer-coarse:min-w-11 dark:text-brand-400">
      {children}
    </Link>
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

// Kennzahl im Hero; der CPU-Wert trägt die Farbe der Pulslinie.
function Stat({ label, value, sub, accent }: { label: string; value: string; sub?: string; accent?: string }) {
  return (
    <div className={cx('min-w-0 border-l-2 pl-3', accent ?? 'border-stone-900/10 dark:border-white/10')}>
      <dt className="text-xs font-medium text-stone-600 dark:text-stone-400">{label}</dt>
      <dd className="truncate text-lg font-semibold tabular-nums sm:text-xl">{value}</dd>
      {sub && <dd className="truncate text-xs text-stone-500 tabular-nums dark:text-stone-400">{sub}</dd>}
    </div>
  )
}

const accent = { ok: 'border-brand-500', warn: 'border-[#ffb000]', crit: 'border-ora-orange' }

// Begrüßung mit dem Ora-Puls: Zustand, Kennzahlen und die lebende CPU-Linie.
function Hero({ pools, active }: { pools?: S['Pool'][]; active: boolean }) {
  const { t, lang } = usePrefs()
  const { user } = useSession()
  const now = useNow()
  const info = useApi<S['SystemInfo']>('/system/info')
  const { s, hist, health, error } = useLiveStats(pools, active, 'home')
  // CPU-Kachel und Verlauf färben nur nach Systemlast – ein Pool-Problem steht in der Pille.
  const load = health.reason === 'pool' ? sysHealth(s, hist).level : health.level
  const net = hist[hist.length - 1] ?? { rx: 0, tx: 0 }
  const temp = s ? hottest(s) : undefined
  return (
    <section aria-labelledby="home-hello" className="glass relative isolate overflow-hidden rounded-2xl">
      <span aria-hidden="true" className="pointer-events-none absolute -top-24 -right-10 -z-10 size-72 rounded-full bg-ora-purple/25 blur-3xl" />
      <span aria-hidden="true" className="pointer-events-none absolute -bottom-28 left-1/4 -z-10 size-64 rounded-full bg-brand-500/15 blur-3xl" />

      <div className="ora-stagger flex flex-col gap-5 p-5 pb-0 @xl:p-7 @xl:pb-0">
        <div className="flex items-start justify-between gap-6">
          <div className="min-w-0">
            <p className="inline-flex max-w-full items-center gap-2 rounded-full bg-white/70 px-3 py-1 text-xs font-semibold ring-1 ring-stone-900/10 dark:bg-white/[0.06] dark:ring-white/10">
              <PulseDot level={health.level} />
              <span className={cx('truncate', s ? healthText[health.level] : 'text-stone-600 dark:text-stone-300')}>
                {s ? healthLabel(health, t) : error || t('Verbinde …', 'Connecting …')}
              </span>
            </p>
            <h1 id="home-hello" className="mt-3 text-2xl font-semibold tracking-tight text-balance @xl:text-3xl">
              {greeting(now.getHours(), t)}, {user.name}
            </h1>
            <p className="mt-1 text-sm text-pretty text-stone-600 dark:text-stone-400">
              {longDate(now, lang)}
              {info.data && (
                <>
                  <span aria-hidden="true"> · </span>
                  <span className="whitespace-nowrap">{info.data.hostname}</span>
                  <span aria-hidden="true"> · </span>
                  <span className="whitespace-nowrap">oraOS {info.data.version}</span>
                </>
              )}
            </p>
          </div>
          <p className="hidden shrink-0 font-display text-5xl leading-none font-bold tracking-wide tabular-nums @2xl:block @4xl:text-6xl" aria-hidden="true">
            {clock(now, lang)}
          </p>
        </div>

        <dl className="grid grid-cols-2 gap-x-4 gap-y-3 @2xl:grid-cols-4">
          <Stat
            label={t('Prozessor', 'CPU')}
            value={s ? `${Math.round(s.cpuPercent)} %` : '–'}
            sub={s ? `${t('Last', 'Load')} ${(s.load[0] ?? 0).toFixed(2)}` : undefined}
            accent={accent[load]}
          />
          <Stat
            label={t('Arbeitsspeicher', 'Memory')}
            value={s ? `${Math.round(memPercent(s))} %` : '–'}
            sub={s ? `${bytes(s.memUsedBytes, lang)} / ${bytes(s.memTotalBytes, lang)}` : undefined}
          />
          <Stat label={t('Netzwerk', 'Network')} value={`↓ ${rate(net.rx, lang)}`} sub={`↑ ${rate(net.tx, lang)}`} />
          {temp !== undefined ? (
            <Stat label={t('Temperatur', 'Temperature')} value={`${Math.round(temp)} °C`} sub={s ? `${t('läuft seit', 'up')} ${duration(s.uptimeSeconds, lang)}` : undefined} />
          ) : (
            <Stat label={t('Läuft seit', 'Uptime')} value={s ? duration(s.uptimeSeconds, lang) : '–'} />
          )}
        </dl>
      </div>

      <div className="relative mt-1 h-20 sm:h-24">
        <Pulse hist={hist} level={load} className="absolute inset-0 size-full" />
        <span className="absolute bottom-2 left-5 text-[11px] font-medium text-stone-500 sm:left-7 dark:text-stone-400">
          {t('CPU · letzte 80 s', 'CPU · last 80 s')}
        </span>
      </div>
    </section>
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

function StorageWidget({ pools }: { pools: HomePools }) {
  const { t, lang } = usePrefs()
  const roots = useApi<{ roots: S['FileRoot'][] }>('/files/roots')
  useEvents(['pool.changed'], () => void roots.reload())
  const list = pools.data?.pools ?? []
  const sys = roots.data?.roots.find((r) => r.kind === 'system' && r.totalBytes > 0)
  const size = list.reduce((a, p) => a + poolSpace(p).size, 0) + (sys?.totalBytes ?? 0)
  const free = list.reduce((a, p) => a + poolSpace(p).free, 0) + (sys?.availableBytes ?? 0)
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
              used={poolSpace(p).used}
              size={poolSpace(p).size}
              free={poolSpace(p).free}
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

function NetworkWidget({ active }: { active: boolean }) {
  const { t, lang } = usePrefs()
  const { s, hist } = useLiveStats(undefined, active, 'home')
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

/* ---------------------------------------------------------------- App-Verbrauch */

const APP_PREVIEW_COUNT = 3

// Auch eingeklappte und in Ordnern abgelegte Apps zählen. Fehlende Werte
// laufender Apps dürfen die Summe nicht unbemerkt zu klein machen.
function appTotal(items: S['AppUsage'][], key: keyof S['ResourceUsage']) {
  let total = 0
  for (const app of items) {
    const value = app[key]
    if (value !== undefined) total += value
    else if (app.state !== 'stopped') return undefined
  }
  return total
}

const AppUsageWidget = memo(function AppUsageWidget({ apps, active }: { apps: S['App'][] | undefined; active: boolean }) {
  const customIcons = useHomeIcons()
  const icons = useMemo(() => new Map(apps?.map((app) => [app.id, appIconUrl(app)] as const)), [apps])
  const { t, lang } = usePrefs()
  // Der Schreibtisch bleibt hinter geöffneten Fenstern gemountet.
  const usage = useAppUsage(active, useEnergy() === 'eco' ? 20000 : 8000)
  const [expanded, setExpanded] = useState(false)
  if (!active) return null

  // Namen und Symbole stehen vor der ersten Docker-Messung zur Verfügung.
  const items: S['AppUsage'][] = usage.items ?? apps ?? []
  if (!usage.error && !items.length && (usage.items || apps)) return null
  const collator = new Intl.Collator(lang, { numeric: true, sensitivity: 'base' })
  const ordered = [...items].sort((a, b) => Number(a.state === 'stopped') - Number(b.state === 'stopped') || collator.compare(a.name, b.name))
  const cpu = usage.items && appTotal(usage.items, 'cpuPercent')
  const ram = usage.items && appTotal(usage.items, 'memoryBytes')
  const title = t('App-Verbrauch', 'App usage')
  return (
    <Widget
      title={title}
      icon="cpu"
      action={!usage.error && items.length > APP_PREVIEW_COUNT && (
        <button
          type="button"
          className="-my-2 flex min-h-9 items-center gap-1 rounded text-xs font-semibold text-brand-700 hover:underline pointer-coarse:min-h-11 dark:text-brand-400"
          aria-expanded={expanded}
          aria-label={expanded ? t('Weniger Apps anzeigen', 'Show fewer apps') : t(`Alle ${items.length} Apps anzeigen`, `Show all ${items.length} apps`)}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? t('Weniger', 'Show fewer') : t(`Alle ${items.length}`, `Show all ${items.length}`)}
          <Icon name="chevron" className={cx('size-3.5', expanded ? '-rotate-90' : 'rotate-90')} />
        </button>
      )}
    >
      {usage.error ? (
        <Alert tone="warn" title={t('Verbrauch nicht abrufbar', 'Usage unavailable')}>
          <p>{usage.error}</p>
          <Button className="mt-2" size="sm" icon="refresh" onClick={() => void usage.reload()}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        </Alert>
      ) : !items.length ? <Loading /> : (
        <>
          <table aria-label={title} className="w-full text-right text-xs tabular-nums @md:text-sm">
            <thead className="text-stone-600 dark:text-stone-400">
              <tr>
                <th scope="col" className="pb-2 pl-2 text-left font-medium">App</th>
                <th scope="col" className="pb-2 pl-2 font-medium">CPU</th>
                <th scope="col" className="pb-2 pr-2 pl-2 font-medium">RAM</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-stone-900/10 dark:divide-white/10">
              <tr className="bg-ora-purple/[0.08] font-semibold dark:bg-ora-purple/15">
                <th scope="row" className="rounded-l-md py-2 pl-2 text-left">{t('Gesamt', 'Total')}</th>
                <td className="pl-2 whitespace-nowrap">{cpuUsage(cpu, lang)}</td>
                <td className="rounded-r-md pr-2 pl-2 whitespace-nowrap">{ramUsage(ram, lang)}</td>
              </tr>
              {(expanded ? ordered : ordered.slice(0, APP_PREVIEW_COUNT)).map((app) => (
                <tr key={app.id}>
                  <th scope="row" className="py-1.5 pl-2 text-left font-medium">
                    <div className="flex items-center gap-2 @md:gap-3">
                      <AppLogo src={customIcons['app:' + app.id] ?? icons.get(app.id)} name={app.name} size="xs" />
                      <span className="min-w-0 [overflow-wrap:anywhere]">
                        {app.name}
                        {app.state !== 'running' && app.state !== 'stopped' && (
                          <span className="block text-xs text-stone-600 dark:text-stone-400">{appState(app.state, t).text}</span>
                        )}
                      </span>
                    </div>
                  </th>
                  {app.state === 'stopped' && app.cpuPercent === undefined && app.memoryBytes === undefined ? (
                    <td colSpan={2} className="pr-2 text-stone-600 dark:text-stone-400">{appState(app.state, t).text}</td>
                  ) : (
                    <>
                      <td className="pl-2 whitespace-nowrap">{cpuUsage(app.cpuPercent, lang)}</td>
                      <td className="pr-2 pl-2 whitespace-nowrap">{ramUsage(app.memoryBytes, lang)}</td>
                    </>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
          <p className="mt-3 text-xs text-stone-600 dark:text-stone-400">
            {!usage.items ? t('CPU und RAM werden gemessen …', 'Measuring CPU and RAM…') : (
              <>
                {t('100 % CPU = 1 ausgelasteter Kern.', '100% CPU = one fully used core.')}
                {(cpu === undefined || ram === undefined) && ' ' + t('Ein Strich bedeutet, dass Messwerte fehlen.', 'A dash means some readings are missing.')}
              </>
            )}
          </p>
        </>
      )}
    </Widget>
  )
})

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

const VmUsageWidget = memo(function VmUsageWidget({ active }: { active: boolean }) {
  const { t, lang } = usePrefs()
  const { items, reload, error } = useUsage<Vm>('/vms', active, useEnergy() === 'eco' ? 20000 : 5000)
  if (!active) return null
  return (
    <Widget title={t('VM-Verbrauch', 'VM usage')} icon="vm" action={<WidgetLink to="/vms?tab=vms">{t('Verwalten', 'Manage')}</WidgetLink>}>
      {error ? (
        <Alert tone="warn" title={t('Verbrauch nicht abrufbar', 'Usage unavailable')}>
          <Button size="sm" icon="refresh" onClick={reload}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>
      ) : !items ? <Loading /> : !items.length ? (
        <p className="text-sm text-stone-600 dark:text-stone-400">{t('Noch keine virtuellen Maschinen.', 'No virtual machines yet.')}</p>
      ) : (
        <ul className="max-h-72 divide-y divide-stone-200 overflow-auto dark:divide-white/10">
          {items.map(vm => (
            <li key={vm.id} className="flex items-center gap-2 py-2">
              <TemplateIcon template={vm.template ?? 'custom'} />
              <div className="min-w-0">
                <p className="truncate text-sm font-medium" title={vm.name}>{vm.name}</p>
                <p className="text-xs text-stone-600 tabular-nums dark:text-stone-400">
                  {vm.state === 'running'
                    ? `CPU ${vm.usage?.cpuPending ? '…' : cpuUsage(vm.usage?.cpuPercent, lang)} · RAM ${ramUsage(vm.usage?.memoryBytes, lang)}`
                    : stateView(vm.state, t).label}
                </p>
              </div>
            </li>
          ))}
        </ul>
      )}
    </Widget>
  )
})

const LxcUsageWidget = memo(function LxcUsageWidget({ active }: { active: boolean }) {
  const { t, lang } = usePrefs()
  const { items, reload, error } = useUsage<S['LXCUsage']>('/lxc/usage', active, useEnergy() === 'eco' ? 20000 : 5000)
  if (!active) return null
  return (
    <Widget title={t('LXC-Verbrauch', 'LXC usage')} icon="vm" action={<WidgetLink to="/vms?tab=lxc">{t('Verwalten', 'Manage')}</WidgetLink>}>
      {error ? (
        <Alert tone="warn" title={t('Verbrauch nicht abrufbar', 'Usage unavailable')}>
          <Button size="sm" icon="refresh" onClick={reload}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>
      ) : !items ? <Loading /> : !items.length ? (
        <p className="text-sm text-stone-600 dark:text-stone-400">{t('Keine LXC-Container vorhanden.', 'There are no LXC containers.')}</p>
      ) : (
        <ul className="max-h-72 divide-y divide-stone-200 overflow-auto dark:divide-white/10">
          {items.map((ct) => (
            <li key={ct.name} className="flex items-center gap-2 py-2">
              <LxcIcon template={ct.template} />
              <div className="min-w-0">
                <p className="truncate text-sm font-medium" title={ct.name}>{ct.name}</p>
                <p className="text-xs text-stone-600 tabular-nums dark:text-stone-400">
                  {ct.running
                    ? `CPU ${ct.cpuPending ? '…' : cpuUsage(ct.cpuPercent, lang)} · RAM ${ramUsage(ct.memoryBytes, lang)}`
                    : lxcState(ct, t).label}
                </p>
              </div>
            </li>
          ))}
        </ul>
      )}
    </Widget>
  )
})

export function DashboardPage({ apps, pools, active }: { apps: Loaded<{ apps: S['App'][] }>; pools: HomePools; active: boolean }) {
  const { isAdmin } = useSession()
  return (
    <HomeLayout
      banner={isAdmin && <UpdateBanner />}
      cards={{
        system: <Hero pools={pools.data?.pools} active={active} />,
        launchpad: <Launchpad apps={apps} />,
        shares: !isAdmin && <MyShares />,
        apps: isAdmin && <AppUsageWidget apps={apps.data?.apps} active={active} />,
        vms: isAdmin && <VmUsageWidget active={active} />,
        lxc: isAdmin && <LxcUsageWidget active={active} />,
        storage: isAdmin && <StorageWidget pools={pools} />,
        network: <NetworkWidget active={active} />,
      }}
    />
  )
}
