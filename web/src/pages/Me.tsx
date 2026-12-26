// Mein Konto: Passwort ändern, Passkeys, Sprache und Farbschema.
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { api, errorText, type S } from '../api/client'
import { getEnergy, setEnergy, type Energy } from '../lib/liveStats'
import { dateTime } from '../lib/format'
import { Logo } from '../components/Screen'
import { usePrefs, type Lang, type Theme } from '../lib/prefs'
import { installWebApp, useWebApp } from '../lib/webApp'
import { useSession } from '../lib/session'
import { useApi, type Loaded } from '../lib/useApi'
import { Alert, Badge, Button, Card, Details, ErrorText, Field, IconButton, Loading, Modal, PageHeader, Select, TextField } from '../components/ui'
import { SecurityOverview } from './SecurityOverview'
import { createPasskey, passkeyError, passkeySupport, supportText } from './passkeys'

export function MePage() {
  const [profile, setProfile] = useState(getEnergy)
  const { t, lang, setLang, theme, setTheme } = usePrefs()
  const { user, isAdmin } = useSession()
  const [cur, setCur] = useState('')
  const [pw, setPw] = useState('')
  const [pw2, setPw2] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [ok, setOk] = useState('')
  const sessions = useApi<{ sessions: S['ActiveSession'][] }>('/auth/sessions')
  const passkeys = useApi<S['PasskeyList']>('/auth/passkeys')

  const tooShort = [...pw].length < 10

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (tooShort || pw !== pw2) return
    setBusy(true)
    setErr('')
    setOk('')
    try {
      await api.put('/auth/password', { current: cur, new: pw })
      setOk(
        passkeys.data?.passkeys.length === 0
          ? t('Passwort geändert. Andere Anmeldungen wurden abgemeldet.', 'Password changed. Other sessions were signed out.')
          : t('Passwort geändert. Andere Anmeldungen wurden abgemeldet und deine Passkeys entfernt.', 'Password changed. Other sessions were signed out and your passkeys were removed.'),
      )
      void sessions.reload()
      void passkeys.reload()
      setCur('')
      setPw('')
      setPw2('')
    } catch (e2) {
      setErr(errorText(e2))
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <PageHeader title={t('Mein Konto', 'My account')} subtitle={t('Passwort, Passkeys und Darstellung', 'Password, passkeys and appearance')} />
      <SecurityOverview passkeys={passkeys} sessions={sessions} />
      <div className="grid gap-6 lg:grid-cols-2">
        <Card title={t('Passwort ändern', 'Change password')} icon="key">
          <form className="space-y-4" onSubmit={(e) => void submit(e)}>
            <p className="flex items-center gap-2">
              <span className="font-semibold">{user.name}</span>
              <Badge tone={isAdmin ? 'info' : 'neutral'}>{isAdmin ? t('Administrator', 'Administrator') : t('Benutzer', 'User')}</Badge>
            </p>
            <TextField label={t('Aktuelles Passwort', 'Current password')} type="password" autoComplete="current-password" required value={cur} onChange={(e) => setCur(e.target.value)} />
            <TextField
              label={t('Neues Passwort', 'New password')}
              type="password"
              autoComplete="new-password"
              required
              hint={t('Mindestens 10 Zeichen. Gilt auch für den Zugriff auf Freigaben.', 'At least 10 characters. Also used for accessing shares.')}
              error={pw && tooShort ? t('Noch zu kurz.', 'Too short.') : undefined}
              value={pw}
              onChange={(e) => setPw(e.target.value)}
            />
            <TextField
              label={t('Neues Passwort wiederholen', 'Repeat new password')}
              type="password"
              autoComplete="new-password"
              required
              error={pw2 && pw2 !== pw ? t('Die Passwörter stimmen nicht überein.', 'Passwords do not match.') : undefined}
              value={pw2}
              onChange={(e) => setPw2(e.target.value)}
            />
            <p className="text-sm text-stone-600 dark:text-stone-400">
              {t('Beim Ändern werden andere Anmeldungen beendet und alle deine Passkeys entfernt.', 'Changing it ends your other sessions and removes all your passkeys.')}
            </p>
            {ok && <Alert tone="ok">{ok}</Alert>}
            <ErrorText error={err} />
            <Button type="submit" variant="primary" busy={busy} disabled={!cur || tooShort || pw !== pw2}>
              {t('Passwort ändern', 'Change password')}
            </Button>
          </form>
        </Card>
        <div className="space-y-6">
          <PasskeyCard list={passkeys} />
          <Card title={t('Darstellung', 'Appearance')} icon="monitor">
            <div className="space-y-4">
              <Field label={t('Sprache', 'Language')} htmlFor="me-lang">
                <Select id="me-lang" value={lang} onChange={(e) => setLang(e.target.value as Lang)}>
                  <option value="de">Deutsch</option>
                  <option value="en">English</option>
                </Select>
              </Field>
              <Field label={t('Farbschema', 'Theme')} htmlFor="me-theme">
                <Select id="me-theme" value={theme} onChange={(e) => setTheme(e.target.value as Theme)}>
                  <option value="system">{t('Automatisch (wie das Gerät)', 'Automatic (like the device)')}</option>
                  <option value="light">{t('Hell', 'Light')}</option>
                  <option value="dark">{t('Dunkel', 'Dark')}</option>
                </Select>
              </Field>
              <Field htmlFor="me-energy" label={t('Energieprofil für Home', 'Home energy profile')} hint={t('Bestimmt, wie oft CPU und Netzwerk neu gezeichnet werden. Sparsam aktualisiert auch den Verbrauch von Apps, VMs und LXC-Containern seltener. Warnungen erscheinen sofort. Ohne eigene Wahl läuft Home auf kleinen Geräten (bis 4 GB RAM oder 2 Kerne) sparsam.', 'Controls CPU and network redraws. Power saver also refreshes app, VM and LXC usage less often. Alerts appear immediately. Unless you choose a profile, Home uses power saver on small devices (up to 4 GB RAM or 2 cores).')}>
                <Select id="me-energy" value={profile} onChange={(e) => {
                  const value = e.target.value as Energy
                  setEnergy(value)
                  setProfile(value)
                }}>
                  <option value="eco">{t('Sparsam · alle 20 s', 'Power saver · every 20 s')}</option>
                  <option value="balanced">{t('Ausgeglichen · im Leerlauf alle 10 s', 'Balanced · every 10 s when idle')}</option>
                  <option value="live">{t('Echtzeit · alle 2 s', 'Real time · every 2 s')}</option>
                </Select>
              </Field>
              <p className="text-sm text-stone-500">{t('Wird nur in diesem Browser gespeichert.', 'Stored in this browser only.')}</p>
            </div>
          </Card>
          <WebAppCard />
        </div>
      </div>
    </>
  )
}

function WebAppCard() {
  const { t } = usePrefs()
  const state = useWebApp()
  const [failed, setFailed] = useState(false)
  const apple = /iPhone|iPad|iPod/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)
  if (state === 'installed') return null

  return (
    <Card title={t('oraOS als App', 'oraOS as an app')} icon="download">
      <div className="flex items-start gap-3">
        <Logo className="size-12" />
        <div className="min-w-0 space-y-3 text-sm text-stone-600 dark:text-stone-300">
          <p>
            {state === 'ready'
              ? t('Öffne oraOS direkt über das App-Symbol auf diesem Gerät.', 'Launch oraOS directly from its app icon on this device.')
              : apple
                ? t('Öffne oraOS in Safari. Tippe auf „Teilen“ und „Zu Home-Bildschirm hinzufügen“. Wähle „Als Web-App öffnen“, falls angeboten.', 'Open oraOS in Safari. Tap Share, then Add to Home Screen. Choose Open as Web App if offered.')
                : t('Wähle im Browsermenü „App installieren“ oder „Zum Startbildschirm hinzufügen“, falls verfügbar.', 'Choose Install app or Add to Home screen from your browser menu if available.')}
          </p>
          {state === 'ready' && (
            <Button icon="plus" onClick={() => void installWebApp().catch(() => setFailed(true))}>
              {t('oraOS installieren', 'Install oraOS')}
            </Button>
          )}
          {failed && <Alert tone="warn">{t('Der Installationsdialog ließ sich nicht öffnen. Nutze das Browsermenü.', 'The install dialog could not open. Use the browser menu.')}</Alert>}
          <p>{t('Der Server muss erreichbar sein. Nutze HTTPS mit einem vertrauenswürdigen Zertifikat.', 'The server must be reachable. Use HTTPS with a trusted certificate.')}</p>
        </div>
      </div>
    </Card>
  )
}

type Passkey = S['PasskeyList']['passkeys'][number]

function PasskeyCard({ list }: { list: Loaded<S['PasskeyList']> }) {
  const { t, lang } = usePrefs()
  const [creating, setCreating] = useState(false)
  const [removing, setRemoving] = useState<Passkey>()
  const [done, setDone] = useState('')
  const box = useRef<HTMLDivElement>(null)
  const support = passkeySupport()
  const keys = list.data?.passkeys
  // Immer neu laden: Auch nach einem Fehler kann der Server den Auftrag ausgeführt haben.
  const close = () => {
    setCreating(false)
    setRemoving(undefined)
    return list.reload()
  }
  return (
    <Card title="Passkeys" icon="shield">
      <div ref={box} tabIndex={-1} className="space-y-4 outline-none">
        <p>
          {t(
            'Melde dich ohne Benutzernamen und Passwort an: mit Fingerabdruck, Gesicht, PIN oder Sicherheitsschlüssel. Dein Passwort funktioniert weiterhin.',
            'Sign in without user name and password: with your fingerprint, face, PIN or a security key. Your password keeps working.',
          )}
        </p>
        {list.loading && <Loading />}
        {list.error && (
          <Alert tone="crit" title={t('Passkeys konnten nicht geladen werden.', 'Could not load passkeys.')}>
            <p>{list.error}</p>
            <Button size="sm" onClick={() => void list.reload()}>
              {t('Erneut versuchen', 'Try again')}
            </Button>
          </Alert>
        )}
        {keys?.length === 0 && <p className="text-sm text-stone-600 dark:text-stone-400">{t('Du hast noch keinen Passkey.', 'You have no passkeys yet.')}</p>}
        {keys && keys.length > 0 && (
          <ul className="divide-y divide-stone-200 dark:divide-ora-purple/15" aria-label={t('Deine Passkeys', 'Your passkeys')}>
            {keys.map((k) => (
              <li key={k.id} className="flex items-center gap-3 py-2">
                <div className="min-w-0 flex-1 [overflow-wrap:anywhere]">
                  <p className="font-semibold">{k.name}</p>
                  <p className="text-sm text-stone-600 dark:text-stone-400">
                    {t(`Für ${k.origin}`, `For ${k.origin}`)} · {dateTime(k.createdAt, lang)}
                  </p>
                  {k.origin !== location.origin && <Badge>{t('Gilt nicht für diese Adresse', 'Not valid for this address')}</Badge>}
                </div>
                <IconButton icon="trash" label={t(`Passkey „${k.name}“ löschen`, `Delete passkey “${k.name}”`)} onClick={() => setRemoving(k)} />
              </li>
            ))}
          </ul>
        )}
        {done && <Alert tone="ok">{done}</Alert>}
        {support === 'ok' ? (
          <Button
            icon="plus"
            onClick={() => {
              setDone('')
              setCreating(true)
            }}
          >
            {t('Passkey erstellen', 'Create passkey')}
          </Button>
        ) : (
          <Alert title={t('Hier kannst du keinen Passkey erstellen', 'You cannot create a passkey here')}>{supportText(support, t)}</Alert>
        )}
        <Details summary={t('Voraussetzungen für Passkeys', 'Passkey requirements')}>
          <ul className="list-disc space-y-2 pl-5">
            <li>
              {t(
                'Öffne oraOS mit https:// und dem Namen des Servers, zum Beispiel https://oraos.local. Mit einer IP-Adresse gehen Passkeys nicht.',
                'Open oraOS with https:// and the server name, for example https://oraos.local. Passkeys do not work with an IP address.',
              )}
            </li>
            <li>
              {t(
                'Ein Passkey gilt nur für die Adresse mit Name und Port, unter der du ihn erstellt hast. Nutzt du mehrere Adressen, brauchst du für jede einen eigenen.',
                'A passkey is only valid for the address, including name and port, you created it under. If you use several addresses, you need one for each.',
              )}
            </li>
            <li>
              {t(
                'Dein Gerät muss dem Zertifikat von oraOS vertrauen. Die Browser-Warnung zu bestätigen reicht meist nicht. Richte das Zertifikat auf dem Gerät als vertrauenswürdig ein oder nutze eine eigene Domain mit gültigem Zertifikat.',
                'Your device must trust the oraOS certificate. Accepting the browser warning is usually not enough. Set up the certificate as trusted on the device or use your own domain with a valid certificate.',
              )}
            </li>
            <li>{t('Für Netzlaufwerke brauchst du weiterhin dein Passwort.', 'Network drives still need your password.')}</li>
          </ul>
        </Details>
      </div>
      {creating && (
        <CreatePasskeyDialog
          onClose={() => void close()}
          onDone={(name) => {
            void close()
            setDone(t(`Passkey „${name}“ ist eingerichtet.`, `Passkey “${name}” is set up.`))
          }}
        />
      )}
      {removing && (
        <RemovePasskeyDialog
          passkey={removing}
          onClose={() => void close()}
          onDone={() => {
            setDone(t(`Passkey „${removing.name}“ wurde gelöscht.`, `Passkey “${removing.name}” was deleted.`))
            // Der auslösende Knopf verschwindet mit dem Eintrag, der Fokus soll in der Karte bleiben.
            void close().then(() => box.current?.focus())
          }}
        />
      )}
    </Card>
  )
}

function CreatePasskeyDialog({ onClose, onDone }: { onClose: () => void; onDone: (name: string) => void }) {
  const { t } = usePrefs()
  const [name, setName] = useState('')
  const [pw, setPw] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  // Schließen bricht auch die offene Abfrage des Browsers ab.
  const prompt = useRef<AbortController | null>(null)
  useEffect(() => () => prompt.current?.abort(), [])
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    const abort = new AbortController()
    prompt.current = abort
    setBusy(true)
    setErr('')
    try {
      await createPasskey(name.trim(), pw, abort.signal)
      onDone(name.trim())
    } catch (e2) {
      setErr(passkeyError(e2, 'create', t))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      title={t('Passkey erstellen', 'Create passkey')}
      footer={
        <>
          <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button type="submit" form="passkey-create" variant="primary" busy={busy} disabled={!name.trim() || !pw}>
            {t('Weiter', 'Continue')}
          </Button>
        </>
      }
    >
      <form id="passkey-create" className="space-y-4" onSubmit={(e) => void submit(e)}>
        <TextField
          label={t('Name des Passkeys', 'Passkey name')}
          hint={t('Zum Wiedererkennen, zum Beispiel „Laptop“ oder „Sicherheitsschlüssel“.', 'To recognise it later, for example “Laptop” or “Security key”.')}
          autoComplete="off"
          maxLength={64}
          required
          data-autofocus
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <TextField label={t('Aktuelles Passwort', 'Current password')} type="password" autoComplete="current-password" required value={pw} onChange={(e) => setPw(e.target.value)} />
        <p className="text-sm text-stone-600 dark:text-stone-400">
          {t(`Danach fragt dein Browser, wo der Passkey gespeichert wird. Er gilt nur für ${location.origin}.`, `Your browser then asks where to save the passkey. It is only valid for ${location.origin}.`)}
        </p>
        <ErrorText error={err} />
      </form>
    </Modal>
  )
}

function RemovePasskeyDialog({ passkey, onClose, onDone }: { passkey: Passkey; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [pw, setPw] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setErr('')
    try {
      await api.post('/auth/passkeys/remove', { id: passkey.id, password: pw } satisfies S['PasskeyRemove'])
      onDone()
    } catch (e2) {
      setErr(errorText(e2))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t(`Passkey „${passkey.name}“ löschen?`, `Delete passkey “${passkey.name}”?`)}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button type="submit" form="passkey-remove" variant="danger" icon="trash" busy={busy} disabled={!pw}>
            {t('Löschen', 'Delete')}
          </Button>
        </>
      }
    >
      <form id="passkey-remove" className="space-y-4" onSubmit={(e) => void submit(e)}>
        <p>
          {t(
            `Du kannst dich damit nicht mehr bei ${passkey.origin} anmelden. Andere Sitzungen mit diesem Passkey enden sofort. Den Eintrag in deinem Gerät oder Passwort-Manager musst du dort selbst löschen.`,
            `You can no longer use it to sign in to ${passkey.origin}. Other sessions using this passkey end immediately. You have to delete the entry on your device or in your password manager yourself.`,
          )}
        </p>
        <TextField label={t('Aktuelles Passwort', 'Current password')} type="password" autoComplete="current-password" required data-autofocus value={pw} onChange={(e) => setPw(e.target.value)} />
        <ErrorText error={err} />
      </form>
    </Modal>
  )
}
