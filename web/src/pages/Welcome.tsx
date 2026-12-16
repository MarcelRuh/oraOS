// Einrichtungs-Assistent nach dem ersten Anmelden: Name, Zeitzone, nächste Schritte.
import { useState, type FormEvent } from 'react'
import { api, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { navigate } from '../lib/router'
import { appForPath } from '../lib/apps'
import { Button, ErrorText, Field, Loading, Select, TextField, cx } from '../components/ui'
import { AppTile } from '../components/AppIcon'
import { Icon } from '../components/icons'
import { Logo, Wallpaper } from '../components/Screen'

export function WelcomePage({ info, onDone }: { info: S['SystemInfo']; onDone: () => void }) {
  const { t } = usePrefs()
  const tz = useApi<{ timezones: string[] }>('/system/timezones')
  const [hostname, setHostname] = useState(info.hostname)
  const [timezone, setTimezone] = useState(info.timezone || 'Europe/Berlin')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [step, setStep] = useState<1 | 2>(1)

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
    <Wallpaper className="flex flex-col items-center justify-center p-3 sm:p-6">
      <main
        aria-labelledby="welcome-title"
        className="glass-strong flex w-full max-w-3xl animate-window-in flex-col overflow-hidden rounded-xl"
      >
        <div className="ora-fill-3 h-0.5" />
        <header className="flex h-13 items-center gap-3 border-b border-stone-900/5 px-4 select-none dark:border-ora-purple/15 dark:bg-black/20">
          <Logo className="size-6" />
          <p className="flex-1 truncate font-display text-xs tracking-[0.18em] uppercase">{t('oraOS einrichten', 'Set up oraOS')}</p>
          <ol className="flex items-center gap-1.5" aria-label={t('Fortschritt', 'Progress')}>
            {steps.map((label, i) => (
              <li key={label} className="flex items-center gap-1.5 text-xs font-semibold">
                <span
                  aria-current={step === i + 1 ? 'step' : undefined}
                  className={cx(
                    'grid size-6 place-items-center rounded-sm font-mono',
                    step > i + 1 ? 'bg-ora-green text-ink' : step === i + 1 ? 'ora-fill text-white shadow-[0_0_12px_rgb(255_0_110/0.5)]' : 'bg-stone-900/10 dark:bg-ora-purple/20',
                  )}
                >
                  {step > i + 1 ? <Icon name="check" className="size-3.5" /> : i + 1}
                </span>
                <span className="hidden sm:inline">{label}</span>
              </li>
            ))}
          </ol>
        </header>
        <div className="bg-stone-100/70 p-5 sm:p-8 dark:bg-ink/55">
          <p className="ora-kicker mb-1">{t(`Schritt ${step} von 2`, `Step ${step} of 2`)}</p>
          <h1 id="welcome-title" className="ora-title text-2xl font-bold sm:text-3xl">
            {step === 1 ? t('Fast geschafft!', 'Almost done!') : t('Dein Server ist bereit', 'Your server is ready')}
          </h1>
          <p className="mt-1 mb-6 text-stone-600 dark:text-stone-400">
            {step === 1 ? t('Noch zwei kurze Angaben, dann ist dein Server bereit.', 'Two quick settings and your server is ready.') : t('Womit möchtest du anfangen?', 'Where do you want to start?')}
          </p>
          {step === 1 ? (
            <form onSubmit={save} className="space-y-5">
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
            <div className="grid gap-3 sm:grid-cols-2">
              {next.map((n) => {
                const app = appForPath(n.to, true)
                return (
                  <button
                    key={n.to}
                    type="button"
                    onClick={() => void finish(n.to)}
                    className="ora-press flex items-center gap-4 rounded-lg bg-white/70 p-4 text-left shadow-sm ring-1 ring-stone-900/5 transition hover:ring-brand-500 dark:bg-card/80 dark:ring-ora-purple/20 dark:hover:shadow-[0_0_20px_-6px_rgb(255_0_110/0.6)]"
                  >
                    {app && <AppTile app={app} />}
                    <span className="min-w-0">
                      <span className="block font-semibold">{n.title}</span>
                      <span className="text-sm text-stone-600 dark:text-stone-400">{n.text}</span>
                    </span>
                  </button>
                )
              })}
              <div className="flex justify-end pt-2 sm:col-span-2">
                <Button variant="secondary" onClick={() => void finish('/')}>
                  {t('Zum Schreibtisch', 'Go to desktop')}
                </Button>
              </div>
            </div>
          )}
        </div>
      </main>
    </Wallpaper>
  )
}
