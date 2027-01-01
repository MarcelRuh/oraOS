// Eigene App installieren: wahlweise über ein Formular (Image, Ports, Ordner,
// Variablen …) oder direkt als Docker-Compose-Datei. Das Formular kann eine
// Compose-Datei oder einen „docker run“-Befehl übernehmen; beim Wechsel
// zwischen beiden Ansichten wird umgewandelt.
import { useState } from 'react'
import { api, errorText, type S } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { Alert, Button, Details, ErrorText, Field, Input, Modal, Select, Tabs, TextArea, TextField } from '../../components/ui'
import { JobProgress } from '../../components/JobProgress'
import { preflightBlocks } from '../../lib/preflight'
import { installLabel, PermissionOptions, PreflightNote, usePreflight } from './Preflight'
import { type T, EditSection, extrasKey, extrasErrors, RowsHint, MAX_EXTRA_PORTS, MAX_EXTRA_FOLDERS, MAX_VARS, newRowId, AddRow, ExtraPortRow, ExtraMount, MountHead, VarRow } from './form'
import {
  type CustomSpec,
  type Imported,
  type Restart,
  RESTARTS,
  blankSpec,
  composeName,
  dirSlug,
  imageName,
  toCompose,
  specErrors,
  looksLikeRun,
  looksLikeCompose,
  parseRun,
  parseCompose,
} from './compose'

type Mode = 'form' | 'yaml'

const NAME_RE = /^[a-z][a-z0-9-]{1,30}$/

const restartLabel = (r: Restart, t: T) =>
  ({
    'unless-stopped': t('Immer, außer von Hand gestoppt (empfohlen)', 'Always, unless stopped by hand (recommended)'),
    always: t('Immer', 'Always'),
    'on-failure': t('Nur nach einem Fehler', 'Only after a failure'),
    no: t('Nie', 'Never'),
  })[r]

// Vergleichswert für „hat sich am Formular etwas geändert?“ (ohne Zeilen-IDs).
const specKey = (s: CustomSpec) => JSON.stringify([extrasKey(s), s.image.trim(), s.restart, s.host, s.command.trim(), s.hostname.trim(), s.devices.trim(), s.capAdd.trim()])

export function CustomModal({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [mode, setMode] = useState<Mode>('form')
  const [spec, setSpec] = useState<CustomSpec>(blankSpec)
  const [name, setName] = useState('')
  const [nameTouched, setNameTouched] = useState(false)
  const [imageTouched, setImageTouched] = useState(false)
  const [compose, setCompose] = useState('')
  const [env, setEnv] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [jobId, setJobId] = useState('')
  const [done, setDone] = useState<boolean | null>(null)
  // Hinweise des letzten Imports (lossy = das Formular bildet nicht alles ab).
  const [notes, setNotes] = useState<string[]>([])
  const [lossy, setLossy] = useState(false)
  const [importText, setImportText] = useState('')
  const [importErr, setImportErr] = useState('')
  // Zuletzt übernommene Compose-Datei: Bleibt das Formular unverändert, wird
  // genau diese Datei installiert bzw. beim Wechsel wieder angezeigt.
  const [orig, setOrig] = useState<{ yaml: string; key: string } | null>(null)

  const edit = (f: (s: CustomSpec) => CustomSpec) => setSpec((s) => f(s))
  const unchanged = orig !== null && orig.key === specKey(spec)

  // Prüfung: bei Host-Netzwerk zählen die (ausgeblendeten) Ports nicht.
  const checked = spec.host ? { ...spec, ports: [] } : spec
  const xErr = extrasErrors(checked, [], t, { folderOptional: true })
  const sErr = specErrors(checked, env, t)
  const rowErr: Record<string, Record<string, string>> = { ...xErr }
  for (const [id, fields] of Object.entries(sErr.rows)) rowErr[id] = { ...fields, ...(xErr[id] ?? {}) }
  const advErr = sErr.command ?? sErr.hostname ?? sErr.devices ?? sErr.capAdd
  const formOk = !sErr.image && !advErr && Object.keys(rowErr).length === 0
  const nameOk = NAME_RE.test(name)
  const ok = nameOk && (mode === 'form' ? formOk : compose.trim() !== '')

  const setImage = (image: string) => {
    edit((s) => ({ ...s, image }))
    if (!nameTouched) setName(imageName(image))
  }

  // Übernimmt ein Import-Ergebnis ins Formular.
  const apply = (r: Imported, yaml: string | null) => {
    setSpec(r.spec)
    setNotes(r.notes)
    setLossy(r.lossy)
    setImageTouched(true)
    if (r.name && (!nameTouched || name === '')) {
      setName(r.name)
      setNameTouched(false)
    }
    setOrig(yaml === null ? null : { yaml, key: specKey(r.spec) })
  }

  const importFrom = () => {
    const text = importText.trim()
    setImportErr('')
    try {
      if (looksLikeRun(text)) apply(parseRun(text, t), null)
      else if (looksLikeCompose(text)) apply(parseCompose(text, t), importText)
      else {
        setImportErr(t('Das ist weder eine Compose-Datei (mit „services:“) noch ein „docker run“-Befehl.', 'This is neither a compose file (with “services:”) nor a “docker run” command.'))
        return
      }
      setImportText('')
    } catch (e) {
      setImportErr(e instanceof Error ? e.message : String(e))
    }
  }

  const switchMode = (m: Mode) => {
    if (m === mode) return
    setErr('')
    if (m === 'yaml') {
      setCompose(unchanged && orig ? orig.yaml : spec.image.trim() || specKey(spec) !== specKey(blankSpec()) ? toCompose(spec, name) : compose)
      setMode('yaml')
      return
    }
    if (compose.trim() === '') {
      setMode('form')
      return
    }
    try {
      const r = parseCompose(compose, t)
      apply(r, compose)
      if (name === '') setName(r.name || composeName(compose))
      setMode('form')
    } catch (e) {
      setErr(t(`Die Datei passt nicht ins Formular: ${e instanceof Error ? e.message : String(e)}`, `The file does not fit the form: ${e instanceof Error ? e.message : String(e)}`))
    }
  }

  // Datei vom Rechner laden (Compose bis 64 KB, .env bis 32 KB).
  const load = async (f: File | undefined, max: number, set: (v: string) => void) => {
    if (!f) return
    if (f.size > max) {
      setErr(t(`Die Datei ${f.name} ist zu groß.`, `The file ${f.name} is too large.`))
      return
    }
    setErr('')
    const text = await f.text()
    set(text)
    return text
  }

  const buildBody = (): S['CustomAppInstall'] => ({ name, compose: mode === 'form' ? (unchanged && orig ? orig.yaml : toCompose(spec, name)) : compose, env })
  const { check, recheck, permissions } = usePreflight('/apps/custom/preflight', ok && !jobId ? JSON.stringify(buildBody()) : null, mode)

  const run = async () => {
    setBusy(true)
    setErr('')
    try {
      const r = await api.post<S['JobStarted']>('/apps/custom', { ...buildBody(), ...permissions.body })
      setJobId(r.jobId)
    } catch (e) {
      setErr(errorText(e))
      // Die Berechtigungen galten für die letzte Prüfung – nach einer Absage neu prüfen und neu wählen.
      if (permissions.body.setPermissions) recheck()
    } finally {
      setBusy(false)
    }
  }

  const nameField = (
    <TextField
      label={t('Name der App', 'App name')}
      hint={t('Kleinbuchstaben, Ziffern und -, 2–31 Zeichen.', 'Lowercase letters, digits and -, 2–31 characters.')}
      autoComplete="off"
      spellCheck={false}
      value={name}
      maxLength={31}
      error={name !== '' && !nameOk ? t('Beginnt mit einem Buchstaben, dann Kleinbuchstaben, Ziffern und -.', 'Starts with a letter, then lowercase letters, digits and -.') : undefined}
      onChange={(e) => {
        setName(e.target.value.toLowerCase())
        setNameTouched(true)
      }}
    />
  )

  return (
    <Modal
      open
      wide
      onClose={onClose}
      closeDisabled={busy}
      title={t('Eigene App installieren', 'Install custom app')}
      footer={
        jobId ? (
          <Button
            variant={done ? 'primary' : 'secondary'}
            onClick={() => {
              if (done) onDone()
              onClose()
            }}
          >
            {t('Schließen', 'Close')}
          </Button>
        ) : (
          <>
            <PreflightNote check={check} recheck={recheck} />
            <RowsHint show={mode === 'form' && Object.keys(rowErr).length > 0} t={t} />
            <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant="primary" icon="download" busy={busy} disabled={!ok || preflightBlocks(check)} onClick={() => void run()}>
              {installLabel(check, t)}
            </Button>
          </>
        )
      }
    >
      {jobId ? (
        <JobProgress jobId={jobId} onDone={(v) => setDone(v)} />
      ) : (
        <>
          <Tabs
            tabs={[
              { id: 'form', label: t('Formular', 'Form') },
              { id: 'yaml', label: 'Docker Compose' },
            ]}
            value={mode}
            onChange={switchMode}
          />
          {mode === 'form' ? (
            <>
              <Details summary={t('Aus Docker Compose oder „docker run“ übernehmen', 'Take over from Docker Compose or “docker run”')}>
                <div className="space-y-3 pt-2">
                  <TextArea
                    id="custom-import"
                    rows={6}
                    spellCheck={false}
                    className="font-mono text-xs"
                    placeholder={'docker run -d --name jellyfin \\\n  -p 8096:8096 \\\n  -v /pfad/config:/config \\\n  lscr.io/linuxserver/jellyfin:latest'}
                    aria-label={t('Compose-Datei oder „docker run“-Befehl', 'Compose file or “docker run” command')}
                    value={importText}
                    onChange={(e) => setImportText(e.target.value)}
                  />
                  <p className="text-xs text-stone-500 dark:text-stone-400">
                    {t('Füllt das Formular aus. Bei mehreren Diensten in einer Compose-Datei nimmt das Formular den ersten – für alle Dienste die Ansicht „Docker Compose“ nutzen.', 'Fills in the form. With several services in a compose file the form takes the first – use the “Docker Compose” view for all services.')}
                  </p>
                  <ErrorText error={importErr} />
                  <Button size="sm" icon="download" disabled={importText.trim() === ''} onClick={importFrom}>
                    {t('Übernehmen', 'Take over')}
                  </Button>
                </div>
              </Details>
              {notes.length > 0 && (
                <Alert tone={lossy ? 'warn' : 'info'} title={lossy ? t('Nicht alles passt ins Formular', 'Not everything fits the form') : t('Übernommen', 'Taken over')}>
                  <ul className="list-disc space-y-1 pl-4">
                    {notes.map((n) => (
                      <li key={n}>{n}</li>
                    ))}
                  </ul>
                  {lossy && orig && (
                    <div className="mt-3 space-y-2">
                      <p>
                        {unchanged
                          ? t('Solange du im Formular nichts änderst, installiert oraOS die Original-Datei.', 'As long as you change nothing in the form, oraOS installs the original file.')
                          : t('Du hast das Formular geändert – installiert wird jetzt, was im Formular steht.', 'You changed the form – what is in the form is installed now.')}
                      </p>
                      <Button
                        size="sm"
                        onClick={() => {
                          setCompose(orig.yaml)
                          setErr('')
                          setMode('yaml')
                        }}
                      >
                        {t('Original-Datei bearbeiten', 'Edit original file')}
                      </Button>
                    </div>
                  )}
                </Alert>
              )}
              <EditSection title={t('App', 'App')}>
                <div className="grid items-start gap-3 sm:grid-cols-2">
                  <TextField
                    label={t('Image', 'Image')}
                    hint={t('Aus Docker Hub, GHCR oder einer anderen Registry.', 'From Docker Hub, GHCR or another registry.')}
                    placeholder="lscr.io/linuxserver/jellyfin:latest"
                    autoComplete="off"
                    spellCheck={false}
                    className="font-mono"
                    value={spec.image}
                    error={imageTouched || spec.image !== '' ? sErr.image : undefined}
                    onBlur={() => setImageTouched(true)}
                    onChange={(e) => setImage(e.target.value)}
                  />
                  {nameField}
                </div>
              </EditSection>
              <EditSection
                title={t('Anschlüsse (Ports)', 'Ports')}
                hint={spec.host ? undefined : t('Am Rechner der Port, über den du die App erreichst; im Container der Port, auf dem die App lauscht.', 'On the host the port you reach the app on; in the container the port the app listens on.')}
              >
                {spec.host ? (
                  <p className="text-sm text-stone-500 dark:text-stone-400">
                    {t('Diese App nutzt das Netzwerk des Rechners direkt – alle ihre Ports sind ohne Freigabe erreichbar.', 'This app uses the host network directly – all its ports are reachable without mapping.')}
                  </p>
                ) : (
                  <>
                    {spec.ports.map((p, i) => (
                      <ExtraPortRow
                        key={p.id}
                        row={p}
                        n={i + 1}
                        title={t(`Port ${i + 1}`, `Port ${i + 1}`)}
                        err={rowErr[p.id]}
                        t={t}
                        onChange={(r) => edit((s) => ({ ...s, ports: s.ports.map((o) => (o.id === r.id ? r : o)) }))}
                        onRemove={() => edit((s) => ({ ...s, ports: s.ports.filter((o) => o.id !== p.id) }))}
                      />
                    ))}
                    {spec.ports.length < MAX_EXTRA_PORTS && (
                      <AddRow label={t('Port hinzufügen', 'Add port')} onClick={() => edit((s) => ({ ...s, ports: [...s.ports, { id: newRowId(), container: '', host: '', protocol: 'tcp' }] }))} />
                    )}
                  </>
                )}
              </EditSection>
              <EditSection
                title={t('Ordner', 'Folders')}
                hint={t(
                  'Ordner auf dem Rechner, die die App sieht. Leer gelassen bekommt sie einen eigenen Ordner bei den App-Daten; fehlende Ordner legt oraOS an.',
                  'Folders on the host that the app can see. Left empty, it gets its own folder in the app data; oraOS creates missing folders.',
                )}
              >
                {spec.folders.length > 0 && <MountHead t={t} />}
                {spec.folders.map((f, i) => (
                  <ExtraMount
                    key={f.id}
                    row={f}
                    n={i + 1}
                    title={t(`Ordner ${i + 1}`, `Folder ${i + 1}`)}
                    placeholder={`/DATA/AppData/${name || 'app'}/${dirSlug(f.path)}`}
                    err={rowErr[f.id]}
                    t={t}
                    onChange={(r) => edit((s) => ({ ...s, folders: s.folders.map((o) => (o.id === r.id ? r : o)) }))}
                    onRemove={() => edit((s) => ({ ...s, folders: s.folders.filter((o) => o.id !== f.id) }))}
                  />
                ))}
                {spec.folders.length < MAX_EXTRA_FOLDERS && (
                  <AddRow label={t('Ordner hinzufügen', 'Add folder')} onClick={() => edit((s) => ({ ...s, folders: [...s.folders, { id: newRowId(), folder: '', path: '', readOnly: false }] }))} />
                )}
              </EditSection>
              <EditSection
                title={t('Umgebungsvariablen', 'Environment variables')}
                hint={t('Vorbelegt sind TZ, PUID, PGID, AppID und ORAOS_DATA – nutzbar als ${PUID} usw. Ein einzelnes $ schreibst du als $$.', 'TZ, PUID, PGID, AppID and ORAOS_DATA are preset – usable as ${PUID} etc. Write a single $ as $$.')}
              >
                {spec.vars.length > 0 && (
                  <div className="grid gap-3 sm:grid-cols-2">
                    {spec.vars.map((v) => (
                      <VarRow
                        key={v.id}
                        row={v}
                        err={rowErr[v.id]}
                        t={t}
                        onChange={(r) => edit((s) => ({ ...s, vars: s.vars.map((o) => (o.id === r.id ? r : o)) }))}
                        onRemove={() => edit((s) => ({ ...s, vars: s.vars.filter((o) => o.id !== v.id) }))}
                      />
                    ))}
                  </div>
                )}
                {spec.vars.length < MAX_VARS && (
                  <AddRow label={t('Variable hinzufügen', 'Add variable')} onClick={() => edit((s) => ({ ...s, vars: [...s.vars, { id: newRowId(), key: '', value: '', catalog: false, locked: false }] }))} />
                )}
              </EditSection>
              <EditSection title={t('Netzwerk & Neustart', 'Network & restart')}>
                <div className="grid items-start gap-3 sm:grid-cols-2">
                  <Field
                    label={t('Netzwerk', 'Network')}
                    htmlFor="custom-network"
                    hint={spec.host ? t('Nur nötig für Apps, die Geräte im Netz suchen (z. B. Home Assistant, Pi-hole).', 'Only needed for apps that discover devices on the network (e.g. Home Assistant, Pi-hole).') : undefined}
                  >
                    <Select id="custom-network" value={spec.host ? 'host' : 'bridge'} onChange={(e) => edit((s) => ({ ...s, host: e.target.value === 'host' }))}>
                      <option value="bridge">{t('Eigenes Netzwerk der App (empfohlen)', 'App’s own network (recommended)')}</option>
                      <option value="host">{t('Netzwerk des Rechners (host)', 'Host network')}</option>
                    </Select>
                  </Field>
                  <Field label={t('Neustart', 'Restart')} htmlFor="custom-restart">
                    <Select id="custom-restart" value={spec.restart} onChange={(e) => edit((s) => ({ ...s, restart: RESTARTS.find((r) => r === e.target.value) ?? 'unless-stopped' }))}>
                      {RESTARTS.map((r) => (
                        <option key={r} value={r}>
                          {restartLabel(r, t)}
                        </option>
                      ))}
                    </Select>
                  </Field>
                </div>
              </EditSection>
              <Details summary={t('Erweitert', 'Advanced')}>
                <div className="grid items-start gap-3 pt-2 sm:grid-cols-2">
                  <TextField
                    label={t('Befehl (optional)', 'Command (optional)')}
                    placeholder="--config /config"
                    autoComplete="off"
                    spellCheck={false}
                    className="font-mono"
                    value={spec.command}
                    error={sErr.command}
                    onChange={(e) => edit((s) => ({ ...s, command: e.target.value }))}
                  />
                  <TextField
                    label={t('Hostname (optional)', 'Hostname (optional)')}
                    placeholder="mein-server"
                    autoComplete="off"
                    spellCheck={false}
                    value={spec.hostname}
                    error={sErr.hostname}
                    onChange={(e) => edit((s) => ({ ...s, hostname: e.target.value }))}
                  />
                  <Field label={t('Geräte (optional)', 'Devices (optional)')} htmlFor="custom-devices" error={sErr.devices} hint={t('Ein Gerät je Zeile, z. B. /dev/dri für Grafik-Beschleunigung.', 'One device per line, e.g. /dev/dri for hardware acceleration.')}>
                    <TextArea id="custom-devices" rows={3} spellCheck={false} className="font-mono text-xs" placeholder={'/dev/dri\n/dev/ttyUSB0'} value={spec.devices} onChange={(e) => edit((s) => ({ ...s, devices: e.target.value }))} />
                  </Field>
                  <TextField
                    label={t('Zusätzliche Rechte (optional)', 'Extra capabilities (optional)')}
                    hint={t('Durch Komma getrennt, z. B. NET_ADMIN. Voller Systemzugriff ist nicht möglich.', 'Comma-separated, e.g. NET_ADMIN. Full system access is not possible.')}
                    placeholder="NET_ADMIN"
                    autoComplete="off"
                    spellCheck={false}
                    className="font-mono"
                    value={spec.capAdd}
                    error={sErr.capAdd}
                    onChange={(e) => edit((s) => ({ ...s, capAdd: e.target.value.toUpperCase() }))}
                  />
                </div>
              </Details>
              {advErr && <p className="text-sm text-red-700 dark:text-red-400">{t('Bitte die Angaben unter „Erweitert“ prüfen.', 'Please check the entries under “Advanced”.')}</p>}
            </>
          ) : (
            <>
              <Alert tone="warn">{t('Für Fortgeschrittene: oraOS prüft die Datei auf gefährliche Einstellungen (z. B. vollen Systemzugriff) und lehnt sie dann ab.', 'For advanced users: oraOS checks the file for dangerous settings (e.g. full system access) and rejects them.')}</Alert>
              <div className="grid items-start gap-3 sm:grid-cols-2">{nameField}</div>
              <Field label={t('Compose-Datei hochladen (optional)', 'Upload compose file (optional)')} htmlFor="custom-compose-file">
                <Input
                  id="custom-compose-file"
                  type="file"
                  accept=".yml,.yaml,text/yaml,application/x-yaml"
                  onChange={(e) => {
                    const f = e.target.files?.[0]
                    void load(f, 64 << 10, setCompose).then((text) => {
                      if (text !== undefined && name === '') setName(composeName(text, f?.name))
                    })
                  }}
                />
              </Field>
              <Field
                label="docker-compose.yml"
                htmlFor="custom-compose"
                hint={t(
                  'Ordner wie ./config, /DATA/AppData/… oder /opt/… legt oraOS in den AppData-Ordner der App. Vorbelegt: TZ, PUID, PGID, AppID, ORAOS_DATA.',
                  'Folders like ./config, /DATA/AppData/… or /opt/… are placed in the app’s AppData folder. Preset: TZ, PUID, PGID, AppID, ORAOS_DATA.',
                )}
              >
                <TextArea
                  id="custom-compose"
                  rows={14}
                  spellCheck={false}
                  className="font-mono text-xs"
                  value={compose}
                  onChange={(e) => setCompose(e.target.value)}
                  onBlur={() => {
                    if (name === '') setName(composeName(compose))
                  }}
                />
              </Field>
            </>
          )}
          <Details summary={t('Variablen (.env)', 'Variables (.env)')}>
            <div className="space-y-3 pt-2">
              <Input id="custom-env-file" type="file" accept=".env,text/plain" aria-label={t('.env-Datei hochladen', 'Upload .env file')} onChange={(e) => void load(e.target.files?.[0], 32 << 10, setEnv)} />
              <TextArea
                id="custom-env"
                rows={6}
                spellCheck={false}
                className="font-mono text-xs"
                placeholder={'DB_PASSWORD=geheim\nPUID=1000'}
                aria-label={t('Inhalt der .env-Datei', 'Contents of the .env file')}
                value={env}
                onChange={(e) => setEnv(e.target.value)}
              />
              <p className="text-xs text-stone-500">
                {t('Eine Variable je Zeile (KEY=wert). Gilt für ${VAR} in der Datei und im Formular sowie für env_file: .env.', 'One variable per line (KEY=value). Used for ${VAR} in the file and the form and for env_file: .env.')}
              </p>
            </div>
          </Details>
          <PermissionOptions permissions={permissions} disabled={busy} />
          <ErrorText error={err} reveal />
        </>
      )}
    </Modal>
  )
}
