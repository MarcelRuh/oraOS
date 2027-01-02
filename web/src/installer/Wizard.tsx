// Assistent: Willkommen → Platte → Einstellungen → Prüfen und starten.
import { useState, type ReactNode } from 'react'
import { usePrefs } from '../lib/prefs'
import { bytes } from '../lib/format'
import { Alert, Badge, Button, cx, Field, Select, Spinner, TextField } from '../components/ui'
import { Icon } from '../components/icons'
import { install, installErrorText, InstallError, type Choice, type Disk, type DiskList, type Info, type SettingsField, type Status } from './api'
import { RemoteAccess, Stepper, SummaryRow, Window } from './parts'

const hostRe = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/
const userRe = /^[a-z][a-z0-9_-]{0,31}$/

type Form = { hostname: string; timezone: string; keyboard: string; user: string; password: string; password2: string }
type Errors = Partial<Record<SettingsField | 'password2', string>>

export function Wizard({ info, onStarted }: { info: Info; onStarted: (s: Status) => void }) {
  const { t, lang } = usePrefs()
  const [step, setStep] = useState(0)
  const [list, setList] = useState<DiskList | null>(null)
  const [listErr, setListErr] = useState<unknown>(null)
  const [scanning, setScanning] = useState(false)
  const [disk, setDisk] = useState<Disk | null>(null)
  const [form, setForm] = useState<Form>({ ...info.defaults, password: '', password2: '' })
  const [errors, setErrors] = useState<Errors>({})
  const [confirm, setConfirm] = useState('')
  const [busy, setBusy] = useState(false)
  const [verifyStart, setVerifyStart] = useState(false)
  const [startErr, setStartErr] = useState<unknown>(null)

  const steps = [t('Start', 'Start'), t('Platte', 'Disk'), t('Einstellungen', 'Settings'), t('Prüfen', 'Review')]

  async function scan() {
    setScanning(true)
    setListErr(null)
    try {
      const l = await install.disks()
      setList(l)
      // Auswahl verwerfen, wenn die Platte fehlt oder nicht mehr geeignet ist.
      setDisk((cur) => (cur ? (l.disks.find((d) => d.byId === cur.byId && d.eligible) ?? null) : null))
    } catch (e) {
      setList(null)
      setDisk(null)
      setListErr(e)
    } finally {
      setScanning(false)
    }
  }

  function go(n: number) {
    if (n === 1 && !list && !scanning) void scan()
    if (n !== 3) {
      setStartErr(null)
      setConfirm('')
    }
    setStep(n)
  }

  function set<K extends keyof Form>(k: K, v: Form[K]) {
    setForm((f) => ({ ...f, [k]: v }))
    setErrors((e) => ({ ...e, [k]: undefined }))
  }

  function validate(): boolean {
    const e: Errors = {}
    const h = form.hostname.trim()
    if (!hostRe.test(h) || h === 'localhost')
      e.hostname = t('Kleinbuchstaben, Ziffern und Bindestrich, höchstens 63 Zeichen.', 'Lowercase letters, digits and dashes, at most 63 characters.')
    if (!userRe.test(form.user.trim()))
      e.user = t('Beginnt mit einem Kleinbuchstaben; danach Kleinbuchstaben, Ziffern, _ oder -.', 'Starts with a lowercase letter; then lowercase letters, digits, _ or -.')
    if ([...form.password].length < info.minPassword)
      e.password = t(`Mindestens ${info.minPassword} Zeichen.`, `At least ${info.minPassword} characters.`)
    else if ([...form.password].length > 256) e.password = t('Höchstens 256 Zeichen.', 'At most 256 characters.')
    if (form.password2 !== form.password) e.password2 = t('Die Passwörter stimmen nicht überein.', 'The passwords don’t match.')
    if (!form.timezone) e.timezone = t('Bitte wählen.', 'Please choose.')
    if (!form.keyboard) e.keyboard = t('Bitte wählen.', 'Please choose.')
    setErrors(e)
    return Object.keys(e).length === 0
  }

  const want = (disk?.confirm ?? disk?.serial ?? '').trim().toUpperCase()
  const confirmed = want !== '' && confirm.trim().toUpperCase() === want

  // Nach verlorener Antwort nur den Stand abfragen. Erst ein bestätigter
  // Leerlauf und die erneute Bestätigung erlauben einen weiteren Versuch.
  async function checkStart() {
    setBusy(true)
    try {
      const current = await install.status()
      if (current.phase !== 'idle') {
        onStarted(current)
        return
      }
      setVerifyStart(false)
      setConfirm('')
    } catch {
      setVerifyStart(true)
    } finally {
      setBusy(false)
    }
  }

  async function start() {
    if (busy || verifyStart || !disk || !confirmed) return
    setBusy(true)
    setStartErr(null)
    try {
      const s = await install.start({
        disk: disk.byId,
        confirm: confirm.trim(),
        hostname: form.hostname.trim(),
        timezone: form.timezone,
        keyboard: form.keyboard,
        user: form.user.trim(),
        password: form.password,
      })
      onStarted(s)
    } catch (e) {
      if (e instanceof InstallError && (e.status === 409 || e.status === 0 || e.status >= 500 || e.code === 'invalid_response')) {
        setStartErr(e)
        await checkStart()
        return
      }
      if (e instanceof InstallError && e.field) {
        const f = e.field as SettingsField
        setErrors((x) => ({ ...x, [f]: e.message }))
        if (f === 'disk') {
          setDisk(null)
          void scan()
          setStep(1)
        } else if (f !== 'confirm') {
          setStep(2)
        }
      }
      setStartErr(e)
    } finally {
      setBusy(false)
    }
  }

  const back = (
    <Button variant="ghost" icon="back" onClick={() => go(step - 1)} disabled={busy || verifyStart}>
      {t('Zurück', 'Back')}
    </Button>
  )

  if (step === 0) {
    return (
      <Window
        icon="download"
        kicker={t('Willkommen', 'Welcome')}
        title={t('oraOS installieren', 'Install oraOS')}
        subtitle={t('In wenigen Minuten wird aus diesem Gerät dein NAS.', 'In a few minutes this device becomes your NAS.')}
        footer={
          <>
            <span className="text-xs text-stone-500 dark:text-stone-400">{info.product} {info.version}</span>
            <Button variant="primary" icon="chevron" onClick={() => go(1)}>
              {t('Los geht’s', 'Let’s go')}
            </Button>
          </>
        }
      >
        <Stepper steps={steps} current={0} />
        <ul className="mb-6 space-y-3 text-sm">
          <Point icon="disk">
            {t(
              `oraOS kommt auf eine eigene Systemplatte (mindestens ${bytes(info.minDiskBytes, 'de')}). Sie wird dabei vollständig gelöscht.`,
              `oraOS goes onto its own system disk (at least ${bytes(info.minDiskBytes, 'en')}). It will be erased completely.`,
            )}
          </Point>
          <Point icon="storage">
            {t(
              'Datenplatten bleiben unberührt. Speicher-Pools legst du danach bequem in der Weboberfläche an.',
              'Data disks stay untouched. You create storage pools afterwards in the web interface.',
            )}
          </Point>
          <Point icon="shield">
            {t(
              'Danach meldest du dich im Browser mit dem Konto an, das du gleich anlegst. Ein zweites Konto ist nicht nötig.',
              'Afterwards you sign in in the browser with the account you are about to create. You don’t need a second account.',
            )}
          </Point>
        </ul>
        {info.access && <RemoteAccess access={info.access} />}
      </Window>
    )
  }

  if (step === 1) {
    return (
      <Window
        wide
        icon="disk"
        tile="blue"
        kicker={t('Schritt 2 von 4', 'Step 2 of 4')}
        title={t('Systemplatte wählen', 'Choose system disk')}
        subtitle={t('Auf diese Platte wird oraOS installiert.', 'oraOS will be installed on this disk.')}
        footer={
          <>
            {back}
            <div className="flex gap-2">
              <Button icon="refresh" onClick={() => void scan()} busy={scanning}>
                {t('Neu suchen', 'Rescan')}
              </Button>
              <Button variant="primary" icon="chevron" disabled={!disk || scanning} onClick={() => go(2)}>
                {t('Weiter', 'Next')}
              </Button>
            </div>
          </>
        }
      >
        <Stepper steps={steps} current={1} />
        <DiskChooser
          list={list}
          error={listErr}
          scanning={scanning}
          selected={disk}
          onSelect={(d) => {
            setDisk(d)
            setErrors((e) => ({ ...e, disk: undefined }))
          }}
          fieldError={errors.disk}
        />
      </Window>
    )
  }

  if (step === 2) {
    return (
      <Window
        icon="settings"
        tile="violet"
        kicker={t('Schritt 3 von 4', 'Step 3 of 4')}
        title={t('Einstellungen', 'Settings')}
        subtitle={t('Name im Netz, Region und dein Administrator-Konto.', 'Network name, region and your administrator account.')}
        footer={
          <>
            {back}
            <Button variant="primary" icon="chevron" onClick={() => validate() && go(3)}>
              {t('Weiter', 'Next')}
            </Button>
          </>
        }
      >
        <Stepper steps={steps} current={2} />
        <form
          className="grid gap-5 sm:grid-cols-2"
          onSubmit={(e) => {
            e.preventDefault()
            if (validate()) go(3)
          }}
        >
          <div className="sm:col-span-2">
            <TextField
              label={t('Gerätename', 'Device name')}
              value={form.hostname}
              onChange={(e) => set('hostname', e.target.value.toLowerCase())}
              error={errors.hostname}
              hint={t('So heißt das NAS im Netzwerk, z. B. „nas“.', 'The NAS’s name in the network, e.g. “nas”.')}
              autoComplete="off"
              spellCheck={false}
              maxLength={63}
              required
            />
          </div>
          <ChoiceField label={t('Zeitzone', 'Time zone')} value={form.timezone} choices={info.timezones} onChange={(v) => set('timezone', v)} error={errors.timezone} />
          <ChoiceField label={t('Tastatur', 'Keyboard')} value={form.keyboard} choices={info.keyboards} onChange={(v) => set('keyboard', v)} error={errors.keyboard} />
          <div className="sm:col-span-2">
            <TextField
              label={t('Benutzername', 'User name')}
              value={form.user}
              onChange={(e) => set('user', e.target.value.toLowerCase())}
              error={errors.user}
              hint={t('Dein Administrator-Konto für die Weboberfläche und für die Anmeldung am Gerät (mit sudo).', 'Your administrator account for the web interface and for signing in on the device (with sudo).')}
              autoComplete="username"
              spellCheck={false}
              maxLength={32}
              required
            />
          </div>
          <PasswordField label={t('Passwort', 'Password')} value={form.password} onChange={(v) => set('password', v)} error={errors.password} hint={t(`Mindestens ${info.minPassword} Zeichen. Gilt zunächst für beide Anmeldungen.`, `At least ${info.minPassword} characters. Initially used for both sign-ins.`)} />
          <PasswordField label={t('Passwort wiederholen', 'Repeat password')} value={form.password2} onChange={(v) => set('password2', v)} error={errors.password2} />
          <button type="submit" className="hidden" tabIndex={-1} aria-hidden="true" />
        </form>
      </Window>
    )
  }

  const tz = info.timezones.find((c) => c.id === form.timezone)?.label ?? form.timezone
  const kb = info.keyboards.find((c) => c.id === form.keyboard)?.label ?? form.keyboard
  return (
    <Window
      icon="check"
      tile="rose"
      kicker={t('Schritt 4 von 4', 'Step 4 of 4')}
      title={t('Prüfen und installieren', 'Review and install')}
      footer={
        <>
          {back}
          {verifyStart ? (
            <Button icon="refresh" busy={busy} onClick={() => void checkStart()}>
              {t('Status prüfen', 'Check status')}
            </Button>
          ) : (
            <Button variant="danger" icon="download" busy={busy} disabled={!confirmed} onClick={() => void start()}>
              {t('Jetzt installieren', 'Install now')}
            </Button>
          )}
        </>
      }
    >
      <Stepper steps={steps} current={3} />
      {disk && (
        <>
          <div className="mb-5 divide-y divide-stone-900/10 rounded-lg bg-stone-900/[0.03] px-4 ring-1 ring-stone-900/10 dark:divide-white/[0.06] dark:bg-white/[0.03] dark:ring-white/[0.08]">
            <SummaryRow icon="disk" label={t('Systemplatte', 'System disk')}>
              {disk.model || t('Unbekannte Platte', 'Unknown disk')} · {bytes(disk.sizeBytes, lang)}
              <span className="block font-mono text-xs font-normal text-stone-500 dark:text-stone-400">
                {disk.devPath}
                {disk.serial && ` · ${disk.serial}`}
              </span>
            </SummaryRow>
            <SummaryRow icon="monitor" label={t('Gerätename', 'Device name')}>
              <span className="font-mono">{form.hostname}</span>
            </SummaryRow>
            <SummaryRow icon="globe" label={t('Region', 'Region')}>
              {tz} · {kb}
            </SummaryRow>
            <SummaryRow icon="users" label={t('Administrator', 'Administrator')}>
              <span className="font-mono">{form.user}</span>
            </SummaryRow>
          </div>
          <Alert tone="crit" title={t('Alle Daten werden gelöscht', 'All data will be erased')} className="mb-5">
            {t(
              `Alles auf „${disk.model || disk.devPath}“ wird unwiderruflich gelöscht. Das lässt sich nicht rückgängig machen.`,
              `Everything on “${disk.model || disk.devPath}” will be erased irreversibly. This cannot be undone.`,
            )}
          </Alert>
          <TextField
            label={t('Zur Bestätigung die Kennung der Platte eingeben', 'Type the disk’s identifier to confirm')}
            hint={
              <>
                {t('Kennung: ', 'Identifier: ')}
                <span className="font-mono font-semibold text-stone-700 dark:text-stone-200">{want}</span>
              </>
            }
            value={confirm}
            disabled={busy || verifyStart}
            onChange={(e) => {
              setConfirm(e.target.value)
              setErrors((x) => ({ ...x, confirm: undefined }))
            }}
            error={errors.confirm}
            autoComplete="off"
            spellCheck={false}
            className="font-mono"
          />
        </>
      )}
      {verifyStart ? (
        <Alert tone="warn" className="mt-5">
          {t('Die Installation läuft möglicherweise schon. Lass das Gerät eingeschaltet und prüfe den Status.', 'Installation may already be running. Leave the device on and check the status.')}
        </Alert>
      ) : startErr != null && !(startErr instanceof InstallError && startErr.field && startErr.field !== 'confirm') && (
        <Alert tone="crit" className="mt-5">
          {installErrorText(startErr, t)}
        </Alert>
      )}
    </Window>
  )
}

function Point({ icon, children }: { icon: 'disk' | 'storage' | 'shield'; children: ReactNode }) {
  return (
    <li className="flex gap-3">
      <span className="grid size-8 shrink-0 place-items-center rounded-md bg-ora-purple/10 text-ora-purple ring-1 ring-ora-purple/25 dark:text-fuchsia-300">
        <Icon name={icon} className="size-4" />
      </span>
      <span className="pt-1 leading-relaxed text-stone-700 dark:text-stone-300">{children}</span>
    </li>
  )
}

function ChoiceField({ label, value, choices, onChange, error }: { label: string; value: string; choices: Choice[]; onChange: (v: string) => void; error?: string }) {
  const id = 'f-' + label.toLowerCase().replace(/[^a-z]/g, '')
  // Gruppen in der Reihenfolge des Servers.
  const groups: { name: string; items: Choice[] }[] = []
  for (const c of choices) {
    const g = c.group ?? ''
    let entry = groups.find((x) => x.name === g)
    if (!entry) {
      entry = { name: g, items: [] }
      groups.push(entry)
    }
    entry.items.push(c)
  }
  return (
    <Field label={label} htmlFor={id} error={error}>
      <Select id={id} value={value} onChange={(e) => onChange(e.target.value)} aria-invalid={error ? true : undefined}>
        {groups.map((g) =>
          g.name ? (
            <optgroup key={g.name} label={g.name}>
              {g.items.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.label}
                </option>
              ))}
            </optgroup>
          ) : (
            g.items.map((c) => (
              <option key={c.id} value={c.id}>
                {c.label}
              </option>
            ))
          ),
        )}
      </Select>
    </Field>
  )
}

function PasswordField({ label, value, onChange, error, hint }: { label: string; value: string; onChange: (v: string) => void; error?: string; hint?: string }) {
  const { t } = usePrefs()
  const [show, setShow] = useState(false)
  return (
    <div className="relative">
      <TextField
        label={label}
        type={show ? 'text' : 'password'}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        error={error}
        hint={hint}
        autoComplete="new-password"
        className="pr-11"
        maxLength={256}
        required
      />
      <button
        type="button"
        onClick={() => setShow((s) => !s)}
        className="absolute top-6.5 right-0 grid size-11 place-items-center rounded-md text-stone-500 hover:text-stone-900 dark:text-stone-400 dark:hover:text-white"
        aria-label={show ? t('Passwort verbergen', 'Hide password') : t('Passwort anzeigen', 'Show password')}
        aria-pressed={show}
      >
        <Icon name={show ? 'lock' : 'key'} className="size-4" />
      </button>
    </div>
  )
}

function diskKind(d: Disk): string {
  if (d.transport === 'nvme') return 'NVMe-SSD'
  return d.rotational ? 'HDD' : 'SSD'
}

function DiskChooser({
  list,
  error,
  scanning,
  selected,
  onSelect,
  fieldError,
}: {
  list: DiskList | null
  error: unknown
  scanning: boolean
  selected: Disk | null
  onSelect: (d: Disk) => void
  fieldError?: string
}) {
  const { t, lang } = usePrefs()
  if (error != null) return <Alert tone="crit">{installErrorText(error, t)}</Alert>
  if (!list) {
    return (
      <div className="flex items-center gap-3 py-10 text-stone-600 dark:text-stone-400" role="status">
        <Spinner />
        {t('Suche Platten …', 'Looking for disks …')}
      </div>
    )
  }
  const any = list.disks.some((d) => d.eligible)
  return (
    <div className={cx('space-y-4', scanning && 'opacity-60')}>
      {list.container && (
        <Alert tone="warn" title={t('Container erkannt', 'Container detected')}>
          {t(
            `Der Installer läuft in einem Container (${list.container}). Installieren geht nur auf echter Hardware oder in einer VM.`,
            `The installer runs inside a container (${list.container}). Installing only works on real hardware or in a VM.`,
          )}
        </Alert>
      )}
      {list.failClosed && (
        <Alert tone="crit" title={t('Platten nicht sicher erkannt', 'Disks not reliably detected')}>
          {t('Zur Sicherheit ist keine Platte wählbar. Details stehen unten.', 'For safety no disk can be chosen. Details are below.')}
        </Alert>
      )}
      {list.warnings?.map((w) => (
        <Alert key={w} tone="warn">
          {w}
        </Alert>
      ))}
      {fieldError && <Alert tone="crit">{fieldError}</Alert>}
      {list.disks.length === 0 ? (
        <Alert tone="warn" title={t('Keine Platte gefunden', 'No disk found')}>
          {t('Schließe eine Platte an und suche neu.', 'Connect a disk and rescan.')}
        </Alert>
      ) : (
        <div role="radiogroup" aria-label={t('Systemplatte', 'System disk')} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          {list.disks.map((d) => {
            const on = selected?.byId === d.byId
            return (
              <label
                key={d.byId}
                className={cx(
                  'relative flex gap-3 rounded-lg p-4 ring-1 transition has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-ora-cyan',
                  d.eligible ? 'ora-press cursor-pointer' : 'cursor-not-allowed opacity-55',
                  on
                    ? 'bg-ora-pink/[0.08] ring-ora-pink/70 shadow-[0_0_24px_-8px_rgb(255_0_110/0.7)]'
                    : 'bg-stone-900/[0.03] ring-stone-900/10 hover:ring-stone-900/25 dark:bg-white/[0.03] dark:ring-white/[0.08] dark:hover:ring-white/20',
                )}
              >
                <input type="radio" name="disk" className="sr-only" checked={on} disabled={!d.eligible || scanning} onChange={() => onSelect(d)} />
                <span
                  className={cx(
                    'mt-0.5 grid size-10 shrink-0 place-items-center rounded-md ring-1',
                    on ? 'ora-fill text-white ring-transparent' : 'bg-stone-900/5 text-stone-600 ring-stone-900/10 dark:bg-white/5 dark:text-stone-300 dark:ring-white/10',
                  )}
                >
                  <Icon name={on ? 'check' : 'disk'} className="size-5" />
                </span>
                <span className="min-w-0 flex-1">
                  <span className="flex flex-wrap items-baseline justify-between gap-x-2">
                    <span className="truncate font-semibold">{d.model || t('Unbekannte Platte', 'Unknown disk')}</span>
                    <span className="font-display text-lg font-bold tabular-nums">{bytes(d.sizeBytes, lang)}</span>
                  </span>
                  <span className="mt-1 flex flex-wrap gap-1.5">
                    <Badge tone="info">{diskKind(d)}</Badge>
                    {d.transport && d.transport !== 'nvme' && <Badge>{d.transport.toUpperCase()}</Badge>}
                    {d.removable && <Badge tone="warn">{t('Wechseldatenträger', 'Removable')}</Badge>}
                  </span>
                  <span className="mt-1.5 block truncate font-mono text-xs text-stone-500 dark:text-stone-400">
                    {d.devPath}
                    {d.serial && ` · ${d.serial}`}
                  </span>
                  {d.why && <span className="mt-1.5 block text-xs font-medium text-amber-700 dark:text-amber-300">{d.why}</span>}
                  {d.eligible && d.hasData && (
                    <span className="mt-1.5 block text-xs font-medium text-red-700 dark:text-red-400">
                      {t('Enthält Daten', 'Contains data')}
                      {d.dataHints?.length ? `: ${d.dataHints.join(', ')}` : ''}
                    </span>
                  )}
                </span>
              </label>
            )
          })}
        </div>
      )}
      {!any && list.disks.length > 0 && (
        <p className="text-sm text-stone-600 dark:text-stone-400">
          {t('Keine der Platten ist geeignet. Gründe stehen bei der jeweiligen Platte.', 'None of the disks is suitable. Reasons are shown on each disk.')}
        </p>
      )}
    </div>
  )
}
