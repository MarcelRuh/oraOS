import { useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { Alert, Badge, Button, Card, Loading, Select, Tabs, TextField } from '../components/ui'
import { DriveArt } from '../components/DriveMap'
import { bytes, dateTime } from '../lib/format'
import { smartHealth } from '../lib/labels'
import { usePrefs } from '../lib/prefs'
import { Link, navigate, useQuery } from '../lib/router'
import { useApi } from '../lib/useApi'
import { BackupForecasts, type BackupForecast } from './DiskMap'
import { Fleet } from './Fleet'

type Kind = 'app' | 'vm' | 'lxc' | 'folder' | 'sync'
type Code = 'failed' | 'late' | 'missing' | 'partial' | 'unknown' | 'unavailable' | 'target' | 'space'
type OverviewData = {
  kinds: { kind: Kind; total: number; current: number; pending: number; problems: number; unplanned: number; unknown: number; unavailable?: boolean; last: number }[]
  issues: { code: Code; kind: Kind | 'target'; count: number }[]
  open: number
  last: number
  next?: number
}
type Report = S['SystemReport'] & { overview?: OverviewData; backupDisks?: BackupForecast[] }
type Send = 'off' | 'problems' | 'weekly'
type Preferences = S['ReportPreferences'] & { backups?: Send }
type Area = 'overview' | 'coverage' | 'drives' | 'servers'
const muted = 'text-sm text-stone-600 dark:text-stone-400'
const link = 'font-medium text-brand-700 underline dark:text-brand-300'
const when = (at: number) => at ? new Date(at * 1000).toISOString() : undefined
const low = (v: Report['space'][number]) => v.free <= v.total / 10 || (v.days !== undefined && v.days <= 30)
const late = (v: Report['coverage'][number]) => v.state === 'failed' || v.state === 'late'

export function Reports() {
  const { t, lang } = usePrefs()
  const part = useQuery('section')
  const section = part === 'drives' || part === 'coverage' || part === 'servers' ? part : 'overview'
  const view = useApi<Report>('/system/reports')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const report = view.data
  const refresh = async () => {
    setBusy(true)
    setSaved(false)
    setError('')
    try { await view.reload() } finally { setBusy(false) }
  }
  if (view.loading) return <Loading />
  if (!report) return <Alert tone="crit">{view.error} <Button onClick={refresh} busy={busy}>{t('Erneut versuchen', 'Try again')}</Button></Alert>
  const prefs = report.preferences
  const save = async (change: Partial<Preferences>) => {
    setBusy(true)
    setSaved(false)
    setError('')
    try {
      const updated = await api.put<Preferences>('/system/reports', { ...prefs, ...change })
      view.set({ ...report, preferences: updated })
      setSaved(true)
    } catch (e) {
      setError(errorText(e))
    } finally { setBusy(false) }
  }
  return (
    <div className="@container space-y-4 [overflow-wrap:anywhere]">
      <Tabs<Area> grid value={section} onChange={(v) => {
        setSaved(false)
        setError('')
        navigate('/system?tab=reports&section=' + v)
      }} tabs={[
        { id: 'overview', label: t('Übersicht', 'Overview') },
        { id: 'coverage', label: t('Sicherungen', 'Backups'), count: report.coverage.filter(late).length || undefined },
        { id: 'drives', label: t('Einbauorte', 'Drive bays') },
        { id: 'servers', label: t('Server', 'Servers') },
      ]} />
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className={muted}>{t('Stand', 'Updated')} · {dateTime(when(report.at), lang)}</p>
        <Button size="sm" icon="refresh" onClick={refresh} busy={busy}>{t('Neu prüfen', 'Refresh')}</Button>
      </div>
      {(error || view.error) && <Alert tone="crit">{error || view.error}</Alert>}
      {saved && <p role="status">{t('Gespeichert', 'Saved')}</p>}
      {section === 'overview' && <>
        <Guidance data={report} />
        <Space data={report} />
        {!!report.backupDisks?.length && <Card><BackupForecasts list={report.backupDisks} /></Card>}
        <Card title={t('Automatische Berichte', 'Automatic reports')}>
          <div className="space-y-3">
            <label className="flex items-center gap-3">
              <input type="checkbox" checked={prefs.weekly} disabled={busy} onChange={() => void save({ weekly: !prefs.weekly })} />
              {t('Wöchentlicher System- und Plattenbericht', 'Weekly system and disk report')}
            </label>
            {!!report.lastWeekly && <p className={muted}>{t('Letzter Bericht', 'Last report')} · {dateTime(when(report.lastWeekly), lang)}</p>}
            <label className="flex items-center gap-3">
              <input type="checkbox" checked={prefs.alerts} disabled={busy} onChange={() => void save({ alerts: !prefs.alerts })} />
              {t('Bei überfälligen oder fehlgeschlagenen Sicherungen und nach 7 Tagen ohne externes Sicherungsziel warnen', 'Warn about failed or overdue backups and external destinations missing for 7 days')}
            </label>
            <div className="space-y-1">
              <label className="block text-sm font-medium" htmlFor="report-backups">{t('Wöchentliche Sicherungsübersicht senden', 'Send weekly backup overview')}</label>
              <Select id="report-backups" value={prefs.backups ?? 'off'} disabled={busy} onChange={(e) => void save({ backups: e.target.value as Send })}>
                <option value="off">{t('Nicht senden', 'Do not send')}</option>
                <option value="problems">{t('Nur bei offenen Problemen', 'Only when problems are open')}</option>
                <option value="weekly">{t('Jede Woche', 'Every week')}</option>
              </Select>
              <p className={muted}>{t('Ohne offene Probleme ist die Übersicht eine Info. Wege mit „ab Warnung“ bekommen sie dann nicht.', 'Without open problems the overview is an info message. Channels set to “from Warning” do not receive it then.')}</p>
              {!!report.overview?.last && <p className={muted}>{t('Letzte Übersicht', 'Last overview')} · {dateTime(when(report.overview.last), lang)}</p>}
              {(prefs.backups ?? 'off') !== 'off' && !!report.overview?.next && <p className={muted}>{t('Nächste Auswertung', 'Next evaluation')} · {dateTime(when(report.overview.next), lang)}</p>}
            </div>
            <p className={muted}>{t('Die Zusammenfassung enthält nur Anzahlen. Versand gemäß deinen Einstellungen.', 'Summaries only include counts. Delivery follows your settings.')} <Link className={link} to="/notifications">{t('Benachrichtigungen', 'Notifications')}</Link></p>
          </div>
        </Card>
      </>}
      {section === 'coverage' && <>{report.overview && <BackupOverview data={report.overview} />}<Destinations data={report} /><Coverage data={report} /></>}
      {section === 'drives' && <Bays key={prefs.revision} data={report} busy={busy} save={save} />}
      {section === 'servers' && <Fleet key={prefs.revision} data={report} busy={busy} save={save} />}
    </div>
  )
}

const diskRoute = (id?: string) => id ? '/disks?drive=' + encodeURIComponent(id) : '/disks'
const diskWarning = (d: Report['disks'][number]) => d.health === 'warning' || d.health === 'failing'

function Guidance({ data }: { data: Report }) {
  const { t } = usePrefs()
  const tasks: { text: string; to: string }[] = []
  const section = '/system?tab=reports&section='
  const alerts = data.disks.filter(diskWarning)
  if (alerts.length) {
    tasks.push({ text: t('Auffällige Platte. Sichere wichtige Daten und prüfe vor dem Austausch Seriennummer und SMART-Werte.', 'Disk warning. Back up important files and check the serial number and SMART before replacement.'), to: alerts.length === 1 ? diskRoute(alerts[0].id) : section + 'drives' })
  }
  if (data.coverage.some(late)) tasks.push({ text: t('Prüfe, ob das Sicherungsziel erreichbar ist und Platz hat. Wiederhole die betroffene Sicherung.', 'Check the destination and free space, then rerun the affected backup.'), to: section + 'coverage' })
  if (data.space.some(low)) tasks.push({ text: t('Der Platz wird knapp. Prüfe große Dateien und die Aufbewahrung alter Sicherungen.', 'Space is running low. Review large files and backup retention.'), to: '/files' })
  if (data.limits.includes('heat')) tasks.push({ text: t('Hohe Temperatur. Prüfe Lüftung und Kühlung und miss danach erneut.', 'High temperature. Check cooling and airflow, then measure again.'), to: '/system?tab=diagnostics' })
  if (data.limits.some((x) => x === 'memory' || x === 'load')) tasks.push({ text: t('Ressourcen knapp. Sortiere nach RAM oder CPU und prüfe die größten Verbraucher.', 'Resources are tight. Sort by memory or CPU and review the busiest processes.'), to: '/tasks' })
  if (data.coverage.some((v) => ['missing', 'partial'].includes(v.state))) tasks.push({ text: t('Wähle die fehlenden Daten im Sicherungsplan aus und prüfe eine Rücksicherung.', 'Add missing data to a backup plan and test a restore.'), to: section + 'coverage' })
  const absent: Record<string, string> = {
    apps: 'Apps', vms: 'VMs', lxc: 'LXC', disks: t('Festplatten', 'Disks'), smart: 'SMART',
    roots: t('Laufwerke', 'Drives'), datasets: t('Speicherbereiche', 'Datasets'), folders: t('Ordner', 'Folders'),
  }
  return (
    <Card title={t('Diagnoseassistent', 'Troubleshooting')} actions={<Button size="sm" onClick={() => navigate('/system?tab=diagnostics')}>{t('Dienste prüfen', 'Check services')}</Button>}>
      {data.missing.length > 0 && <p className={muted}>{t('Nicht verfügbar', 'Unavailable')} · {data.missing.map((x) => absent[x] ?? x).join(', ')}</p>}
      {tasks.length ? <ol className="mt-2 list-decimal space-y-3 pl-5 text-sm">{tasks.map(({ text, to }) => (
        <li key={text}>{text} <Link className={link} to={to}>{t('Öffnen', 'Open')}</Link></li>
      ))}</ol> : <p>{t('Keine Handlungsempfehlung aus den verfügbaren Messwerten.', 'No action suggested by the available readings.')}</p>}
    </Card>
  )
}

function Space({ data }: { data: Report }) {
  const { t, lang } = usePrefs()
  return (
    <Card title={t('Wann wird der Platz knapp?', 'When will storage fill up?')} actions={<Button size="sm" onClick={() => navigate('/storage')}>{t('Speicher erweitern', 'Expand storage')}</Button>}>
      <div className="grid gap-4 sm:grid-cols-2">
        {data.space.map((v) => (
          <div key={v.name} className="min-w-0 space-y-1">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <strong>{v.name}</strong>
              <Badge tone={low(v) ? 'warn' : 'neutral'}>{v.days === undefined ? t('Keine Prognose', 'No estimate') :
                v.days === 0 ? t('Voll', 'Full') : v.days === 1 ? t('Voll in ca. einem Tag', 'Full in about one day') : t('Voll in ca. ' + v.days + ' Tagen', 'Full in about ' + v.days + ' days')}</Badge>
            </div>
            <progress className="bar h-2 w-full" aria-label={v.name} value={v.total - v.free} max={v.total} />
            <p className={muted}>{bytes(v.free, lang)} {t('frei von', 'free of')} {bytes(v.total, lang)} · {v.samples} {t('Tageswerte', 'daily samples')}</p>
          </div>
        ))}
      </div>
      <p className={'mt-3 ' + muted}>{t('Schätzung ab drei Tageswerten und 48 Stunden bei sinkendem freien Platz. Größere Änderungen der Gesamtkapazität starten die Messung neu.', 'Estimates need falling free space and three daily samples across at least 48 hours. Resizing resets the trend.')}</p>
    </Card>
  )
}

/** Alle Sicherungsarten auf einen Blick. Nicht Prüfbares steht nie als in Ordnung da. */
export function BackupOverview({ data }: { data: OverviewData }) {
  const { t, lang } = usePrefs()
  const kinds: Record<Kind | 'target', string> = {
    app: 'Apps', vm: 'VMs', lxc: 'LXC', folder: t('Ordner', 'Folders'), sync: t('Dateiabgleich', 'File sync'), target: t('Sicherungsziele', 'Backup destinations'),
  }
  const codes: Record<Code, string> = {
    failed: t('fehlgeschlagen', 'failed'), late: t('überfällig', 'overdue'), missing: t('ohne Plan', 'without a schedule'), partial: t('nur teilweise im Plan', 'only partly scheduled'),
    unknown: t('unklar', 'unclear'), unavailable: t('nicht prüfbar', 'cannot be checked'), target: t('nicht erreichbar', 'not reachable'), space: t('fast voll', 'almost full'),
  }
  const routes: Record<Kind | 'target', string> = {
    app: '/backup?tab=apps', vm: '/backup?tab=vms', lxc: '/vms?tab=lxc', folder: '/backup?tab=folders', sync: '/backup?tab=sync', target: '/backup?tab=atlas',
  }
  const minor: Code[] = ['missing', 'partial']
  const list = data.kinds ?? []
  const issues = data.issues ?? []
  const unclear = list.length === 0 || list.some((k) => k.unavailable || k.unknown > 0)
  return (
    <Card title={t('Alle Sicherungen auf einen Blick', 'All backups at a glance')}>
      <ul className="grid gap-3 sm:grid-cols-2">
        {list.map((k) => {
          const rest = [
            k.problems > 0 && `${k.problems} ${t('mit Problem', 'with a problem')}`,
            k.pending > 0 && `${k.pending} ${t('warten auf den ersten Lauf', 'awaiting the first run')}`,
            k.unplanned > 0 && `${k.unplanned} ${t('ohne vollständigen Plan', 'without a full schedule')}`,
            k.unknown > 0 && `${k.unknown} ${t('unklar', 'unclear')}`,
          ].filter(Boolean).join(' · ')
          return (
            <li key={k.kind} className="min-w-0 space-y-1 rounded-xl bg-stone-100/80 p-3 text-sm dark:bg-white/[0.04]">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <strong>{kinds[k.kind] ?? k.kind}</strong>
                {k.unavailable ? <Badge tone="warn">{t('Nicht prüfbar', 'Cannot be checked')}</Badge>
                  : k.total === 0 ? <Badge>{t('Nichts vorhanden', 'Nothing here')}</Badge>
                    : <Badge tone={k.problems > 0 ? 'crit' : k.current === k.total ? 'ok' : 'warn'}>{t(`${k.current} von ${k.total} aktuell`, `${k.current} of ${k.total} up to date`)}</Badge>}
              </div>
              {rest && <p className={muted}>{rest}</p>}
              {!!k.last && <p className={muted}>{t('Letzte Sicherung', 'Last backup')} · {dateTime(when(k.last), lang)}</p>}
            </li>
          )
        })}
      </ul>
      {issues.length > 0 ? (
        <>
          <h3 className="mt-4 font-semibold">{t('Offene Probleme', 'Open problems')} ({data.open})</h3>
          <ul className="divide-y divide-stone-500/20 text-sm">
            {issues.map((i) => (
              <li key={i.kind + i.code} className="flex min-h-11 flex-wrap items-center justify-between gap-x-3 gap-y-1 py-2">
                <Link className={link} to={routes[i.kind] ?? '/backup'}>{kinds[i.kind] ?? i.kind}</Link>
                <Badge tone={minor.includes(i.code) ? 'warn' : 'crit'}>{i.count} {codes[i.code] ?? i.code}</Badge>
              </li>
            ))}
          </ul>
        </>
      ) : <p className="mt-4 text-sm">{unclear ? t('Der Stand ist nicht vollständig prüfbar.', 'The status cannot be checked completely.') : t('Keine offenen Probleme.', 'No open problems.')}</p>}
    </Card>
  )
}

function Destinations({ data }: { data: Report }) {
  const { t, lang } = usePrefs()
  if (!data.destinations?.length) return null
  const stamp = (value: number) => value ? dateTime(when(value), lang) : t('Kein Nachweis', 'No record')
  return <Card title={t('Letzte Erfolge je Ziel', 'Last successes by destination')}>
    <p className={muted}>{t('Jeder Zeitpunkt bezieht sich auf den letzten belegten Vorgang. Eine Prüfung kann eine ältere Kopie betreffen.', 'Each date marks the latest recorded action. A check may refer to an older copy.')}</p>
    <ul className="divide-y divide-stone-500/20 text-sm wrap-anywhere">
      {data.destinations.map((d, i) => <li key={i} className="space-y-2 py-4">
        <p><strong>{d.name}</strong> · {d.source === 'app' ? 'Apps' : d.source === 'vm' ? 'VMs' : d.source === 'folder' ? t('Ordner', 'Folders') : d.source}</p>
        {d.seen > 0 && <p className={muted}>{t('Zuletzt verbunden', 'Last connected')} · {stamp(d.seen)}</p>}
        {d.missing && <Badge tone="warn">{t('Ziel fehlt', 'Target missing')}</Badge>}
        <dl className="grid gap-3 @xl:grid-cols-3">
          <div><dt className={muted}>{t('Kopiert', 'Copied')}</dt><dd>{stamp(d.copied)}</dd></div>
          <div><dt className={muted}>{t('Geprüft', 'Verified')}</dt><dd>{stamp(d.verified)}</dd></div>
          <div><dt className={muted}>{t('Wiederhergestellt oder getestet', 'Restored or trial-restored')}</dt><dd>{stamp(d.restored)}</dd></div>
        </dl>
      </li>)}
    </ul>
  </Card>
}

function Coverage({ data }: { data: Report }) {
  const { t, lang } = usePrefs()
  const [open, setOpen] = useState(false)
  const state = {
    done: t('Lauf erfolgreich', 'Run succeeded'), late: t('Überfällig', 'Overdue'), pending: t('Erster Lauf offen', 'Awaiting first run'),
    missing: t('Kein Zeitplan', 'No schedule'), partial: t('Nur Teilordner', 'Subfolders only'), failed: t('Fehlgeschlagen', 'Failed'), unknown: t('Uhrzeit prüfen', 'Check time'),
  }
  const route = { vm: '/backup?tab=vms', folder: '/backup?tab=folders', app: '/backup?tab=apps', lxc: '/vms?tab=lxc' }
  const kinds = { vm: 'VM', folder: t('Ordner', 'Folder'), app: 'App', lxc: 'LXC' }
  const [unchecked, setUnchecked] = useState(false)
  const entries = data.coverage.filter((v) => (!open || v.state !== 'done') && (!unchecked || !v.verified)).sort((a, b) => Number(late(b)) - Number(late(a)))
  return (
    <Card title={t('Sicherungsübersicht', 'Backup coverage')}>
      <p className={muted}>{t('Geprüft werden tägliche oraOS-Pläne und ihre letzten Läufe. Nach 26 Stunden gilt eine Sicherung als überfällig. Ordner zählen bei direkter Auswahl. Als geprüft zählt nur ein Nachweis zur letzten Sicherung. Der Bericht startet keine neue Prüfung.', 'Checks daily oraOS schedules and their last runs. A backup is overdue after 26 hours. Folders count when selected directly. Only a check of the latest backup counts. Opening the report does not verify files.')}</p>
      <label className="my-4 flex items-center gap-2 text-sm"><input type="checkbox" checked={open} onChange={() => setOpen(!open)} />{t('Nur offene Einträge', 'Only outstanding items')}</label>
      <label className="my-4 flex items-center gap-2 text-sm"><input type="checkbox" checked={unchecked} onChange={() => setUnchecked(!unchecked)} />{t('Ohne Prüfnachweis', 'No verification record')} ({data.coverage.filter(v => !v.verified).length})</label>
      <ul className="divide-y divide-stone-500/20">{entries.map((v, i) => (
        <li key={i} className="flex flex-wrap items-center justify-between gap-2 py-3">
          <div className="min-w-0 flex-1 basis-36"><span className={muted}>{kinds[v.kind]} · </span><strong>{v.name}</strong>
            {!!v.last && <p className={muted}>{dateTime(when(v.last), lang)}</p>}
            <p className={muted}>{v.verified ? t('Geprüft am', 'Verified on') + ' ' + dateTime(when(v.verified), lang) : t('Ohne Prüfnachweis', 'No verification record')}</p>
          </div>
          <Badge tone={late(v) ? 'crit' : v.state === 'done' ? 'ok' : 'warn'}>{state[v.state]}</Badge>
          <Link className={link} to={route[v.kind]}>{t('Zum Plan', 'Schedule')}</Link>
        </li>
      ))}</ul>
      {!entries.length && <p>{t('Keine passenden Einträge.', 'No matching items.')}</p>}
      <Link to="/backup?tab=protection" className={link}>{t('Sicherungen prüfen', 'Verify backups')}</Link>
    </Card>
  )
}

function Bays({ data, busy, save }: { data: Report; busy: boolean; save: (v: Partial<Preferences>) => Promise<void> }) {
  const { t, lang } = usePrefs()
  const [slots, setSlots] = useState(data.preferences.slots)
  return (
    <Card title={t('Platten und Einbaupositionen', 'Drive health and bays')}>
      <p className={muted}>{t('Vergleiche die Seriennummer am Gerät. Trage dann den tatsächlichen Steckplatz ein. Die Zuordnung folgt der dauerhaften Plattenkennung.', 'Match each serial number on the device, then enter its physical bay. Labels follow the persistent disk ID.')}</p>
      <form className="mt-4 space-y-4" onSubmit={(e) => {
        e.preventDefault()
        void save({ slots: Object.fromEntries(Object.entries(slots).filter(([, label]) => label.trim())) })
      }}>
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {data.disks.map((v) => {
            const status = smartHealth(v.health, t)
            return (
              <div key={v.device} className="min-w-0 space-y-3 rounded-lg bg-stone-500/5 p-4 ring-1 ring-stone-500/25">
                <div className="flex items-start gap-3">
                  <DriveArt disk={v} tone={status.tone} className="w-12" />
                  <div className="min-w-0 space-y-1 text-sm">
                    <strong>{v.model || v.device}</strong>
                    <p>{bytes(v.size, lang)} · {v.pool || v.device}</p>
                    <p className="font-mono">SN {v.serial || '–'}</p>
                    <Badge tone={status.tone}>{status.text}</Badge>
                    {v.temperature !== undefined && ' ' + v.temperature + ' °C'} {v.standby && t('Ruhezustand', 'Standby')}
                  </div>
                </div>
                {v.id && diskWarning(v) && <Link className={link} to={diskRoute(v.id)}>{t('Festplatte öffnen', 'Open disk')} · {v.device}</Link>}
                {v.id ? <TextField label={t('Einbauposition', 'Drive bay') + ' · ' + v.device} value={slots[v.id] ?? ''} maxLength={48}
                  onChange={(e) => setSlots({ ...slots, [v.id]: e.target.value })} /> :
                  <p className={muted}>{t('Keine dauerhafte Kennung', 'No persistent ID')}</p>}
              </div>
            )
          })}
        </div>
        <div className="flex flex-wrap gap-2">
          <Button type="submit" variant="primary" busy={busy}>{t('Positionen speichern', 'Save bays')}</Button>
          <Button onClick={() => navigate('/disks')}>{t('SMART prüfen', 'Check SMART')}</Button>
          <Button onClick={() => navigate('/system?tab=energy')}>{t('USV einrichten', 'Set up UPS')}</Button>
        </div>
      </form>
      {!!data.lastWeekly && <details className="mt-4">
        <summary className="min-h-11 cursor-pointer py-3 font-medium">{t('Letzter Plattenbericht', 'Last disk report')} · {dateTime(when(data.lastWeekly), lang)}</summary>
        {!data.weeklyDisks.length && <p className={muted}>{t('Keine Messwerte im Bericht.', 'No readings in this report.')}</p>}
        <ul className="divide-y divide-stone-500/20">{data.weeklyDisks.map((v) => {
          const status = smartHealth(v.health, t)
          return <li key={v.device} className="flex flex-wrap items-center gap-2 py-2 text-sm">
            <strong>{v.model || v.device}</strong> SN {v.serial || '–'}
            <Badge tone={status.tone}>{status.text}</Badge>
            {v.temperature !== undefined && v.temperature + ' °C'} {v.standby && t('Ruhezustand', 'Standby')}
          </li>
        })}</ul>
      </details>}
    </Card>
  )
}
