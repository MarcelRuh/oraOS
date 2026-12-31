// System: Gerät, Netzwerk (Network.tsx), Updates, Energie (Energy.tsx), Diagnose
// (Diagnostics.tsx), Protokoll, Über oraOS – erst einrichten, dann nachsehen.
// Die Sicherung ist ein eigenes Programm (Backup.tsx).
import { useEffect, useRef, useState } from 'react'
import { navigate, useQuery } from '../lib/router'
import { api, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useStatusPoll } from '../lib/useStatusPoll'
import { checkUi, reloadUi, useUiStale } from '../lib/uiVersion'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { bytes, dateTime, duration } from '../lib/format'
import { canRepair, checkFailed, checkReason, missingPackage, retryText, updateBusy, updateFailure } from '../lib/updateStatus'
import { Reports } from './Reports'
import { SetupGuide } from './SetupGuide'
import { Diagnostics } from './Diagnostics'
import { Energy } from './Energy'
import { NetworkTab } from './Network'
import { PiCard } from '../components/PiHealth'
import { PackageUpdates } from '../components/PackageUpdates'
import { PostCheck } from '../components/PostCheck'
import { SaverCard } from '../components/Saver'
import { openPower } from '../components/Power'
import { Alert, Badge, Button, Card, CopyText, Details, ErrorText, Field, KV, Loading, PageHeader, Select, Spinner, Tabs, TextField } from '../components/ui'

type Tab = 'reports' | 'setup' | 'device' | 'network' | 'update' | 'energy' | 'diagnostics' | 'audit' | 'about'

export function SystemPage() {
  const { t } = usePrefs()
  const requested = useQuery('tab')
  const [chosen, choose] = useState<Tab>('device')
  // Von der Startseite führen Hinweise direkt zu diesen Bereichen.
  const linked = requested === 'reports' || requested === 'setup' || requested === 'energy' || requested === 'diagnostics' ||
    requested === 'network' || requested === 'update' || requested === 'device' ? requested : undefined
  const tab = linked ?? chosen
  const sections = useRef<HTMLDivElement>(null)
  const previous = useRef(tab)
  useEffect(() => {
    // „Diagnose öffnen“ entfernt den auslösenden Knopf samt bisherigem Fokus.
    if (previous.current !== tab && linked && document.activeElement === document.body) {
      sections.current?.querySelector<HTMLButtonElement>('[role="tab"][aria-selected="true"]')?.focus()
    }
    previous.current = tab
  }, [tab, linked])
  const setTab = (next: Tab) => {
    choose(next)
    if (linked) navigate('/system', true)
  }
  return (
    <>
      <div ref={sections} className="@container">
        <div className="@max-lg:[&_p]:hidden">
          <PageHeader title={t('System', 'System')} subtitle={t('Gerät, Netzwerk, Updates, Energie und Diagnose.', 'Device, network, updates, energy and diagnostics.')} />
        </div>
        <Tabs<Tab>
          grid={3}
          value={tab}
          onChange={setTab}
          tabs={[
            { id: 'device', label: t('Gerät', 'Device') },
            { id: 'reports', label: t('Berichte', 'Reports') },
            { id: 'setup', label: t('Einrichten', 'Set up') },
            { id: 'network', label: t('Netzwerk', 'Network') },
            { id: 'update', label: t('Updates', 'Updates') },
            { id: 'energy', label: t('Energie', 'Energy') },
            { id: 'diagnostics', label: t('Diagnose', 'Diagnostics') },
            { id: 'audit', label: t('Protokoll', 'Log') },
            { id: 'about', label: t('Über', 'About') },
          ]}
        />
      </div>
      {tab === 'device' && <Device />}
      {tab === 'reports' && <Reports />}
      {tab === 'setup' && <SetupGuide />}
      {tab === 'network' && <NetworkTab />}
      {tab === 'update' && <Update />}
      {tab === 'energy' && <Energy />}
      {tab === 'diagnostics' && <div className="space-y-4"><PiCard /><Diagnostics /></div>}
      {tab === 'audit' && <Audit />}
      {tab === 'about' && <About />}
    </>
  )
}

// ---------- Gerät ----------

function Device() {
  const { t, lang } = usePrefs()
  const info = useApi<S['SystemInfo']>('/system/info')
  if (info.loading) return <Loading />
  if (!info.data) return <Alert tone="crit">{info.error}</Alert>
  const i = info.data
  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <Card title={t('Dieses Gerät', 'This device')} icon="cpu">
        <KV
          items={[
            [t('Name', 'Name'), i.hostname],
            [t('oraOS-Version', 'oraOS version'), i.version],
            [t('Betriebssystem', 'Operating system'), i.os ?? '–'],
            [t('Architektur', 'Architecture'), i.architecture ?? '–'],
            [t('Prozessor', 'Processor'), `${i.cpuModel} (${i.cpuCores} ${t('Kerne', 'cores')})`],
            [t('Arbeitsspeicher', 'Memory'), bytes(i.memTotalBytes, lang)],
            [t('Läuft seit', 'Up for'), duration(i.uptimeSeconds, lang)],
            [t('Zeitzone', 'Time zone'), i.timezone],
            ['Kernel', i.kernel],
            ['ZFS', i.zfsVersion || t('nicht installiert', 'not installed')],
          ]}
        />
        {i.devMode && (
          <Alert tone="warn" className="mt-4">
            {t('Entwicklungsmodus: Festplatten werden nur simuliert.', 'Development mode: disks are simulated.')}
          </Alert>
        )}
      </Card>
      <Card title={t('So erreichst du oraOS', 'How to reach oraOS')} icon="globe">
        <div className="space-y-3">
          {i.urls.map((u) => (
            <CopyText key={u} text={u} />
          ))}
          {i.tlsFingerprint && (
            <Details summary={t('Sicherheitswarnung im Browser?', 'Security warning in the browser?')}>
              <p className="mb-2 text-sm">
                {t(
                  'oraOS nutzt ein eigenes Zertifikat. Der Browser warnt deshalb beim ersten Besuch. Vergleiche diesen Fingerabdruck mit dem im Browser angezeigten – stimmt er, ist die Verbindung sicher.',
                  'oraOS uses its own certificate, so the browser warns on the first visit. Compare this fingerprint with the one shown by the browser – if it matches, the connection is secure.',
                )}
              </p>
              <p className="font-mono text-xs break-all">{i.tlsFingerprint}</p>
            </Details>
          )}
        </div>
      </Card>
      {i.services && i.services.length > 0 && (
        <Card title={t('Dienste', 'Services')} icon="settings">
          <ul className="grid gap-2 sm:grid-cols-2">
            {i.services.map((s) => (
              <li key={s.name} className="flex items-center justify-between gap-2 rounded-md bg-stone-50 px-3 py-2 ring-1 ring-stone-900/5 dark:bg-ink/60 dark:ring-ora-purple/15">
                <span>{s.title}</span>
                <Badge tone={s.active ? 'ok' : 'warn'}>{s.active ? t('Läuft', 'Running') : t('Gestoppt', 'Stopped')}</Badge>
              </li>
            ))}
          </ul>
        </Card>
      )}
      <PiCard />
      <SaverCard />
      <SettingsCard info={i} onSaved={() => void info.reload()} />
      <PowerCard />
    </div>
  )
}

function SettingsCard({ info, onSaved }: { info: S['SystemInfo']; onSaved: () => void }) {
  const { t } = usePrefs()
  const tz = useApi<{ timezones: string[] }>('/system/timezones')
  const [hostname, setHostname] = useState(info.hostname)
  const [timezone, setTimezone] = useState(info.timezone)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [ok, setOk] = useState(false)
  const valid = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(hostname)
  const changed = hostname !== info.hostname || timezone !== info.timezone
  const save = async () => {
    setBusy(true)
    setErr('')
    setOk(false)
    try {
      const body: S['SystemSettingsRequest'] = {}
      if (hostname !== info.hostname) body.hostname = hostname
      if (timezone !== info.timezone) body.timezone = timezone
      await api.put('/system/settings', body)
      setOk(true)
      onSaved()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card title={t('Einstellungen', 'Settings')} icon="edit">
      <div className="space-y-4">
        <TextField
          label={t('Gerätename', 'Device name')}
          hint={t(`Im Netzwerk erreichbar als ${hostname || '…'}.local – Kleinbuchstaben, Ziffern und -.`, `Reachable on the network as ${hostname || '…'}.local – lowercase letters, digits and -.`)}
          error={hostname && !valid ? t('Nur Kleinbuchstaben, Ziffern und - (nicht am Anfang oder Ende).', 'Only lowercase letters, digits and - (not at start or end).') : undefined}
          maxLength={63}
          value={hostname}
          onChange={(e) => setHostname(e.target.value.toLowerCase())}
        />
        <Field label={t('Zeitzone', 'Time zone')} htmlFor="sys-tz">
          <Select id="sys-tz" value={timezone} onChange={(e) => setTimezone(e.target.value)}>
            {(tz.data?.timezones ?? [info.timezone]).map((z) => (
              <option key={z}>{z}</option>
            ))}
          </Select>
        </Field>
        {hostname !== info.hostname && (
          <Alert tone="info">
            {t(
              'Nach dem Speichern ändert sich die Adresse. Freigaben musst du auf anderen Geräten eventuell neu verbinden.',
              'The address changes after saving. You may need to reconnect shares on other devices.',
            )}
          </Alert>
        )}
        {ok && <Alert tone="ok">{t('Gespeichert.', 'Saved.')}</Alert>}
        <ErrorText error={err} />
        <Button variant="primary" busy={busy} disabled={!changed || !valid} onClick={() => void save()}>
          {t('Speichern', 'Save')}
        </Button>
      </div>
    </Card>
  )
}

function PowerCard() {
  const { t } = usePrefs()
  return (
    <Card title={t('Ein/Aus', 'Power')} icon="power">
      <div className="flex flex-wrap gap-3">
        <Button icon="refresh" onClick={() => openPower('reboot')}>
          {t('Neu starten', 'Restart')}
        </Button>
        <Button variant="danger" icon="power" onClick={() => openPower('poweroff')}>
          {t('Ausschalten', 'Shut down')}
        </Button>
      </div>
    </Card>
  )
}

// ---------- Updates ----------

function Update() {
  const section = useQuery('section')
  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <UpdateStatus />
      <PackageUpdates focus={section === 'packages'} />
      <AutoUpdate />
    </div>
  )
}

function UpdateStatus() {
  const { t, lang } = usePrefs()
  const up = useApi<S['UpdateStatus']>('/system/update')
  const [err, setErr] = useState<{ message: string; status: S['UpdateStatus'] | undefined }>()
  const [busy, setBusy] = useState('')
  useEvents(['update', 'ws.open'], () => void up.reload())
  // Beim Neustart kann das letzte Ereignis ausbleiben. Auch ohne
  // WebSocket bis zum Ergebnis nachsehen, jeweils erst nach der Antwort.
  const working = !!up.data && updateBusy(up.data)
  const retryAt = Date.parse(up.data?.retryAt ?? '')
  const [now, setNow] = useState(Date.now)
  const waiting = retryAt > now
  useEffect(() => {
    if (!waiting) return
    const delay = Math.min(86_400_000, Math.max(0, retryAt - Date.now()))
    const timer = window.setTimeout(() => setNow(Date.now()), delay)
    return () => window.clearTimeout(timer)
  }, [retryAt, waiting, now])
  const { reload } = up
  useStatusPoll(working, reload)
  const stale = useUiStale()
  const done = up.data?.state === 'done'
  // Der Dienst prüft kurz nach dem Neustart. Höchstens zwei Minuten nachsehen;
  // ältere Versionen liefern kein Ergebnis.
  const [waited, setWaited] = useState(0)
  const awaiting = done && !!up.data && up.data.postCheck?.version !== up.data.current && waited < 12
  useEffect(() => {
    if (!awaiting) return
    const timer = window.setTimeout(() => void reload().finally(() => setWaited(waited + 1)), 10_000)
    return () => window.clearTimeout(timer)
  }, [awaiting, waited, reload])
  useEffect(() => {
    if (done) void checkUi(true)
  }, [done])
  const start = async (action: 'check' | 'install') => {
    setBusy(action)
    setErr(undefined)
    try {
      await api.post('/system/update', { action })
    } catch (e) {
      setErr({ message: errorText(e), status: up.data })
    } finally {
      // Der Dienst kann den Auftrag trotz verlorener Antwort ausführen.
      await up.reload()
      setBusy('')
    }
  }
  if (up.loading) return <Loading />
  if (!up.data || (up.error && !working)) return (
    <Alert tone="crit" title={t('Update-Status konnte nicht geladen werden.', 'Could not load update status.')}>
      <p>{up.error}</p>
      <Button size="sm" onClick={() => void up.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
    </Alert>
  )
  const u = up.data
  // Nach einer misslungenen Suche gilt der vorige Stand nur noch als zuletzt bekannt.
  const known = checkFailed(u)
  const failure = updateFailure(u)
  const changes = [...new Set((u.notes ?? '').split('\n').map((line) => line.trim().replace(/^[•-]\s+/, '')).filter(Boolean))]
  const stateText: Record<S['UpdateStatus']['state'], string> = {
    idle: '',
    checking: t('Suche nach Updates …', 'Checking for updates …'),
    downloading: t('Update wird heruntergeladen und geprüft …', 'Downloading and verifying update …'),
    installing: t('Update wird installiert – oraOS startet danach kurz neu …', 'Installing update – oraOS restarts briefly afterwards …'),
    failed: t('Das Update hat nicht geklappt.', 'The update failed.'),
    done: t('Update installiert.', 'Update installed.'),
  }
  return (
    <Card title={t('oraOS aktualisieren', 'Update oraOS')} icon="download">
      <div className="space-y-4">
        <KV
          items={[
            [t('Installiert', 'Installed'), u.current],
            [known ? t('Zuletzt bekannte Version', 'Last known version') : t('Neueste Version', 'Latest version'), u.latest || '–'],
            [known ? t('Letzte erfolgreiche Suche', 'Last successful check') : t('Zuletzt gesucht', 'Last checked'), u.checkedAt ? dateTime(u.checkedAt, lang) : t('noch nie', 'never')],
          ]}
        />
        {working && (
          <div className="flex items-center gap-3" role="status">
            <Spinner />
            <span>
              {u.message || stateText[u.state]}
              {up.error && <span className="block text-sm">{t('Verbindung unterbrochen. Der Status wird erneut abgefragt.', 'Connection interrupted. Retrying status check.')}</span>}
            </span>
          </div>
        )}
        {known && (
          <Alert tone="warn" title={t('Die Suche nach Updates hat nicht geklappt.', 'Could not check for updates.')}>
            <p data-reason={u.checkError ?? ''}>{checkReason(u, t)}</p>
            <p>{retryText(u, t, lang)}</p>
          </Alert>
        )}
        {missingPackage(u) && (
          <Alert tone="info" title={u.latest
            ? t(`Version ${u.latest} ist für dieses Gerät noch nicht bereit`, `Version ${u.latest} is not ready for this device yet`)
            : t('Die neue Version ist für dieses Gerät noch nicht bereit', 'The new version is not ready for this device yet')}>
            {t('Das passende Paket fehlt noch. Suche später noch einmal nach Updates.', 'The matching package is still missing. Check for updates again later.')}
          </Alert>
        )}
        {failure && (
          <Alert tone="crit" title={{
            download: t('Das Update konnte nicht vorbereitet werden.', 'The update could not be prepared.'),
            install: t('Die Installation wurde nicht abgeschlossen.', 'The installation was not completed.'),
            unknown: stateText.failed,
          }[failure]}>
            {/* Meldungen des Dienstes sind immer deutsch. */}
            {u.message ? <p lang="de">{u.message}</p> : failure !== 'download' && <p>{t('Details stehen im Protokoll.', 'See the log for details.')}</p>}
            {failure === 'download'
              ? <p>{t(`oraOS läuft unverändert mit Version ${u.current} weiter.`, `oraOS keeps running version ${u.current}.`)}</p>
              : <p>{t('Protokoll anzeigen:', 'Show the log:')} <code className="break-all">sudo journalctl -u oraos-update.service</code></p>}
            {canRepair(u) && (
              <details className="mt-2">
                <summary className="cursor-pointer py-2 font-semibold pointer-coarse:py-3">{t('Installation reparieren', 'Repair installation')}</summary>
                <p>{t('Paket und Prüfdaten sind noch vorhanden. Lies zuerst das Protokoll, sichere deine Daten und warte, bis alle Aufträge beendet sind. Führe diese Befehle einzeln an der lokalen Konsole aus. Die Weboberfläche wird dabei gestoppt.', 'The package and verification files are still there. Read the log first, back up your data and wait for all tasks to finish. Run these commands one at a time at the local console. The web interface will stop.')}</p>
                <code className="block py-2 break-all">sudo systemctl stop orad<br />sudo /usr/lib/oraos/oraos-update --repair<br />sudo systemctl start orad</code>
              </details>
            )}
          </Alert>
        )}
        {u.state === 'done' && <Alert tone="ok">{u.message || stateText.done}</Alert>}
        {!working && u.postCheck && <PostCheck check={u.postCheck} current={u.current} />}
        {awaiting && <p role="status" className="text-sm text-stone-600 dark:text-stone-400">{t('Prüfung nach dem Update läuft …', 'Checking after the update …')}</p>}
        {!working && u.available && (
          <Alert tone="info" title={known
            ? t(`Zuletzt bekannt: Version ${u.latest} ist verfügbar`, `Last known: version ${u.latest} is available`)
            : t(`Version ${u.latest} ist verfügbar`, `Version ${u.latest} is available`)}>
            {changes.length > 0 && (
              <ul className="list-disc space-y-1 pl-5 [overflow-wrap:anywhere]">
                {changes.map((change) => (
                  <li key={change}>{change}</li>
                ))}
              </ul>
            )}
          </Alert>
        )}
        {u.state === 'idle' && !u.available && u.checkedAt && !known && !missingPackage(u) && <Alert tone="ok">{t('oraOS ist auf dem neuesten Stand.', 'oraOS is up to date.')}</Alert>}
        {!busy && err?.status?.state === u.state && err.status.checkedAt === u.checkedAt && <ErrorText error={err.message} />}
        <div className="flex flex-wrap gap-3">
          <Button icon="refresh" busy={busy === 'check'} disabled={working || !!busy || waiting} onClick={() => void start('check')}>
            {known ? t('Erneut suchen', 'Check again') : t('Nach Updates suchen', 'Check for updates')}
          </Button>
          {u.available && (
            <Button variant="primary" icon="download" busy={busy === 'install'} disabled={working || !!busy} onClick={() => void start('install')}>
              {t('Jetzt installieren', 'Install now')}
            </Button>
          )}
          {stale && (
            <Button variant="primary" icon="refresh" onClick={reloadUi}>
              {t('Oberfläche neu laden', 'Reload interface')}
            </Button>
          )}
        </div>
        {u.available && !working && (
          <p className="text-sm text-stone-600 dark:text-stone-400">
            {t(
              'oraOS prüft vor dem Installieren Prüfsumme und Signatur des Pakets. Passt etwas nicht, bleibt die bisherige Version. Beim Installieren ist die Oberfläche kurz nicht erreichbar.',
              'oraOS verifies the checksum and signature of the package before installing. If something does not match, the current version stays. The interface is briefly unavailable during installation.',
            )}
          </p>
        )}
      </div>
    </Card>
  )
}

type Schedule = S['UpdateSchedule']
type AutoMode = Schedule['mode']

// Zeitpunkt in der Zeitzone des Geräts (nicht des Browsers) anzeigen.
function slotText(unix: number, tz: string, lang: 'de' | 'en'): string {
  try {
    return new Date(unix * 1000).toLocaleString(lang === 'en' ? 'en-GB' : 'de-DE', { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', timeZone: tz })
  } catch {
    return dateTime(new Date(unix * 1000).toISOString(), lang)
  }
}

function AutoUpdate() {
  const { t } = usePrefs()
  const sch = useApi<Schedule>('/system/update/schedule')
  useEvents(['updateSchedule', 'ws.open'], () => void sch.reload())
  return (
    <Card title={t('Automatische Updates', 'Automatic updates')} icon="shield">
      {sch.loading && <Loading />}
      {!sch.loading && (sch.error || !sch.data) && (
        <Alert tone="crit" title={t('Zeitplan konnte nicht geladen werden.', 'Could not load schedule.')}>
          <p>{sch.error}</p>
          <Button size="sm" onClick={() => void sch.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>
      )}
      {sch.data && (
        <AutoUpdateForm key={`${sch.data.mode}|${sch.data.day}|${sch.data.time}`} data={sch.data} disabled={!!sch.error} onSaved={sch.reload} />
      )}
      <p className="mt-4 text-sm text-stone-600 dark:text-stone-400">
        {t(
          'Ist die Suche eingeschaltet, prüft oraOS zum gewählten Termin auch Debian und ZFS. Diese Updates installiert es erst nach deiner Bestätigung. Nur Sicherheits-Updates für Debian kommen unabhängig davon jede Nacht. Bei der Suche werden keine Daten über dich übertragen.',
          'If checking is turned on, oraOS also checks Debian and ZFS at the chosen time. It only installs these updates after you confirm. Only Debian security updates are installed every night regardless. No data about you is transmitted when checking.',
        )}
      </p>
    </Card>
  )
}

function AutoUpdateForm({ data, disabled, onSaved }: { data: Schedule; disabled: boolean; onSaved: () => Promise<void> }) {
  const { t, lang } = usePrefs()
  const [mode, setMode] = useState<AutoMode>(data.mode)
  const [day, setDay] = useState(data.day)
  const [time, setTime] = useState(data.time)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const validTime = /^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(time)
  const changed = mode !== data.mode || day !== data.day || time !== data.time
  const days = [
    t('Täglich', 'Daily'),
    t('Montags', 'Mondays'),
    t('Dienstags', 'Tuesdays'),
    t('Mittwochs', 'Wednesdays'),
    t('Donnerstags', 'Thursdays'),
    t('Freitags', 'Fridays'),
    t('Samstags', 'Saturdays'),
    t('Sonntags', 'Sundays'),
  ]
  const save = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.put('/system/update/schedule', { mode, day, time: mode === 'off' && !validTime ? data.time : time })
      await onSaved()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const last = data.last
  const resultTone: Record<NonNullable<Schedule['last']>['result'], 'ok' | 'info' | 'warn' | 'crit'> = {
    current: 'ok',
    available: 'info',
    installing: 'info',
    installed: 'ok',
    failed: 'crit',
    skipped: 'warn',
    error: 'warn',
  }
  return (
    <div className="space-y-4">
      {data.disabled && (
        <Alert tone="warn">
          {data.disabled === 'dev'
            ? t(
                'Im Entwicklungsmodus sucht oraOS nicht automatisch nach Updates. Die Einstellung wird trotzdem gespeichert.',
                'In development mode oraOS does not check for updates automatically. The setting is saved anyway.',
              )
            : t(
                'Die Update-Suche ist in der Konfiguration abgeschaltet (ORAD_UPDATE_CHECK). Die Einstellung wird trotzdem gespeichert.',
                'Update checks are turned off in the configuration (ORAD_UPDATE_CHECK). The setting is saved anyway.',
              )}
        </Alert>
      )}
      <Field label={t('Neue oraOS-Versionen', 'New oraOS versions')} htmlFor="auto-mode">
        <Select id="auto-mode" disabled={busy} value={mode} onChange={(e) => setMode(e.target.value as AutoMode)}>
          <option value="off">{t('Nicht automatisch suchen', 'Do not check automatically')}</option>
          <option value="notify">{t('Suchen und nur melden', 'Check and notify only')}</option>
          <option value="install">{t('Automatisch installieren', 'Install automatically')}</option>
        </Select>
      </Field>
      {mode !== 'off' && (
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('Wann', 'When')} htmlFor="auto-day">
            <Select id="auto-day" disabled={busy} value={day} onChange={(e) => setDay(Number(e.target.value))}>
              {days.map((d, i) => (
                <option key={i} value={i}>
                  {d}
                </option>
              ))}
            </Select>
          </Field>
          <TextField
            label={t(`Uhrzeit (${data.timezone})`, `Time (${data.timezone})`)}
            type="time"
            step={60}
            disabled={busy}
            required
            value={time}
            error={time && !validTime ? t('Bitte als HH:MM angeben.', 'Please use HH:MM.') : undefined}
            onChange={(e) => setTime(e.target.value.slice(0, 5))}
          />
        </div>
      )}
      {mode === 'install' && (
        <p className="text-sm text-stone-600 dark:text-stone-400">
          {t(
            'Ist dein Gerät aus oder beschäftigt, holt oraOS das Update bis zu 6 Stunden nach dem Termin nach. Danach bekommst du nur eine Meldung. Während der Installation ist die Oberfläche kurz nicht erreichbar.',
            'If your device is off or busy, oraOS can install the update up to 6 hours after the scheduled time. After that, you only get a notification. The interface is briefly unavailable during installation.',
          )}
        </p>
      )}
      <KV
        items={[
          [t('Nächster Lauf', 'Next run'), !changed && data.nextRun ? slotText(data.nextRun, data.timezone, lang) : '–'],
          [t('Letzter Lauf', 'Last run'), last ? slotText(last.lastRun, data.timezone, lang) : t('noch nie', 'never')],
        ]}
      />
      {last && <Alert tone={resultTone[last.result]}>{last.message}</Alert>}
      <ErrorText error={err} />
      <Button variant="primary" busy={busy} disabled={disabled || !changed || (mode !== 'off' && !validTime)} onClick={() => void save()}>
        {t('Speichern', 'Save')}
      </Button>
    </div>
  )
}

// ---------- Protokoll ----------

function eventTone(e: string): 'ok' | 'warn' | 'crit' | 'info' | 'neutral' {
  if (e === 'done') return 'ok'
  if (e === 'failed' || e === 'rejected' || e === 'interrupted') return 'crit'
  if (e === 'cancelled') return 'warn'
  if (e === 'started' || e === 'planned') return 'info'
  return 'neutral'
}

function Audit() {
  const { t, lang } = usePrefs()
  const [pages, setPages] = useState<S['AuditEntry'][][]>([])
  const first = useApi<{ entries: S['AuditEntry'][]; nextBeforeId?: number }>('/audit?limit=100')
  const [next, setNext] = useState<number | undefined | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [verify, setVerify] = useState<{ ok: boolean; entries: number; message?: string } | null>(null)
  const [vbusy, setVbusy] = useState(false)

  const cursor = next === null ? first.data?.nextBeforeId : next
  const more = async () => {
    if (!cursor) return
    setBusy(true)
    setErr('')
    try {
      const r = await api.get<{ entries: S['AuditEntry'][]; nextBeforeId?: number }>(`/audit?limit=100&beforeId=${cursor}`)
      setPages([...pages, r.entries])
      setNext(r.nextBeforeId)
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const check = async () => {
    setVbusy(true)
    try {
      setVerify(await api.get('/audit/verify'))
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setVbusy(false)
    }
  }

  if (first.loading) return <Loading />
  if (first.error && !first.data) return <Alert tone="crit">{first.error}</Alert>
  const entries = [...(first.data?.entries ?? []), ...pages.flat()]
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <p className="flex-1 text-sm text-stone-600 dark:text-stone-400">
          {t(
            'Hier steht jede wichtige Änderung: wer, wann, was. Die Einträge sind miteinander verkettet, nachträgliche Änderungen fallen auf.',
            'Every important change is listed here: who, when, what. Entries are chained, so later tampering is detected.',
          )}
        </p>
        <Button icon="shield" busy={vbusy} onClick={() => void check()}>
          {t('Echtheit prüfen', 'Verify integrity')}
        </Button>
      </div>
      {verify && (
        <Alert tone={verify.ok ? 'ok' : 'crit'}>
          {verify.ok
            ? t(`Alle ${verify.entries} Einträge sind unverändert.`, `All ${verify.entries} entries are unchanged.`)
            : verify.message || t(`Nach Eintrag ${verify.entries} wurde das Protokoll verändert.`, `The log was altered after entry ${verify.entries}.`)}
        </Alert>
      )}
      <ErrorText error={err} />
      <Card>
        {entries.length === 0 ? (
          <p className="text-stone-500">{t('Noch keine Einträge.', 'No entries yet.')}</p>
        ) : (
          <ul className="divide-y divide-stone-200 dark:divide-stone-800">
            {entries.map((e) => (
              <li key={e.id} className="flex flex-col gap-1 py-3 text-sm sm:flex-row sm:items-start sm:gap-4">
                <span className="w-40 shrink-0 text-stone-500">{dateTime(e.at, lang)}</span>
                <span className="w-28 shrink-0">
                  <Badge tone={eventTone(e.event)}>{e.event}</Badge>
                </span>
                <span className="min-w-0 flex-1">
                  <span className="font-mono font-medium">{e.action}</span>
                  <span className="text-stone-500">
                    {' · '}
                    {e.userName || t('System', 'System')}
                    {e.ip ? ` · ${e.ip}` : ''}
                  </span>
                  {e.detail && Object.keys(e.detail).length > 0 && <span className="mt-1 block font-mono text-xs break-all text-stone-500">{JSON.stringify(e.detail)}</span>}
                </span>
              </li>
            ))}
          </ul>
        )}
      </Card>
      {cursor ? (
        <div className="flex justify-center">
          <Button busy={busy} onClick={() => void more()}>
            {t('Ältere Einträge laden', 'Load older entries')}
          </Button>
        </div>
      ) : null}
    </div>
  )
}

// ---------- Über ----------

function About() {
  const { t } = usePrefs()
  const v = useApi<S['Version']>('/version')
  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <Card title="oraOS" icon="info">
        <div className="space-y-3 text-sm">
          <p>
            {t(
              'Ein einfaches Betriebssystem für den Heimserver: Speicher, Freigaben, Benutzer und Apps – ohne Fachwissen.',
              'A simple operating system for your home server: storage, shares, users and apps – no expertise required.',
            )}
          </p>
          {v.data && (
            <p className="text-stone-500">
              {t('Version', 'Version')} {v.data.version}
            </p>
          )}
          <p>
            <a className="font-medium text-brand-700 underline dark:text-brand-400" href="https://github.com/MarcelRuh/oraOS" target="_blank" rel="noreferrer noopener">
              github.com/MarcelRuh/oraOS
            </a>
          </p>
        </div>
      </Card>
      <Card title={t('Lizenz & Datenschutz', 'License & privacy')} icon="shield">
        <div className="space-y-3 text-sm text-stone-600 dark:text-stone-400">
          <p>
            {t(
              'oraOS ist freie Software unter der GNU General Public License Version 3 (GPL-3.0-only). Du darfst es nutzen, untersuchen, verändern und weitergeben. Es gibt keine Garantie.',
              'oraOS is free software under the GNU General Public License version 3 (GPL-3.0-only). You may use, study, modify and share it. There is no warranty.',
            )}
          </p>
          <p>
            {t(
              'oraOS sendet keine Nutzungsdaten. Verbindungen ins Internet gibt es nur für Updates, App-Downloads und die von dir eingerichteten Benachrichtigungen.',
              'oraOS sends no usage data. Internet connections are only made for updates, app downloads and the notifications you set up.',
            )}
          </p>
        </div>
      </Card>
    </div>
  )
}
