import { lazy, Suspense, useMemo, useState, type ReactNode } from 'react'
import type { S } from '../api/client'
import { AppLogo } from '../components/AppLogo'
import { Icon } from '../components/icons'
import { Alert, Button, Empty, IconButton, Input, Loading, PageHeader, Select, Tabs, cx } from '../components/ui'
import { appIconUrl } from '../lib/appIcon'
import { bytes, cpuUsage, ramUsage, rate } from '../lib/format'
import { useHomeIcons } from '../lib/homeIcons'
import { appState } from '../lib/labels'
import { useLiveStats } from '../lib/liveStats'
import { usePrefs } from '../lib/prefs'
import { usePath } from '../lib/router'
import { useAppUsage, useUsage } from '../lib/useAppUsage'
import { LxcIcon } from './lxc/LxcIcon'
import { stateView as lxcState } from './lxc/types'
import { TemplateIcon } from './vms/TemplateIcon'
import { stateView, type Vm, type T } from './vms/types'

const UsageHistory = lazy(() => import('./UsageHistory'))

type Tab = 'history' | 'apps' | 'vms' | 'lxc' | 'processes'
type Row = S['ResourceUsage'] & {
  id: string
  name: string
  memoryEstimated?: boolean
  pid?: number
  status: string
  icon?: ReactNode
  rxBytes?: number
  txBytes?: number
}
const base = ['cpuPercent', 'memoryBytes', 'readBytes', 'writeBytes'] as const
const withNetwork = [...base, 'rxBytes', 'txBytes'] as const
const hasNetwork = (tab: Tab) => tab === 'apps' || tab === 'lxc'
type SortKey = (typeof withNetwork)[number] | 'name' | 'pid'
const PAGE = 50

function processStatus(state: string, t: T) {
  switch (state) {
    case 'running':
      return t('Läuft', 'Running')
    case 'sleeping':
      return t('Schläft', 'Sleeping')
    case 'waiting':
      return t('Wartet auf E/A', 'Waiting for I/O')
    case 'stopped':
      return t('Angehalten', 'Stopped')
    case 'idle':
      return t('Leerlauf', 'Idle')
    case 'zombie':
      return 'Zombie'
    default:
      return t('Unbekannt', 'Unknown')
  }
}

function HostUsage({ active }: { active: boolean }) {
  const { t, lang } = usePrefs()
  const { s, hist, error } = useLiveStats(undefined, active)
  const net = hist.at(-1)
  const readings = [
    ['CPU', s ? cpuUsage(s.cpuPercent, lang) : '–'],
    ['RAM', ramUsage(s?.memUsedBytes, lang)],
    [t('Empfang', 'Incoming'), net ? rate(net.rx, lang) : '–'],
    [t('Versand', 'Outgoing'), net ? rate(net.tx, lang) : '–'],
  ]
  if (error && !s) return <Alert tone="warn">{error}</Alert>
  return (
    <dl aria-label={t('Gesamtes Gerät', 'Entire device')} className="glass grid grid-cols-2 gap-3 rounded-xl px-4 py-3 @xl:grid-cols-4">
      {readings.map(([label, value]) => (
        <div key={label}>
          <dt className="text-xs text-stone-600 dark:text-stone-400">{label}</dt>
          <dd className="font-semibold tabular-nums @xl:text-xl">{value}</dd>
        </div>
      ))}
    </dl>
  )
}

export function TasksPage({ apps }: { apps?: S['App'][] }) {
  const { t, lang } = usePrefs()
  const active = usePath().replace(/\/+$/, '') === '/tasks'
  const [tab, setTab] = useState<Tab>('apps')
  const [search, setSearch] = useState('')
  const [limit, setLimit] = useState(PAGE)
  const [sort, setSort] = useState<SortKey>('cpuPercent')
  const [desc, setDesc] = useState(true)
  const custom = useHomeIcons()
  const icons = useMemo(() => new Map(apps?.map((app) => [app.id, appIconUrl(app)] as const)), [apps])
  const app = useAppUsage(active && tab === 'apps')
  const vm = useUsage<Vm>('/vms', active && tab === 'vms', 4000)
  const lxc = useUsage<S['LXCUsage']>('/lxc/usage', active && tab === 'lxc', 4000)
  const processes = useUsage<S['ProcessUsage']>('/system/processes', active && tab === 'processes', 3000)
  const reading = { history: app, apps: app, vms: vm, lxc, processes }[tab]
  const metrics = hasNetwork(tab) ? withNetwork : base
  const labels = {
    name: 'Name',
    pid: 'PID',
    cpuPercent: 'CPU',
    memoryBytes: 'RAM',
    readBytes: t('Gelesen', 'Read'),
    writeBytes: t('Geschrieben', 'Written'),
    rxBytes: t('Empfangen', 'Received'),
    txBytes: t('Gesendet', 'Sent'),
  }
  const rows = useMemo<Row[]>(() => {
    switch (tab) {
      case 'history':
        return []
      case 'apps':
        return (app.items ?? apps ?? []).map((item) => ({
          ...item,
          status: appState(item.state, t).text,
          icon: <AppLogo src={custom['app:' + item.id] ?? icons.get(item.id)} name={item.name} size="xs" />,
        }))
      case 'vms':
        return (vm.items ?? []).map((item) => ({
          ...item.usage,
          id: item.id,
          name: item.name,
          status: stateView(item.state, t).label,
          icon: <TemplateIcon template={item.template ?? 'custom'} />,
        }))
      case 'lxc':
        return (lxc.items ?? []).map((item) => ({
          ...item,
          id: item.name,
          status: lxcState(item, t).label,
          icon: <LxcIcon template={item.template} />,
        }))
      case 'processes':
        return (processes.items ?? []).map((item) => ({
          ...item,
          id: String(item.pid),
          status: processStatus(item.state, t),
        }))
    }
  }, [tab, app.items, apps, icons, custom, vm.items, lxc.items, processes.items, t])

  const ordered = useMemo(() => {
    const query = search.trim().toLocaleLowerCase(lang)
    const collator = new Intl.Collator(lang, { numeric: true, sensitivity: 'base' })
    const matching = rows.filter((row) => row.name.toLocaleLowerCase(lang).includes(query) || row.pid?.toString().includes(query))
    return matching.sort((a, b) => {
      const x = a[sort]
      const y = b[sort]
      // Fehlende Messwerte (z. B. beim Start) bleiben in beiden Richtungen unten.
      if ((x === undefined) !== (y === undefined)) return x === undefined ? 1 : -1
      const diff = typeof x === 'number' && typeof y === 'number' ? x - y : sort === 'name' ? collator.compare(a.name, b.name) : 0
      return (desc ? -diff : diff) || collator.compare(a.name, b.name) || collator.compare(a.id, b.id)
    })
  }, [rows, sort, desc, search, lang])
  function chooseSort(key: SortKey) {
    setSort(key)
    setDesc(key !== 'name' && key !== 'pid')
    setLimit(PAGE)
  }

  return (
    <div className="@container space-y-3">
      <div className="sr-only @xl:not-sr-only">
        <PageHeader
          title={t('Aufgabenmanager', 'Task manager')}
          subtitle={t('Aktuelle Auslastung des gesamten Geräts', 'Current usage across the entire device')}
        />
      </div>
      <p className="text-sm font-semibold @xl:hidden">{t('Gesamtes Gerät', 'Entire device')}</p>
      <HostUsage active={active} />
      <Tabs<Tab>
        tabs={[
          { id: 'apps', label: 'Apps' },
          { id: 'vms', label: 'VMs' },
          { id: 'lxc', label: 'LXC' },
          { id: 'processes', label: t('Prozesse', 'Processes') },
          { id: 'history', label: t('Verlauf', 'History') },
        ]}
        value={tab}
        onChange={(next) => {
          if (tab === next) return
          setTab(next)
          setSearch('')
          setLimit(PAGE)
          if (sort === 'pid' || (!hasNetwork(next) && (sort === 'rxBytes' || sort === 'txBytes'))) chooseSort('cpuPercent')
        }}
      />
      {tab === 'history' ? <Suspense fallback={<Loading />}><UsageHistory active={active} /></Suspense> : <>
      <div className="flex flex-wrap items-center gap-2">
        <div className="min-w-0 basis-full @xl:flex-1">
          <Input
            type="search"
            aria-label={t('Suchen', 'Search')}
            placeholder={tab === 'processes' ? t('Name oder PID', 'Name or PID') : t('Name suchen', 'Search by name')}
            value={search}
            onChange={(e) => {
              setSearch(e.target.value)
              setLimit(PAGE)
            }}
          />
        </div>
        <div className="min-w-0 flex-1 @xl:flex-none">
          <Select aria-label={t('Sortieren nach', 'Sort by')} value={sort} onChange={(e) => chooseSort(e.target.value as SortKey)}>
            <option value="name">Name</option>
            {tab === 'processes' && <option value="pid">PID</option>}
            {metrics.map((key) => (
              <option key={key} value={key}>
                {labels[key]}
              </option>
            ))}
          </Select>
        </div>
        <IconButton
          icon="up"
          className={desc ? 'rotate-180' : ''}
          label={desc ? t('Aufsteigend sortieren', 'Sort ascending') : t('Absteigend sortieren', 'Sort descending')}
          onClick={() => setDesc(!desc)}
        />
        <IconButton icon="refresh" label={t('Jetzt aktualisieren', 'Refresh now')} onClick={reading.reload} disabled={!reading.error && !reading.items} />
      </div>
      <p className="text-xs leading-relaxed text-stone-600 dark:text-stone-400">
        {t(
          'Je Eintrag gelten 100 % CPU pro Kern. Datenmengen sind Zählerstände. Ein Strich steht für fehlende Werte.',
          'Each row shows 100% CPU per core. Data volumes are cumulative. A dash means no reading is available.',
        )}
        {rows.some((row) => row.memoryEstimated) && ' ' + t('≈ kennzeichnet geschätzte RAM-Werte.', '≈ marks estimated RAM usage.')}
      </p>
      {reading.error ? (
        <Alert tone="warn" title={t('Verbrauch nicht abrufbar', 'Usage unavailable')}>
          <p>{reading.error}</p>
          <Button size="sm" className="mt-2" icon="refresh" onClick={reading.reload}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        </Alert>
      ) : !reading.items && !rows.length ? (
        <Loading />
      ) : !ordered.length ? (
        <Empty icon="search" title={search.trim() ? t('Keine Treffer', 'No matches') : t('Keine Einträge', 'No entries')} />
      ) : (
        <div className="glass overflow-hidden rounded-xl">
          <div className="flex items-center justify-between gap-2 px-4 py-3 text-xs text-stone-600 dark:text-stone-400">
            <span>
              {ordered.length} {ordered.length === 1 ? t('Eintrag', 'entry') : t('Einträge', 'entries')}
            </span>
            <span className="inline-flex items-center gap-1">
              <Icon name="refresh" className="size-3" />
              {reading.items ? t('Automatische Aktualisierung', 'Auto-refresh') : t('Messung läuft …', 'Measuring …')}
            </span>
          </div>
          <ul>
            {ordered.slice(0, limit).map((row) => (
              <li
                key={row.id}
                className="grid items-center gap-3 border-t border-stone-200 px-4 py-3 @4xl:grid-cols-[minmax(0,1fr)_3fr] dark:border-white/10"
              >
                <div className="flex min-w-0 items-center gap-2">
                  {row.icon}
                  <div className="min-w-0">
                    <p className="truncate text-sm font-semibold" title={row.name}>
                      {row.name}
                    </p>
                    <p className="text-xs text-stone-600 dark:text-stone-400">
                      {row.pid && `PID ${row.pid} · `}
                      {row.status}
                    </p>
                  </div>
                </div>
                <dl
                  className={cx(
                    'grid grid-cols-2 gap-x-2 gap-y-2 @4xl:text-right',
                    hasNetwork(tab) ? '@md:grid-cols-3 @2xl:grid-cols-6' : '@md:grid-cols-4',
                  )}
                >
                  {metrics.map((key) => (
                    <div key={key}>
                      <dt className="text-xs text-stone-600 dark:text-stone-400">{labels[key]}</dt>
                      <dd className={cx('text-sm tabular-nums', key === sort && 'font-semibold text-brand-700 dark:text-brand-400')}>
                        {key === 'cpuPercent' ? cpuUsage(row[key], lang) : key === 'memoryBytes' ? ramUsage(row[key], lang, row.memoryEstimated) : bytes(row[key], lang)}
                      </dd>
                    </div>
                  ))}
                </dl>
              </li>
            ))}
          </ul>
          {ordered.length > limit && (
            <Button className="w-full" variant="ghost" onClick={() => setLimit(limit + PAGE)}>
              {t('Weitere anzeigen', 'Show more')}
            </Button>
          )}
        </div>
      )}
      </>}
    </div>
  )
}
