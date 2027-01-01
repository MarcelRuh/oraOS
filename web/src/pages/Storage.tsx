// Speicher: Pools anlegen/prüfen/erweitern, Ordner, Schnappschüsse, Zeitpläne.
import { useEffect, useId, useState, type ReactNode } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { poolLayouts } from '../lib/poolLayouts'
import { forgetSwap, isSwapping, loadSwaps, rememberSwap, saveSwaps, swapNews, swapRisk, type SwapNews } from '../lib/deviceGuide'
import { useApi } from '../lib/useApi'
import type { RootsResponse } from '../lib/fileRoots'
import { dataDrive, eligibleDisks, singlePlan, systemRoom, type SingleView } from '../lib/singleStorage'
import { raidDisks, raidPlan } from '../lib/raidStorage'
import { useRaid } from '../lib/useRaid'
import { hasUsableSpace, poolAccessible, poolLayoutLabel } from '../lib/storageOverview'
import { SingleDrive, SingleSetupModal } from '../components/SingleDrive'
import { RaidArrayCard, RaidSetupCard, RaidSetupModal } from '../components/RaidStorage'
import { Capacity, FolderLink, PoolTotal, SetupCard, StorageOverview, SystemStorage, TrashStorage } from '../components/StorageOverview'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { bytes, bytesToGb, dateTime, duration, gbToBytes, percent, rate } from '../lib/format'
import { poolHealth, poolSpace } from '../lib/labels'
import { Alert, Badge, Bar, Button, Card, cx, Details, Empty, ErrorText, Field, Loading, Modal, PageHeader, Select, Tabs, TextField, Toggle } from '../components/ui'
import { ConfirmPlan, usePlan } from '../components/ConfirmPlan'
import { DiskReview, PoolDiagram } from '../components/PoolWizard'
import { RunningJobs } from '../components/JobProgress'
import { Icon } from '../components/icons'
import { diskOf } from '../components/DriveMap'
import { diskLabel, SmartDialog } from './Disks'
import { ExternalStorage } from './ExternalStorage'

import { Analysis } from './Analysis'

type Tab = 'analysis' | 'external' | 'pools' | 'folders' | 'snapshots' | 'schedules'
type T = (de: string, en: string) => string

const encPath = (name: string) => name.split('/').map(enc).join('/')

export function StoragePage() {
  const { t } = usePrefs()
  const [tab, setTab] = useState<Tab>('pools')
  return (
    <>
      <PageHeader title={t('Speicher', 'Storage')} />
      <Tabs<Tab>
        value={tab}
        onChange={setTab}
        tabs={[
          { id: 'pools', label: t('Übersicht', 'Overview') },
          { id: 'folders', label: t('Ordner', 'Folders') },
          { id: 'snapshots', label: t('Sicherungspunkte', 'Restore points') },
          { id: 'schedules', label: t('Automatik', 'Automation') },
          { id: 'analysis', label: t('Analyse', 'Analysis') },
          { id: 'external', label: t('Externe Speicher', 'External storage') },
        ]}
      />
      {tab === 'pools' && <PoolsTab />}
      {tab === 'analysis' && <Analysis />}
      {tab === 'external' && <ExternalStorage />}
      {tab === 'folders' && <FoldersTab />}
      {tab === 'snapshots' && <SnapshotsTab />}
      {tab === 'schedules' && <SchedulesTab />}
    </>
  )
}

// ---------- Pools ----------

function availableDisks(inv: S['Inventory'] | undefined): S['Disk'][] {
  return (inv?.disks ?? []).filter((d) => d.role === 'available' && d.byId !== '')
}

function Group({ title, intro, children }: { title: string; intro?: ReactNode; children: ReactNode }) {
  const id = useId()
  return (
    <section aria-labelledby={id} className="space-y-3">
      <div>
        <h2 id={id} className="text-lg font-semibold tracking-tight">{title}</h2>
        {intro && <p className="text-sm text-stone-600 dark:text-stone-400">{intro}</p>}
      </div>
      {children}
    </section>
  )
}

function PoolsTab() {
  const { t, lang } = usePrefs()
  const pools = useApi<{ pools: S['Pool'][]; zfsAvailable: boolean }>('/pools')
  const inv = useApi<S['Inventory']>('/disks')
  const roots = useApi<RootsResponse>('/files/roots')
  const single = useApi<SingleView>('/storage/single')
  const raid = useRaid()
  const onlineRaids = raid.data?.arrays.filter((a) => a.state !== 'offline').map((a) => a.name).sort().join(',')
  const listedRaids = roots.data?.roots.filter((r) => r.kind === 'raid').map((r) => r.name).sort().join(',')
  const reloadRoots = roots.reload
  useEffect(() => {
    if (onlineRaids !== undefined && listedRaids !== undefined && onlineRaids !== listedRaids) void reloadRoots()
  }, [onlineRaids, listedRaids, reloadRoots])
  const root = roots.data?.roots.find((r) => r.kind === 'system')
  const system = systemRoom(single.data, root)
  useEvents(['pool.changed', 'disks.changed', 'job', 'ws.reconnected'], (m) => {
    if (m.type === 'job') {
      const j = m.data as { state?: string } | undefined
      if (j?.state === 'running') return
    }
    if (m.type !== 'job') void roots.reload()
    void pools.reload()
    void inv.reload()
    void single.reload()
    void raid.reload()
  })
  const plan = usePlan()
  const [creationDisks, setCreationDisks] = useState<string | null>(null)
  const [setup, setSetup] = useState(false)
  const [raidSetup, setRaidSetup] = useState(false)
  const [expandPool, setExpandPool] = useState<S['Pool'] | null>(null)
  const [smartDisk, setSmartDisk] = useState<S['Disk'] | null>(null)
  const [replacement, setReplacement] = useState<{ name: string; key: string } | null>(null)
  // Nach dem Tausch kennt ZFS die alte Platte nicht mehr. Damit klar bleibt, welche ausgebaut werden darf, merkt sie sich der Browser.
  const [swaps, setSwaps] = useState(loadSwaps)
  const list = pools.data?.pools ?? []
  const replacePool = list.find((pool) => pool.name === replacement?.name)
  const free = inv.error || inv.data?.failClosed ? [] : availableDisks(inv.data)
  const allDisks = inv.data?.disks ?? []
  const usable = inv.data && !inv.error ? eligibleDisks(inv.data) : undefined
  const news = swapNews(list, swaps, (v, byId) => diskOf(v, allDisks)?.byId === byId)
  // Auch ohne neue Ereignisse den Fortschritt sehen. Erst nach der Antwort
  // erneut abfragen, damit langsame ZFS-Abfragen nicht abgebrochen werden.
  const { data, reload: reloadPools } = pools
  useEffect(() => {
    if (!data?.pools?.some((pool) => pool.scan?.state === 'scanning' || isSwapping(pool))) return
    let active = true
    let id = window.setTimeout(refresh, 10000)
    async function refresh() {
      if (document.visibilityState === 'visible') await reloadPools()
      // Bei einem Fehler bleiben die bisherigen Daten und der Assistent erhalten.
      if (active) id = window.setTimeout(refresh, 10000)
    }
    return () => {
      active = false
      window.clearTimeout(id)
    }
  }, [data, reloadPools])
  // Nur Änderungen der Platten zurückmelden, nicht eine andere Reihenfolge.
  const diskKey = JSON.stringify(free.map((d) => [d.byId, d.serial, d.sizeBytes, d.hasData]).sort())
  const replacementKey = (pool: S['Pool']) => diskKey + JSON.stringify(leaves(pool.vdevs).map((v) => [v.guid, v.path, v.state]).sort())
  const reload = () => {
    void pools.reload()
    void inv.reload()
    void roots.reload()
    void single.reload()
    void raid.reload()
  }

  const unavailable = !pools.data?.zfsAvailable
  const startCreate = () => { plan.setError(''); setCreationDisks(diskKey) }
  const startExpand = (pool: S['Pool']) => { plan.setError(''); setExpandPool(pool) }
  const startReplace = (pool: S['Pool']) => { plan.setError(''); setReplacement({ name: pool.name, key: replacementKey(pool) }) }
  const startSingle = () => { plan.setError(''); setSetup(true) }
  const startRaid = () => { plan.setError(''); setRaidSetup(true) }
  const drive = single.data?.disks[0]
  const container = inv.data?.container
  const offerSingle = !!single.data && !drive && !container
  const arrays = raid.data?.arrays ?? []
  const offerRaid = !!raid.data?.available && !container
  const empty = usable && !inv.data?.failClosed ? raidDisks(usable) : undefined
  const choices = [offerSingle, !unavailable, offerRaid].filter(Boolean).length
  const taken = [...list, ...arrays, ...(single.data?.disks ?? [])].map((s) => s.name)
  const singleDrive = single.data && !container && <SingleDrive view={single.data} disks={inv.data?.failClosed ? undefined : usable} onView={single.set} onSetup={startSingle} />
  return (
    <div className="space-y-6">
      {(roots.error || single.error || raid.error || pools.error || inv.error) && <div className="space-y-3">
        {roots.error && (
          <Alert tone="warn" title={t('Systemplatte und Ordner konnten nicht geladen werden.', 'Could not load the system disk and folders.')}>
            <Button size="sm" onClick={() => void roots.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
          </Alert>
        )}
        {single.error && (
          <Alert tone="warn" title={single.data
            ? t('Der Stand des Einzellaufwerks ist möglicherweise veraltet.', 'Single drive information may be out of date.')
            : t('Das Einzellaufwerk konnte nicht geladen werden.', 'Could not load the single drive.')}>
            <p>{single.error}</p>
            <Button size="sm" onClick={() => void single.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
          </Alert>
        )}
        {raid.error && (
          <Alert tone="warn" title={raid.data
            ? t('Der Stand des Linux-RAID ist möglicherweise veraltet.', 'Linux RAID information may be out of date.')
            : t('Linux-RAID konnte nicht geladen werden.', 'Could not load Linux RAID.')}>
            <p>{raid.error}</p>
            <Button size="sm" onClick={() => void raid.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
          </Alert>
        )}
        {pools.error && <Alert tone={pools.data ? 'warn' : 'crit'} title={pools.data
          ? t('Die Speicherübersicht ist möglicherweise veraltet.', 'Storage information may be out of date.')
          : t('Speicher konnten nicht geladen werden.', 'Could not load pools.')}>
          <p>{pools.error}</p>
          <Button size="sm" onClick={() => void reloadPools()}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>}
        {inv.error && <Alert tone="crit" title={t('Festplatten konnten nicht geladen werden.', 'Could not load disks.')}>
          <p>{inv.error}</p>
          <Button size="sm" onClick={() => void inv.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>}
      </div>}
      <RunningJobs prefix="disk." />
      <RunningJobs prefix="pool." />
      <RunningJobs prefix="raid." />
      <ErrorText error={plan.error} />
      {(system || drive || list.length > 0 || arrays.length > 0 || pools.loading) && <Group title={t('Aktive Speicher', 'Active storage')}>
        {system && <SystemStorage room={system} root={dataDrive(single.data) ? undefined : root} />}
        {drive && singleDrive}
        {pools.loading && <Loading label={t('Speicher werden geladen …', 'Loading pools …')} />}
        {list.length > 0 && (
          <div className="ora-panel @container divide-y divide-stone-200 rounded-lg dark:divide-ora-purple/20">
            <PoolTotal pools={list} />
            {list.map((p) => (
              <PoolRow
                key={p.name}
                pool={p}
                root={roots.data?.roots.find((r) => r.kind === 'pool' && r.name === p.name)}
                freeCount={inv.error ? 0 : free.length}
                onChanged={reload}
                onExpand={() => startExpand(p)}
                onReplace={() => startReplace(p)}
                disks={allDisks}
                swaps={news.filter((n) => n.pool === p.name)}
                onSwapSeen={(m) => setSwaps(saveSwaps(forgetSwap(swaps, m)))}
                onDestroy={() => void plan.start(t(`Speicher „${p.name}“ löschen`, `Delete storage “${p.name}”`), { action: 'pool.destroy', poolDestroy: { pool: p.name } })}
              />
            ))}
          </div>
        )}
        {arrays.map((a) => <RaidArrayCard key={a.name} array={a} root={roots.data?.roots.find((r) => r.kind === 'raid' && r.name === a.name)} />)}
      </Group>}
      {(offerSingle || offerRaid || (pools.data && (!unavailable || !inv.loading))) && (
        <Group title={t('Speicher einrichten', 'Set up storage')}
          intro={!unavailable && list.length === 0 && arrays.length === 0 && !drive && !inv.error && !inv.loading &&
            t('Noch kein Speicher angelegt. Wähle aus, was zu deinen Laufwerken passt.', 'No storage yet. Choose what suits your drives.')}>
          {inv.data?.failClosed && !container && (
            <Alert tone="warn" title={t('Zur Sicherheit sind alle Platten gesperrt', 'All disks are locked for safety')}>
              {t('Die Systemplatte konnte nicht sicher erkannt werden. Details stehen im Protokoll.', 'The system disk could not be identified safely. Details are in the log.')}
            </Alert>
          )}
          {choices > 0 && <div className={cx('grid gap-3', choices > 1 && 'lg:grid-cols-2')}>
            {offerSingle && singleDrive}
            {!unavailable && (
              <SetupCard icon="storage" title={t('Datenspeicher mit ZFS/RAID', 'Data pool with ZFS/RAID')}
                action={<Button size="sm" icon="plus" onClick={startCreate} disabled={!!inv.error || free.length === 0}>{t('Speicher anlegen', 'Create storage')}</Button>}>
                <p>{t('Eine oder mehrere Festplatten als ein Speicher, auf Wunsch mit Schutz vor einem Plattenausfall.', 'One or more disks as a single storage, optionally protected against a disk failure.')}</p>
                {!inv.error && !inv.loading && !inv.data?.failClosed && free.length === 0 && <p>{t('Baue dafür eine freie Festplatte ein. Die Systemplatte kann nicht verwendet werden.', 'Install a free disk for this. The system disk cannot be used.')}</p>}
              </SetupCard>
            )}
            {offerRaid && <div className={cx('grid', choices === 3 && 'lg:col-span-2')}><RaidSetupCard disks={empty} onSetup={startRaid} /></div>}
          </div>}
          {pools.data && unavailable && !inv.loading && (container ? (
            <Alert tone="info" title={t('Speicherverwaltung im Container nicht möglich', 'Storage management is not possible in a container')}>
              {t(
                'oraOS läuft in einem Container und kann dort kein ZFS nutzen. Speicher, Ordner, Freigaben und Apps brauchen aber einen ZFS-Speicher. Für den vollen Umfang installiere oraOS direkt auf dem Gerät oder in einer virtuellen Maschine (VM) mit durchgereichten Festplatten.',
                'oraOS is running in a container and cannot use ZFS there. Storage, folders, shares and apps need ZFS storage, though. For the full feature set, install oraOS directly on the device or in a virtual machine (VM) with passed-through disks.',
              )}
            </Alert>
          ) : (
            <Alert tone="warn" title={offerRaid ? t('ZFS nicht verfügbar', 'ZFS unavailable') : t('Speicherverwaltung nicht verfügbar', 'Storage management unavailable')}>
              {t('Das Dateisystem ZFS ist auf diesem Gerät nicht installiert oder nicht geladen. Details stehen im Protokoll.', 'The ZFS file system is not installed or not loaded on this device. Details are in the log.')}
            </Alert>
          ))}
        </Group>
      )}
      {inv.loading && <Loading label={t('Laufwerke werden geladen …', 'Loading drives …')} />}
      <StorageOverview
        disks={inv.error ? undefined : inv.data?.disks}
        freeCount={free.length}
        pools={list}
        system={system}
        single={drive}
        raids={arrays}
        onHealth={setSmartDisk}
        onReplace={startReplace}
        onExpand={unavailable ? undefined : startExpand}
        onCreate={unavailable ? undefined : startCreate}
        onSingle={offerSingle && usable?.length ? startSingle : undefined}
      />
      <TrashStorage />
      {setup && (
        <SingleSetupModal
          disks={usable ?? []}
          taken={taken}
          busy={plan.busy}
          error={plan.error}
          onClose={() => { plan.setError(''); setSetup(false) }}
          onPlan={async (disk, name, approved) => {
            if (await plan.start(t('Einzellaufwerk einrichten', 'Set up single drive'), singlePlan(disk, name, approved))) setSetup(false)
          }}
        />
      )}
      {raidSetup && (
        <RaidSetupModal
          disks={empty ?? []}
          taken={taken}
          busy={plan.busy}
          error={plan.error}
          onClose={() => { plan.setError(''); setRaidSetup(false) }}
          onPlan={async (name, level, disks) => {
            if (await plan.start(t('Linux-RAID anlegen', 'Create Linux RAID'), raidPlan(name, level, disks))) setRaidSetup(false)
          }}
        />
      )}
      {creationDisks !== null && (
        <CreatePoolModal
          key={diskKey}
          disks={free}
          disksChanged={diskKey !== creationDisks}
          onClose={() => setCreationDisks(null)}
          onPlan={async (body) => {
            if (await plan.start(t('Speicher anlegen', 'Create storage'), body)) setCreationDisks(null)
          }}
          busy={plan.busy}
          error={plan.error}
        />
      )}
      {expandPool && (
        <DiskPickModal
          title={t(`Speicher „${expandPool.name}“ erweitern`, `Expand storage “${expandPool.name}”`)}
          intro={t('Wähle die Festplatte(n), die hinzukommen sollen. Ob das so geht, prüft oraOS im nächsten Schritt.', 'Choose the disk(s) to add. oraOS checks in the next step whether this works.')}
          disks={free}
          multi
          busy={plan.busy}
          error={plan.error}
          onClose={() => setExpandPool(null)}
          onPick={async (ids) => {
            if (await plan.start(t('Speicher erweitern', 'Expand storage'), { action: 'pool.expand', poolExpand: { pool: expandPool.name, disks: ids } })) setExpandPool(null)
          }}
        />
      )}
      {replacement && replacePool && (
        <ReplaceModal
          key={replacementKey(replacePool)}
          changed={replacementKey(replacePool) !== replacement.key}
          onRefresh={reload}
          diskError={inv.error}
          pool={replacePool}
          disks={free}
          allDisks={allDisks}
          busy={plan.busy}
          error={plan.error}
          onClose={() => setReplacement(null)}
          onPick={async (old, nu) => {
            const pool = replacePool.name
            const source = leaves(replacePool.vdevs).find((v) => v.guid === old)
            const disk = source && diskOf(source, allDisks)
            const target = free.find((d) => d.byId === nu)
            if (!(await plan.start(t('Festplatte tauschen', 'Replace disk'), { action: 'pool.replace', poolReplace: { pool, old, new: nu } }))) return
            setSwaps(saveSwaps(rememberSwap(swaps, {
              pool, old, next: nu, at: Date.now(),
              oldName: disk ? diskLabel(disk, lang) : source ? vdevTitle(source, t) : old,
              oldSerial: disk?.serial ?? '',
              nextName: target ? diskLabel(target, lang) : nu,
            })))
            setReplacement(null)
          }}
        />
      )}
      <SmartDialog key={smartDisk?.byId ?? 'none'} disk={smartDisk} onClose={() => setSmartDisk(null)} />
      <ConfirmPlan preview={plan.preview} title={plan.title} onClose={plan.clear} onDone={reload} />
    </div>
  )
}

function scanText(s: S['PoolScan'], t: T, lang: 'de' | 'en'): string {
  const what = s.function === 'scrub' ? t('Prüfung', 'Check') : t('Wiederherstellung', 'Rebuild')
  if (s.state === 'scanning') {
    const parts = [`${what} ${t('läuft', 'running')} · ${percent(s.progress * 100, lang)}`]
    if (s.bytesPerSecond) parts.push(`Ø ${rate(s.bytesPerSecond, lang)}`)
    if (s.remainingSeconds) {
      const remaining = s.remainingSeconds < 60 ? t('unter 1 Min.', 'under 1 min') : duration(s.remainingSeconds, lang)
      parts.push(t(`noch ca. ${remaining}`, `about ${remaining} left`))
    }
    if (s.errors > 0) parts.push(t(`${s.errors} Fehler`, `${s.errors} errors`))
    return parts.join(' · ')
  }
  if (s.state === 'canceled') return `${what} ${t('abgebrochen', 'canceled')}${s.endedAt ? ' · ' + dateTime(s.endedAt, lang) : ''}`
  const err = s.errors === 0 ? t('keine Fehler', 'no errors') : t(`${s.errors} Fehler`, `${s.errors} errors`)
  return `${t('Letzte', 'Last')} ${what}: ${s.endedAt ? dateTime(s.endedAt, lang) : '–'} · ${err}`
}

function PoolRow({
  pool,
  disks,
  root,
  freeCount,
  onChanged,
  onExpand,
  onReplace,
  onDestroy,
  swaps,
  onSwapSeen,
}: {
  pool: S['Pool']
  disks: S['Disk'][]
  root?: S['FileRoot']
  freeCount: number
  onChanged: () => void
  onExpand: () => void
  onReplace: () => void
  onDestroy: () => void
  swaps: SwapNews[]
  onSwapSeen: (m: NonNullable<SwapNews['memory']>) => void
}) {
  const { t, lang } = usePrefs()
  const h = poolHealth(pool.health, t)
  const accessible = poolAccessible(pool)
  const raw = !hasUsableSpace(pool)
  const space = poolSpace(raw ? { ...pool, usableBytes: 0 } : pool)
  const [open, setOpen] = useState(false)
  const detailsId = useId()
  const degraded = pool.health.toUpperCase() === 'DEGRADED'
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const scanning = pool.scan?.state === 'scanning'
  const scrubbing = scanning && pool.scan?.function === 'scrub'

  const scrub = async (start: boolean) => {
    setBusy(true)
    setErr('')
    try {
      if (start) await api.post(`/pools/${enc(pool.name)}/scrub`, {})
      else await api.del(`/pools/${enc(pool.name)}/scrub`)
      onChanged()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  const groups: [string, S['Vdev'][] | undefined][] = [
    [t('Reserve', 'Spares'), pool.spares],
    [t('Zwischenspeicher', 'Cache'), pool.cache],
    [t('Protokoll', 'Log'), pool.logs],
    [t('Spezial', 'Special'), pool.special],
    [t('Deduplizierung', 'Deduplication'), pool.dedup],
  ]
  const detailsLabel = t(`Details zu „${pool.name}“`, `Details for “${pool.name}”`)
  return (
    <article className="flex flex-col gap-3 px-4 py-3">
      <div className="relative grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2 gap-y-2 @xl:grid-cols-[35%_minmax(0,1fr)_auto] @2xl:gap-x-5">
        <div className="min-w-0">
          <h4 className="text-sm font-semibold [overflow-wrap:anywhere]">{pool.name}</h4>
          <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1">
            <Badge tone={h.tone}>{h.text}</Badge>
            <span className="text-xs text-stone-600 dark:text-stone-400">{poolLayoutLabel(pool.vdevs, t)}</span>
          </div>
        </div>
        <div className="col-span-2 row-start-2 @xl:col-span-1 @xl:col-start-2 @xl:row-start-1">
          {accessible
            ? <Capacity space={space} raw={raw} />
            : <span className="text-sm text-stone-600 dark:text-stone-400">{t('Nicht verfügbar', 'Unavailable')}</span>}
        </div>
        <div className="contents @xl:flex @xl:items-center @xl:justify-end @xl:gap-1">
          {(degraded || (accessible && freeCount > 0)) && (
            <div className="relative z-10 col-span-2 row-start-3 w-fit @2xl:mr-2">
              {degraded ? (
                <Button size="sm" icon="refresh" disabled={scanning && !scrubbing} onClick={onReplace}>
                  {t('Reparieren', 'Repair')}
                </Button>
              ) : (
                <Button size="sm" icon="plus" onClick={onExpand}>{t('Erweitern', 'Expand')}</Button>
              )}
            </div>
          )}
          <div className="col-start-2 row-start-1 flex items-center">
            {accessible && root && <div className="relative z-10"><FolderLink root={root} /></div>}
            <button type="button" className="flex size-11 cursor-pointer items-center justify-center rounded-md text-stone-600 before:absolute before:inset-0 hover:bg-ora-purple/10 dark:text-stone-300"
              onClick={() => setOpen(!open)} title={detailsLabel} aria-label={detailsLabel} aria-expanded={open} aria-controls={detailsId}>
              <Icon name="chevron" className={cx('size-5', open && 'rotate-90')} />
            </button>
          </div>
        </div>
      </div>
      {accessible && pool.capacityPercent >= 80 && (
        <Alert tone={pool.capacityPercent >= 90 ? 'crit' : 'warn'}>
          {t('Der Speicher wird voll. Lösche alte Daten oder erweitere ihn, damit er schnell und sicher bleibt.', 'The storage is getting full. Delete old data or expand it to keep it fast and safe.')}
        </Alert>
      )}
      {pool.health.toUpperCase() !== 'ONLINE' && (pool.status || pool.action) && (
        <Alert tone={h.tone === 'crit' ? 'crit' : 'warn'} title={t('Was ist los?', 'What is wrong?')}>
          {pool.status}
          {pool.action && <span className="block">{pool.action}</span>}
        </Alert>
      )}
      {pool.scan && (open || scanning || pool.scan.errors > 0 || pool.scan.state === 'canceled') && (
        <div className="space-y-1">
          <p className="text-sm text-stone-600 dark:text-stone-400">{scanText(pool.scan, t, lang)}</p>
          {pool.scan.state === 'scanning' && <progress className="bar" value={pool.scan.progress} max={1} aria-label={t('Fortschritt', 'Progress')} />}
        </div>
      )}
      {swaps.map((n) => <SwapStatus key={n.memory?.old ?? n.state} news={n} onSeen={onSwapSeen} />)}
      <ErrorText error={err} />
      <div id={detailsId} hidden={!open}>
        {open && <div className="space-y-3 border-t border-stone-200 pt-3 dark:border-ora-purple/20">
          <div className="flex flex-wrap items-baseline justify-between gap-2 text-sm">
            <h5 className="font-semibold">{t('Aufbau und Festplatten', 'Layout and disks')}</h5>
            {accessible && space.size > 0 && <span>{raw && t('Brutto ', 'Raw ')}{bytes(space.used, lang)} {t('belegt', 'used')}</span>}
          </div>
          <div>
            <VdevTree vdevs={pool.vdevs} disks={disks} />
            {groups.map(([label, devices]) => !!devices?.length && (
              <div key={label}>
                <p className="mt-3 text-xs font-semibold text-stone-500 uppercase">{label}</p>
                <VdevTree vdevs={devices} disks={disks} />
              </div>
            ))}
          </div>
          <div className="flex flex-wrap gap-2">
            {scrubbing ? (
              <Button size="sm" icon="stop" busy={busy} onClick={() => void scrub(false)}>
                {t('Prüfung stoppen', 'Stop check')}
              </Button>
            ) : (
              <Button size="sm" icon="shield" busy={busy} disabled={scanning} onClick={() => void scrub(true)}>
                {t('Jetzt prüfen', 'Check now')}
              </Button>
            )}
            {degraded && freeCount > 0 && (
              <Button size="sm" icon="plus" onClick={onExpand}>{t('Erweitern', 'Expand')}</Button>
            )}
            {!degraded && (
              <Button size="sm" icon="refresh" disabled={scanning && !scrubbing} onClick={onReplace}>
                {t('Platte tauschen', 'Replace disk')}
              </Button>
            )}
            <Button size="sm" variant="danger" icon="trash" onClick={onDestroy}>
              {t('Löschen', 'Delete')}
            </Button>
          </div>
        </div>}
      </div>
    </article>
  )
}

function vdevTitle(v: S['Vdev'], t: T): string {
  if (v.type === 'mirror') return t('Spiegel · RAID 1 (Kopie auf 2+ Platten)', 'Mirror · RAID 1')
  if (v.type === 'raidz') {
    const level = v.name.replace(/-\d+$/, '').toLowerCase()
    if (level === 'raidz1' || level === 'raidz') return t('RAID 5 (raidz1) · 1 Platte darf ausfallen', 'RAID 5 (raidz1) · 1 disk may fail')
    if (level === 'raidz2') return t('RAID 6 (raidz2) · 2 Platten dürfen ausfallen', 'RAID 6 (raidz2) · 2 disks may fail')
    if (level === 'raidz3') return t('RAIDZ3 · 3 Platten dürfen ausfallen', 'RAIDZ3 · 3 disks may fail')
    return level.toUpperCase()
  }
  return v.path ? v.path.split('/').pop() ?? v.name : v.name
}

function VdevTree({ vdevs, disks, depth = 0 }: { vdevs: S['Vdev'][]; disks: S['Disk'][]; depth?: number }) {
  const { t, lang } = usePrefs()
  return (
    <ul className={cx('space-y-1', depth > 0 && 'ml-5 border-l border-stone-300 pl-3 dark:border-stone-700')}>
      {vdevs.map((v) => {
        const h = poolHealth(v.state, t)
        const errs = v.readErrors + v.writeErrors + v.checksumErrors
        const disk = v.children?.length ? undefined : diskOf(v, disks)
        return (
          <li key={v.guid ?? v.name} className="text-sm">
            <div className="flex flex-wrap items-center gap-2 py-0.5">
              <Icon name={v.children?.length ? 'storage' : 'disk'} className="size-4 text-stone-400" />
              {disk && <span>{diskLabel(disk, lang)}</span>}
              <span className={cx('font-mono text-xs break-all', disk && 'text-stone-600 dark:text-stone-400')}>{vdevTitle(v, t)}</span>
              <Badge tone={h.tone}>{h.text}</Badge>
              {errs > 0 && (
                <Badge tone="crit">
                  {errs} {t('Fehler', 'errors')}
                </Badge>
              )}
            </div>
            {v.children && v.children.length > 0 && <VdevTree vdevs={v.children} disks={disks} depth={depth + 1} />}
          </li>
        )
      })}
    </ul>
  )
}

function DiskCheckList({ disks, selected, onToggle, multi }: { disks: S['Disk'][]; selected: string[]; onToggle: (id: string) => void; multi: boolean }) {
  const { t, lang } = usePrefs()
  if (disks.length === 0) return <Alert tone="info">{t('Keine freie Festplatte vorhanden.', 'No free disk available.')}</Alert>
  return (
    <ul className="space-y-2">
      {disks.map((d) => {
        const on = selected.includes(d.byId)
        return (
          <li key={d.byId}>
            <label
              className={cx(
                'flex cursor-pointer items-start gap-3 rounded-xl p-3 ring-1 transition-colors',
                on ? 'bg-brand-50 ring-brand-500 dark:bg-brand-950/40' : 'ring-stone-200 hover:bg-stone-50 dark:ring-stone-800 dark:hover:bg-stone-800/50',
              )}
            >
              <input type={multi ? 'checkbox' : 'radio'} name="disk-pick" className="mt-1 size-4 accent-brand-600" checked={on} onChange={() => onToggle(d.byId)} />
              <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
                <span className="block font-medium">{diskLabel(d, lang)}</span>
                <span className="block text-xs text-stone-500">
                  {t('Seriennr.', 'Serial')} <span className="font-mono">{d.serial}</span>
                </span>
                {d.hasData && (
                  <span className="mt-1 block text-xs font-semibold text-amber-700 dark:text-amber-400">
                    {t('Wenn du diese Platte verwendest, werden ihre Daten gelöscht!', 'Using this disk will erase its data!')}
                    {d.dataHints?.length ? ` (${d.dataHints.join(', ')})` : ''}
                  </span>
                )}
              </span>
            </label>
          </li>
        )
      })}
    </ul>
  )
}

function CreatePoolModal({
  disks,
  disksChanged,
  onClose,
  onPlan,
  busy,
  error,
}: {
  disks: S['Disk'][]
  disksChanged: boolean
  onClose: () => void
  onPlan: (body: object) => Promise<void>
  busy: boolean
  error: string
}) {
  const { t } = usePrefs()
  const [step, setStep] = useState(1)
  const [sel, setSel] = useState<string[]>([])
  const [choices, setChoices] = useState<ReturnType<typeof poolLayouts>>(null)
  const [selected, setSelected] = useState(0)
  const [name, setName] = useState(t('daten', 'data'))
  const [loading, setLoading] = useState(false)
  const [err, setErr] = useState('')

  const toggle = (id: string) => setSel((s) => (s.includes(id) ? s.filter((x) => x !== id) : [...s, id]))
  const loadLayouts = async () => {
    setLoading(true)
    setErr('')
    try {
      const c = await api.post<S['LayoutChoice']>('/pools/layouts', { disks: sel })
      const layouts = poolLayouts(c, sel)
      if (!layouts) {
        setErr(t('Die Empfehlung passt nicht mehr zur Plattenauswahl. Bitte wähle die Platten erneut.', 'The layouts no longer match the selected disks. Select the disks again.'))
        setSel([])
        return
      }
      setChoices(layouts)
      setSelected(0)
      setStep(2)
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setLoading(false)
    }
  }
  const nameOk = /^[a-z][a-z0-9_-]{0,31}$/.test(name)
  const opt = choices?.[selected]
  if (step === 3 && opt) {
    return (
      <DiskReview
        title={t('Speicher anlegen', 'Create storage')}
        summary={`${name} · ${opt.layout.title} · ${opt.layout.usableText}`}
        disks={disks.filter((d) => opt.disks.includes(d.byId))}
        onBack={() => setStep(2)}
        onClose={onClose}
        onPreview={() => void onPlan({ action: 'pool.create', pool: { name, layout: opt.layout.kind, disks: opt.disks } })}
        busy={busy}
        error={error}
      />
    )
  }

  return (
    <Modal
      key={step}
      open
      wide
      onClose={onClose}
      closeDisabled={busy}
      title={t('Speicher anlegen', 'Create storage')}
      footer={
        step === 1 ? (
          <>
            <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant="primary" busy={loading} disabled={sel.length === 0} onClick={() => void loadLayouts()}>
              {t('Weiter', 'Next')}
            </Button>
          </>
        ) : (
          <>
            <Button disabled={busy} onClick={() => setStep(1)}>{t('Zurück', 'Back')}</Button>
            <Button
              variant="primary"
              busy={busy}
              disabled={!nameOk || !opt}
              onClick={() => setStep(3)}
            >
              {t('SMART prüfen', 'Check SMART')}
            </Button>
          </>
        )
      }
    >
      {step === 1 && (
        <>
          <p tabIndex={-1} data-autofocus className="text-sm font-medium">
            {t('Schritt 1 von 3 · Welche Festplatten sollen zum Speicher gehören?', 'Step 1 of 3 · Which disks should belong to the storage?')}
          </p>
          {disksChanged && sel.length === 0 && (
            <Alert tone="warn">{t('Die verfügbaren Platten haben sich geändert. Bitte wähle sie erneut aus.', 'Available disks have changed. Please select them again.')}</Alert>
          )}
          <fieldset disabled={loading} aria-label={t('Festplatten', 'Disks')}>
            <DiskCheckList disks={disks} selected={sel} onToggle={toggle} multi />
          </fieldset>
        </>
      )}
      {step === 2 && choices && (
        <>
          <p tabIndex={-1} data-autofocus className="text-sm font-medium">
            {t('Schritt 2 von 3 · Wie sollen die Platten zusammenarbeiten?', 'Step 2 of 3 · How should the disks work together?')}
          </p>
          <div className="space-y-2" role="radiogroup" aria-label={t('Speicherlayout', 'Storage layout')}>
            {choices.map(({ layout: o }, i) => (
              <label
                key={o.kind + o.diskCount}
                className={cx(
                  'block cursor-pointer rounded-xl p-4 ring-1 transition-colors',
                  selected === i ? 'bg-brand-50 ring-2 ring-brand-500 dark:bg-brand-950/40' : 'ring-stone-200 hover:bg-stone-50 dark:ring-stone-800 dark:hover:bg-stone-800/50',
                )}
              >
                <span className="flex items-start gap-3">
                  <input type="radio" name="layout" className="mt-1 size-4 accent-brand-600" checked={selected === i} disabled={busy} onChange={() => setSelected(i)} />
                  <span className="min-w-0 flex-1 space-y-1">
                    <span className="flex flex-wrap items-center gap-2 font-semibold">
                      {o.title}
                      {choices[0].layout.unused?.length ? (
                        <span className="text-sm font-normal">{t(`${o.diskCount} von ${sel.length} Platten`, `${o.diskCount} of ${sel.length} disks`)}</span>
                      ) : null}
                      {i === 0 && <Badge tone="ok">{t('Empfohlen', 'Recommended')}</Badge>}
                    </span>
                    <span className="block text-sm">
                      {t('Nutzbar', 'Usable')}: <strong>{o.usableText}</strong> · {o.toleranceText}
                    </span>
                    {(o.warnings ?? []).map((w) => (
                      <span key={w} className="block text-sm text-amber-700 dark:text-amber-400">
                        {w}
                      </span>
                    ))}
                    {(o.hints ?? []).map((w) => (
                      <span key={w} className="block text-sm text-stone-600 [overflow-wrap:anywhere] dark:text-stone-400">
                        {w}
                      </span>
                    ))}
                  </span>
                </span>
              </label>
            ))}
          </div>
          {opt && <PoolDiagram layout={opt.layout} disks={disks} />}
          <TextField
            label={t('Name des Speichers', 'Storage name')}
            hint={t('Kleinbuchstaben, Ziffern, - und _; beginnt mit einem Buchstaben.', 'Lowercase letters, digits, - and _; starts with a letter.')}
            value={name}
            disabled={busy}
            onChange={(e) => setName(e.target.value.toLowerCase())}
            error={name && !nameOk ? t('Dieser Name ist nicht erlaubt.', 'This name is not allowed.') : undefined}
            maxLength={32}
          />
          <p className="text-sm">{t('Als Nächstes liest oraOS die SMART-Werte der verwendeten Platten aus. Erst nach der Vorschau bestätigst du das Anlegen.', 'Next, oraOS reads SMART data from the disks in this layout. You confirm creation after the preview.')}</p>
        </>
      )}
      <ErrorText error={err || error} />
    </Modal>
  )
}

function DiskPickModal({
  title,
  intro,
  disks,
  multi,
  busy,
  error,
  onClose,
  onPick,
}: {
  title: string
  intro: string
  disks: S['Disk'][]
  multi: boolean
  busy: boolean
  error: string
  onClose: () => void
  onPick: (ids: string[]) => Promise<void>
}) {
  const { t } = usePrefs()
  const [sel, setSel] = useState<string[]>([])
  const toggle = (id: string) => setSel((s) => (multi ? (s.includes(id) ? s.filter((x) => x !== id) : [...s, id]) : [id]))
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={title}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" busy={busy} disabled={sel.length === 0} onClick={() => void onPick(sel)}>
            {t('Vorschau anzeigen', 'Show preview')}
          </Button>
        </>
      }
    >
      <p className="text-sm text-stone-600 dark:text-stone-400">{intro}</p>
      <DiskCheckList disks={disks} selected={sel} onToggle={toggle} multi={multi} />
      <ErrorText error={error} />
    </Modal>
  )
}

function leaves(vs: S['Vdev'][]): S['Vdev'][] {
  return (vs ?? []).flatMap((v) => (v.children && v.children.length > 0 ? leaves(v.children) : v.guid ? [v] : []))
}

function SwapBackupStatus() {
  const { t, lang } = usePrefs()
  const check = useApi<S['BackupChecks']>('/backup-checks')
  const last = check.data?.last
  if (check.loading) return <Loading />
  return (
    <Alert tone={last?.checked && !last.error && !last.failed && !last.skipped ? 'info' : 'warn'} title={t('Sicherungen vor dem Plattentausch', 'Backups before disk replacement')}>
      {last ? [
        dateTime(new Date(last.at * 1000).toISOString(), lang),
        last.checked + t(' geprüft', ' checked'), last.restored + t(' testweise wiederhergestellt', ' test restores'),
        last.failed + t(' fehlgeschlagen', ' failed'), (last.skipped ?? 0) + t(' ausgelassen', ' skipped'),
        last.error,
      ].filter(Boolean).join(' · ') : check.error ? (
        <>
          <p className="mb-2">{check.error}</p>
          <Button size="sm" icon="refresh" onClick={() => void check.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
        </>
      ) : t('Kein Ergebnis verfügbar.', 'No result available.')}
      <p>{t('Diese Prüfung umfasst App- und VM-Sicherungen. Prüfe zusätzlich, ob alle wichtigen Daten dieses Pools getrennt gesichert sind.', 'This check covers app and VM backups. Also verify that important pool data has a separate backup.')}</p>
      <a className="underline" href="/backup?tab=protection" target="_blank" rel="noopener noreferrer">{t('Schutz in neuem Tab öffnen', 'Open protection in a new tab')}</a>
    </Alert>
  )
}

/** Der ganze Weg auf einen Blick, im Assistenten und danach beim Speicher. */
function SwapSteps({ now }: { now: number }) {
  const { t } = usePrefs()
  const steps = [
    t('Platten wählen', 'Choose disks'),
    t('Prüfen und bestätigen', 'Check and confirm'),
    t('Wiederherstellung abwarten', 'Wait for the rebuild'),
    t('Alte Platte entfernen', 'Remove the old disk'),
  ]
  return (
    <ol aria-label={t('Ablauf des Plattentauschs', 'Disk replacement steps')} className="grid gap-x-3 gap-y-2 text-xs sm:grid-cols-4">
      {steps.map((text, i) => (
        <li key={i} aria-current={i === now ? 'step' : undefined} className={cx(
          'flex items-start gap-1.5 border-l-2 pl-2 sm:border-t-2 sm:border-l-0 sm:pt-2 sm:pl-0',
          i <= now ? 'border-brand-500' : 'border-stone-300 dark:border-stone-700',
          i === now ? 'font-semibold' : 'text-stone-600 dark:text-stone-400',
        )}>
          {i < now && <Icon name="check" className="size-4 shrink-0" />}
          <span>{text}{i < now && <span className="sr-only"> ({t('erledigt', 'done')})</span>}</span>
        </li>
      ))}
    </ol>
  )
}

function SwapStatus({ news: { state, memory }, onSeen }: { news: SwapNews; onSeen: (m: NonNullable<SwapNews['memory']>) => void }) {
  const { t } = usePrefs()
  const id = useId()
  const title = {
    running: t('Plattentausch läuft', 'Disk replacement in progress'),
    open: t('Plattentausch noch nicht abgeschlossen', 'Disk replacement not finished yet'),
    check: t('Plattentausch mit Problemen beendet', 'Disk replacement finished with problems'),
    done: t('Plattentausch abgeschlossen', 'Disk replacement finished'),
  }[state]
  return (
    <section aria-labelledby={id} data-swap={state} className="space-y-3 rounded-lg p-3 text-sm ring-1 ring-stone-200 dark:ring-ora-purple/20">
      <h4 id={id} className="font-semibold">{title}</h4>
      <SwapSteps now={state === 'done' ? 3 : 2} />
      {memory && (
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 [overflow-wrap:anywhere]">
          <dt className="text-stone-600 dark:text-stone-400">{t('Alte Platte', 'Old disk')}</dt>
          <dd>{memory.oldName}{memory.oldSerial && <> · {t('Seriennr.', 'Serial')} <span className="font-mono text-xs">{memory.oldSerial}</span></>}</dd>
          <dt className="text-stone-600 dark:text-stone-400">{t('Neue Platte', 'New disk')}</dt>
          <dd>{memory.nextName}</dd>
        </dl>
      )}
      {state === 'running' && <p>{t('Lass alle Platten angeschlossen, auch die alte, falls sie noch eingebaut ist. Du kannst den Speicher weiter benutzen.', 'Leave all disks connected, including the old one if it is still installed. You can keep using the storage.')}</p>}
      {state === 'open' && <p>{t('Die Wiederherstellung läuft gerade nicht, und die alte Platte gehört noch zum Speicher. Entferne keine Platte und prüfe die Verbindung der neuen.', 'The rebuild is not running and the old disk is still part of the storage. Do not remove any disk, and check the connection of the new one.')}</p>}
      {state === 'check' && <p>{t('Die neue Platte oder die Wiederherstellung meldet Fehler. Bewahre die alte Platte unverändert auf und prüfe zuerst den Zustand dieses Speichers und deine Sicherungen.', 'The new disk or the rebuild reports errors. Keep the old disk unchanged and first check the status of this storage and your backups.')}</p>}
      {state === 'done' && memory && (
        <>
          <p>{memory.oldSerial
            ? t('Die neue Platte ist fertig eingebunden. Du kannst die alte jetzt ausbauen. Vergleiche vorher die Seriennummer auf dem Aufkleber.', 'The new disk is fully in use. You can remove the old one now. Compare the serial number on its label first.')
            : t('Die neue Platte ist fertig eingebunden. Die Seriennummer der alten war nicht lesbar: Baue nur eine Platte aus, die in der Übersicht keinem Speicher zugeordnet ist.', 'The new disk is fully in use. The serial number of the old one could not be read: only remove a disk that the overview does not assign to any storage.')}</p>
          <p className="text-stone-600 dark:text-stone-400">{t('Schalte das Gerät vorher aus, wenn es keinen Wechsel im Betrieb unterstützt. Auf der alten Platte können noch deine Daten liegen.', 'Shut the device down first if it does not support hot swapping. The old disk may still contain your data.')}</p>
          <Button size="sm" icon="check" onClick={() => onSeen(memory)}>{t('Hinweis schließen', 'Dismiss')}</Button>
        </>
      )}
    </section>
  )
}

/** Einbau der neuen Platte. Ohne freien Anschluss darf nur die sicher erkannte alte Platte weichen. */
function ConnectSteps({ serial, stay, redundant }: { serial?: string; stay: string[]; redundant: boolean }) {
  const { t } = usePrefs()
  return (
    <ol className="list-decimal space-y-1 pl-5 text-sm [overflow-wrap:anywhere]">
      <li>{t('Schalte das Gerät aus, wenn es keinen Wechsel im Betrieb unterstützt.', 'Shut the device down if it does not support hot swapping.')}</li>
      <li>{t('Am sichersten: Lass die alte Platte eingebaut und stecke die neue an einen freien Anschluss.', 'Safest option: leave the old disk installed and connect the new one to a free port.')}</li>
      <li>
        {!redundant
          ? t('Baue die alte Platte nicht vorher aus. Dieser Speicher hat keine zweite Kopie, aus der oraOS die Daten holen könnte.', 'Do not remove the old disk beforehand. This storage has no second copy to rebuild the data from.')
          : serial
            ? <>{t('Ist kein Anschluss frei, ersetze nur die Platte mit der Seriennummer', 'If no port is free, replace only the disk with serial number')} <strong className="font-mono text-xs">{serial}</strong>.</>
            : t('Die alte Platte wird gerade nicht erkannt. Ist kein Anschluss frei, vergleiche die Seriennummern auf den Aufklebern.', 'The old disk is currently not detected. If no port is free, compare the serial numbers on the labels.')}
        {redundant && !serial && stay.length > 0 && <> {t('Diese Platten müssen eingebaut bleiben:', 'These disks must stay installed:')} <span className="font-mono text-xs">{stay.join(', ')}</span></>}
      </li>
      <li>{t('Wähle danach hier „Platten neu einlesen“.', 'Then choose “Refresh disks” here.')}</li>
    </ol>
  )
}

function ReplaceModal({
  pool,
  disks,
  allDisks,
  changed,
  diskError,
  busy,
  error,
  onRefresh,
  onClose,
  onPick,
}: {
  pool: S['Pool']
  disks: S['Disk'][]
  allDisks: S['Disk'][]
  changed: boolean
  diskError: string
  busy: boolean
  error: string
  onRefresh: () => void
  onClose: () => void
  onPick: (old: string, nu: string) => Promise<void>
}) {
  const { t, lang } = usePrefs()
  const [step, setStep] = useState(1)
  const [old, setOld] = useState('')
  const [nu, setNu] = useState('')
  const title = t(`Festplatte in „${pool.name}“ tauschen`, `Replace disk in “${pool.name}”`)
  const online = (d: S['Vdev']) => Number(d.state.toUpperCase() === 'ONLINE')
  const devices = leaves(pool.vdevs).sort((a, b) => online(a) - online(b))
  const source = devices.find((d) => d.guid === old)
  const target = disks.find((d) => d.byId === nu)
  const rebuilding = pool.scan?.state === 'scanning' && pool.scan.function === 'resilver'
  const original = source && `${vdevTitle(source, t)} · GUID ${old}`
  const sourceDisk = source && diskOf(source, allDisks)
  const risk = source && swapRisk(pool.vdevs, old)
  const healthy = source && online(source) && source.readErrors + source.writeErrors + source.checksumErrors === 0
  if (step === 3 && original && target && !rebuilding) {
    return (
      <DiskReview
        title={title}
        summary={t(
          `Ersatz für ${original}. Danach bestätigst du die Änderungen. Entferne die alte Platte erst, wenn oraOS den Tausch als abgeschlossen meldet.`,
          `Replacement for ${original}. Next you confirm the changes. Only remove the old disk once oraOS reports the replacement as finished.`,
        )}
        disks={[target]}
        onBack={() => setStep(2)}
        onClose={onClose}
        onPreview={() => void onPick(old, nu)}
        busy={busy}
        error={error}
      />
    )
  }
  const connect = (
    <ConnectSteps
      serial={sourceDisk?.serial}
      stay={devices.filter((d) => d !== source).flatMap((d) => diskOf(d, allDisks)?.serial || [])}
      redundant={risk?.redundant ?? false}
    />
  )
  return (
    <Modal
      key={step}
      open wide title={title} onClose={onClose}
      footer={
        <>
          <Button onClick={step === 1 ? onClose : () => setStep(1)}>{step === 1 ? t('Abbrechen', 'Cancel') : t('Zurück', 'Back')}</Button>
          <Button variant="primary" disabled={rebuilding || !source || (step === 2 && !target)} onClick={() => setStep(step + 1)}>
            {step === 1 ? t('Weiter', 'Next') : t('SMART prüfen', 'Check SMART')}
          </Button>
        </>
      }
    >
      <SwapSteps now={rebuilding ? 2 : 0} />
      {rebuilding && <Alert tone="info">{t('Die Wiederherstellung läuft bereits.', 'A rebuild is already running.')}</Alert>}
      {rebuilding && pool.scan && (
        <div className="space-y-1">
          <p className="text-sm">{scanText(pool.scan, t, lang)}</p>
          <progress className="bar" value={pool.scan.progress} max={1} aria-label={t('Fortschritt', 'Progress')} />
        </div>
      )}
      {step === 1 ? (
        <>
          <h3 tabIndex={-1} data-autofocus className="font-semibold">{t('Schritt 1 von 3 · Welche Platte soll ersetzt werden?', 'Step 1 of 3 · Which disk needs replacing?')}</h3>
          <SwapBackupStatus />
          <p className="text-sm">{t('Prüfe zuerst deine Sicherung und gleiche die Kennung der betroffenen Platte ab. Entferne keine intakte Platte aus dem Verbund.', 'Check your backup first and verify the affected disk’s identifier. Do not remove a working disk from the array.')}</p>
          {changed && <Alert tone="warn">{t('Die Platten oder ihr Zustand haben sich geändert. Bitte wähle erneut.', 'The disks or their status have changed. Please select again.')}</Alert>}
          {!devices.length && <Alert tone="warn">{t('Keine Platte mit eindeutiger Kennung gefunden.', 'No disk with a unique ID found.')}</Alert>}
          <div className="space-y-2" role="radiogroup" aria-label={t('Bisherige Platte', 'Current disk')}>
            {devices.map((d) => {
              const health = poolHealth(d.state, t)
              const errors = d.readErrors + d.writeErrors + d.checksumErrors
              const disk = diskOf(d, allDisks)
              return (
                <label key={d.guid} className={cx(
                  'flex cursor-pointer items-start gap-3 rounded-xl p-3 text-sm ring-1',
                  d.guid === old ? 'bg-brand-50 ring-brand-500 dark:bg-brand-950/40' : 'ring-stone-200 dark:ring-stone-800',
                )}>
                  <input type="radio" name="replace-old" className="mt-1 size-4 shrink-0 accent-brand-600" checked={d.guid === old} onChange={() => { setOld(d.guid!); setNu('') }} />
                  <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
                    <span className="flex flex-wrap items-center gap-2">
                      <strong>{vdevTitle(d, t)}</strong>
                      <Badge tone={health.tone}>{health.text}</Badge>
                      {errors > 0 && <Badge tone="crit">{t(`${errors} Fehler`, `${errors} errors`)}</Badge>}
                    </span>
                    {disk
                      ? <span className="block">{diskLabel(disk, lang)} · {t('Seriennr.', 'Serial')} <span className="font-mono text-xs">{disk.serial || '–'}</span></span>
                      : <span className="block text-stone-600 dark:text-stone-400">{t('Wird vom Gerät gerade nicht erkannt.', 'Currently not detected by the device.')}</span>}
                    <span className="font-mono text-xs">GUID {d.guid}</span>
                  </span>
                </label>
              )
            })}
          </div>
          {healthy && <Alert tone="info">{t('Diese Platte meldet keinen Fehler. Tausche sie nur, wenn du das bewusst möchtest, etwa gegen eine größere.', 'This disk reports no errors. Only replace it if you mean to, for example with a larger one.')}</Alert>}
          {risk && !risk.redundant && <Alert tone="warn">{t('Dieser Speicher hat keine Ausfallsicherheit. Die alte Platte muss bis zum Ende angeschlossen und lesbar bleiben. Sichere vorher alle wichtigen Daten.', 'This storage has no redundancy. The old disk must stay connected and readable until the end. Back up all important data first.')}</Alert>}
          {!!risk?.others.length && <Alert tone="warn">{t('Im selben Verbund ist noch eine andere Platte gestört:', 'Another disk in the same array has a problem:')} {risk.others.map((v) => vdevTitle(v, t)).join(', ')}. {t('Sichere zuerst alle wichtigen Daten und prüfe die Kabel.', 'Back up all important data and check the cables first.')}</Alert>}
        </>
      ) : (
        <>
          <h3 tabIndex={-1} data-autofocus className="font-semibold">{t('Schritt 2 von 3 · Ersatzplatte wählen', 'Step 2 of 3 · Choose a replacement disk')}</h3>
          <p className="text-sm [overflow-wrap:anywhere]">{t('Ersatz für', 'Replacement for')} {original}</p>
          <p className="text-sm">{t('Wähle eine mindestens gleich große, freie Platte. oraOS prüft die Größe vor dem Tausch. Die Wiederherstellung kann mehrere Stunden dauern.', 'Choose a free disk of at least the same size. oraOS checks its size before replacement. Rebuilding can take several hours.')}</p>
          {diskError ? <Alert tone="crit">{diskError}</Alert> : (
            <DiskCheckList disks={disks} selected={[nu]} onToggle={setNu} multi={false} />
          )}
          {target && sourceDisk && target.sizeBytes < sourceDisk.sizeBytes && <Alert tone="warn">{t('Diese Platte ist kleiner als die bisherige und passt vielleicht nicht.', 'This disk is smaller than the current one and may not fit.')}</Alert>}
          {disks.length ? <Details summary={t('Neue Platte noch nicht dabei? So schließt du sie an', 'New disk not listed? How to connect it')}>{connect}</Details> : connect}
        </>
      )}
      <Button size="sm" icon="refresh" onClick={onRefresh}>{t('Platten neu einlesen', 'Refresh disks')}</Button>
    </Modal>
  )
}

// ---------- Ordner ----------

function kindText(k: S['Dataset']['kind'], t: T): string {
  switch (k) {
    case 'pool':
      return t('Hauptordner', 'Main folder')
    case 'app':
      return t('App-Daten', 'App data')
    case 'system':
      return t('System', 'System')
    default:
      return t('Ordner', 'Folder')
  }
}

function FoldersTab() {
  const { t, lang } = usePrefs()
  const ds = useApi<{ datasets: S['Dataset'][] }>('/datasets')
  const pools = useApi<{ pools: S['Pool'][] }>('/pools')
  const reload = () => {
    void ds.reload()
    void pools.reload()
  }
  useEvents(['pool.changed', 'ws.reconnected'], reload)
  const plan = usePlan()
  const [creating, setCreating] = useState(false)
  const [quotaFor, setQuotaFor] = useState<S['Dataset'] | null>(null)

  const failed = (error: string) => (
    <Alert tone="crit" title={error}>
      <Button size="sm" icon="refresh" onClick={reload}>{t('Erneut versuchen', 'Try again')}</Button>
    </Alert>
  )
  if (ds.loading) return <Loading />
  if (ds.error && !ds.data) return failed(ds.error)
  const list = (ds.data?.datasets ?? []).filter((d) => d.kind !== 'system')
  const poolNames = (pools.data?.pools ?? []).map((p) => p.name)

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-stone-600 dark:text-stone-400">{t('Ordner kannst du später im Netzwerk freigeben. Eine Grenze (Kontingent) verhindert, dass ein Ordner alles belegt.', 'Folders can be shared on the network later. A limit (quota) stops a folder from filling everything.')}</p>
        <Button variant="primary" icon="plus" disabled={poolNames.length === 0} onClick={() => setCreating(true)}>
          {t('Ordner anlegen', 'Create folder')}
        </Button>
      </div>
      <ErrorText error={plan.error || ds.error} />
      {/* Ohne Speicherliste ist „Ordner anlegen“ gesperrt, das braucht einen Grund. */}
      {pools.error && !pools.data && failed(pools.error)}
      {list.length === 0 && <Empty icon="storage" title={t('Noch keine Ordner', 'No folders yet')}>{t('Lege zuerst einen Speicher an.', 'Create storage first.')}</Empty>}
      <div className="grid gap-4 md:grid-cols-2">
        {list.map((d) => (
          <Card key={d.name}>
            <div className="space-y-3">
              <div className="flex flex-wrap items-center gap-2">
                <p className="font-semibold break-all">{d.name}</p>
                <Badge tone={d.kind === 'folder' ? 'info' : 'neutral'}>{kindText(d.kind, t)}</Badge>
                {(d.shares ?? []).map((s) => (
                  <Badge key={s} tone="ok">
                    <Icon name="share" className="size-3" /> {s}
                  </Badge>
                ))}
              </div>
              <p className="text-sm text-stone-600 dark:text-stone-400">
                {bytes(d.usedBytes, lang)} {t('belegt', 'used')} · {bytes(d.availableBytes, lang)} {t('frei', 'free')}
                {d.quotaBytes > 0 && ` · ${t('Grenze', 'Limit')} ${bytes(d.quotaBytes, lang)}`}
                {d.compressRatio && d.compressRatio > 1.05 ? ` · ${t('Platzersparnis', 'Space saving')} ${d.compressRatio.toFixed(2)}×` : ''}
              </p>
              {d.quotaBytes > 0 && <Bar value={d.usedBytes} max={d.quotaBytes} label={t('Belegung', 'Usage')} />}
              {d.mountpoint ? (
                <p className="font-mono text-xs text-stone-500">{d.mountpoint}</p>
              ) : (
                <p className="text-sm text-amber-700 dark:text-amber-400">
                  {t('Nicht eingehängt – der Inhalt ist gerade nicht erreichbar.', 'Not mounted – the content is unavailable right now.')}
                </p>
              )}
              {d.kind === 'folder' && (
                <div className="flex flex-wrap justify-end gap-2">
                  <Button size="sm" icon="edit" onClick={() => setQuotaFor(d)}>
                    {t('Grenze ändern', 'Change limit')}
                  </Button>
                  <Button
                    size="sm"
                    variant="danger"
                    icon="trash"
                    busy={plan.busy}
                    onClick={() => void plan.start(t(`Ordner „${d.name}“ löschen`, `Delete folder “${d.name}”`), { action: 'dataset.destroy', datasetDestroy: { name: d.name } })}
                  >
                    {t('Löschen', 'Delete')}
                  </Button>
                </div>
              )}
            </div>
          </Card>
        ))}
      </div>
      {creating && <CreateFolderModal pools={poolNames} onClose={() => setCreating(false)} onDone={() => void ds.reload()} />}
      {quotaFor && <QuotaModal ds={quotaFor} onClose={() => setQuotaFor(null)} onDone={() => void ds.reload()} />}
      <ConfirmPlan preview={plan.preview} title={plan.title} onClose={plan.clear} onDone={() => void ds.reload()} />
    </div>
  )
}

function CreateFolderModal({ pools, onClose, onDone }: { pools: string[]; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [pool, setPool] = useState(pools[0] ?? '')
  const [name, setName] = useState('')
  const [quota, setQuota] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const ok = /^[a-z0-9][a-z0-9_-]{0,63}$/.test(name)
  const save = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.post('/datasets', { pool, name, quotaBytes: gbToBytes(quota) })
      onDone()
      onClose()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t('Ordner anlegen', 'Create folder')}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" busy={busy} disabled={!ok || !pool} onClick={() => void save()}>
            {t('Anlegen', 'Create')}
          </Button>
        </>
      }
    >
      {pools.length > 1 && (
        <Field label={t('Speicher', 'Storage')} htmlFor="folder-pool">
          <Select id="folder-pool" value={pool} onChange={(e) => setPool(e.target.value)}>
            {pools.map((p) => (
              <option key={p}>{p}</option>
            ))}
          </Select>
        </Field>
      )}
      <TextField
        label={t('Name', 'Name')}
        hint={t('z. B. fotos, dokumente, familie – Kleinbuchstaben, Ziffern, - und _.', 'e.g. photos, documents – lowercase letters, digits, - and _.')}
        value={name}
        onChange={(e) => setName(e.target.value.toLowerCase())}
        error={name && !ok ? t('Dieser Name ist nicht erlaubt.', 'This name is not allowed.') : undefined}
        maxLength={64}
        data-autofocus
      />
      <TextField label={t('Grenze in GB (optional)', 'Limit in GB (optional)')} hint={t('Leer lassen = keine Grenze.', 'Leave empty = no limit.')} inputMode="decimal" value={quota} onChange={(e) => setQuota(e.target.value)} />
      <ErrorText error={err} />
    </Modal>
  )
}

function QuotaModal({ ds, onClose, onDone }: { ds: S['Dataset']; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [quota, setQuota] = useState(bytesToGb(ds.quotaBytes))
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const save = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.patch(`/datasets/${encPath(ds.name)}`, { quotaBytes: gbToBytes(quota) })
      onDone()
      onClose()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t(`Grenze für „${ds.name}“`, `Limit for “${ds.name}”`)}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" busy={busy} onClick={() => void save()}>
            {t('Speichern', 'Save')}
          </Button>
        </>
      }
    >
      <TextField label={t('Grenze in GB', 'Limit in GB')} hint={t('Leer lassen = keine Grenze.', 'Leave empty = no limit.')} inputMode="decimal" value={quota} onChange={(e) => setQuota(e.target.value)} data-autofocus />
      <ErrorText error={err} />
    </Modal>
  )
}

// ---------- Sicherungspunkte ----------

function SnapshotsTab() {
  const { t, lang } = usePrefs()
  const ds = useApi<{ datasets: S['Dataset'][] }>('/datasets')
  const targets = (ds.data?.datasets ?? []).filter((d) => d.kind !== 'system')
  const [picked, setPicked] = useState('')
  const dataset = picked || targets[0]?.name || ''
  const snaps = useApi<{ snapshots: S['Snapshot'][] }>(dataset ? `/snapshots?dataset=${enc(dataset)}` : null)
  const plan = usePlan()
  const [label, setLabel] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  if (ds.loading) return <Loading />
  if (ds.error && !ds.data) return <Alert tone="crit">{ds.error}</Alert>
  if (targets.length === 0) return <Empty icon="camera" title={t('Noch keine Ordner', 'No folders yet')}>{t('Lege zuerst einen Speicher an.', 'Create storage first.')}</Empty>

  const create = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.post('/snapshots', { dataset, label })
      setLabel('')
      void snaps.reload()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const list = [...(snaps.data?.snapshots ?? [])].sort((a, b) => b.createdAt.localeCompare(a.createdAt))
  const labelOk = /^[a-z0-9-]{0,40}$/.test(label)

  return (
    <div className="space-y-4">
      <Alert tone="info">
        {t('Ein Sicherungspunkt hält den Zustand eines Ordners fest. Gelöschte oder überschriebene Dateien lassen sich damit zurückholen. Er schützt aber nicht vor dem Ausfall aller Festplatten – dafür braucht es eine Kopie auf einem anderen Gerät.', 'A restore point captures the state of a folder. Deleted or overwritten files can be recovered from it. It does not protect against all disks failing – that needs a copy on another device.')}
      </Alert>
      <Card>
        <div className="grid gap-4 md:grid-cols-[1fr_1fr_auto] md:items-end">
          <Field label={t('Ordner', 'Folder')} htmlFor="snap-ds">
            <Select id="snap-ds" disabled={busy || plan.busy} value={dataset} onChange={(e) => setPicked(e.target.value)}>
              {targets.map((d) => (
                <option key={d.name} value={d.name}>
                  {d.name}
                </option>
              ))}
            </Select>
          </Field>
          <TextField
            label={t('Bezeichnung (optional)', 'Label (optional)')}
            placeholder={t('vor-update', 'before-update')}
            value={label}
            maxLength={40}
            disabled={busy}
            onChange={(e) => setLabel(e.target.value.toLowerCase())}
            error={!labelOk ? t('Nur Kleinbuchstaben, Ziffern und -.', 'Only lowercase letters, digits and -.') : undefined}
          />
          <Button variant="primary" icon="camera" busy={busy} disabled={!labelOk} onClick={() => void create()}>
            {t('Jetzt festhalten', 'Create now')}
          </Button>
        </div>
        <ErrorText error={err || plan.error || ds.error} />
      </Card>
      {dataset && <PolicyCard key={dataset} dataset={dataset} />}
      <Card title={t('Vorhandene Sicherungspunkte', 'Existing restore points')} icon="camera">
        {snaps.loading && <Loading />}
        {snaps.error && <Alert tone="crit">{snaps.error}</Alert>}
        {snaps.data && list.length === 0 && <p className="text-sm text-stone-500">{t('Für diesen Ordner gibt es noch keine.', 'None for this folder yet.')}</p>}
        <ul className="divide-y divide-stone-200 dark:divide-stone-800">
          {list.map((s) => (
            <li key={s.name} className="flex flex-wrap items-center justify-between gap-3 py-3">
              <div className="min-w-0">
                <p className="font-medium">
                  {dateTime(s.createdAt, lang)} {s.auto && <Badge>{t('automatisch', 'automatic')}</Badge>}
                </p>
                <p className="text-xs text-stone-500">
                  {s.label || '–'} · {bytes(s.usedBytes, lang)} {t('eigener Platz', 'own space')}
                </p>
              </div>
              <div className="flex gap-2">
                <Button
                  size="sm"
                  icon="refresh"
                  busy={plan.busy}
                  onClick={() => void plan.start(t('Ordner zurücksetzen', 'Roll back folder'), { action: 'snapshot.rollback', snapshotRollback: { name: s.name } })}
                >
                  {t('Zurücksetzen', 'Roll back')}
                </Button>
                <Button
                  size="sm"
                  variant="danger"
                  icon="trash"
                  busy={plan.busy}
                  onClick={() => void plan.start(t('Sicherungspunkt löschen', 'Delete restore point'), { action: 'snapshot.destroy', snapshotDestroy: { name: s.name } })}
                >
                  {t('Löschen', 'Delete')}
                </Button>
              </div>
            </li>
          ))}
        </ul>
      </Card>
      <ConfirmPlan preview={plan.preview} title={plan.title} onClose={plan.clear} onDone={() => void snaps.reload()} />
    </div>
  )
}

function PolicyCard({ dataset }: { dataset: string }) {
  const { t } = usePrefs()
  const pol = useApi<{ policies: S['SnapshotPolicy'][] }>('/snapshot-policies')
  const found = pol.data?.policies.find((p) => p.dataset === dataset)
  const [edit, setEdit] = useState<S['SnapshotPolicy'] | null>(null)
  const cur = edit ?? found ?? { dataset, enabled: false, hourly: 24, daily: 14, weekly: 8, monthly: 12 }
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const [err, setErr] = useState('')
  const set = (p: Partial<S['SnapshotPolicy']>) => {
    setMsg('')
    setEdit({ ...cur, ...p })
  }
  const save = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.put('/snapshot-policies', cur)
      setEdit(null)
      await pol.reload()
      setMsg(t('Gespeichert.', 'Saved.'))
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const num = (k: 'hourly' | 'daily' | 'weekly' | 'monthly', de: string, en: string) => (
    <TextField label={t(de, en)} type="number" min={0} max={1000} value={String(cur[k])} disabled={busy || !cur.enabled} onChange={(e) => set({ [k]: Math.max(0, Math.min(1000, Number(e.target.value) || 0)) })} />
  )
  return (
    <Card title={t('Automatische Sicherungspunkte', 'Automatic restore points')} icon="refresh">
      {pol.loading ? (
        <Loading />
      ) : pol.error ? (
        <Alert tone="crit">
          <p>{pol.error}</p>
          <Button size="sm" onClick={() => void pol.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>
      ) : (
        <div className="space-y-4">
          <Toggle disabled={busy} checked={cur.enabled} onChange={(v) => set({ enabled: v })} label={t(`Für „${dataset}“ automatisch anlegen`, `Create automatically for “${dataset}”`)} hint={t('Ältere werden nach den Zahlen unten automatisch aufgeräumt.', 'Older ones are cleaned up according to the numbers below.')} />
          <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
            {num('hourly', 'Stündliche behalten', 'Keep hourly')}
            {num('daily', 'Tägliche behalten', 'Keep daily')}
            {num('weekly', 'Wöchentliche behalten', 'Keep weekly')}
            {num('monthly', 'Monatliche behalten', 'Keep monthly')}
          </div>
          <div className="flex items-center justify-end gap-3">
            {msg && <span className="text-sm text-emerald-700 dark:text-emerald-400">{msg}</span>}
            <Button variant="primary" busy={busy} disabled={!edit} onClick={() => void save()}>
              {t('Speichern', 'Save')}
            </Button>
          </div>
          <ErrorText error={err} />
        </div>
      )}
    </Card>
  )
}

// ---------- Automatik ----------

function SchedulesTab() {
  const { t, lang } = usePrefs()
  const sch = useApi<S['Schedules']>('/schedules')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  if (sch.loading) return <Loading />
  if (sch.error && !sch.data) return <Alert tone="crit">{sch.error}</Alert>
  const s = sch.data
  if (!s) return null
  const save = async (p: Partial<S['Schedules']>) => {
    setBusy(true)
    setErr('')
    try {
      await api.put('/schedules', { scrubEnabled: s.scrubEnabled, smartEnabled: s.smartEnabled, ...p })
      await sch.reload()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card title={t('Regelmäßige Prüfungen', 'Regular checks')} icon="shield">
      <div className="space-y-6">
        <Toggle
          checked={s.scrubEnabled}
          disabled={busy}
          onChange={(v) => void save({ scrubEnabled: v })}
          label={t('Speicher monatlich prüfen', 'Check storage monthly')}
          hint={
            <>
              {t('Liest alle Daten und repariert schleichende Fehler automatisch.', 'Reads all data and repairs silent errors automatically.')}{' '}
              {s.lastScrubAt && `${t('Zuletzt', 'Last')}: ${dateTime(s.lastScrubAt, lang)}`}
            </>
          }
        />
        <Toggle
          checked={s.smartEnabled}
          disabled={busy}
          onChange={(v) => void save({ smartEnabled: v })}
          label={t('Festplatten wöchentlich testen', 'Test disks weekly')}
          hint={
            <>
              {t('Kurzer Selbsttest jeder Platte; bei Auffälligkeiten bekommst du eine Nachricht.', 'Short self-test of every disk; you get a message if anything looks wrong.')}{' '}
              {s.lastSmartAt && `${t('Zuletzt', 'Last')}: ${dateTime(s.lastSmartAt, lang)}`}
            </>
          }
        />
        <ErrorText error={err || sch.error} />
      </div>
    </Card>
  )
}
