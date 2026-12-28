import { useState } from 'react'
import { Button, Card } from '../components/ui'
import { Link } from '../lib/router'
import { usePrefs } from '../lib/prefs'
import { useWebApp } from '../lib/webApp'

const key = 'oraos.setupGuide'
const profiles = ['nas', 'media', 'smart'] as const
type Profile = typeof profiles[number]
type Step = { title: string; detail: string; path: string }

function readStep(): { profile: Profile; index: number } {
  try {
    const item = JSON.parse(sessionStorage.getItem(key) ?? 'null')
    if (item && profiles.includes(item.profile) && Number.isInteger(item.index) && item.index >= 0 && item.index <= 4) return item
  } catch { /* Storage is optional. */ }
  return { profile: 'nas', index: 0 }
}

export function SetupGuide() {
  const { t } = usePrefs()
  const app = useWebApp()
  const [{ profile, index }, setStep] = useState(readStep)
  const change = (profile: Profile, index: number) => {
    setStep({ profile, index })
    try { sessionStorage.setItem(key, JSON.stringify({ profile, index })) } catch { /* Keep in memory. */ }
  }
  const names = { nas: 'NAS', media: t('Medienserver', 'Media server'), smart: t('Smart Home', 'Smart home') }
  const storage = {
    title: t('Speicher auswählen', 'Choose storage'), path: '/storage',
    detail: t('Prüfe freien Platz und Zustand. Nutze einen vorhandenen Pool oder richte einen neuen mit leeren Platten ein.', 'Check available space and health. Use an existing pool or create one with empty disks.'),
  }
  const backup = {
    title: t('Sicherungen planen', 'Schedule backups'), path: profile === 'nas' ? '/backup?tab=folders' : '/backup?tab=apps',
    detail: t('Wähle die Daten, eine tägliche Uhrzeit und ein separates Ziel. Starte den ersten Lauf und prüfe das Archiv.', 'Select data, a daily time and a separate destination. Run the first backup and check the archive.'),
  }
  const guides: Record<Profile, Step[]> = {
    nas: [storage,
      { title: t('Konten einrichten', 'Create accounts'), path: '/accounts', detail: t('Lege für jede Person ein eigenes Konto an und ordne bei Bedarf Gruppen zu.', 'Create individual accounts and assign groups as needed.') },
      { title: t('Ordner freigeben', 'Share folders'), path: '/shares', detail: t('Wähle den Ordner und vergib Lese- oder Schreibrechte. Teste den Zugriff am zweiten Gerät.', 'Select the folder and assign read or write access. Test it on another device.') },
      backup],
    media: [storage,
      { title: t('Medienordner vorbereiten', 'Prepare media folders'), path: '/files', detail: t('Lege Ordner für Filme und Serien an. Merke dir die Pfade für die Bibliothek.', 'Create folders for movies and series. Note the paths for your library.') },
      { title: t('Jellyfin einrichten', 'Set up Jellyfin'), path: '/apps?view=all&find=Jellyfin', detail: t('Prüfe Kompatibilität, Port und Ordner im Store. Installiere Jellyfin und öffne die App, um die Bibliothek hinzuzufügen.', 'Review compatibility, port and folders in the store. Install Jellyfin and open it to add your library.') },
      backup],
    smart: [
      { title: t('Netzwerk prüfen', 'Check network'), path: '/system?tab=network', detail: t('Prüfe die lokale Adresse und die Erreichbarkeit aus dem Netzwerk der Geräte.', 'Check the local address and connectivity from your devices’ network.') },
      { title: t('Home Assistant auswählen', 'Choose Home Assistant'), path: '/apps?view=all&find=Home%20Assistant', detail: t('Prüfe die Hinweise zu Netzwerk und benötigten Geräten vor der Installation im Store.', 'Review network and hardware requirements before installing from the store.') },
      { title: t('Geräte verbinden', 'Connect devices'), path: '/apps?view=installed', detail: t('Öffne Home Assistant. Richte das Konto ein und füge Geräte über die Integrationen in der Oberfläche hinzu.', 'Open Home Assistant. Set up your account and add devices through integrations in the interface.') },
      backup],
  }
  const items = guides[profile]
  const step = items[index]
  return (
    <div className="space-y-4">
      <Card title={t('Geführte Einrichtung', 'Guided setup')}>
        <div className="flex flex-wrap gap-2">
          {profiles.map((p) => <Button key={p} aria-pressed={p === profile} variant={p === profile ? 'primary' : 'secondary'} onClick={() => { if (p !== profile) change(p, 0) }}>{names[p]}</Button>)}
        </div>
        <p className="my-4 text-sm">{t('Öffne den jeweiligen Bereich und bestätige Änderungen dort. Kehre danach über System → Einrichten zurück und markiere den Schritt als erledigt.', 'Open each section and confirm changes there. Return via System → Set up to mark each step complete.')}</p>
        <progress className="bar" aria-label={names[profile]} value={index} max={items.length} />
        <div aria-live="polite" className="my-4 space-y-3">
          {step ? <>
            <h3 className="font-semibold">{index + 1} / {items.length} · {step.title}</h3>
            <p>{step.detail}</p>
            <Link className="inline-flex min-h-11 items-center font-semibold text-brand-700 underline dark:text-brand-300" to={step.path}>{t('Bereich öffnen', 'Open section')}</Link>
          </> : <p>{t('Alle Schritte markiert. Prüfe jetzt die Sicherungsübersicht.', 'All steps marked complete. Review your backup coverage now.')}</p>}
        </div>
        <div className="flex flex-wrap gap-2">
          <Button disabled={!index} onClick={() => change(profile, index - 1)}>{t('Zurück', 'Back')}</Button>
          {step ? <Button variant="primary" onClick={() => change(profile, index + 1)}>{t('Erledigt und weiter', 'Done and continue')}</Button> :
            <Button onClick={() => change(profile, 0)}>{t('Neu beginnen', 'Start over')}</Button>}
        </div>
      </Card>
      <Card title={t('Nächste Schritte', 'Next steps')}>
        <div className="flex flex-col items-start text-brand-700 underline *:inline-flex *:min-h-10 *:items-center pointer-coarse:*:min-h-11 dark:text-brand-300">
          <Link to="/system?tab=reports&section=coverage">{t('Sicherungsübersicht', 'Backup coverage')}</Link>
          <Link to="/system?tab=energy">{t('USV einrichten', 'Set up UPS')}</Link>
          <Link to="/system?tab=reports&section=servers">{t('Weitere Server verwalten', 'Manage other servers')}</Link>
          {app !== 'installed' && <Link to="/me">{t('oraOS auf dem Startbildschirm installieren', 'Add oraOS to your home screen')}</Link>}
        </div>
      </Card>
    </div>
  )
}
