// Erste Einrichtung und Anmeldung (Sperrbildschirm).
import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { api, errorText, type S } from '../api/client'
import { usePrefs } from '../lib/prefs'
import { Alert, Button, Details, ErrorText, TextField, Toggle } from '../components/ui'
import { Icon } from '../components/icons'
import { AppTile } from '../components/AppIcon'
import { Logo, Wallpaper } from '../components/Screen'
import { clock, longDate, useNow } from '../lib/useNow'
import { loginWithPasskey, passkeyError, passkeySupport, supportText } from './passkeys'

// Sperrbildschirm-Rahmen: Hintergrundbild, große Uhr und eine Glas-Karte für das Formular.
function AuthFrame({ title, subtitle, children, showClock }: { title: string; subtitle: string; children: ReactNode; showClock?: boolean }) {
  const { t, lang, setLang } = usePrefs()
  const now = useNow()
  return (
    <Wallpaper className="flex flex-col">
      <header className="flex items-center justify-between gap-3 p-4 sm:p-6">
        <div className="flex items-center gap-2.5">
          <Logo className="size-9 drop-shadow-[0_0_10px_rgb(255_0_110/0.5)]" />
          <span className="ora-logo text-xl">oraOS</span>
        </div>
        <button
          type="button"
          onClick={() => setLang(lang === 'de' ? 'en' : 'de')}
          className="glass ora-press inline-flex h-10 items-center gap-1.5 rounded-md px-4 text-sm font-semibold"
          aria-label={t('Sprache wechseln – English', 'Change language – Deutsch')}
        >
          <Icon name="globe" className="size-4" />
          {lang === 'de' ? 'English' : 'Deutsch'}
        </button>
      </header>
      <main className="flex flex-1 flex-col items-center justify-center px-4 pb-12">
        {showClock && (
          <time dateTime={now.toISOString()} className="mb-8 flex animate-fade-in flex-col items-center text-center">
            <span className="ora-gradient-text font-display text-6xl font-bold tracking-tight tabular-nums sm:text-7xl">{clock(now, lang)}</span>
            <span className="ora-kicker mt-3">{longDate(now, lang)}</span>
          </time>
        )}
        <div className="glass-strong relative w-full max-w-md animate-window-in overflow-hidden rounded-xl p-6 sm:p-8">
          <div className="ora-fill-3 absolute inset-x-0 top-0 h-0.5" />
          <div className="mb-6 flex items-center gap-4">
            <AppTile app={{ icon: 'lock', tile: 'brand' }} />
            <div className="min-w-0">
              <p className="ora-kicker mb-1">oraOS</p>
              <h1 className="ora-title text-2xl font-bold">{title}</h1>
              <p className="text-stone-600 dark:text-stone-400">{subtitle}</p>
            </div>
          </div>
          {children}
        </div>
      </main>
    </Wallpaper>
  )
}

export function SetupPage({ onDone }: { onDone: (s: S['Session']) => void }) {
  const { t } = usePrefs()
  const [code, setCode] = useState('')
  const [name, setName] = useState('admin')
  const [pw, setPw] = useState('')
  const [pw2, setPw2] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const mismatch = pw2 !== '' && pw !== pw2
  const tooShort = [...pw].length < 10
  const short = pw !== '' && tooShort

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (pw !== pw2 || tooShort) return
    setBusy(true)
    setError('')
    try {
      onDone(await api.post<S['Session']>('/setup', { code: code.trim().split(/\s+/)[0] ?? '', name: name.trim(), password: pw }))
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <AuthFrame title={t('Willkommen bei oraOS', 'Welcome to oraOS')} subtitle={t('Lege jetzt dein Administrator-Konto an.', 'Create your administrator account now.')}>
      <form onSubmit={submit} className="space-y-4">
        <Alert tone="info">
          {t(
            'Den Einrichtungs-Code zeigt der Server auf seinem Bildschirm an. Alternativ: ',
            'The server shows the setup code on its screen. Alternatively: ',
          )}
          <code className="font-mono">sudo cat /var/lib/oraos/setup-code</code>
        </Alert>
        <TextField
          label={t('Einrichtungs-Code', 'Setup code')}
          value={code}
          onChange={(e) => setCode(e.target.value)}
          placeholder="ABCD-EFGH"
          autoComplete="one-time-code"
          spellCheck={false}
          required
          autoFocus
        />
        <TextField label={t('Benutzername', 'User name')} value={name} onChange={(e) => setName(e.target.value)} autoComplete="username" required />
        <TextField
          label={t('Passwort', 'Password')}
          type="password"
          value={pw}
          onChange={(e) => setPw(e.target.value)}
          autoComplete="new-password"
          hint={t('Mindestens 10 Zeichen. Ein ganzer Satz ist leicht zu merken und sicher.', 'At least 10 characters. A whole sentence is easy to remember and safe.')}
          error={short ? t('Bitte mindestens 10 Zeichen.', 'Please use at least 10 characters.') : undefined}
          required
        />
        <TextField
          label={t('Passwort wiederholen', 'Repeat password')}
          type="password"
          value={pw2}
          onChange={(e) => setPw2(e.target.value)}
          autoComplete="new-password"
          error={mismatch ? t('Die Passwörter sind nicht gleich.', 'The passwords do not match.') : undefined}
          required
        />
        <ErrorText error={error} />
        <Button type="submit" variant="primary" className="w-full" busy={busy} disabled={!code || !name || tooShort || pw !== pw2}>
          {t('Konto anlegen', 'Create account')}
        </Button>
      </form>
    </AuthFrame>
  )
}

export function LoginPage({ onDone }: { onDone: (s: S['Session']) => void }) {
  const { t } = usePrefs()
  const [name, setName] = useState('')
  const [pw, setPw] = useState('')
  const [remember, setRemember] = useState(false)
  const [busy, setBusy] = useState<'' | 'password' | 'passkey'>('')
  const [error, setError] = useState('')
  const support = passkeySupport()
  const prompt = useRef<AbortController | null>(null)
  useEffect(() => () => prompt.current?.abort(), [])

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy('password')
    setError('')
    try {
      onDone(await api.post<S['Session']>('/auth/login', { name: name.trim(), password: pw, remember }))
    } catch (err) {
      setError(errorText(err))
      setPw('')
    } finally {
      setBusy('')
    }
  }

  const passkey = async () => {
    const abort = new AbortController()
    prompt.current = abort
    setBusy('passkey')
    setError('')
    try {
      onDone(await loginWithPasskey(remember, abort.signal))
    } catch (err) {
      setError(passkeyError(err, 'login', t))
    } finally {
      setBusy('')
    }
  }

  return (
    <AuthFrame showClock title={t('Anmelden', 'Sign in')} subtitle={t('Melde dich mit deinem oraOS-Konto an.', 'Sign in with your oraOS account.')}>
      <form onSubmit={submit} className="space-y-4">
        <TextField label={t('Benutzername', 'User name')} value={name} onChange={(e) => setName(e.target.value)} autoComplete="username" required autoFocus />
        <TextField label={t('Passwort', 'Password')} type="password" value={pw} onChange={(e) => setPw(e.target.value)} autoComplete="current-password" required />
        <Toggle checked={remember} onChange={setRemember} label={t('Angemeldet bleiben', 'Stay signed in')} hint={t('Nur auf eigenen Geräten verwenden.', 'Only use on your own devices.')} />
        <ErrorText error={error} />
        <Button type="submit" variant="primary" className="w-full" busy={busy === 'password'} disabled={!name || !pw || !!busy}>
          {t('Anmelden', 'Sign in')}
        </Button>
        {support === 'ok' ? (
          <>
            <p className="flex items-center gap-3 text-sm text-stone-600 before:h-px before:flex-1 before:bg-stone-300 after:h-px after:flex-1 after:bg-stone-300 dark:text-stone-400 dark:before:bg-ora-purple/30 dark:after:bg-ora-purple/30">
              {t('oder', 'or')}
            </p>
            <Button icon="key" className="w-full" busy={busy === 'passkey'} disabled={!!busy} onClick={() => void passkey()}>
              {t('Mit Passkey anmelden', 'Sign in with a passkey')}
            </Button>
          </>
        ) : (
          <Details summary={t('Passkeys sind hier nicht möglich', 'Passkeys are not available here')}>
            <p>
              {supportText(support, t)} {t('Mit dem Passwort kannst du dich weiterhin anmelden.', 'You can still sign in with your password.')}
            </p>
          </Details>
        )}
      </form>
    </AuthFrame>
  )
}
