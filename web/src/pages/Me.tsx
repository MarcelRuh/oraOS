// Mein Konto: Passwort ändern, Sprache und Farbschema.
import { useState, type FormEvent } from 'react'
import { api, errorText } from '../api/client'
import { usePrefs, type Lang, type Theme } from '../lib/prefs'
import { useSession } from '../lib/session'
import { Alert, Badge, Button, Card, ErrorText, Field, PageHeader, Select, TextField } from '../components/ui'

export function MePage() {
  const { t, lang, setLang, theme, setTheme } = usePrefs()
  const { user, isAdmin } = useSession()
  const [cur, setCur] = useState('')
  const [pw, setPw] = useState('')
  const [pw2, setPw2] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [ok, setOk] = useState(false)

  const tooShort = [...pw].length < 10

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (tooShort || pw !== pw2) return
    setBusy(true)
    setErr('')
    setOk(false)
    try {
      await api.put('/auth/password', { current: cur, new: pw })
      setOk(true)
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
      <PageHeader title={t('Mein Konto', 'My account')} subtitle={t('Passwort und Darstellung', 'Password and appearance')} />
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
            {ok && <Alert tone="ok">{t('Passwort geändert. Andere Anmeldungen wurden abgemeldet.', 'Password changed. Other sessions were signed out.')}</Alert>}
            <ErrorText error={err} />
            <Button type="submit" variant="primary" busy={busy} disabled={!cur || tooShort || pw !== pw2}>
              {t('Passwort ändern', 'Change password')}
            </Button>
          </form>
        </Card>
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
            <p className="text-sm text-stone-500">{t('Wird nur in diesem Browser gespeichert.', 'Stored in this browser only.')}</p>
          </div>
        </Card>
      </div>
    </>
  )
}
