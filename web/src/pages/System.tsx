// System: Gerät, Updates, Sicherung, Protokoll, Über oraOS.
import { useEffect, useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { checkUi, reloadUi, useUiStale } from '../lib/uiVersion'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { bytes, dateTime, duration } from '../lib/format'
import { Alert, Badge, Button, Card, CopyText, Details, ErrorText, Field, Input, KV, Loading, Modal, PageHeader, Select, Spinner, Tabs, TextField } from '../components/ui'

type Tab = 'device' | 'update' | 'backup' | 'audit' | 'about'

export function SystemPage() {
  const { t } = usePrefs()
  const [tab, setTab] = useState<Tab>('device')
  return (
    <>
      <PageHeader title={t('System', 'System')} subtitle={t('Gerät, Updates, Sicherung der Einstellungen und Protokoll.', 'Device, updates, settings backup and log.')} />
      <Tabs<Tab>
        value={tab}
        onChange={setTab}
        tabs={[
          { id: 'device', label: t('Gerät', 'Device') },
          { id: 'update', label: t('Updates', 'Updates') },
          { id: 'backup', label: t('Sicherung', 'Backup') },
          { id: 'audit', label: t('Protokoll', 'Log') },
          { id: 'about', label: t('Über', 'About') },
        ]}
      />
      {tab === 'device' && <Device />}
      {tab === 'update' && <Update />}
      {tab === 'backup' && <Backup />}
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
  if (info.error || !info.data) return <Alert tone="crit">{info.error}</Alert>
  const i = info.data
  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <Card title={t('Dieses Gerät', 'This device')} icon="cpu">
        <KV
          items={[
            [t('Name', 'Name'), i.hostname],
            [t('oraOS-Version', 'oraOS version'), i.version],
            [t('Betriebssystem', 'Operating system'), i.os ?? '–'],
            [t('Prozessor', 'Processor'), `${i.cpuModel} (${i.cpuCores} ${t('Kerne', 'cores')})`],
            [t('Arbeitsspeicher', 'Memory'), bytes(i.memTotalBytes, lang)],
            [t('Läuft seit', 'Up for'), duration(i.uptimeSeconds, lang)],
            [t('Zeitzone', 'Time zone'), i.timezone],
            ['Kernel', i.kernel],
            ['ZFS', i.zfsVersion || t('nicht installiert', 'not installed')],
          ]}
        />
        {i.devMode && <Alert tone="warn" className="mt-4">{t('Entwicklungsmodus: Festplatten werden nur simuliert.', 'Development mode: disks are simulated.')}</Alert>}
      </Card>
      <Card title={t('So erreichst du oraOS', 'How to reach oraOS')} icon="globe">
        <div className="space-y-3">
          {i.urls.map((u) => (
            <CopyText key={u} text={u} />
          ))}
          {i.tlsFingerprint && (
            <Details summary={t('Sicherheitswarnung im Browser?', 'Security warning in the browser?')}>
              <p className="mb-2 text-sm">
                {t('oraOS nutzt ein eigenes Zertifikat. Der Browser warnt deshalb beim ersten Besuch. Vergleiche diesen Fingerabdruck mit dem im Browser angezeigten – stimmt er, ist die Verbindung sicher.', 'oraOS uses its own certificate, so the browser warns on the first visit. Compare this fingerprint with the one shown by the browser – if it matches, the connection is secure.')}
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
        {hostname !== info.hostname && <Alert tone="info">{t('Nach dem Speichern ändert sich die Adresse. Freigaben musst du auf anderen Geräten eventuell neu verbinden.', 'The address changes after saving. You may need to reconnect shares on other devices.')}</Alert>}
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
  const [ask, setAsk] = useState<'reboot' | 'poweroff' | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [done, setDone] = useState<'reboot' | 'poweroff' | null>(null)
  const run = async () => {
    if (!ask) return
    setBusy(true)
    setErr('')
    try {
      await api.post('/system/power', { action: ask })
      setDone(ask)
      setAsk(null)
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card title={t('Ein/Aus', 'Power')} icon="power">
      {done ? (
        <Alert tone="info" title={done === 'reboot' ? t('oraOS startet neu …', 'oraOS is restarting …') : t('oraOS wird ausgeschaltet …', 'oraOS is shutting down …')}>
          {done === 'reboot' ? t('Lade die Seite in ein bis zwei Minuten neu.', 'Reload the page in a minute or two.') : t('Du kannst das Gerät vom Strom trennen, sobald es aus ist.', 'You can unplug the device once it is off.')}
        </Alert>
      ) : (
        <div className="flex flex-wrap gap-3">
          <Button icon="refresh" onClick={() => setAsk('reboot')}>
            {t('Neu starten', 'Restart')}
          </Button>
          <Button variant="danger" icon="power" onClick={() => setAsk('poweroff')}>
            {t('Ausschalten', 'Shut down')}
          </Button>
        </div>
      )}
      <Modal
        open={!!ask}
        onClose={() => setAsk(null)}
        title={ask === 'reboot' ? t('Jetzt neu starten?', 'Restart now?') : t('Jetzt ausschalten?', 'Shut down now?')}
        footer={
          <>
            <Button onClick={() => setAsk(null)}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant={ask === 'poweroff' ? 'danger' : 'primary'} busy={busy} onClick={() => void run()}>
              {ask === 'reboot' ? t('Neu starten', 'Restart') : t('Ausschalten', 'Shut down')}
            </Button>
          </>
        }
      >
        <p>{t('Freigaben und Apps sind währenddessen nicht erreichbar. Laufende Kopiervorgänge werden abgebrochen.', 'Shares and apps are unavailable meanwhile. Running copy jobs will be interrupted.')}</p>
        {ask === 'poweroff' && <p className="text-sm text-stone-500">{t('Zum Wiedereinschalten musst du den Knopf am Gerät drücken.', 'To turn it back on you need to press the button on the device.')}</p>}
        <ErrorText error={err} />
      </Modal>
    </Card>
  )
}

// ---------- Updates ----------

function Update() {
  const { t, lang } = usePrefs()
  const up = useApi<S['UpdateStatus']>('/system/update')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')
  useEvents(['update'], () => void up.reload())
  const stale = useUiStale()
  const done = up.data?.state === 'done'
  useEffect(() => {
    if (done) void checkUi(true)
  }, [done])
  const start = async (action: 'check' | 'install') => {
    setBusy(action)
    setErr('')
    try {
      await api.post('/system/update', { action })
      await up.reload()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy('')
    }
  }
  if (up.loading) return <Loading />
  if (up.error || !up.data) return <Alert tone="crit">{up.error}</Alert>
  const u = up.data
  const working = u.state === 'checking' || u.state === 'downloading' || u.state === 'installing'
  const stateText: Record<S['UpdateStatus']['state'], string> = {
    idle: '',
    checking: t('Suche nach Updates …', 'Checking for updates …'),
    downloading: t('Update wird heruntergeladen und geprüft …', 'Downloading and verifying update …'),
    installing: t('Update wird installiert – oraOS startet danach kurz neu …', 'Installing update – oraOS restarts briefly afterwards …'),
    failed: t('Das Update hat nicht geklappt.', 'The update failed.'),
    done: t('Update installiert.', 'Update installed.'),
  }
  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <Card title={t('oraOS aktualisieren', 'Update oraOS')} icon="download">
        <div className="space-y-4">
          <KV
            items={[
              [t('Installiert', 'Installed'), u.current],
              [t('Neueste Version', 'Latest version'), u.latest || '–'],
              [t('Zuletzt gesucht', 'Last checked'), u.checkedAt ? dateTime(u.checkedAt, lang) : t('noch nie', 'never')],
            ]}
          />
          {working && (
            <div className="flex items-center gap-3" role="status">
              <Spinner /> <span>{u.message || stateText[u.state]}</span>
            </div>
          )}
          {u.state === 'failed' && <Alert tone="crit" title={stateText.failed}>{u.message || t('Details stehen im Protokoll. Die bisherige Version läuft weiter.', 'Details are in the log. The previous version keeps running.')}</Alert>}
          {u.state === 'done' && <Alert tone="ok">{u.message || stateText.done}</Alert>}
          {!working && u.available && (
            <Alert tone="info" title={t(`Version ${u.latest} ist verfügbar`, `Version ${u.latest} is available`)}>
              {u.notes && <p className="whitespace-pre-line">{u.notes}</p>}
              <p className="mt-2 text-sm">{t('Deine Daten bleiben unverändert. Die Oberfläche ist während der Installation kurz nicht erreichbar.', 'Your data stays untouched. The interface is briefly unavailable during installation.')}</p>
            </Alert>
          )}
          {!working && !u.available && u.checkedAt && u.state !== 'failed' && <Alert tone="ok">{t('oraOS ist auf dem neuesten Stand.', 'oraOS is up to date.')}</Alert>}
          <ErrorText error={err} />
          <div className="flex flex-wrap gap-3">
            <Button icon="refresh" busy={busy === 'check'} disabled={working} onClick={() => void start('check')}>
              {t('Nach Updates suchen', 'Check for updates')}
            </Button>
            {u.available && (
              <Button variant="primary" icon="download" busy={busy === 'install'} disabled={working} onClick={() => void start('install')}>
                {t('Jetzt installieren', 'Install now')}
              </Button>
            )}
            {stale && (
              <Button variant="primary" icon="refresh" onClick={reloadUi}>
                {t('Oberfläche neu laden', 'Reload interface')}
              </Button>
            )}
          </div>
        </div>
      </Card>
      <Card title={t('Automatische Sicherheits-Updates', 'Automatic security updates')} icon="shield">
        <p className="text-sm text-stone-600 dark:text-stone-400">
          {t('Sicherheits-Updates für das Grundsystem (Debian) installiert oraOS automatisch jede Nacht. oraOS selbst prüft einmal täglich, ob es eine neue Version gibt – installiert wird sie erst, wenn du es hier bestätigst. Dabei werden keine Daten über dich übertragen.', 'oraOS installs security updates for the base system (Debian) automatically every night. oraOS itself checks once a day for a new version – it is only installed after you confirm here. No data about you is transmitted.')}
        </p>
      </Card>
    </div>
  )
}

// ---------- Sicherung ----------

function Backup() {
  const { t, lang } = usePrefs()
  const [pass, setPass] = useState('')
  const [pass2, setPass2] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [ok, setOk] = useState(false)

  const [file, setFile] = useState<File | null>(null)
  const [rpass, setRpass] = useState('')
  const [rbusy, setRbusy] = useState(false)
  const [rerr, setRerr] = useState('')
  const [restored, setRestored] = useState<{ createdAt: string; hostname: string; version: string; apps: string[] } | null>(null)

  const download = async () => {
    setBusy(true)
    setErr('')
    setOk(false)
    try {
      const r = await api.raw('POST', '/system/backup', { passphrase: pass })
      const blob = await r.blob()
      const m = /filename="?([^";]+)"?/.exec(r.headers.get('Content-Disposition') ?? '')
      const name = m?.[1] ?? `oraos-backup-${new Date().toISOString().slice(0, 10)}.oraosbak`
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = name
      document.body.appendChild(a)
      a.click()
      a.remove()
      setTimeout(() => URL.revokeObjectURL(url), 10000)
      setOk(true)
      setPass('')
      setPass2('')
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  const restore = async () => {
    if (!file) return
    setRbusy(true)
    setRerr('')
    try {
      const fd = new FormData()
      fd.append('file', file)
      fd.append('passphrase', rpass)
      const r = await api.raw('POST', '/system/restore', fd)
      setRestored((await r.json()) as { createdAt: string; hostname: string; version: string; apps: string[] })
      setRpass('')
    } catch (e) {
      setRerr(errorText(e))
    } finally {
      setRbusy(false)
    }
  }

  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <Card title={t('Einstellungen sichern', 'Back up settings')} icon="download">
        <div className="space-y-4">
          <p className="text-sm text-stone-600 dark:text-stone-400">
            {t('Lädt eine verschlüsselte Datei mit allen Einstellungen herunter: Benutzer, Freigaben, Apps, Benachrichtigungen. Deine Dateien selbst sind nicht enthalten – die bleiben auf den Festplatten.', 'Downloads an encrypted file with all settings: users, shares, apps, notifications. Your files themselves are not included – they stay on the disks.')}
          </p>
          <TextField label={t('Passwort für die Sicherung', 'Backup password')} type="password" autoComplete="new-password" hint={t('Mindestens 8 Zeichen. Ohne dieses Passwort lässt sich die Sicherung nicht öffnen – gut aufheben!', 'At least 8 characters. The backup cannot be opened without it – keep it safe!')} value={pass} onChange={(e) => setPass(e.target.value)} />
          <TextField label={t('Passwort wiederholen', 'Repeat password')} type="password" autoComplete="new-password" value={pass2} error={pass2 && pass2 !== pass ? t('Die Passwörter stimmen nicht überein.', 'Passwords do not match.') : undefined} onChange={(e) => setPass2(e.target.value)} />
          {ok && <Alert tone="ok">{t('Sicherung heruntergeladen. Lege sie an einem sicheren Ort ab, z. B. auf einem USB-Stick.', 'Backup downloaded. Store it somewhere safe, e.g. on a USB stick.')}</Alert>}
          <ErrorText error={err} />
          <Button variant="primary" icon="download" busy={busy} disabled={pass.length < 8 || pass !== pass2} onClick={() => void download()}>
            {t('Sicherung herunterladen', 'Download backup')}
          </Button>
        </div>
      </Card>
      <Card title={t('Sicherung wiederherstellen', 'Restore backup')} icon="upload">
        {restored ? (
          <Alert tone="ok" title={t('Sicherung geprüft', 'Backup verified')}>
            <p>
              {t(`Gerät „${restored.hostname}“, Version ${restored.version}, erstellt ${dateTime(restored.createdAt, lang)}.`, `Device “${restored.hostname}”, version ${restored.version}, created ${dateTime(restored.createdAt, lang)}.`)}
            </p>
            {restored.apps.length > 0 && <p>{t('Apps:', 'Apps:')} {restored.apps.join(', ')}</p>}
            <p className="mt-2">{t('oraOS startet jetzt neu und übernimmt die Einstellungen. Melde dich danach mit den Zugangsdaten aus der Sicherung an.', 'oraOS now restarts and applies the settings. Afterwards sign in with the credentials from the backup.')}</p>
          </Alert>
        ) : (
          <div className="space-y-4">
            <p className="text-sm text-stone-600 dark:text-stone-400">{t('Ersetzt alle aktuellen Einstellungen durch die aus der Sicherung. Dateien auf den Festplatten bleiben unverändert.', 'Replaces all current settings with those from the backup. Files on the disks stay unchanged.')}</p>
            <Field label={t('Sicherungsdatei (.oraosbak)', 'Backup file (.oraosbak)')} htmlFor="restore-file">
              <Input id="restore-file" type="file" accept=".oraosbak,application/octet-stream" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
            </Field>
            <TextField label={t('Passwort der Sicherung', 'Backup password')} type="password" autoComplete="off" value={rpass} onChange={(e) => setRpass(e.target.value)} />
            <ErrorText error={rerr} />
            <Button variant="danger" icon="upload" busy={rbusy} disabled={!file || rpass === ''} onClick={() => void restore()}>
              {t('Wiederherstellen', 'Restore')}
            </Button>
          </div>
        )}
      </Card>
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
  if (first.error) return <Alert tone="crit">{first.error}</Alert>
  const entries = [...(first.data?.entries ?? []), ...pages.flat()]
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <p className="flex-1 text-sm text-stone-600 dark:text-stone-400">
          {t('Hier steht jede wichtige Änderung: wer, wann, was. Die Einträge sind miteinander verkettet, nachträgliche Änderungen fallen auf.', 'Every important change is listed here: who, when, what. Entries are chained, so later tampering is detected.')}
        </p>
        <Button icon="shield" busy={vbusy} onClick={() => void check()}>
          {t('Echtheit prüfen', 'Verify integrity')}
        </Button>
      </div>
      {verify && (
        <Alert tone={verify.ok ? 'ok' : 'crit'}>
          {verify.ok ? t(`Alle ${verify.entries} Einträge sind unverändert.`, `All ${verify.entries} entries are unchanged.`) : verify.message || t(`Nach Eintrag ${verify.entries} wurde das Protokoll verändert.`, `The log was altered after entry ${verify.entries}.`)}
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
          <p>{t('Ein einfaches Betriebssystem für den Heimserver: Speicher, Freigaben, Benutzer und Apps – ohne Fachwissen.', 'A simple operating system for your home server: storage, shares, users and apps – no expertise required.')}</p>
          {v.data && <p className="text-stone-500">{t('Version', 'Version')} {v.data.version}</p>}
          <p>
            <a className="font-medium text-brand-700 underline dark:text-brand-400" href="https://github.com/MarcelRuh/oraOS" target="_blank" rel="noreferrer noopener">
              github.com/MarcelRuh/oraOS
            </a>
          </p>
        </div>
      </Card>
      <Card title={t('Lizenz & Datenschutz', 'License & privacy')} icon="shield">
        <div className="space-y-3 text-sm text-stone-600 dark:text-stone-400">
          <p>{t('oraOS ist freie Software unter der GNU General Public License Version 3 (GPL-3.0-only). Du darfst es nutzen, untersuchen, verändern und weitergeben. Es gibt keine Garantie.', 'oraOS is free software under the GNU General Public License version 3 (GPL-3.0-only). You may use, study, modify and share it. There is no warranty.')}</p>
          <p>{t('oraOS sendet keine Nutzungsdaten. Verbindungen ins Internet gibt es nur für Updates, App-Downloads und die von dir eingerichteten Benachrichtigungen.', 'oraOS sends no usage data. Internet connections are only made for updates, app downloads and the notifications you set up.')}</p>
        </div>
      </Card>
    </div>
  )
}
