// Einstieg der Installer-Oberfläche: Info laden, Fernzugriff anmelden,
// danach Assistent oder Fortschritt – je nach Stand der Installation.
import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { usePrefs } from '../lib/prefs'
import { Alert, Button, Field, Input } from '../components/ui'
import { BootScreen, MessageScreen } from '../components/Screen'
import { install, installErrorText, InstallError, onUnauthorized, type Info, type Status } from './api'
import { Frame, Window } from './parts'
import { Wizard } from './Wizard'
import { Progress } from './Progress'

export function InstallerApp() {
  const { t } = usePrefs()
  const [info, setInfo] = useState<Info | null>(null)
  const [status, setStatus] = useState<Status | null>(null)
  // Rohfehler – übersetzt wird erst beim Anzeigen (Sprachwechsel lädt nicht neu).
  const [error, setError] = useState<unknown>(null)
  const [needLogin, setNeedLogin] = useState(false)

  const [loggingOut, setLoggingOut] = useState(false)
  const [logoutError, setLogoutError] = useState<unknown>(null)

  const load = useCallback(async () => {
    setError(null)
    setStatus(null)
    try {
      const i = await install.info()
      setInfo(i)
      if (!i.local && !i.authenticated) {
        setNeedLogin(true)
        return
      }
      setNeedLogin(false)
      setStatus(await install.status())
    } catch (e) {
      if (e instanceof InstallError && e.code === 'unauthenticated') return
      setError(e)
    }
  }, [])

  useEffect(() => {
    onUnauthorized(() => setNeedLogin(true))
    return () => onUnauthorized(null)
  }, [])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load()
  }, [load])

  const errorText = error ? installErrorText(error, t) : ''
  if (errorText && !info) {
    return (
      <MessageScreen
        title={t('Installer nicht erreichbar', 'Installer not reachable')}
        actions={
          <Button variant="primary" icon="refresh" onClick={() => void load()}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        }
      >
        {errorText}
      </MessageScreen>
    )
  }
  if (!info) return <BootScreen />

  const logout =
    !info.local && !needLogin ? (
      <Button
        variant="ghost"
        icon="logout"
        aria-label={t('Abmelden', 'Sign out')}
        className="glass h-10"
        busy={loggingOut}
        onClick={() => {
          setLoggingOut(true)
          setLogoutError(null)
          void install.logout().then(() => {
            setStatus(null)
            setNeedLogin(true)
          }).catch(setLogoutError).finally(() => setLoggingOut(false))
        }}
      >
        <span className="hidden sm:inline">{t('Abmelden', 'Sign out')}</span>
      </Button>
    ) : undefined

  return (
    <Frame version={info.version} actions={logout}>
      {logoutError != null && !needLogin && <Alert tone="crit">{installErrorText(logoutError, t)}</Alert>}
      {needLogin ? (
        <CodeLogin onDone={load} />
      ) : errorText ? (
        <Window icon="alert" tile="amber" kicker={t('Installation', 'Setup')} title={t('Verbindung unterbrochen', 'Connection lost')}>
          <Alert tone="crit">{errorText}</Alert>
          <div className="mt-5 flex justify-end">
            <Button variant="primary" icon="refresh" onClick={() => void load()}>
              {t('Erneut versuchen', 'Try again')}
            </Button>
          </div>
        </Window>
      ) : !status ? (
        <BootPanel />
      ) : status.phase === 'idle' ? (
        <Wizard info={info} onStarted={setStatus} />
      ) : (
        <Progress info={info} initial={status} />
      )}
    </Frame>
  )
}

function BootPanel() {
  const { t } = usePrefs()
  return (
    <div className="h-1 w-52 overflow-hidden rounded-full bg-stone-900/10 dark:bg-white/[0.06]" role="status">
      <span className="sr-only">{t('Wird geladen …', 'Loading…')}</span>
      <div className="ora-fill-3 h-full w-2/5 animate-boot rounded-full" />
    </div>
  )
}

// Anmeldung per Zugangscode, wenn der Installer aus dem Netz geöffnet wird.
function CodeLogin({ onDone }: { onDone: () => Promise<void> }) {
  const { t } = usePrefs()
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (busy || !code.trim()) return
    setBusy(true)
    setError('')
    try {
      await install.login(code)
      await onDone()
    } catch (err) {
      if (err instanceof InstallError && err.code === 'bad_code') {
        setError(t('Der Zugangscode stimmt nicht.', 'The access code is wrong.'))
      } else if (err instanceof InstallError && err.code === 'rate_limited') {
        const s = err.retryAfter ?? 60
        setError(t(`Zu viele Versuche. Bitte in ${s} Sekunden erneut versuchen.`, `Too many attempts. Please try again in ${s} seconds.`))
      } else if (err instanceof InstallError && err.code === 'remote_disabled') {
        setError(t('Der Fernzugriff ist ausgeschaltet. Bitte direkt am Gerät installieren.', 'Remote access is disabled. Please install on the device itself.'))
      } else {
        setError(installErrorText(err, t))
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <Window
      icon="lock"
      kicker={t('Fernzugriff', 'Remote access')}
      title={t('Zugangscode eingeben', 'Enter access code')}
      subtitle={t('Der Code steht am Bildschirm des Geräts.', 'The code is shown on the device’s screen.')}
    >
      <form onSubmit={(e) => void submit(e)} className="space-y-5">
        {error && <Alert tone="crit">{error}</Alert>}
        <Field label={t('Zugangscode', 'Access code')} htmlFor="install-code" hint={t('Groß-/Kleinschreibung und Bindestrich sind egal.', 'Case and dash don’t matter.')}>
          <Input
            id="install-code"
            value={code}
            onChange={(e) => setCode(e.target.value.toUpperCase())}
            autoComplete="one-time-code"
            autoCapitalize="characters"
            spellCheck={false}
            maxLength={16}
            placeholder="XXXX-XXXX"
            className="text-center font-mono text-2xl tracking-[0.2em]"
            autoFocus
            required
          />
        </Field>
        <Button type="submit" variant="primary" icon="key" busy={busy} className="w-full">
          {t('Weiter', 'Continue')}
        </Button>
      </form>
    </Window>
  )
}
