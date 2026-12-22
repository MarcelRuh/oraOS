// Speicher: Pools anlegen/prüfen/erweitern, Ordner, Schnappschüsse, Zeitpläne.
import { useMemo, useState } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { bytes, bytesToGb, dateTime, gbToBytes, percent } from '../lib/format'
import { poolHealth, poolSpace } from '../lib/labels'
import { Alert, Badge, Bar, Button, Card, cx, Details, Empty, ErrorText, Field, Loading, Modal, PageHeader, Select, Tabs, TextField, Toggle } from '../components/ui'
import { ConfirmPlan, usePlan } from '../components/ConfirmPlan'
import { RunningJobs } from '../components/JobProgress'
import { Icon } from '../components/icons'
import { diskLabel } from './Disks'

type Tab = 'pools' | 'folders' | 'snapshots' | 'schedules'
type T = (de: string, en: string) => string

const encPath = (name: string) => name.split('/').map(enc).join('/')

export function StoragePage() {
  const { t } = usePrefs()
  const [tab, setTab] = useState<Tab>('pools')
  return (
    <>
      <PageHeader
        title={t('Speicher', 'Storage')}
        subtitle={t('Hier fasst du Festplatten zu einem Speicher zusammen und legst Ordner und Sicherungspunkte an.', 'Combine disks into storage and manage folders and restore points.')}
      />
      <Tabs<Tab>
        value={tab}
        onChange={setTab}
        tabs={[
          { id: 'pools', label: t('Speicher', 'Storage') },
          { id: 'folders', label: t('Ordner', 'Folders') },
          { id: 'snapshots', label: t('Sicherungspunkte', 'Restore points') },
          { id: 'schedules', label: t('Automatik', 'Automation') },
        ]}
      />
      {tab === 'pools' && <PoolsTab />}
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

function PoolsTab() {
  const { t } = usePrefs()
  const pools = useApi<{ pools: S['Pool'][]; zfsAvailable: boolean }>('/pools')
  const inv = useApi<S['Inventory']>('/disks')
  useEvents(['pool.changed', 'disks.changed', 'job'], (m) => {
    if (m.type === 'job') {
      const j = m.data as { state?: string } | undefined
      if (j?.state === 'running') return
    }
    void pools.reload()
    void inv.reload()
  })
  const plan = usePlan()
  const [creating, setCreating] = useState(false)
  const [expandPool, setExpandPool] = useState<S['Pool'] | null>(null)
  const [replacePool, setReplacePool] = useState<S['Pool'] | null>(null)
  const free = availableDisks(inv.data)
  const reload = () => {
    void pools.reload()
    void inv.reload()
  }

  if (pools.loading) return <Loading />
  if (pools.error) return <Alert tone="crit">{pools.error}</Alert>
  if (pools.data && !pools.data.zfsAvailable && inv.loading) return <Loading />
  if (pools.data && !pools.data.zfsAvailable && inv.data?.container)
    return (
      <Alert tone="info" title={t('Speicherverwaltung im Container nicht möglich', 'Storage management is not possible in a container')}>
        {t(
          'oraOS läuft in einem Container und kann dort kein ZFS nutzen. Speicher, Ordner, Freigaben und Apps brauchen aber einen ZFS-Speicher. Für den vollen Umfang installiere oraOS direkt auf dem Gerät oder in einer virtuellen Maschine (VM) mit durchgereichten Festplatten.',
          'oraOS is running in a container and cannot use ZFS there. Storage, folders, shares and apps need ZFS storage, though. For the full feature set, install oraOS directly on the device or in a virtual machine (VM) with passed-through disks.',
        )}
      </Alert>
    )
  if (pools.data && !pools.data.zfsAvailable)
    return (
      <Alert tone="warn" title={t('Speicherverwaltung nicht verfügbar', 'Storage management unavailable')}>
        {t('Das Dateisystem ZFS ist auf diesem Gerät nicht installiert oder nicht geladen. Details stehen im Protokoll.', 'The ZFS file system is not installed or not loaded on this device. Details are in the log.')}
      </Alert>
    )
  const list = pools.data?.pools ?? []

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-stone-600 dark:text-stone-400">
          {inv.error ? t('Freie Festplatten unbekannt.', 'Available disks unknown.') : inv.loading ? t('Festplatten werden geladen …', 'Loading disks …') : free.length === 1
            ? t('1 freie Festplatte verfügbar.', '1 free disk available.')
            : t(`${free.length} freie Festplatten verfügbar.`, `${free.length} free disks available.`)}
        </p>
        <Button variant="primary" icon="plus" onClick={() => setCreating(true)} disabled={!!inv.error || free.length === 0}>
          {t('Speicher anlegen', 'Create storage')}
        </Button>
      </div>
      <ErrorText error={plan.error} />
      {inv.error && <Alert tone="crit" title={t('Festplatten konnten nicht geladen werden.', 'Could not load disks.')}>
        <p>{inv.error}</p>
        <Button size="sm" onClick={() => void inv.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
      </Alert>}
      <RunningJobs prefix="pool." />
      {list.length === 0 && !inv.error && !inv.loading && (
        <Empty icon="storage" title={t('Noch kein Speicher angelegt', 'No storage yet')}>
          {free.length > 0
            ? t('Klicke auf „Speicher anlegen“ und wähle die Festplatten aus, die du nutzen möchtest.', 'Click “Create storage” and choose the disks you want to use.')
            : t('Baue eine freie Festplatte ein. Die Systemplatte kann nicht verwendet werden.', 'Install a free disk. The system disk cannot be used.')}
        </Empty>
      )}
      {list.map((p) => (
        <PoolCard
          key={p.name}
          pool={p}
          freeCount={inv.error ? 0 : free.length}
          onChanged={reload}
          onExpand={() => setExpandPool(p)}
          onReplace={() => setReplacePool(p)}
          onDestroy={() => void plan.start(t(`Speicher „${p.name}“ löschen`, `Delete storage “${p.name}”`), { action: 'pool.destroy', poolDestroy: { pool: p.name } })}
        />
      ))}
      {creating && (
        <CreatePoolModal
          disks={free}
          onClose={() => setCreating(false)}
          onPlan={async (body) => {
            if (await plan.start(t('Speicher anlegen', 'Create storage'), body)) setCreating(false)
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
      {replacePool && (
        <ReplaceModal
          pool={replacePool}
          disks={free}
          busy={plan.busy}
          error={plan.error}
          onClose={() => setReplacePool(null)}
          onPick={async (old, nu) => {
            if (await plan.start(t('Festplatte tauschen', 'Replace disk'), { action: 'pool.replace', poolReplace: { pool: replacePool.name, old, new: nu } })) setReplacePool(null)
          }}
        />
      )}
      <ConfirmPlan preview={plan.preview} title={plan.title} onClose={plan.clear} onDone={reload} />
    </div>
  )
}

function scanText(s: S['PoolScan'], t: T, lang: 'de' | 'en'): string {
  const what = s.function === 'scrub' ? t('Prüfung', 'Check') : t('Wiederherstellung', 'Rebuild')
  if (s.state === 'scanning') return `${what} ${t('läuft', 'running')}: ${percent(s.progress * 100, lang)}`
  if (s.state === 'canceled') return `${what} ${t('abgebrochen', 'canceled')}${s.endedAt ? ' · ' + dateTime(s.endedAt, lang) : ''}`
  const err = s.errors === 0 ? t('keine Fehler', 'no errors') : t(`${s.errors} Fehler`, `${s.errors} errors`)
  return `${t('Letzte', 'Last')} ${what}: ${s.endedAt ? dateTime(s.endedAt, lang) : '–'} · ${err}`
}

function PoolCard({
  pool,
  freeCount,
  onChanged,
  onExpand,
  onReplace,
  onDestroy,
}: {
  pool: S['Pool']
  freeCount: number
  onChanged: () => void
  onExpand: () => void
  onReplace: () => void
  onDestroy: () => void
}) {
  const { t, lang } = usePrefs()
  const h = poolHealth(pool.health, t)
  const space = poolSpace(pool)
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

  return (
    <Card
      icon="storage"
      title={
        <span className="flex flex-wrap items-center gap-2">
          {pool.name} <Badge tone={h.tone}>{h.text}</Badge>
        </span>
      }
      actions={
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
          <Button size="sm" icon="plus" disabled={freeCount === 0} onClick={onExpand}>
            {t('Erweitern', 'Expand')}
          </Button>
          <Button size="sm" icon="refresh" disabled={freeCount === 0} onClick={onReplace}>
            {t('Platte tauschen', 'Replace disk')}
          </Button>
          <Button size="sm" variant="danger" icon="trash" onClick={onDestroy}>
            {t('Löschen', 'Delete')}
          </Button>
        </div>
      }
    >
      <div className="space-y-4">
        <div>
          <div className="mb-1 flex justify-between text-sm">
            <span>
              {bytes(space.used, lang)} {t('belegt', 'used')}
            </span>
            <span className="text-stone-500">
              {bytes(space.free, lang)} {t('frei von', 'free of')} {bytes(space.size, lang)}
            </span>
          </div>
          <Bar value={pool.capacityPercent} label={t('Belegung', 'Usage')} />
        </div>
        {pool.capacityPercent >= 80 && (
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
        {pool.scan && (
          <div className="space-y-1">
            <p className="text-sm text-stone-600 dark:text-stone-400">{scanText(pool.scan, t, lang)}</p>
            {pool.scan.state === 'scanning' && <Bar value={pool.scan.progress * 100} label={t('Fortschritt', 'Progress')} />}
          </div>
        )}
        <ErrorText error={err} />
        <Details summary={t('Aufbau und Festplatten', 'Layout and disks')}>
          <VdevTree vdevs={pool.vdevs} />
          {(pool.spares ?? []).length > 0 && (
            <>
              <p className="mt-3 text-xs font-semibold text-stone-500 uppercase">{t('Reserve', 'Spares')}</p>
              <VdevTree vdevs={pool.spares ?? []} />
            </>
          )}
          {(pool.cache ?? []).length > 0 && (
            <>
              <p className="mt-3 text-xs font-semibold text-stone-500 uppercase">{t('Zwischenspeicher', 'Cache')}</p>
              <VdevTree vdevs={pool.cache ?? []} />
            </>
          )}
        </Details>
      </div>
    </Card>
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

function VdevTree({ vdevs, depth = 0 }: { vdevs: S['Vdev'][]; depth?: number }) {
  const { t } = usePrefs()
  return (
    <ul className={cx('space-y-1', depth > 0 && 'ml-5 border-l border-stone-300 pl-3 dark:border-stone-700')}>
      {vdevs.map((v) => {
        const h = poolHealth(v.state, t)
        const errs = v.readErrors + v.writeErrors + v.checksumErrors
        return (
          <li key={v.guid ?? v.name} className="text-sm">
            <div className="flex flex-wrap items-center gap-2 py-0.5">
              <Icon name={v.children?.length ? 'storage' : 'disk'} className="size-4 text-stone-400" />
              <span className="font-mono text-xs break-all">{vdevTitle(v, t)}</span>
              <Badge tone={h.tone}>{h.text}</Badge>
              {errs > 0 && (
                <Badge tone="crit">
                  {errs} {t('Fehler', 'errors')}
                </Badge>
              )}
            </div>
            {v.children && v.children.length > 0 && <VdevTree vdevs={v.children} depth={depth + 1} />}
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
              <span className="min-w-0 flex-1">
                <span className="block font-medium">{diskLabel(d, lang)}</span>
                <span className="block text-xs text-stone-500">
                  {t('Seriennr.', 'Serial')} <span className="font-mono">{d.serial}</span>
                </span>
                {d.hasData && (
                  <span className="mt-1 block text-xs font-semibold text-amber-700 dark:text-amber-400">
                    {t('Enthält Daten – sie werden gelöscht!', 'Contains data – it will be erased!')}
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
  onClose,
  onPlan,
  busy,
  error,
}: {
  disks: S['Disk'][]
  onClose: () => void
  onPlan: (body: object) => Promise<void>
  busy: boolean
  error: string
}) {
  const { t } = usePrefs()
  const [step, setStep] = useState(1)
  const [sel, setSel] = useState<string[]>(disks.length <= 4 ? disks.map((d) => d.byId) : [])
  const [choice, setChoice] = useState<S['LayoutChoice'] | null>(null)
  const [kind, setKind] = useState('')
  const [name, setName] = useState(t('daten', 'data'))
  const [loading, setLoading] = useState(false)
  const [err, setErr] = useState('')

  const toggle = (id: string) => setSel((s) => (s.includes(id) ? s.filter((x) => x !== id) : [...s, id]))
  const loadLayouts = async () => {
    setLoading(true)
    setErr('')
    try {
      const c = await api.post<S['LayoutChoice']>('/pools/layouts', { disks: sel })
      setChoice(c)
      setKind(c.recommended.kind)
      setStep(2)
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setLoading(false)
    }
  }
  const nameOk = /^[a-z][a-z0-9_-]{0,31}$/.test(name)
  const opt = choice?.options.find((o) => o.kind === kind)

  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t('Speicher anlegen', 'Create storage')}
      footer={
        step === 1 ? (
          <>
            <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant="primary" busy={loading} disabled={sel.length === 0} onClick={() => void loadLayouts()}>
              {t('Weiter', 'Next')}
            </Button>
          </>
        ) : (
          <>
            <Button onClick={() => setStep(1)}>{t('Zurück', 'Back')}</Button>
            <Button variant="primary" busy={busy} disabled={!nameOk || !opt} onClick={() => void onPlan({ action: 'pool.create', pool: { name, layout: kind, disks: sel } })}>
              {t('Vorschau anzeigen', 'Show preview')}
            </Button>
          </>
        )
      }
    >
      {step === 1 && (
        <>
          <p className="text-sm text-stone-600 dark:text-stone-400">
            {t('Schritt 1 von 2: Welche Festplatten sollen zum Speicher gehören?', 'Step 1 of 2: Which disks should belong to the storage?')}
          </p>
          <fieldset disabled={loading} aria-label={t('Festplatten', 'Disks')}>
            <DiskCheckList disks={disks} selected={sel} onToggle={toggle} multi />
          </fieldset>
        </>
      )}
      {step === 2 && choice && (
        <>
          <p className="text-sm text-stone-600 dark:text-stone-400">
            {t('Schritt 2 von 2: Wie sollen die Platten zusammenarbeiten?', 'Step 2 of 2: How should the disks work together?')}
          </p>
          <div className="space-y-2" role="radiogroup" aria-label={t('Speicherlayout', 'Storage layout')}>
            {choice.options.map((o) => (
              <label
                key={o.kind}
                className={cx(
                  'block rounded-xl p-4 ring-1 transition-colors',
                  o.reason ? 'cursor-not-allowed opacity-60 ring-stone-200 dark:ring-stone-800' : 'cursor-pointer',
                  !o.reason && kind === o.kind ? 'bg-brand-50 ring-2 ring-brand-500 dark:bg-brand-950/40' : !o.reason && 'ring-stone-200 hover:bg-stone-50 dark:ring-stone-800 dark:hover:bg-stone-800/50',
                )}
              >
                <span className="flex items-start gap-3">
                  <input type="radio" name="layout" className="mt-1 size-4 accent-brand-600" checked={kind === o.kind} disabled={!!o.reason} onChange={() => setKind(o.kind)} />
                  <span className="min-w-0 flex-1 space-y-1">
                    <span className="flex flex-wrap items-center gap-2 font-semibold">
                      {o.title}
                      {o.kind === choice.recommended.kind && <Badge tone="ok">{t('Empfohlen', 'Recommended')}</Badge>}
                    </span>
                    {o.reason ? (
                      <span className="block text-sm">{o.reason}</span>
                    ) : (
                      <>
                        <span className="block text-sm">
                          {t('Nutzbar', 'Usable')}: <strong>{o.usableText}</strong> · {o.toleranceText}
                        </span>
                        {(o.warnings ?? []).map((w) => (
                          <span key={w} className="block text-sm text-amber-700 dark:text-amber-400">
                            {w}
                          </span>
                        ))}
                        {(o.hints ?? []).map((w) => (
                          <span key={w} className="block text-xs text-stone-500">
                            {w}
                          </span>
                        ))}
                      </>
                    )}
                  </span>
                </span>
              </label>
            ))}
          </div>
          <TextField
            label={t('Name des Speichers', 'Storage name')}
            hint={t('Kleinbuchstaben, Ziffern, - und _; beginnt mit einem Buchstaben.', 'Lowercase letters, digits, - and _; starts with a letter.')}
            value={name}
            onChange={(e) => setName(e.target.value.toLowerCase())}
            error={name && !nameOk ? t('Dieser Name ist nicht erlaubt.', 'This name is not allowed.') : undefined}
            maxLength={32}
          />
          <Alert tone="info">{t('Im nächsten Schritt siehst du genau, was passiert, und musst es bestätigen. Bis dahin wird nichts verändert.', 'Next you will see exactly what happens and must confirm it. Nothing is changed until then.')}</Alert>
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
      title={title}
      footer={
        <>
          <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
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
  return vs.flatMap((v) => (v.children && v.children.length > 0 ? leaves(v.children) : v.guid ? [v] : []))
}

function ReplaceModal({
  pool,
  disks,
  busy,
  error,
  onClose,
  onPick,
}: {
  pool: S['Pool']
  disks: S['Disk'][]
  busy: boolean
  error: string
  onClose: () => void
  onPick: (old: string, nu: string) => Promise<void>
}) {
  const { t } = usePrefs()
  const devs = useMemo(() => leaves(pool.vdevs), [pool.vdevs])
  const broken = devs.find((d) => d.state.toUpperCase() !== 'ONLINE')
  const [old, setOld] = useState(broken?.guid ?? devs[0]?.guid ?? '')
  const [nu, setNu] = useState<string[]>([])
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t(`Festplatte in „${pool.name}“ tauschen`, `Replace disk in “${pool.name}”`)}
      footer={
        <>
          <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" busy={busy} disabled={!old || nu.length !== 1} onClick={() => void onPick(old, nu[0])}>
            {t('Vorschau anzeigen', 'Show preview')}
          </Button>
        </>
      }
    >
      <Field label={t('Welche Platte soll raus?', 'Which disk should be replaced?')} htmlFor="replace-old">
        <Select id="replace-old" value={old} onChange={(e) => setOld(e.target.value)}>
          {devs.map((d) => (
            <option key={d.guid} value={d.guid}>
              {(d.path ?? d.name).split('/').pop()} – {d.state}
            </option>
          ))}
        </Select>
      </Field>
      <p className="text-sm font-medium">{t('Welche neue Platte kommt rein?', 'Which new disk goes in?')}</p>
      <DiskCheckList disks={disks} selected={nu} onToggle={(id) => setNu([id])} multi={false} />
      <Alert tone="info">{t('Die Daten werden danach automatisch auf die neue Platte kopiert. Das kann Stunden dauern; der Speicher bleibt nutzbar.', 'The data is then copied to the new disk automatically. This may take hours; the storage stays usable.')}</Alert>
      <ErrorText error={error} />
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
  useEvents(['pool.changed'], () => void ds.reload())
  const plan = usePlan()
  const [creating, setCreating] = useState(false)
  const [quotaFor, setQuotaFor] = useState<S['Dataset'] | null>(null)

  if (ds.loading) return <Loading />
  if (ds.error) return <Alert tone="crit">{ds.error}</Alert>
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
      <ErrorText error={plan.error} />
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
      title={t('Ordner anlegen', 'Create folder')}
      footer={
        <>
          <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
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
        autoFocus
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
      title={t(`Grenze für „${ds.name}“`, `Limit for “${ds.name}”`)}
      footer={
        <>
          <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" busy={busy} onClick={() => void save()}>
            {t('Speichern', 'Save')}
          </Button>
        </>
      }
    >
      <TextField label={t('Grenze in GB', 'Limit in GB')} hint={t('Leer lassen = keine Grenze.', 'Leave empty = no limit.')} inputMode="decimal" value={quota} onChange={(e) => setQuota(e.target.value)} autoFocus />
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
  if (ds.error) return <Alert tone="crit">{ds.error}</Alert>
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
        <ErrorText error={err || plan.error} />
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
  if (sch.error) return <Alert tone="crit">{sch.error}</Alert>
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
        <ErrorText error={err} />
      </div>
    </Card>
  )
}
