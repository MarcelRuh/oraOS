// Erste Einrichtung und Anmeldung (Sperrbildschirm).
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { api, ApiError, errorText, type S } from '../api/client'
import { usePrefs } from '../lib/prefs'
import { Alert, Button, Details, ErrorText, TextField, Toggle } from '../components/ui'
import { Icon } from '../components/icons'
import { Logo, Wallpaper } from '../components/Screen'
import { clock, longDate, useNow } from '../lib/useNow'
import { loginWithPasskey, passkeyError, passkeySupport, supportText } from './passkeys'
import './auth.css'

// Bogen über dem Horizont, von links (0) nach rechts (1) gefüllt. Reine Darstellung:
// Was er zeigt, steht immer auch als Text oder Eingabefeld daneben.
export function Arc({ value, hours }: { value: number; hours?: boolean }) {
  const id = useId()
  const lit = Math.min(1, Math.max(0, value))
  const at = (share: number, radius: number) => ({
    x: +(200 - radius * Math.cos(Math.PI * share)).toFixed(2),
    y: +(200 - radius * Math.sin(Math.PI * share)).toFixed(2),
  })
  const point = at(lit, 190)
  const path = 'M10 200A190 190 0 0 1 390 200'
  const dash = `${(lit * 1000).toFixed(1)} 1000`
  return (
    <svg viewBox="0 0 400 212" className="auth-arc" aria-hidden="true" focusable="false">
      <defs>
        <linearGradient id={`${id}-line`} gradientUnits="userSpaceOnUse" x1="10" x2="390" y1="0" y2="0">
          <stop offset="0" />
          <stop offset="0.55" />
          <stop offset="1" />
        </linearGradient>
        <linearGradient id={`${id}-ground`} gradientUnits="userSpaceOnUse" x1="-20" x2="420" y1="0" y2="0">
          <stop offset="0" stopOpacity="0" />
          <stop offset="0.5" stopOpacity="0.8" />
          <stop offset="1" stopOpacity="0" />
        </linearGradient>
        <radialGradient id={`${id}-glow`}>
          <stop offset="0" stopOpacity="0.5" />
          <stop offset="0.4" stopOpacity="0.16" />
          <stop offset="1" stopOpacity="0" />
        </radialGradient>
      </defs>
      <path d={path} className="auth-track" />
      <path d="M-20 200H420" stroke={`url(#${id}-ground)`} />
      {hours && (
        <>
          <path d="M21 200A179 179 0 0 1 379 200" pathLength={24} strokeDasharray="0.05 0.95" className="auth-ticks" />
          {[6, 12, 18].map((hour) => (
            <text key={hour} {...at(hour / 24, 162)} textAnchor="middle" dominantBaseline="central" className="auth-hour">
              {hour}
            </text>
          ))}
        </>
      )}
      {lit > 0 && (
        <>
          <path d={path} pathLength={1000} strokeDasharray={dash} stroke={`url(#${id}-line)`} className="auth-lit auth-lit-soft" />
          <path d={path} pathLength={1000} strokeDasharray={dash} stroke={`url(#${id}-line)`} className="auth-lit" />
        </>
      )}
      {/* neuer Schlüssel je Fortschritt: der Punkt leuchtet am neuen Ort auf, statt quer durchs Bild zu wandern */}
      <g key={hours ? 'now' : lit} className="auth-point">
        <circle cx={point.x} cy={point.y} r="58" fill={`url(#${id}-glow)`} />
        <circle cx={point.x} cy={point.y} r="5" className="auth-dot" />
      </g>
    </svg>
  )
}

// Gemeinsamer Rahmen: Hintergrundbild, Marke, Bogen (stage) und die Karte mit dem Formular.
export function AuthFrame({ stage, action, wide, labelledBy, children }: { stage: ReactNode; action?: ReactNode; wide?: boolean; labelledBy?: string; children: ReactNode }) {
  return (
    <Wallpaper className="auth-screen flex flex-col">
      <header className="flex min-h-19 items-center justify-between gap-3 px-4 py-4 sm:px-8 sm:py-6">
        <div className="flex items-center gap-2.5">
          <Logo className="size-9" />
          <span className="ora-logo text-xl">oraOS</span>
        </div>
        {action}
      </header>
      <main className="auth-main" data-wide={wide || undefined} aria-labelledby={labelledBy}>
        {stage}
        <div className="auth-card">{children}</div>
      </main>
    </Wallpaper>
  )
}

function LanguageButton() {
  const { t, lang, setLang } = usePrefs()
  return (
    <button
      type="button"
      onClick={() => setLang(lang === 'de' ? 'en' : 'de')}
      className="glass ora-press inline-flex h-11 items-center gap-1.5 rounded-md px-4 text-sm font-medium"
      aria-label={t('Sprache wechseln – English', 'Change language – Deutsch')}
    >
      <Icon name="globe" className="size-4" />
      {lang === 'de' ? 'English' : 'Deutsch'}
    </button>
  )
}

function Heading({ title, subtitle }: { title: string; subtitle: string }) {
  return (
    <div className="mb-6">
      <h1 className="ora-title text-2xl font-bold sm:text-3xl">{title}</h1>
      <p className="mt-1 text-stone-600 dark:text-stone-400">{subtitle}</p>
    </div>
  )
}

// Uhr des Sperrbildschirms: Der Bogen zeigt, wie weit der Tag ist.
function Clock() {
  const { lang } = usePrefs()
  const now = useNow()
  return (
    <time dateTime={now.toISOString()} className="auth-stage">
      <Arc value={(now.getHours() * 60 + now.getMinutes()) / 1440} hours />
      <span className="auth-now">{clock(now, lang)}</span>
      <span className="auth-date">{longDate(now, lang)}</span>
    </time>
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

  const ready = [code, name, !tooShort, pw2 && pw === pw2].filter(Boolean).length

  return (
    <AuthFrame
      action={<LanguageButton />}
      stage={
        <div className="auth-stage" data-large-only aria-hidden="true">
          <Arc value={ready / 4} />
          <span className="auth-mark">
            <Logo className="size-28" />
          </span>
        </div>
      }
    >
      <Heading title={t('Willkommen bei oraOS', 'Welcome to oraOS')} subtitle={t('Lege jetzt dein Administrator-Konto an.', 'Create your administrator account now.')} />
      <form onSubmit={submit} className="auth-form space-y-4" data-failed={error ? '' : undefined}>
        <Alert tone="info">
          {t(
            'Den Einrichtungs-Code zeigt der Server auf seinem Bildschirm an. Alternativ: ',
            'The server shows the setup code on its screen. Alternatively: ',
          )}
          <code className="font-mono wrap-anywhere">sudo cat /var/lib/oraos/setup-code</code>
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
  const form = useRef<HTMLFormElement>(null)
  useEffect(() => () => prompt.current?.abort(), [])

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy('password')
    setError('')
    try {
      onDone(await api.post<S['Session']>('/auth/login', { name: name.trim(), password: pw, remember }))
    } catch (err) {
      setError(err instanceof ApiError && err.code === 'login_failed' ? t('Name oder Passwort falsch.', 'Incorrect username or password.') : errorText(err))
      setPw('')
      // Der gesperrte Knopf hat den Fokus verloren; weiter geht es beim Passwort.
      form.current?.querySelector<HTMLInputElement>('input[type=password]')?.focus()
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
    <AuthFrame action={<LanguageButton />} stage={<Clock />}>
      <Heading title={t('Anmelden', 'Sign in')} subtitle={t('Melde dich mit deinem oraOS-Konto an.', 'Sign in with your oraOS account.')} />
      <form ref={form} onSubmit={submit} className="auth-form space-y-4" data-failed={error ? '' : undefined}>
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
