// Inhalte der Home-Karten „Übertragungen“ und „Sicherungen“. Den Rahmen setzt das Dashboard.
import { useContext, useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from 'react'
import type { S } from '../api/client'
import { targetFor } from '../lib/activity'
import { useEvents } from '../lib/events'
import { copyPercent, copyText } from '../lib/fileCopy'
import { isActive, percentDone, phaseText } from '../lib/fileSync'
import { bytes, dateTime, percent } from '../lib/format'
import { trafficLight } from '../lib/rescue'
import { usePrefs } from '../lib/prefs'
import { backupLight, uploadRow } from '../lib/resources'
import { Link } from '../lib/router'
import { useSession } from '../lib/session'
import { jobPace, paceText, syncPace, uploadPace, useJobRates, useSyncRate } from '../lib/transfers'
import { useApi, useInterval } from '../lib/useApi'
import { useFileSync } from '../lib/useFileSync'
import { Transfers } from '../lib/windowActive'
import { Alert, Badge, Button, Loading } from './ui'

const muted = 'text-xs text-stone-600 dark:text-stone-400'
const link = 'inline-flex min-h-9 items-center rounded text-xs font-semibold text-brand-700 hover:underline pointer-coarse:min-h-11 dark:text-brand-400'

function Row({ to, title, note, detail, value }: { to?: string; title: string; note?: ReactNode; detail?: string; value?: number }) {
  const { lang } = usePrefs()
  const head = <span className="truncate text-sm font-medium" title={title}>{title}</span>
  return (
    <li className="space-y-1.5 py-2.5 first:pt-0 last:pb-0">
      <div className="flex items-center justify-between gap-3">
        {to ? <Link to={to} className="flex min-w-0 rounded hover:underline pointer-coarse:min-h-11 pointer-coarse:items-center">{head}</Link> : head}
        {value !== undefined && <span className={`${muted} tabular-nums`}>{percent(value, lang)}</span>}
      </div>
      {/* Kein <Bar>: Dessen Warnfarben ab 80 % gelten vollem Speicher, nicht fast fertigen Übertragungen. */}
      {value !== undefined && <progress className="bar block w-full" value={value} max={100} aria-label={title} />}
      {note && <p className={`${muted} tabular-nums`}>{note}</p>}
      {detail && <p className={`${muted} truncate`} title={detail}>{detail}</p>}
    </li>
  )
}

/** Der Abgleich ist Sache der Admins; eine eigene Komponente, damit andere ihn nie abfragen. */
function SyncRow({ active, children }: { active: boolean; children: (row: ReactNode) => ReactNode }) {
  const { t, lang } = usePrefs()
  const { data } = useFileSync(60_000, active)
  const rate = useSyncRate(data)
  const status = data?.status
  if (!status || !isActive(status.phase)) return children(null)
  return children(
    <Row key="sync" to="/backup?tab=sync" title={t('Dateiabgleich', 'File sync')} note={[phaseText(status.phase, t), paceText(syncPace(status, rate), lang)].filter(Boolean).join(' · ')} detail={status.current} value={status.phase === 'scanning' ? undefined : percentDone(status)} />,
  )
}

/** Uploads dieses Browsers, laufende Aufträge und der Dateiabgleich an einer Stelle. */
export function TransfersBody({ active }: { active: boolean }) {
  const { t, lang } = usePrefs()
  const { isAdmin } = useSession()
  const channel = useContext(Transfers)
  const snapshot = useSyncExternalStore(channel.subscribe, channel.read, channel.read)
  const upload = uploadRow(snapshot)
  const jobs = useApi<{ jobs: S['Job'][] }>(isAdmin ? '/jobs?limit=20&includeActive=true' : null)
  // Ereignisse kommen in Schüben und auch bei geschlossenem Fenster: gebündelt und beim Zurückkehren einmal abrufen.
  const dirty = useRef(false)
  useEvents(['job', 'ws.reconnected'], () => { dirty.current = true })
  // Ereignisse melden Start und Ende; der lange Takt holt nur nach, was verloren ging.
  useInterval(() => { dirty.current = true }, 60_000, active && isAdmin)
  useInterval(() => {
    if (!dirty.current) return
    dirty.current = false
    return jobs.reload()
  }, 900, active && isAdmin)
  const rates = useJobRates(jobs.data)
  const live = jobs.data?.jobs.filter((j) => j.state === 'running' || j.state === 'queued') ?? []

  const list = (sync: ReactNode) => {
    if (jobs.loading && !jobs.data && !upload && !sync) return <Loading />
    if (jobs.error && !jobs.data && !upload && !sync) {
      return (
        <Alert tone="warn" title={t('Aufträge nicht abrufbar', 'Tasks unavailable')}>
          <Button size="sm" icon="refresh" onClick={() => void jobs.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>
      )
    }
    if (!upload && !sync && !live.length) return <p className="text-sm text-stone-600 dark:text-stone-400">{t('Gerade läuft keine Übertragung.', 'No transfers are running.')}</p>
    return (
      <ul className="max-h-72 divide-y divide-stone-200 overflow-auto dark:divide-white/10">
        {upload && (
          <Row
            title={t(`Hochladen: noch ${upload.left} ${upload.left === 1 ? 'Datei' : 'Dateien'}`, `Uploading: ${upload.left} ${upload.left === 1 ? 'file' : 'files'} left`)}
            value={upload.percent}
            note={[
              paceText(uploadPace(snapshot), lang),
              upload.paused > 0 && t(`${upload.paused} angehalten`, `${upload.paused} paused`),
              upload.errors > 0 && t(`${upload.errors} fehlgeschlagen`, `${upload.errors} failed`),
            ].filter(Boolean).join(' · ')}
          />
        )}
        {sync}
        {live.map((j) => {
          const pace = jobPace(j, rates[j.id], lang)
          const copying = copyText(j, pace, t)
          return (
            <Row
              key={j.id}
              to={targetFor(j.kind)}
              title={copying?.label ?? (j.message || j.kind)}
              value={copying ? copyPercent(j) : j.state === 'running' ? j.progress * 100 : undefined}
              note={copying?.detail ?? (j.state === 'queued' ? t('Wartet', 'Waiting') : pace)}
            />
          )
        })}
      </ul>
    )
  }
  return isAdmin ? <SyncRow active={active}>{list}</SyncRow> : list(null)
}

/** Sicherungsampel aus dem vorhandenen Prüfstand, dazu der Weg zu Meldungen aufs Handy. */
type Quota = {
  state: 'none' | 'unscanned' | 'running' | 'partial' | 'ready' | 'error'
  plan?: string
  otherPlans: number
  files: number
  protected: number
  short: number
  unprotected: number
  unknown: number
  bytes: number
  protectedBytes: number
  percent?: number
  stamp: number
  stale?: boolean
}

/** Anteil der Dateien mit allen gewünschten Kopien. Eine Quote gibt es nur nach vollständiger Zählung. */
function ProtectionQuota({ active }: { active: boolean }) {
  const { t, lang } = usePrefs()
  const quota = useApi<Quota>('/system/protection')
  const inventory = useApi<S['SyncInventory']>('/file-sync/catalog')
  const q = quota.data
  const counting = q?.state === 'running'
  useInterval(() => void quota.reload(), counting ? 10_000 : 10 * 60_000, active)
  useInterval(() => void inventory.reload(), 10 * 60_000, active)
  const pending = useRef(false)
  const { reload: reloadQuota } = quota
  const { reload: reloadInventory } = inventory
  useEvents(['file-sync.changed', 'ws.reconnected'], () => {
    pending.current = !active
    if (active) {
      void reloadQuota()
      void reloadInventory()
    }
  })
  // Auch bei geschlossenem Fenster kommen Ereignisse an. Beim Zurückkehren
  // genügt ein Abruf für alle verpassten Änderungen.
  useEffect(() => {
    if (!active || !pending.current) return
    pending.current = false
    void reloadQuota()
    void reloadInventory()
  }, [active, reloadQuota, reloadInventory])
  if (!q?.state && !quota.error) return null
  // Bis beide Antworten da sind, zeigt die Ampel nichts. Ein Fehler ist nie grün.
  const light = (quota.error || inventory.error || inventory.data) && trafficLight(quota.error ? undefined : q, inventory.error ? undefined : inventory.data?.routes, t)
  const count = (n: number) => n.toLocaleString(lang === 'de' ? 'de-DE' : 'en-GB')
  const known = q?.state === 'ready' && q.percent !== undefined
  const open = !!q && q.unprotected + q.short + q.unknown > 0
  const text = !q?.state || quota.error ? t('Die Schutzquote ist gerade nicht abrufbar.', 'The protection rate is unavailable right now.') : known ? '' : {
    none: t('Für deine Dateien gibt es noch keinen Sicherungsplan.', 'There is no backup plan for your files yet.'),
    unscanned: t('Noch unbekannt. Die Quote steht nach dem ersten Abgleich fest.', 'Not known yet. The rate is available after the first sync.'),
    running: t('Wird gerade gezählt.', 'Counting right now.'),
    partial: t('Zu viele Dateien für eine vollständige Zählung. Deshalb gibt es keine Quote.', 'Too many files for a complete count, so there is no rate.'),
    error: t('Die Dateien konnten nicht gezählt werden.', 'The files could not be counted.'),
    ready: t('Der Plan enthält noch keine Dateien.', 'The plan contains no files yet.'),
  }[q.state]
  return (
    <section aria-label={t('Schutzquote', 'Protection rate')} className="space-y-2 border-t border-stone-500/20 pt-3">
      <div className="flex items-center justify-between gap-3">
        <h3 className="text-sm font-medium">{t('Geschützte Dateien', 'Protected files')}</h3>
        {known && !quota.error && <Badge tone={open || q.stale ? 'warn' : 'ok'}>{q.percent} %</Badge>}
      </div>
      {light && <div role="status" className="space-y-1 text-sm wrap-anywhere">
        <p><Badge tone={light.tone}>{{ crit: t('Rot', 'Red'), warn: t('Gelb', 'Yellow'), ok: t('Grün', 'Green'), neutral: t('Unbekannt', 'Unknown') }[light.tone]}</Badge> {light.text}</p>
        {light.tone !== 'ok' && <p><strong>{t('Nächster Schritt:', 'Next step:')}</strong> {light.action}</p>}
        {light.more > 0 && <p className={muted}>{t(`Noch ${light.more} ${light.more === 1 ? 'weiterer Punkt' : 'weitere Punkte'} offen.`, `${light.more} more ${light.more === 1 ? 'item' : 'items'} pending.`)}</p>}
      </div>}
      {(!light || quota.error) && text && <p className={muted}>{text}</p>}
      <Link to="/backup?tab=sync" className={link}>{q?.state === 'none' ? t('Sicherung einrichten', 'Set up a backup') : t('Dateiabgleich öffnen', 'Open file sync')}</Link>
      {q && !quota.error && q.state !== 'none' && <details className="space-y-2">
        <summary className="min-h-9 cursor-pointer rounded py-2 text-sm font-medium pointer-coarse:min-h-11">{t('Sicherungsdetails', 'Backup details')}</summary>
        {light && light.tone === 'ok' && <p className={muted}>{light.action}</p>}
        {text ? (light && <p className={muted}>{text}</p>) : (
          <>
            <progress className="bar h-1.5 w-full" aria-label={t('Geschützte Dateien', 'Protected files')} value={q.percent} max={100} />
            <p className={muted}>
              {t(`${count(q.protected)} von ${count(q.files)} Dateien haben genügend unabhängige Kopien`, `${count(q.protected)} of ${count(q.files)} files have enough independent copies`)} ({bytes(q.protectedBytes, lang)} {t('von', 'of')} {bytes(q.bytes, lang)}).
            </p>
            {open && <p className={muted}>{[
              q.unprotected > 0 && `${count(q.unprotected)} ${t('ohne unabhängige Kopie', 'without an independent copy')}`,
              q.short > 0 && `${count(q.short)} ${t('mit zu wenigen unabhängigen Kopien', 'with too few independent copies')}`,
              q.unknown > 0 && `${count(q.unknown)} ${t('unklar', 'unclear')}`,
            ].filter(Boolean).join(' · ')}</p>}
          </>
        )}
        {!!q?.plan && <p className={`${muted} wrap-anywhere`}>
          {t('Plan: ', 'Plan: ')}{q.plan}
          {q.otherPlans > 0 && t(` (${q.otherPlans} ${q.otherPlans === 1 ? 'weiterer Plan zählt' : 'weitere Pläne zählen'} hier nicht mit)`, ` (${q.otherPlans} more ${q.otherPlans === 1 ? 'plan is' : 'plans are'} not counted here)`)}
          {q.stamp > 0 && ` · ${t('Dateiliste vom', 'File list from')} ${dateTime(new Date(q.stamp * 1000).toISOString(), lang)}`}
        </p>}
        {q?.stale && <p className="text-xs font-medium text-amber-800 dark:text-amber-300">{t('Die Dateiliste ist älter als sieben Tage. Neue Dateien fehlen darin.', 'The file list is more than seven days old. New files are missing.')}</p>}
        {light && <Link to="/backup?tab=atlas" className={link}>{t('Datenwege ansehen', 'View data routes')}</Link>}
      </details>}
    </section>
  )
}

export function BackupBody({ active }: { active: boolean }) {
  const { isAdmin } = useSession()
  return (
    <div className="space-y-4">
      <CheckStatus active={active} />
      {isAdmin && <ProtectionQuota active={active} />}
    </div>
  )
}

function CheckStatus({ active }: { active: boolean }) {
  // Die Uhr läuft mit der Abfrage mit, damit „veraltet“ auch auf einer lange offenen Seite stimmt.
  const [now, setNow] = useState(() => Date.now() / 1000)
  const { t, lang } = usePrefs()
  const checks = useApi<S['BackupChecks']>('/backup-checks')
  const channels = useApi<{ channels: S['Channel'][] }>('/notify/channels')
  useEvents(['backups', 'ws.reconnected'], () => { if (active) void checks.reload() })
  useInterval(() => {
    setNow(Date.now() / 1000)
    void checks.reload()
  }, 5 * 60_000, active)
  const data = checks.data
  if (!data) {
    return checks.error ? (
      <Alert tone="warn" title={t('Prüfstand nicht abrufbar', 'Check status unavailable')}>
        <Button size="sm" icon="refresh" onClick={() => void checks.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
      </Alert>
    ) : <Loading />
  }
  const light = backupLight(data, now)
  const total = light.good + light.failed
  const [badge, text] = light.tone === 'crit'
    ? [t('Rot', 'Red'), light.failed > 0
        ? t(`${light.failed} von ${total} Sicherungen fehlerhaft`, `${light.failed} of ${total} backups are faulty`)
        : t('Die letzte Prüfung ist fehlgeschlagen', 'The last check failed')]
    : light.tone === 'ok'
      ? [t('Grün', 'Green'), t(`${total} ${total === 1 ? 'Sicherung' : 'Sicherungen'} geprüft und in Ordnung`, `${total} ${total === 1 ? 'backup' : 'backups'} checked and fine`)]
      : [t('Gelb', 'Yellow'), total === 0
          ? t('Es wurde noch keine Sicherung geprüft', 'No backup has been checked yet')
          : t('Die letzte Prüfung ist über einen Monat her', 'The last check was over a month ago')]
  return (
    <div className="space-y-3">
      <div role="status" className="flex flex-wrap items-center gap-2">
        <Badge tone={light.tone}>{badge}</Badge>
        <p className="text-sm font-medium">{text}</p>
      </div>
      {data.running ? (
        <p className={muted}>{t('Eine Prüfung läuft gerade.', 'A check is running.')}</p>
      ) : light.newest > 0 && (
        <p className={muted}>{t('Zuletzt geprüft: ', 'Last checked: ')}{dateTime(new Date(light.newest * 1000).toISOString(), lang)}</p>
      )}
      {channels.data && !channels.data.channels.some((c) => c.enabled) && (
        <Link to="/notifications?tab=channels" className={link}>{t('Handy-Meldungen einrichten', 'Set up phone alerts')}</Link>
      )}
    </div>
  )
}
