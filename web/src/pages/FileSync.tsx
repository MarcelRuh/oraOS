// Dateisynchronisation (nur Admins): gespeicherte Pläne, Vorschau, Start,
// Fortschritt. Von Hand startet nur, was vorher als Vorschau zu sehen war;
// Zeitplan und Anschluss starten ohne – deshalb die Rückfrage beim Spiegeln und bei Massenänderungen.
import { SyncCalendar, SyncOptions, SyncPlans } from './SyncPlans'
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { Alert, Badge, Button, Card, cx, Details, ErrorText, IconButton, Loading, Modal, Spinner, TextField, Toggle } from '../components/ui'
import { FOLDER_TONE, FolderPicker } from '../components/FolderPicker'
import { Icon } from '../components/icons'
import {
  byRisk, countEntries, countFiles, countSteps, DEFAULT_TIME, driveFolder, groupTitle, isActive, isDrive, MAX_TARGETS, mirrorsUnattended, normalize, phaseText, placeName, planProblem, samePlan,
  type Drive, type Item, type Mode, type Plan, type Status,
} from '../lib/fileSync'
import { bytes, dateTime } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { useFileSync, type FileSyncState } from '../lib/useFileSync'
import { targetMissing, useBackupTargets, type Targets } from './BackupTarget'
import { StaleNote, SyncControls, SyncProgress } from './FileSyncProgress'

type T = (de: string, en: string) => string
type Ask = { kind: 'save'; revision: string; preview: boolean } | { kind: 'run'; enqueue: boolean; revision: string; token: string; guarded: boolean; suspicious: boolean; mirror: boolean; copies: number; deletes: number; targets: string[] }

const muted = 'text-xs text-stone-600 dark:text-stone-400'
const focusRing = 'rounded-md outline-none focus-visible:ring-2 focus-visible:ring-brand-500'

export function FileSync() {
  const { t } = usePrefs()
  const sync = useFileSync()
  const targets = useBackupTargets()
  const [draft, setDraft] = useState<Plan>()
  const [tried, setTried] = useState(false)
  const [saved, setSaved] = useState(false)
  const [ask, setAsk] = useState<Ask>()
  const view = sync.data
  if (!view)
    return sync.loadError ? (
      <Alert tone="crit" title={t('Synchronisation nicht verfügbar', 'Sync unavailable')}>
        <p className="mb-2">{sync.loadError}</p>
        <Button icon="refresh" onClick={() => void sync.reload()}>{t('Erneut versuchen', 'Retry')}</Button>
      </Alert>
    ) : (
      <Loading />
    )

  const plan = draft ?? view.plan
  const drives: Drive[] = targets.items.filter((x) => x.kind === 'disk' || x.kind === 'nas')
  const places = [...drives, ...Object.entries(view.driveNames ?? {}).filter(([id])=>!drives.some(d=>d.id===id)).map(([id,name])=>({id,name}))]
  const running = isActive(view.status.phase)
  const outdated = !!draft && draft.revision !== view.plan.revision
  const queued = !!view.queue?.some(entry => entry.revision === view.plan.revision)
  const locked = running || !!sync.busy
  const problem = planProblem(plan, t, drives.some(d => d.kind === 'nas' && plan.targets.includes(d.id)))
  const change = (patch: Partial<Plan>) => {
    const next = normalize({ ...plan, ...patch })
    if (drives.some(d => d.kind === 'nas' && next.targets.includes(d.id))) {
      next.independent = next.eject = next.powerSave = next.portable = next.remind = false
    }
    setDraft(samePlan(next, view.plan) ? undefined : next)
    setSaved(false)
    sync.clearError()
  }
  const discard = () => {
    setDraft(undefined)
    setTried(false)
    sync.clearError()
  }
  const save = async (preview: boolean, agreed = false) => {
    if (locked || outdated) return
    setTried(true)
    if (problem) return
    if (mirrorsUnattended(plan) && !agreed) return setAsk({ kind: 'save', revision: plan.revision, preview })
    setSaved(false)
    const next = await sync.save(plan.exclude ? { ...plan, exclude: plan.exclude.map(v => v.trim()).filter(Boolean) } : plan)
    if (!next) return
    setDraft(undefined)
    setTried(false)
    setSaved(true)
    if (preview) await sync.act('preview', next.plan.revision)
  }
  const preview = () => {
    setSaved(false)
    void sync.act('preview', view.plan.revision)
  }
  const run = (enqueue = false) => {
    const { phase, token, copies, deletes } = view.status
    if (phase !== 'ready' || !token || draft) return
    const mirror = view.plan.mode === 'mirror'
    const guarded = !!view.status.guarded
    if (mirror || guarded || enqueue) setAsk({ kind: 'run', enqueue, revision: view.plan.revision, token, guarded, suspicious: !!view.status.suspicious, mirror, copies, deletes,
      targets: view.plan.mode === 'both' ? [view.plan.source, ...view.plan.targets] : view.plan.targets })
    else void sync.act('run', view.plan.revision, token)
  }
  const agree = () => {
    setAsk(undefined) // immer: Hat sich inzwischen etwas geändert, steht der Hinweis dahinter
    if (ask?.kind === 'save') {
      if (ask.revision === view.plan.revision) void save(ask.preview, true)
    }
    else if (ask) void sync.act(ask.enqueue ? 'enqueue' : 'run', ask.revision, ask.token)
  }

  return (
    <div className="space-y-5">
      <TransferQueue sync={sync} disabled={!!draft} />
      {view.review && <Alert tone="warn" title={t('Automatik pausiert', 'Automation paused')}>{t('Prüfe die Vorschau. Erst ein manuell bestätigter, konfliktfreier Abgleich gibt die Automatik wieder frei.', 'Review the preview. Only a manually approved, conflict-free sync resumes automation.')}</Alert>}
      {view.plan.held && <Alert tone="warn" title={t('Automatik nach Wiederherstellung angehalten', 'Automation paused after restore')}>
        {t('Prüfe Quelle, Ziel und Vorschau. Speichere den Plan neu, um ihn an dieses System zu binden und den Zeitplan wieder freizugeben.', 'Review the source, target and preview. Save again to bind this plan to this system and enable its schedule.')}
      </Alert>}
      <SyncPlans sync={sync} locked={locked || !!draft} drives={drives} reset={() => { discard(); setSaved(false) }} />
      {queued && <p>{t('Der Plan steht in der Warteschlange. Entferne den Auftrag dort, um Änderungen vorzunehmen.', 'This plan is queued. Remove the job from the queue to edit it.')}</p>}
      {!queued && (!planProblem(view.plan, t) || view.status.phase !== 'idle') && (
        <StatusCard sync={sync} plan={view.plan} status={view.status} drives={places} unsaved={!!draft} preview={preview} run={run} />
      )}
      <PlanForm places={places} plan={plan} change={change} locked={locked || queued || (!!plan.replaces && !plan.held)} drives={drives} targets={targets} timeError={problem?.field === 'time' && tried ? problem.text : undefined} />
      <div className="space-y-3">
        {outdated && !sync.busy ? (
          <Alert tone="crit" title={t('Der Plan wurde inzwischen geändert', 'The plan has changed')}>
            <p className="mb-2">{t('Zum Beispiel auf einem anderen Gerät. Beim Laden gehen deine Änderungen verloren.', 'For example on another device. Loading it will discard your changes.')}</p>
            <Button icon="refresh" onClick={discard}>{t('Aktuellen Plan laden', 'Load current plan')}</Button>
          </Alert>
        ) : (
          sync.error && <ErrorText error={sync.error} reveal />
        )}
        {tried && problem && <ErrorText error={problem.text} reveal />}
        {saved && !draft && <Alert tone="ok">{t('Plan gespeichert.', 'Plan saved.')}</Alert>}
        {running && <p className="text-sm text-stone-600 dark:text-stone-400">{t('Während der Synchronisation lässt sich der Plan nicht ändern.', 'You cannot change the plan while a sync is running.')}</p>}
        <div className="flex flex-wrap gap-2">
          <Button variant="primary" icon="check" disabled={(!draft && !plan.held) || locked || outdated} onClick={() => void save(true)}>{t('Speichern und Vorschau', 'Save and preview')}</Button>
          <Button busy={sync.busy === 'save'} disabled={(!draft && !plan.held) || locked || outdated} onClick={() => void save(false)}>{t('Speichern', 'Save')}</Button>
          {draft && !outdated && <Button variant="ghost" disabled={locked} onClick={discard}>{t('Verwerfen', 'Discard')}</Button>}
        </div>
      </div>
      <SyncConfirm ask={ask} plan={plan} drives={places} onClose={() => setAsk(undefined)} onAgree={agree} />
    </div>
  )
}

// ---------- Status ----------

function StatusCard({ sync, plan, status, drives, unsaved, preview, run }: { sync: FileSyncState; plan: Plan; status: Status; drives: Drive[]; unsaved: boolean; preview: () => void; run: (enqueue?: boolean) => void }) {
  const { t, lang } = usePrefs()
  const { phase } = status
  const area = useRef<HTMLDivElement>(null)
  const hasFocus = useRef(false)
  // Mit der Phase wechseln die Knöpfe. War der Fokus hier, bleibt er hier.
  useEffect(() => {
    if (hasFocus.current && document.activeElement === document.body) area.current?.focus({ preventScroll: true })
  }, [phase])
  const running = isActive(phase)
  const ready = phase === 'ready'
  const nothing = ready && status.total === 0
  const mirror = plan.mode === 'mirror'
  const time = running ? status.started : status.finished
  const stopped = (phase === 'error' || phase === 'cancelled') && status.total > 0
  const listed = status.items.filter((x) => x.action === 'delete').length
  return (
    <Card title={t('Synchronisation', 'Sync')} icon="refresh">
      <div
        ref={area}
        tabIndex={-1}
        role="group"
        aria-label={t('Stand der Synchronisation', 'Sync status')}
        className={cx('space-y-4 text-sm', focusRing)}
        onFocus={() => { hasFocus.current = true }}
        onBlur={(e) => { if (e.relatedTarget && !e.currentTarget.contains(e.relatedTarget)) hasFocus.current = false }}
      >
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <div className="flex min-w-0 items-center gap-3">
            {(phase === 'scanning' || phase === 'copying') && <Spinner className="size-4 shrink-0" />}
            <p role="status" className="font-semibold">{status.checking && phase==='scanning' ? t('Ziel wird mit dem Katalog verglichen …','Checking target against catalog …') : nothing && !status.conflicts && !status.checking ? t('Alles ist auf dem gleichen Stand', 'Everything is in sync') : phaseText(phase, t)}</p>
          </div>
          {time && <span className={muted}>{running ? t(`seit ${dateTime(time, lang)}`, `since ${dateTime(time, lang)}`) : dateTime(time, lang)}</span>}
        </div>
        {status.recovered && <p className="wrap-anywhere">{status.recovered}</p>}
        {!!status.autoMiB && <Badge tone="info">{t('Tempo angepasst','Speed adjusted')} · {status.loadReason === 'heat' ? t('Temperatur','Temperature') : status.loadReason === 'io' ? t('Laufwerkslast', 'Disk load') : status.loadReason?.toUpperCase()} · {status.autoMiB} MiB/s</Badge>}
        {status.throttled && <Badge tone="info">{t('Medienverbindung · Tempo begrenzt', 'Media connection · Speed limited')}</Badge>}
        {status.message && (phase === 'error' ? <Alert tone="crit"><span className="wrap-anywhere">{status.message}</span></Alert> : <p className="wrap-anywhere">{status.ejected ? t('Ziel geprüft und ausgeworfen.', 'Target verified and ejected.') : status.checking && phase === 'done' ? t('Alle erfassten Dateien stimmen überein.', 'All cataloged files match.') : status.message}</p>)}
        {status.checking && phase === 'error' && status.current && <p className="text-sm wrap-anywhere">{t('Zuletzt geprüft','Last checked')} · {status.current}</p>}
        {status.sameDevice && <Alert tone="warn" title={t('Gemeinsamer Speicher erkannt', 'Shared storage detected')}>{t('Quelle und mindestens ein Ziel teilen sich einen Datenträger oder Pool. Ein Ausfall kann beide Kopien betreffen.', 'Source and target share a drive or pool. A failure may affect both copies.')}</Alert>}
        {!!status.skipped?.length && <Alert tone="warn">{t('Offline und noch ausstehend','Offline and still pending')} · {status.skipped.map(id=>placeName(id,drives,t)).join(', ')}</Alert>}
        {status.usbWarnings?.map(w=><Alert key={w.target} tone="warn" title={placeName(w.target,drives,t)}>
          {w.slow && <p>{t('Das USB-Laufwerk arbeitet ungewöhnlich langsam. Anschluss und Kabel prüfen.','The USB drive is unusually slow. Check the port and cable.')}</p>}
          {w.errors>0 && <p>{t('Neue E/A-Fehler am Gerät','New device I/O errors')} · {w.errors}</p>}
        </Alert>)}
        {status.autoSuspend ? <p>{t('USB-Energiesparen angefordert.','USB autosuspend requested.')}</p> : status.ejected && plan.powerSave && <Alert tone="warn">{t('USB-Energiesparen ist nicht verfügbar.','USB autosuspend is unavailable.')}</Alert>}
        {!!status.suspicious && <Alert tone="warn" title={t('Auffällige Inhaltsänderung','Unusual content change')}>
          {t('Auffällige Überschreibungen','Suspicious overwrites')} · {status.suspicious}. {t('Vor der Freigabe die Originale auf unerwartete Verschlüsselung prüfen. Auch Komprimierung kann diesen Hinweis auslösen.','Check originals for unexpected encryption before approving. Compression can also trigger this warning.')}
          {!!status.suspiciousPaths?.length && <ul className="mt-1 list-disc ps-4">{status.suspiciousPaths.map(name => <li className="wrap-anywhere" key={name}><bdi>{name}</bdi></li>)}</ul>}
        </Alert>}
        {status.guarded && !status.suspicious && <Alert tone="warn" title={t('Ungewöhnlich viele Änderungen oder Löschungen', 'Unusually many changes or deletions')}>{t('Prüfe vor der Freigabe auf unerwartet verschlüsselte Dateien. Die Automatik stoppt bei solchen Massenänderungen.', 'Check for unexpected encryption before approving. Automatic runs stop for bulk changes like this.')}</Alert>}
        {!!status.continued && <p>{t('Aus Teilkopie übernommen', 'Recovered from partial copy')} · {bytes(status.continued, lang)}</p>}
        {!!status.reused && <p>{t('Wiederverwendete Prüfsummen', 'Reused checksums')} · {status.reused}</p>}
        {phase === 'idle' && <p>{t('Die Vorschau zeigt, was sich ändern würde. Dabei wird noch nichts kopiert oder gelöscht.', 'The preview shows what would change. Nothing is copied or deleted yet.')}</p>}
        {stopped && <p className="tabular-nums">{t(`Erledigt: ${countSteps(status, t)}.`, `Completed: ${countSteps(status, t)}.`)}</p>}
        {phase === 'cancelled' && status.done > 0 && <p>{t('Was schon übertragen war, bleibt erhalten. Eine neue Vorschau zeigt den Rest.', 'Files already transferred are kept. A new preview shows what is left.')}</p>}
        {running && <SyncProgress status={status} />}
        {!status.checking && (ready || phase === 'done' || (running && status.total > 0)) && <Counts status={status} />}
        {status.conflicts > 0 && (
          <Alert tone="warn" title={t(`${countEntries(status.conflicts, t)} übersprungen`, `${countEntries(status.conflicts, t)} skipped`)}>
            {plan.mode === 'both'
              ? t('oraOS überspringt, was auf beiden Seiten unterschiedlich ist oder sich nicht abgleichen lässt, zum Beispiel Verknüpfungen. Daran ändert sich nichts. Entscheide selbst, welche Fassung bleiben soll.', 'oraOS skips anything that differs on both sides or cannot be synced, for example links. Nothing changes there. Decide yourself which version to keep.')
              : t('oraOS überspringt, was sich nicht abgleichen lässt, zum Beispiel Verknüpfungen, oder wenn am Ziel etwas im Weg ist. Daran ändert sich nichts.', 'oraOS skips anything that cannot be synced, for example links, or when something at the target is in the way. Nothing changes there.')}
          </Alert>
        )}
        {ready && mirror && status.deletes > 0 && (
          <Alert tone="crit" title={t(`${countEntries(status.deletes, t)} am Ziel ${status.deletes === 1 ? 'wird' : 'werden'} gelöscht`, `${countEntries(status.deletes, t)} will be deleted at the target`)}>
            {listed < status.deletes
              ? t(`Die Liste zeigt nur ${listed.toLocaleString('de')} davon. Prüfe den Zielordner, bevor du startest.`, `The list only shows ${listed.toLocaleString('en')} of them. Check the target folder before you start.`)
              : t('Prüfe die Liste, bevor du startest.', 'Check the list before you start.')}
          </Alert>
        )}
        {(ready || status.conflicts > 0) && status.items.length > 0 && <Sample status={status} drives={drives} mode={plan.mode} />}
        <StaleNote error={sync.loadError} />
        <SyncControls sync={sync} />
        {!running && (
          <>
            <div className="flex flex-wrap gap-2">
              {ready && (!nothing || (!status.conflicts && (plan.catalog || plan.eject || plan.replaces || sync.data?.review))) && (
                <Button variant={mirror || status.guarded ? 'danger' : 'primary'} icon="play" disabled={unsaved || !status.token} aria-busy={sync.busy === 'run'} onClick={() => run()}>
                  {nothing ? plan.eject ? t('Prüfen und auswerfen', 'Verify and eject') : t('Stand bestätigen', 'Confirm current state') : mirror ? t('Jetzt spiegeln', 'Mirror now') : t('Jetzt synchronisieren', 'Sync now')}
                </Button>
              )}
              {ready && !nothing && !status.conflicts && !plan.held && !plan.replaces && <Button disabled={unsaved || !status.token || !!sync.busy} onClick={() => run(true)}>{t('Zur Warteschlange','Add to queue')}</Button>}
              <Button variant={ready ? 'secondary' : 'primary'} icon="search" disabled={unsaved} aria-busy={sync.busy === 'preview'} onClick={preview}>
                {phase === 'idle' ? t('Vorschau erstellen', 'Create preview') : t('Neue Vorschau', 'New preview')}
              </Button>
            </div>
            {unsaved && <p className={muted}>{t('Speichere zuerst deine Änderungen.', 'Save your changes first.')}</p>}
          </>
        )}
      </div>
    </Card>
  )
}

function Counts({ status }: { status: Status }) {
  const { t, lang } = usePrefs()
  const folders = Math.max(0, status.total - status.copies - status.deletes)
  const entries: [string, string][] = [
    [t('Kopieren', 'Copy'), countFiles(status.copies, t) + (status.bytes > 0 ? ` · ${bytes(status.bytes, lang)}` : '')],
    [t('Löschen', 'Delete'), countEntries(status.deletes, t)],
    [t('Neue Ordner', 'New folders'), folders.toLocaleString(lang)],
    [t('Übersprungen', 'Skipped'), countEntries(status.conflicts, t)],
  ]
  return (
    <dl className="grid grid-cols-2 gap-3 @2xl:grid-cols-4">
      {entries.map(([label, value]) => (
        <div key={label} className="min-w-0 rounded-md bg-stone-50 px-3 py-2 ring-1 ring-stone-200 dark:bg-ink/60 dark:ring-ora-purple/20">
          <dt className={muted}>{label}</dt>
          <dd className="font-medium tabular-nums wrap-anywhere">{value}</dd>
        </div>
      ))}
    </dl>
  )
}

function actionBadge(action: Item['action'], t: T): ReactNode {
  switch (action) {
    case 'delete': return <Badge tone="crit">{t('Löschen', 'Delete')}</Badge>
    case 'conflict': return <Badge tone="warn">{t('Übersprungen', 'Skipped')}</Badge>
    case 'mkdir': return <Badge>{t('Neuer Ordner', 'New folder')}</Badge>
    default: return <Badge tone="ok">{t('Kopieren', 'Copy')}</Badge>
  }
}

function Sample({ status, drives, mode }: { status: Status; drives: Drive[]; mode: Mode }) {
  const { t, lang } = usePrefs()
  const title = useId()
  const value = (kind?:string, size?:number) => size != null ? bytes(size,lang) : kind === 'dir' ? t('Ordner','Folder') : kind ? t('Blockiert','Blocked') : t('Fehlt','Missing')
  const place = (x: Item) => {
    const to = placeName(x.to, drives, t)
    return mode === 'both' && x.from ? `${placeName(x.from, drives, t)} → ${to}` : x.action === 'delete' ? to : `→ ${to}`
  }
  return (
    <div className="space-y-2">
      <h3 id={title} className="font-medium">{status.truncated ? t('Auszug der Änderungen', 'Some of the changes') : t('Alle Änderungen', 'All changes')}</h3>
      <div role="region" aria-labelledby={title} tabIndex={0} className={cx('scroll-thin max-h-80 overflow-y-auto ring-1 ring-stone-200 dark:ring-ora-purple/20', focusRing)}>
        <ul className="divide-y divide-stone-200 dark:divide-white/10">
          {byRisk(status.items).map((x, i) => (
            <li key={i} className="flex flex-wrap items-start gap-x-3 gap-y-1 px-3 py-2">
              <span className="w-28 shrink-0">{x.action==='copy' && x.leftKind ? <Badge tone={x.rightKind?'info':'ok'}>{x.rightKind ? t('Geändert','Changed') : t('Neu','New')}</Badge> : actionBadge(x.action, t)}</span>
              <span className="min-w-0 flex-1 basis-48">
                <span className="block wrap-anywhere">{x.path}</span>
                {x.leftKind || x.rightKind ? <span className="mt-1 grid grid-cols-2 gap-3 tabular-nums wrap-anywhere">
                  <span><span className={muted + ' block'}>{t('Quelle','Source')} · {placeName(x.from || '', drives, t)}</span>{value(x.leftKind,x.after)}</span>
                  <span><span className={muted + ' block'}>{t('Ziel','Target')} · {placeName(x.to,drives,t)}</span>{value(x.rightKind,x.before)}</span>
                </span> : <span className={cx(muted, 'block wrap-anywhere')}>{place(x)}</span>}
              </span>
            </li>
          ))}
        </ul>
      </div>
      {status.truncated && <p className={muted}>{t('Die Liste ist gekürzt. Die Zahlen oben gelten für alles.', 'The list is shortened. The numbers above cover everything.')}</p>}
    </div>
  )
}

// ---------- Plan ----------

function PlanForm({ plan, change, locked, drives, places, targets, timeError }: { places:Drive[]; plan: Plan; change: (patch: Partial<Plan>) => void; locked: boolean; drives: Drive[]; targets: Targets; timeError?: string }) {
  const { t } = usePrefs()
  const [pick, setPick] = useState<'source' | 'target'>()
  const list = useRef<HTMLDivElement>(null)
  const radios = useId()
  const listTitle = useId()
  const external = plan.targets.some(isDrive)
  const nas = drives.some(d => d.kind === 'nas' && plan.targets.includes(d.id))
  const rotation = plan.targets.length > 1 && plan.targets.every(id => drives.some(d => d.id === id && d.kind === 'disk'))
  const full = plan.targets.length >= (plan.mode === 'both' ? 1 : MAX_TARGETS)
  const add = (target: string) => { if (!plan.targets.includes(target)) change({ targets: [...plan.targets, target] }) }
  const remove = (target: string) => {
    change({ targets: plan.targets.filter((x) => x !== target) })
    list.current?.focus() // der Knopf verschwindet
  }
  const modes: { id: Mode; label: string; text: string }[] = [
    { id: 'copy', label: t('Kopieren', 'Copy'), text: t('Neue und geänderte Dateien kommen ans Ziel und ersetzen dort die alte Fassung. Zusätzliche Dateien am Ziel bleiben.', 'New and changed files go to the target and replace the old version there. Extra files at the target are kept.') },
    { id: 'mirror', label: t('Spiegeln', 'Mirror'), text: t('Das Ziel wird genau wie die Quelle. Was dort zu viel ist, wird gelöscht.', 'The target becomes an exact copy of the source. Extra files there are deleted.') },
    { id: 'both', label: t('In beide Richtungen', 'Both ways'), text: t('Neue und geänderte Dateien gehen hin und zurück. Gelöscht wird nichts. Wurde eine Datei auf beiden Seiten geändert, überspringt oraOS sie.', 'New and changed files go in both directions. Nothing is deleted. Files changed on both sides are skipped.') },
  ]
  return (
    <div className="grid gap-5 @3xl:grid-cols-2">
      <Card title={t('Quelle und Ziele', 'Source and targets')} icon="folder">
        <div className="space-y-5 text-sm">
          <div className="space-y-2">
            <h3 className="font-medium">{t('Quelle', 'Source')}</h3>
            {plan.source && <Place icon="folder" name={plan.source} />}
            <Button icon="folder" disabled={locked} onClick={() => setPick('source')}>{plan.source ? t('Quelle ändern', 'Change source') : t('Quelle wählen', 'Choose source')}</Button>
          </div>
          <div ref={list} tabIndex={-1} role="group" aria-labelledby={listTitle} className={cx('space-y-2', focusRing)}>
            <h3 id={listTitle} className="font-medium">{t('Ziele', 'Targets')}</h3>
            {plan.targets.length > 0 && (
              <ul className="space-y-2">
                {plan.targets.map((x) => {
                  const name = placeName(x, places, t)
                  const missing = targetMissing(x, targets) || (isDrive(x) && targets.loaded && !drives.some((d) => d.id === x))
                  return (
                    <li key={x}>
                      <Place icon={isDrive(x) ? 'storage' : 'folder'} name={name} badge={isDrive(x) && (missing ? <Badge>{t('nicht angeschlossen', 'not connected')}</Badge> : <Badge tone="info">{drives.find(d => d.id === x)?.kind === 'nas' ? 'NAS' : t('Externe Platte', 'External drive')}</Badge>)}>
                        <IconButton icon="trash" label={t(`Ziel entfernen: ${name}`, `Remove target: ${name}`)} disabled={locked} onClick={() => remove(x)} />
                      </Place>
                    </li>
                  )
                })}
              </ul>
            )}
            <div className="flex flex-wrap gap-2">
              <Button icon="folderPlus" disabled={locked || full} onClick={() => setPick('target')}>{t('Ordner hinzufügen', 'Add folder')}</Button>
              {drives.filter((d) => !plan.targets.includes(d.id)).map((d) => (
                <Button key={d.id} icon="plus" className="max-w-full py-2 text-left wrap-anywhere [&>svg]:shrink-0" disabled={locked || full || (d.kind === 'nas' && (plan.mode !== 'copy' || plan.spread || plan.onConnect))} onClick={() => add(d.id)}>{d.kind === 'nas' && 'NAS · '}{driveFolder(d)}</Button>
              ))}
              <IconButton icon="refresh" label={t('Externe Platten neu suchen', 'Look for external drives again')} aria-busy={targets.busy} onClick={() => { if (!targets.busy) void targets.refresh() }} />
            </div>
            {drives.some(d => d.kind === 'nas') && <p className={muted}>{t('NAS über SMB/NFS unterstützt Kopieren ohne Verteilung oder Anschlussautomatik. Das Netzlaufwerk muss eingehängt bleiben.', 'Mounted SMB/NFS shares support copying without spreading or on-connect triggers. Keep the share mounted.')}</p>}
            {full && <p className={muted}>{plan.mode === 'both' ? t('In beide Richtungen geht nur mit einem Ziel.', 'Both ways only works with one target.') : t(`Höchstens ${MAX_TARGETS} Ziele.`, `Up to ${MAX_TARGETS} targets.`)}</p>}
            {targets.error ? (
              <Alert tone="warn" title={t('Externe Platten konnten nicht geladen werden', 'Could not load external drives')}>{targets.error}</Alert>
            ) : (
              <p className={muted}>{targets.loaded && !drives.length ? t('Keine externe Platte gefunden. Sie muss am Server eingehängt sein.', 'No external drive found. It has to be mounted on the server.') : t('Auf externen Platten nutzt oraOS nur den Ordner „oraos-sync“.', 'On external drives, oraOS only uses the “oraos-sync” folder.')}</p>
            )}
          </div>
        </div>
      </Card>
      <Card title={t('Art der Synchronisation', 'How to sync')} icon="copy">
        <div className="space-y-4 text-sm">
          <fieldset disabled={locked} className="space-y-2 disabled:opacity-60">
            <legend className="sr-only">{t('Art der Synchronisation', 'How to sync')}</legend>
            {modes.map((m) => (
              <label key={m.id} className="flex cursor-pointer items-start gap-3 rounded-md px-3 py-3 ring-1 ring-stone-200 hover:bg-stone-50 has-checked:ring-2 has-checked:ring-brand-500/60 has-focus-visible:ring-2 has-focus-visible:ring-brand-500 dark:ring-ora-purple/20 dark:hover:bg-ora-purple/10">
                <input type="radio" name={radios} value={m.id} disabled={nas && m.id !== 'copy'} className="mt-0.5 size-4 shrink-0 accent-brand-600" checked={plan.mode === m.id} aria-labelledby={`${radios}-${m.id}`} aria-describedby={`${radios}-${m.id}-text`} onChange={() => change({ mode: m.id })} />
                <span className="min-w-0">
                  <span id={`${radios}-${m.id}`} className="block font-medium">{m.label}</span>
                  <span id={`${radios}-${m.id}-text`} className={cx(muted, 'block')}>{m.text}</span>
                </span>
              </label>
            ))}
          </fieldset>
          {plan.mode === 'mirror' && (
            <Alert tone="crit" title={t('Spiegeln löscht Dateien', 'Mirroring deletes files')}>
              {t('Im Zielordner bleibt nur, was auch in der Quelle liegt. Zusätzliche Dateien kommen in den Papierkorb, Ausnahmen bleiben erhalten. Nimm einen Ordner, der nur dafür da ist. Ist die Quelle leer, startet oraOS nicht.', 'The target folder only keeps what is also in the source. Extra files go to trash, excluded files remain. Use a folder that is only for this. If the source is empty, oraOS will not start.')}
            </Alert>
          )}
          {plan.mode === 'both' && <p>{t('Löschst du eine Datei nur auf einer Seite, kommt sie beim nächsten Mal von der anderen zurück. Entferne sie auf beiden Seiten.', 'If you delete a file on one side only, it comes back from the other side next time. Remove it on both sides.')}</p>}
          {plan.mode === 'copy' && (
            <Toggle
              label={t('Auf mehrere Platten verteilen', 'Spread across several drives')}
              hint={plan.targets.length > 1
                ? t('Jede Datei liegt nur auf einer Platte. Das spart Platz, ist aber keine doppelte Sicherung. Die Ziele müssen auf verschiedenen Platten liegen.', 'Each file is stored on only one drive. This saves space but is not a second copy. The targets must be on different drives.')
                : t('Dafür brauchst du mindestens zwei Ziele auf verschiedenen Platten.', 'This needs at least two targets on different drives.')}
              checked={plan.spread}
              disabled={locked || nas || plan.targets.length < 2}
              onChange={(spread) => change({ spread })}
            />
          )}
        </div>
      </Card>
      <SyncOptions plan={plan} change={change} locked={locked} nas={nas} />
      <Card title={t('Automatisch starten', 'Start automatically')} icon="clock" className="@3xl:col-span-2">
        <div className="space-y-4 text-sm">
          <div className="grid gap-4 @3xl:grid-cols-2">
            <div className="space-y-4">
              <Toggle label={t('Zeitplan aktiv', 'Enable schedule')} checked={plan.daily} disabled={locked} onChange={(daily) => change({ daily, time: plan.time || DEFAULT_TIME })} />
              {plan.daily && <SyncCalendar plan={plan} change={change} locked={locked} />}
              {(plan.daily || plan.onConnect || plan.resume || !!plan.checkDays) && <TextField label={plan.daily ? t('Uhrzeit am Server', 'Server time') : t('Startfenster ab (Serverzeit)', 'Start window from (server time)')} type="time" value={plan.time} error={timeError} disabled={locked} onChange={(e) => change({ time: e.target.value })} />}
              {(plan.daily || plan.onConnect || plan.resume || !!plan.checkDays) && <TextField label={t('Start vor (optional)', 'Start before (optional)')} type="time" value={plan.until ?? ''} disabled={locked} onChange={e => change({until:e.target.value})}
                hint={t('Mit Endzeit gilt das Fenster auch beim Anschließen, Fortsetzen und Prüfen. Läufe dürfen danach fertig werden.', 'An end time also limits starts on connection, resume and scheduled checks. Jobs may finish later.')} />}
            </div>
            <Toggle
              label={t('Beim Anschließen einer externen Platte', 'When an external drive is connected')}
              hint={external ? undefined : t('Füge dafür eine externe Platte als Ziel hinzu.', 'Add an external drive as a target to use this.')}
              checked={plan.onConnect}
              disabled={locked || !external || nas}
              onChange={(onConnect) => change({ onConnect })}
            />
          </div>
          {(external || plan.eject) && (
            <Details summary={groupTitle(t('Laufwerke und Warnungen', 'Drives and alerts'), [
              plan.rotate && t('Wechsel', 'rotation'), plan.independent && t('einzeln nachsichern', 'independent sync'), plan.eject && t('Auswerfen', 'eject'),
              plan.eject && plan.powerSave && t('Energiesparen', 'power saving'), external && !!plan.warnDays && t(`Warnung nach ${plan.warnDays} Tagen`, `alert after ${plan.warnDays} days`),
              external && !!plan.warnDays && plan.remind && t('Erinnerung', 'reminder'),
            ])}>
              <div className="space-y-4">
                {rotation && plan.mode === 'copy' && !plan.spread && (
                  <Toggle checked={!!plan.rotate} disabled={locked}
                    label={t('USB-Platten im Wechsel nutzen', 'Rotate USB drives')}
                    hint={t('Speichern erstellt je Platte einen eigenen Plan. Danach genügt eine angeschlossene Platte. Jede erhält eine vollständige Kopie.', 'Saving creates a plan per drive. Connect one at a time afterwards. Each drive gets a full copy.')}
                    onChange={rotate => change({ rotate, onConnect: rotate || plan.onConnect })} />
                )}
                {rotation && plan.mode === 'copy' && !plan.spread && !plan.rotate && plan.onConnect &&
                  <Toggle checked={!!plan.independent} disabled={locked} onChange={independent=>change({independent})}
                    label={t('Angeschlossene Platten einzeln nachsichern','Sync available drives independently')}
                    hint={t('Beim Speichern alle Platten anschließen. Danach startet die Automatik auch mit einzelnen Zielen und behält die Ordnerregeln bei.','Connect all drives when saving. Automatic runs can then sync just the connected drives using the same folder rules.')} />}
                {external && !nas && (plan.targets.length === 1 || plan.rotate) && <Toggle checked={!!plan.eject} disabled={locked} onChange={eject => change({eject})}
                  label={t('USB-Platte nach Prüfung auswerfen', 'Eject USB drive after verification')} hint={t('Für von oraOS verbundene USB-Platten. Liest das Ziel erneut. Erst nach Bestätigung abziehen.', 'For USB drives mounted by oraOS. Reads the target again. Wait for confirmation before unplugging.')} />}
                {plan.eject && <Toggle checked={!!plan.powerSave} disabled={locked} onChange={powerSave=>change({powerSave})}
                  label={t('USB-Energiesparen nach dem Auswerfen','USB power saving after eject')}
                  hint={t('Erlaubt dem Gerät nach erfolgreicher Prüfung und Trennung den Ruhezustand, sofern unterstützt.','Allows the device to suspend after successful verification and ejection, if supported.')} />}
                {external && <TextField type="number" min={0} max={365} value={plan.warnDays || ''} disabled={locked}
                  label={t('Warnung bei fehlendem Ziel oder ausbleibendem Abgleich nach Tagen', 'Days before alerting on a missing target or overdue sync')}
                  hint={t('1 bis 365 Tage. Leer lassen, um die Warnung auszuschalten.', '1 to 365 days. Leave empty to turn off alerts.')}
                  onChange={e => change({ warnDays: Number(e.target.value) })} />}
                {external && !nas && !!plan.warnDays && <Toggle checked={!!plan.remind} disabled={locked} label={t('An fehlende Platte erinnern', 'Remind me about missing drives')} onChange={remind => change({ remind })}
                  hint={t('Wiederholt die Benachrichtigung nach jeweils derselben Frist, bis die Platte wieder angeschlossen ist.', 'Repeats the notification after each such period until the drive is connected again.')} />}
              </div>
            </Details>
          )}
          {(plan.daily || plan.onConnect) && <p>{t('Automatische Starts laufen ohne Vorschau.', 'Automatic runs start without a preview.')}</p>}
        </div>
      </Card>
      {pick && (
        <FolderPicker
          purpose="sync"
          title={pick === 'source' ? t('Quelle', 'Source') : t('Ziel', 'Target')}
          value={pick === 'source' ? plan.source : undefined}
          onClose={() => setPick(undefined)}
          onPick={(path) => {
            setPick(undefined)
            if (pick === 'source') change({ source: path })
            else add(path)
          }}
        />
      )}
    </div>
  )
}

function Place({ icon, name, badge, children }: { icon: 'folder' | 'storage'; name: string; badge?: ReactNode; children?: ReactNode }) {
  return (
    <div className="flex min-h-11 items-center gap-3 rounded-md bg-stone-50 px-3 py-1.5 ring-1 ring-stone-200 dark:bg-ink/60 dark:ring-ora-purple/20">
      <Icon name={icon} className={cx('size-4 shrink-0', FOLDER_TONE)} />
      <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
        <span className="wrap-anywhere">{name}</span>
        {badge}
      </span>
      {children}
    </div>
  )
}

// ---------- Rückfrage beim Spiegeln und bei Massenänderungen ----------

function SyncConfirm({ ask, plan, drives, onClose, onAgree }: { ask?: Ask; plan: Plan; drives: Drive[]; onClose: () => void; onAgree: () => void }) {
  const { t } = usePrefs()
  const now = ask?.kind === 'run'
  const guarded = now && ask.guarded
  const places = (now ? ask.targets : plan.targets).map((x) => placeName(x, drives, t))
  return (
    <Modal
      open={!!ask}
      onClose={onClose}
      title={now && ask.enqueue ? t('Auftrag einreihen?', 'Queue this job?') : now && ask.suspicious ? t('Auffällige Änderungen übernehmen?', 'Apply unusual changes?') : guarded ? t('Viele Änderungen übernehmen?', 'Apply bulk changes?') : now ? t('Jetzt spiegeln?', 'Mirror now?') : t('Automatisch spiegeln?', 'Mirror automatically?')}
      footer={
        <>
          <Button data-autofocus onClick={onClose}>{t('Zurück', 'Back')}</Button>
          <Button variant="danger" onClick={onAgree}>{now && ask.enqueue ? t('Geprüft, einreihen','Reviewed, add to queue') : guarded ? t('Geprüft, synchronisieren', 'Reviewed, sync now') : now ? t('Ja, spiegeln', 'Yes, mirror') : t('Ja, speichern', 'Yes, save')}</Button>
        </>
      }
    >
      <div className="space-y-3 text-sm">
        {now && ask.enqueue && <p>{t('Dieser Auftrag läuft nach dem Start der Warteschlange ohne weitere Rückfrage. Änderungen seit der Vorschau stoppen die Übertragung.', 'When you start the queue, this job runs without another prompt. Changes since preview stop the transfer.')}</p>}
        {guarded && <Alert tone="crit">{t('Die Automatik würde hier stoppen. Prüfe neue Endungen und mögliche ungewollte Verschlüsselung, bevor du diese Änderungen bestätigst.', 'Automatic sync would stop here. Check for new extensions and unexpected encryption before confirming these changes.')}</Alert>}
        {now ? (
          <p className="font-medium">
            {ask.deletes > 0
              ? t(`Laut Vorschau ${ask.deletes === 1 ? 'wird' : 'werden'} am Ziel ${countEntries(ask.deletes, t)} gelöscht.`, `According to the preview, ${countEntries(ask.deletes, t)} will be deleted at the target.`)
              : t('Laut Vorschau wird nichts gelöscht.', 'According to the preview, nothing will be deleted.')}
          </p>
        ) : (
          <p className="font-medium">{t('oraOS löscht dann regelmäßig Dateien am Ziel – ohne Vorschau und ohne Rückfrage.', 'oraOS will then delete files at the target regularly – without a preview and without asking.')}</p>
        )}
        {now && !ask.mirror ? <p>{t('Geplante Kopien', 'Planned copies')} · {ask.copies}</p> :
          <p>{t('Entfernt werden zusätzliche Dateien in folgenden Zielordnern.', 'Extra files in the following destinations will be removed.')}</p>}
        <ul className="list-disc space-y-1 pl-5">
          {places.map((x, i) => <li key={i} className="wrap-anywhere">{x}</li>)}
        </ul>
        <p>{t(`Entfernte Dateien und frühere Versionen landen für ${plan.trashDays || 30} Tage im Papierkorb am Ziel.`, `Removed files and previous versions go to target trash for ${plan.trashDays || 30} days.`)}</p>
      </div>
    </Modal>
  )
}

function TransferQueue({sync, disabled}: {sync:FileSyncState; disabled:boolean}) {
  const {t,lang}=usePrefs()
  const v=sync.data
  const queue=v?.queue ?? []
  if (!v || !queue.length && !v.dispatching && !v.queueError) return null
  const locked=disabled || !!sync.busy
  const act=(action:'dispatch'|'hold'|'promote'|'demote'|'dequeue',id?:string) => void sync.act(action,v.plan.revision,id)
  return <Card title={t('Übertragungswarteschlange','Transfer queue')}>
    <p className={muted}>{t('Der oberste Auftrag hat Vorrang. Nach einem Fehler hält die Warteschlange an. Ein Neustart verwirft wartende Freigaben.','The first job takes priority. Errors stop the queue. Restarting clears pending approvals.')}</p>
    <ol className="my-2 divide-y divide-stone-400/30">
      {queue.map((q,i) => <li key={q.id} className="flex flex-wrap items-center justify-between gap-2 py-2 text-sm">
        <div className="min-w-0 wrap-anywhere"><strong>{i+1}. {q.name}</strong><p>{bytes(q.bytes,lang)}{q.deletes>0 && ' · ' + q.deletes + t(' zum Löschen', ' to delete')}</p></div>
        <div className="flex flex-wrap gap-1">
          <Button size="sm" disabled={locked || i===0} aria-label={t('Höher','Move up')+' · '+q.name} onClick={()=>act('promote',q.id)}>{t('Höher','Up')}</Button>
          <Button size="sm" disabled={locked || i===queue.length-1} aria-label={t('Tiefer','Move down')+' · '+q.name} onClick={()=>act('demote',q.id)}>{t('Tiefer','Down')}</Button>
          <Button size="sm" variant="ghost" disabled={locked} aria-label={t('Entfernen','Remove')+' · '+q.name} onClick={()=>act('dequeue',q.id)}>{t('Entfernen','Remove')}</Button>
        </div>
      </li>)}
    </ol>
    {v.queueError && <ErrorText error={v.queueError}/>}
    {v.dispatching ? <Button disabled={locked} onClick={()=>act('hold')}>{t('Nach diesem Auftrag anhalten','Stop after current job')}</Button>
      : queue.length>0 && <Button variant="primary" icon="play" disabled={locked || isActive(v.status.phase)} onClick={()=>act('dispatch',queue[0].id)}>{t('Warteschlange starten','Start queue')}</Button>}
  </Card>
}
