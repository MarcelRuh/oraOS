// Dateisynchronisation (nur Admins): ein gespeicherter Plan, Vorschau, Start,
// Fortschritt. Von Hand startet nur, was vorher als Vorschau zu sehen war;
// Zeitplan und Anschluss starten ohne – deshalb die Rückfrage beim Spiegeln.
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { Alert, Badge, Button, Card, cx, ErrorText, IconButton, Loading, Modal, Spinner, TextField, Toggle } from '../components/ui'
import { FOLDER_TONE, FolderPicker } from '../components/FolderPicker'
import { Icon } from '../components/icons'
import {
  byRisk, countEntries, countFiles, countSteps, DEFAULT_TIME, driveFolder, isActive, isDrive, MAX_TARGETS, mirrorsUnattended, normalize, phaseText, placeName, planProblem, samePlan,
  type Drive, type Item, type Mode, type Plan, type Status,
} from '../lib/fileSync'
import { bytes, dateTime } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { useFileSync, type FileSyncState } from '../lib/useFileSync'
import { targetMissing, useBackupTargets, type Targets } from './BackupTarget'
import { StaleNote, SyncControls, SyncProgress } from './FileSyncProgress'

type T = (de: string, en: string) => string
type Ask = { kind: 'save'; preview: boolean } | { kind: 'run'; revision: string; token: string; copies: number; deletes: number; targets: string[] }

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
  const drives: Drive[] = targets.items.filter((x) => x.kind === 'disk')
  const running = isActive(view.status.phase)
  const outdated = !!draft && draft.revision !== view.plan.revision
  const locked = running || !!sync.busy
  const problem = planProblem(plan, t)
  const change = (patch: Partial<Plan>) => {
    const next = normalize({ ...plan, ...patch })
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
    if (mirrorsUnattended(plan) && !agreed) return setAsk({ kind: 'save', preview })
    setSaved(false)
    const next = await sync.save(plan)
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
  const run = () => {
    const { phase, token, copies, deletes } = view.status
    if (phase !== 'ready' || !token || draft) return
    if (view.plan.mode === 'mirror') setAsk({ kind: 'run', revision: view.plan.revision, token, copies, deletes, targets: view.plan.targets })
    else void sync.act('run', view.plan.revision, token)
  }
  const agree = () => {
    setAsk(undefined) // immer: Hat sich inzwischen etwas geändert, steht der Hinweis dahinter
    if (ask?.kind === 'save') void save(ask.preview, true)
    else if (ask) void sync.act('run', ask.revision, ask.token)
  }

  return (
    <div className="space-y-5">
      {(!planProblem(view.plan, t) || view.status.phase !== 'idle') && (
        <StatusCard sync={sync} plan={view.plan} status={view.status} drives={drives} unsaved={!!draft} preview={preview} run={run} />
      )}
      <PlanForm plan={plan} change={change} locked={locked} drives={drives} targets={targets} timeError={problem?.field === 'time' && tried ? problem.text : undefined} />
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
          <Button variant="primary" icon="check" disabled={!draft || locked || outdated} onClick={() => void save(true)}>{t('Speichern und Vorschau', 'Save and preview')}</Button>
          <Button busy={sync.busy === 'save'} disabled={!draft || locked || outdated} onClick={() => void save(false)}>{t('Speichern', 'Save')}</Button>
          {draft && !outdated && <Button variant="ghost" disabled={locked} onClick={discard}>{t('Verwerfen', 'Discard')}</Button>}
        </div>
      </div>
      <MirrorConfirm ask={ask} plan={plan} drives={drives} onClose={() => setAsk(undefined)} onAgree={agree} />
    </div>
  )
}

// ---------- Status ----------

function StatusCard({ sync, plan, status, drives, unsaved, preview, run }: { sync: FileSyncState; plan: Plan; status: Status; drives: Drive[]; unsaved: boolean; preview: () => void; run: () => void }) {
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
            <p role="status" className="font-semibold">{nothing && !status.conflicts ? t('Alles ist auf dem gleichen Stand', 'Everything is in sync') : phaseText(phase, t)}</p>
          </div>
          {time && <span className={muted}>{running ? t(`seit ${dateTime(time, lang)}`, `since ${dateTime(time, lang)}`) : dateTime(time, lang)}</span>}
        </div>
        {status.message && (phase === 'error' ? <Alert tone="crit"><span className="wrap-anywhere">{status.message}</span></Alert> : <p className="wrap-anywhere">{status.message}</p>)}
        {phase === 'idle' && <p>{t('Die Vorschau zeigt, was sich ändern würde. Dabei wird noch nichts kopiert oder gelöscht.', 'The preview shows what would change. Nothing is copied or deleted yet.')}</p>}
        {stopped && <p className="tabular-nums">{t(`Erledigt: ${countSteps(status, t)}.`, `Completed: ${countSteps(status, t)}.`)}</p>}
        {phase === 'cancelled' && status.done > 0 && <p>{t('Was schon übertragen war, bleibt erhalten. Eine neue Vorschau zeigt den Rest.', 'Files already transferred are kept. A new preview shows what is left.')}</p>}
        {running && <SyncProgress status={status} />}
        {(ready || phase === 'done' || (running && status.total > 0)) && <Counts status={status} />}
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
              {ready && !nothing && (
                <Button variant={mirror ? 'danger' : 'primary'} icon="play" disabled={unsaved || !status.token} aria-busy={sync.busy === 'run'} onClick={run}>
                  {mirror ? t('Jetzt spiegeln', 'Mirror now') : t('Jetzt synchronisieren', 'Sync now')}
                </Button>
              )}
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
  const { t } = usePrefs()
  const title = useId()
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
              <span className="w-28 shrink-0">{actionBadge(x.action, t)}</span>
              <span className="min-w-0 flex-1 basis-48">
                <span className="block wrap-anywhere">{x.path}</span>
                <span className={cx(muted, 'block wrap-anywhere')}>{place(x)}</span>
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

function PlanForm({ plan, change, locked, drives, targets, timeError }: { plan: Plan; change: (patch: Partial<Plan>) => void; locked: boolean; drives: Drive[]; targets: Targets; timeError?: string }) {
  const { t } = usePrefs()
  const [pick, setPick] = useState<'source' | 'target'>()
  const list = useRef<HTMLDivElement>(null)
  const radios = useId()
  const listTitle = useId()
  const external = plan.targets.some(isDrive)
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
                  const name = placeName(x, drives, t)
                  const missing = targetMissing(x, targets) || (isDrive(x) && targets.loaded && !drives.some((d) => d.id === x))
                  return (
                    <li key={x}>
                      <Place icon={isDrive(x) ? 'storage' : 'folder'} name={name} badge={isDrive(x) && (missing ? <Badge>{t('nicht angeschlossen', 'not connected')}</Badge> : <Badge tone="info">{t('Externe Platte', 'External drive')}</Badge>)}>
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
                <Button key={d.id} icon="plus" className="max-w-full py-2 text-left wrap-anywhere [&>svg]:shrink-0" disabled={locked || full} onClick={() => add(d.id)}>{driveFolder(d)}</Button>
              ))}
              <IconButton icon="refresh" label={t('Externe Platten neu suchen', 'Look for external drives again')} aria-busy={targets.busy} onClick={() => { if (!targets.busy) void targets.refresh() }} />
            </div>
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
                <input type="radio" name={radios} value={m.id} className="mt-0.5 size-4 shrink-0 accent-brand-600" checked={plan.mode === m.id} aria-labelledby={`${radios}-${m.id}`} aria-describedby={`${radios}-${m.id}-text`} onChange={() => change({ mode: m.id })} />
                <span className="min-w-0">
                  <span id={`${radios}-${m.id}`} className="block font-medium">{m.label}</span>
                  <span id={`${radios}-${m.id}-text`} className={cx(muted, 'block')}>{m.text}</span>
                </span>
              </label>
            ))}
          </fieldset>
          {plan.mode === 'mirror' && (
            <Alert tone="crit" title={t('Spiegeln löscht Dateien', 'Mirroring deletes files')}>
              {t('Im Zielordner bleibt nur, was auch in der Quelle liegt. Alles andere darin wird gelöscht. Nimm einen Ordner, der nur dafür da ist. Ist die Quelle leer, startet oraOS nicht.', 'The target folder only keeps what is also in the source. Everything else in it is deleted. Use a folder that is only for this. If the source is empty, oraOS will not start.')}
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
              disabled={locked || plan.targets.length < 2}
              onChange={(spread) => change({ spread })}
            />
          )}
        </div>
      </Card>
      <Card title={t('Automatisch starten', 'Start automatically')} icon="clock" className="@3xl:col-span-2">
        <div className="space-y-4 text-sm">
          <div className="grid gap-4 @3xl:grid-cols-2">
            <div className="space-y-4">
              <Toggle label={t('Täglich', 'Daily')} checked={plan.daily} disabled={locked} onChange={(daily) => change({ daily, time: plan.time || DEFAULT_TIME })} />
              {plan.daily && <TextField label={t('Uhrzeit am Server', 'Server time')} type="time" value={plan.time} error={timeError} disabled={locked} onChange={(e) => change({ time: e.target.value })} />}
            </div>
            <Toggle
              label={t('Beim Anschließen einer externen Platte', 'When an external drive is connected')}
              hint={external ? undefined : t('Füge dafür eine externe Platte als Ziel hinzu.', 'Add an external drive as a target to use this.')}
              checked={plan.onConnect}
              disabled={locked || !external}
              onChange={(onConnect) => change({ onConnect })}
            />
          </div>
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

// ---------- Rückfrage beim Spiegeln ----------

function MirrorConfirm({ ask, plan, drives, onClose, onAgree }: { ask?: Ask; plan: Plan; drives: Drive[]; onClose: () => void; onAgree: () => void }) {
  const { t } = usePrefs()
  const now = ask?.kind === 'run'
  const places = (now ? ask.targets : plan.targets).map((x) => placeName(x, drives, t))
  return (
    <Modal
      open={!!ask}
      onClose={onClose}
      title={now ? t('Jetzt spiegeln?', 'Mirror now?') : t('Automatisch spiegeln?', 'Mirror automatically?')}
      footer={
        <>
          <Button data-autofocus onClick={onClose}>{t('Zurück', 'Back')}</Button>
          <Button variant="danger" onClick={onAgree}>{now ? t('Ja, spiegeln', 'Yes, mirror') : t('Ja, speichern', 'Yes, save')}</Button>
        </>
      }
    >
      <div className="space-y-3 text-sm">
        {now ? (
          <p className="font-medium">
            {ask.deletes > 0
              ? t(`Laut Vorschau ${ask.deletes === 1 ? 'wird' : 'werden'} am Ziel ${countEntries(ask.deletes, t)} gelöscht.`, `According to the preview, ${countEntries(ask.deletes, t)} will be deleted at the target.`)
              : t('Laut Vorschau wird nichts gelöscht.', 'According to the preview, nothing will be deleted.')}
          </p>
        ) : (
          <p className="font-medium">{t('oraOS löscht dann regelmäßig Dateien am Ziel – ohne Vorschau und ohne Rückfrage.', 'oraOS will then delete files at the target regularly – without a preview and without asking.')}</p>
        )}
        <p>{t('Das betrifft alles, was in diesen Ordnern liegt, aber nicht in der Quelle:', 'This affects everything in these folders that is not in the source:')}</p>
        <ul className="list-disc space-y-1 pl-5">
          {places.map((x, i) => <li key={i} className="wrap-anywhere">{x}</li>)}
        </ul>
        <p>{t('Gelöschte Dateien lassen sich hier nicht wiederherstellen.', 'Deleted files cannot be restored here.')}</p>
      </div>
    </Modal>
  )
}
