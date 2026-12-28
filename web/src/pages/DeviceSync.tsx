import { lazy, Suspense, useState } from 'react'
import type { S } from '../api/client'
import { useApi } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { navigate } from '../lib/router'
import { Alert, Button, Card, ErrorText, Loading } from '../components/ui'

const Install = lazy(() => import('./Apps').then(m => ({ default: m.InstallModal })))

export function DeviceSync() {
  const { t, lang } = usePrefs()
  const [device, choose] = useState<'box' | 'pc' | 'phone'>('box')
  const [install, setInstall] = useState<S['CatalogApp']>()
  const local = useApi<{apps:S['App'][]}>('/apps')
  const store = useApi<{apps:S['CatalogApp'][]}>('/apps/catalog')
  const phone = device === 'phone'
  const id = phone ? 'immich' : 'syncthing'
  const name = phone ? 'Immich' : 'Syncthing'
  const app = local.data?.apps.find(a => a.catalogId === id)
  const item = store.data?.apps.find(a => a.id === id)
  const url = app?.state === 'running' && app.webUrl
  const reload = () => { void local.reload(); void store.reload() }
  const steps = phone ? [
    t('Wähle bei der Installation einen eigenen Ordner für „photos“. Erstelle danach in Immich dein erstes Konto.', 'Choose a dedicated photos folder during setup. Then create your first account in Immich.'),
    t('Öffne die Immich-App auf dem Handy und melde dich mit der Serveradresse unten im Heimnetz an.', 'Open the Immich app on your phone and sign in using the server address below on your home network.'),
    t('Erlaube den Fotozugriff. Wähle die Alben, aktiviere die automatische Sicherung und prüfe das erste Foto im Browser.', 'Allow photo access. Select albums, enable automatic backup and check the first photo in the browser.'),
  ] : [
    t('Wähle für „sync“ den gewünschten Datenordner. Sichere die Syncthing-Oberfläche mit einem Passwort.', 'Choose your data folder for “sync”. Set a password on the Syncthing interface.'),
    device === 'pc' ? t('Installiere Syncthing auf dem Windows-PC und aktiviere dort den Autostart.', 'Install Syncthing on Windows and enable automatic startup.') : t('Öffne auf der zweiten Box ebenfalls „Sicherung → Synchronisation → Geräte“ und richte Syncthing ein.', 'Open Backup → Sync → Devices on the second server and set up Syncthing there too.'),
    t('Vergleiche die Geräte-ID beider Seiten, füge das andere Gerät hinzu und bestätige die Verbindung dort.', 'Compare both device IDs, add the other device and confirm the pairing there.'),
    t('Teile /var/syncthing/Sync mit dem Gerät. Nimm die Freigabe am Ziel in einem eigenen Ordner an. Prüfe den automatischen Abgleich mit einer Testdatei.', 'Share /var/syncthing/Sync with the device. Accept the share in a dedicated folder there. Check automatic sync with a test file.'),
  ]
  return (
    <Card title={t('Geräte verbinden', 'Connect devices')}>
      <div className="space-y-4">
        <div className="flex flex-wrap gap-2">
          {(['box','pc','phone'] as const).map(d => (
            <Button key={d} variant={device === d ? 'primary' : 'secondary'} aria-pressed={device === d} onClick={() => choose(d)}>
              {d === 'box' ? t('Weitere oraOS-Box', 'Another oraOS server') : d === 'pc' ? t('Windows-PC', 'Windows PC') : t('Smartphone-Fotos','Phone photos')}
            </Button>
          ))}
        </div>
        <h3 className="font-semibold">{name} {item?.memoryMB ? ' · ' + item.memoryMB + t(' MB RAM empfohlen',' MB RAM recommended') : ''}</h3>
        <ol className="list-decimal space-y-2 pl-5 text-sm wrap-anywhere">{steps.map(s => <li key={s}>{s}</li>)}</ol>
        <Alert tone="warn">{phone
          ? t('Nutze ein vertrauenswürdiges Netz. Sichere für eine Wiederherstellung auch die Datenbank von Immich.', 'Use a trusted network. Back up the Immich database for recovery too.')
          : t('Auch Löschungen können übertragen werden. Aktiviere die Dateiversionierung am Ziel und bewahre eine getrennte Sicherung auf.', 'Deletions can propagate too. Enable file versioning at the destination and keep a separate backup.')}</Alert>
        <ErrorText error={local.error || store.error} />
        {local.loading || store.loading ? <Loading /> : app ? (
          <div className="space-y-2">
            {url ? <p className="break-all text-sm"><a className="underline" href={url} target="_blank" rel="noopener noreferrer">{name} · {url}</a></p> : <p>{t('Öffne die App-Verwaltung und prüfe den Start.', 'Check startup in app management.')}</p>}
            <Button onClick={() => navigate('/apps?view=installed&app=' + encodeURIComponent(app.id))}>{t('App verwalten','Manage app')}</Button>
          </div>
        ) : !local.error && !store.error && (item && !item.installed && (item.supported || item.emulation === 'available') ?
          <Button onClick={() => setInstall(item)}>{t(name+' einrichten','Set up '+name)}</Button> :
          <Alert tone="warn">{(lang === 'de' ? item?.unsupportedReason : item?.unsupportedReasonEn) || t('Prüfe die Verfügbarkeit im App-Store.', 'Check availability in the app store.')}</Alert>)}
        <Button variant="secondary" onClick={reload}>{t('Status prüfen','Check status')}</Button>
        {install && <Suspense fallback={<Loading />}><Install app={install} onClose={() => { setInstall(undefined); reload() }} onDone={() => { setInstall(undefined); reload() }} /></Suspense>}
      </div>
    </Card>
  )
}
