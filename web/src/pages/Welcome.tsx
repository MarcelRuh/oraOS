// Einrichtungs-Assistent nach dem ersten Anmelden: Name, Zeitzone, nächste Schritte.
import { useState, type FormEvent } from 'react'
import { api, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { navigate } from '../lib/router'
import { Button, Card, ErrorText, Field, Loading, PageHeader, Select, TextField } from '../components/ui'
import { Icon, type IconName } from '../components/icons'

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

  const next: { icon: IconName; title: string; text: string; to: string }[] = [
    {
      icon: 'storage',
      title: t('Speicher anlegen', 'Create storage'),
      text: t('Festplatten zu einem sicheren Speicher zusammenfassen.', 'Combine disks into safe storage.'),
      to: '/storage',
    },
    {
      icon: 'share',
      title: t('Ordner freigeben', 'Share a folder'),
      text: t('Ordner für Windows, Mac und Handy erreichbar machen.', 'Make folders reachable from Windows, Mac and phones.'),
      to: '/shares',
    },
    { icon: 'apps', title: t('Apps installieren', 'Install apps'), text: t('Fotos, Filme, Passwörter und mehr.', 'Photos, movies, passwords and more.'), to: '/apps' },
    { icon: 'users', title: t('Benutzer einladen', 'Add people'), text: t('Eigene Konten für die Familie anlegen.', 'Create accounts for your family.'), to: '/accounts' },
  ]

  return (
    <div className="mx-auto max-w-3xl">
      <PageHeader
        title={t('Fast geschafft!', 'Almost done!')}
        subtitle={step === 1 ? t('Noch zwei kurze Angaben, dann ist dein Server bereit.', 'Two quick settings and your server is ready.') : t('Dein Server ist bereit. Womit möchtest du anfangen?', 'Your server is ready. Where do you want to start?')}
      />
      {step === 1 ? (
        <Card>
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
            <div className="flex flex-wrap justify-between gap-2">
              <Button variant="ghost" onClick={() => void finish('/')}>
                {t('Später', 'Later')}
              </Button>
              <Button type="submit" variant="primary" busy={busy}>
                {t('Weiter', 'Continue')}
              </Button>
            </div>
          </form>
        </Card>
      ) : (
        <div className="grid gap-4 sm:grid-cols-2">
          {next.map((n) => (
            <button
              key={n.to}
              type="button"
              onClick={() => void finish(n.to)}
              className="flex items-start gap-4 rounded-2xl bg-white p-6 text-left shadow-sm ring-1 ring-stone-200 transition hover:ring-brand-500 dark:bg-stone-900 dark:ring-stone-800"
            >
              <span className="rounded-xl bg-brand-50 p-3 text-brand-700 dark:bg-brand-950 dark:text-brand-300">
                <Icon name={n.icon} className="size-6" />
              </span>
              <span>
                <span className="block text-lg font-semibold">{n.title}</span>
                <span className="text-stone-600 dark:text-stone-400">{n.text}</span>
              </span>
            </button>
          ))}
          <div className="sm:col-span-2">
            <Button variant="ghost" onClick={() => void finish('/')}>
              {t('Zur Übersicht', 'Go to overview')}
            </Button>
          </div>
        </div>
      )}
    </div>
  )
}
