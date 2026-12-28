// Einrichtungs-Assistent nach dem ersten Anmelden: Name, Zeitzone, nächste Schritte.
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { api, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { navigate } from '../lib/router'
import { appForPath } from '../lib/apps'
import { Button, ErrorText, Field, Loading, Select, TextField } from '../components/ui'
import { AppTile } from '../components/AppIcon'
import { Icon } from '../components/icons'
import { Arc, AuthFrame } from './Auth'

export function WelcomePage({ info, onDone }: { info: S['SystemInfo']; onDone: () => void }) {
  const { t } = usePrefs()
  const tz = useApi<{ timezones: string[] }>('/system/timezones')
  const [hostname, setHostname] = useState(info.hostname)
  const [timezone, setTimezone] = useState(info.timezone || 'Europe/Berlin')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [step, setStep] = useState<1 | 2>(1)
  const heading = useRef<HTMLHeadingElement>(null)
  // Mit dem Formular verschwindet auch der Fokus: beim zweiten Schritt auf die neue Überschrift setzen.
  useEffect(() => {
    if (step === 2) heading.current?.focus()
  }, [step])

  const save = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await api.put<S['SystemInfo']>('/system/settings', { hostname: hostname.trim(), timezone })
      setStep(2)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const finish = async (to: string) => {
    try {
      await api.put('/system/settings', { wizardDone: true })
    } catch {
      // nicht kritisch – Assistent erscheint dann beim nächsten Mal erneut
    }
    onDone()
    navigate(to)
  }

  const next: { title: string; text: string; to: string }[] = [
    {
      title: t('Geführte Einrichtung', 'Guided setup'),
      text: t('NAS, Medienserver oder Smart Home auswählen.', 'Choose NAS, media server or smart home.'),
      to: '/system?tab=setup',
    },
    {
      title: t('Speicher anlegen', 'Create storage'),
      text: t('Festplatten zu einem sicheren Speicher zusammenfassen.', 'Combine disks into safe storage.'),
      to: '/storage',
    },
    {
      title: t('Ordner freigeben', 'Share a folder'),
      text: t('Ordner für Windows, Mac und Handy erreichbar machen.', 'Make folders reachable from Windows, Mac and phones.'),
      to: '/shares',
    },
    { title: t('Apps installieren', 'Install apps'), text: t('Fotos, Filme, Passwörter und mehr.', 'Photos, movies, passwords and more.'), to: '/apps' },
    { title: t('Benutzer einladen', 'Add people'), text: t('Eigene Konten für die Familie anlegen.', 'Create accounts for your family.'), to: '/accounts' },
  ]

  const steps = [t('Grundeinstellungen', 'Basics'), t('Loslegen', 'Get started')]

  return (
    <AuthFrame
      wide
      labelledBy="welcome-title"
      stage={
        <div className="auth-stage">
          <Arc value={step / 2} />
          <span className="auth-name" aria-hidden="true">
            {hostname || 'oraos'}
          </span>
          <ol className="auth-steps" aria-label={t('Fortschritt', 'Progress')}>
            {steps.map((label, i) => (
              <li key={label} aria-current={step === i + 1 ? 'step' : undefined}>
                {step > i + 1 && <Icon name="check" className="size-4" />}
                {label}
                {step > i + 1 && <span className="sr-only">{t('erledigt', 'done')}</span>}
              </li>
            ))}
          </ol>
        </div>
      }
    >
      <div key={step} className="auth-step">
        <p className="mb-1 text-sm text-stone-600 dark:text-stone-400">{t(`oraOS einrichten, Schritt ${step} von 2`, `Set up oraOS, step ${step} of 2`)}</p>
        <h1 ref={heading} tabIndex={-1} id="welcome-title" className="ora-title text-2xl font-bold outline-none focus-visible:shadow-none sm:text-3xl">
          {step === 1 ? t('Fast geschafft!', 'Almost done!') : t('Dein Server ist bereit', 'Your server is ready')}
        </h1>
        <p className="mt-1 mb-6 text-stone-600 dark:text-stone-400">
          {step === 1 ? t('Noch zwei kurze Angaben, dann ist dein Server bereit.', 'Two quick settings and your server is ready.') : t('Womit möchtest du anfangen?', 'Where do you want to start?')}
        </p>
        {step === 1 ? (
          <form onSubmit={save} className="auth-form space-y-5" data-failed={error ? '' : undefined}>
            <TextField
              label={t('Name des Servers', 'Server name')}
              value={hostname}
              onChange={(e) => setHostname(e.target.value.toLowerCase())}
              hint={t(`So erscheint er im Netzwerk, z. B. ${hostname || 'oraos'}.local`, `This is how it appears on the network, e.g. ${hostname || 'oraos'}.local`)}
              pattern="[a-z0-9]([a-z0-9\-]{0,61}[a-z0-9])?"
              title={t('Kleinbuchstaben, Ziffern und Bindestriche', 'Lowercase letters, digits and hyphens')}
              required
            />
            <Field label={t('Zeitzone', 'Time zone')} htmlFor="tz">
              {tz.loading ? (
                <Loading />
              ) : (
                <Select id="tz" value={timezone} onChange={(e) => setTimezone(e.target.value)}>
                  {(tz.data?.timezones ?? [timezone]).map((z) => (
                    <option key={z} value={z}>
                      {z.replaceAll('_', ' ')}
                    </option>
                  ))}
                </Select>
              )}
            </Field>
            <ErrorText error={error} />
            <div className="flex flex-wrap justify-between gap-2 pt-2">
              <Button variant="ghost" onClick={() => void finish('/')}>
                {t('Später', 'Later')}
              </Button>
              <Button type="submit" variant="primary" busy={busy}>
                {t('Weiter', 'Continue')}
              </Button>
            </div>
          </form>
        ) : (
          <>
            <ul className="auth-next">
              {next.map((n) => {
                const app = appForPath(n.to.split('?')[0], true)
                return (
                  <li key={n.to}>
                    <button type="button" onClick={() => void finish(n.to)} className="auth-row ora-press">
                      {app && <AppTile app={app} />}
                      <span className="min-w-0 flex-1">
                        <span className="block font-semibold">{n.title}</span>
                        <span className="text-sm text-stone-600 dark:text-stone-400">{n.text}</span>
                      </span>
                      <Icon name="chevron" className="size-5 shrink-0" />
                    </button>
                  </li>
                )
              })}
            </ul>
            <div className="mt-6 flex justify-end">
              <Button variant="secondary" onClick={() => void finish('/')}>
                {t('Zum Schreibtisch', 'Go to desktop')}
              </Button>
            </div>
          </>
        )}
      </div>
    </AuthFrame>
  )
}
