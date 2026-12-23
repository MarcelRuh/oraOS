import { useState, type ReactNode } from 'react'
import { Link } from '../lib/router'
import { usePrefs } from '../lib/prefs'
import { useApi } from '../lib/useApi'
import { Alert, Button, Card, ErrorText, Loading } from '../components/ui'
import { FolderBackups } from './FolderBackups'
import { VmBackups } from './vms/Backups'
import { BackupProtection } from './BackupProtection'

function Inventory() {
  const { t } = usePrefs()
  const pools = useApi<{ pools: { name: string; health: string }[] }>('/pools')
  const apps = useApi<{ apps: { name: string }[] }>('/apps')
  const vms = useApi<{ items: { name: string }[] }>('/vms')
  const shares = useApi<{ shares: { name: string }[] }>('/shares')
  const groups = [
    {
      label: t('Speicher', 'Storage'),
      to: '/storage',
      items: pools.data?.pools.map((x) => x.name + ' · ' + x.health),
      req: pools,
    },
    {
      label: t('Freigaben', 'Shares'),
      to: '/shares',
      items: shares.data?.shares.map((x) => x.name),
      req: shares,
    },
    {
      label: 'Apps',
      to: '/apps',
      items: apps.data?.apps.map((x) => x.name),
      req: apps,
    },
    {
      label: 'VMs',
      to: '/vms?tab=vms',
      items: vms.data?.items.map((x) => x.name),
      req: vms,
    },
  ]
  return (
    <Card
      title={t('Bestand auf diesem Gerät', 'Inventory on this device')}
      actions={
        <Button size="sm" icon="refresh" onClick={() => groups.forEach((g) => void g.req.reload())}>
          {t('Aktualisieren', 'Refresh')}
        </Button>
      }
    >
      <div className="space-y-3">
        {groups.map((g) => (
          <div key={g.to}>
            <Link className="font-semibold underline" to={g.to}>
              {g.label} {g.items?.length}
            </Link>
            {g.req.loading ? (
              <Loading />
            ) : g.req.error ? (
              <ErrorText error={g.req.error} />
            ) : (
              <p className="break-words text-sm">{g.items?.join(', ') || '—'}</p>
            )}
          </div>
        ))}
      </div>
    </Card>
  )
}

const key = 'oraos.migration'
function savedStep() {
  try {
    const n = Number(localStorage.getItem(key))
    if (Number.isInteger(n) && n >= 0 && n <= 6) return n
  } catch {
    /* privates Fenster */
  }
  return 0
}

export function Migration({ settings, apps }: { settings: ReactNode; apps: ReactNode }) {
  const { t } = usePrefs()
  const [step, setStep] = useState(savedStep)
  const change = (n: number) => {
    setStep(n)
    try {
      localStorage.setItem(key, String(n))
    } catch {
      /* Fortschritt bleibt im Fenster */
    }
  }
  const stages = [
    [
      t('Vorbereitung', 'Preparation'),
      t(
        'Sichere auf dem alten Server Ordner, Apps, VMs und anschließend die Einstellungen auf getrenntem Speicher. Prüfe die Archive und verwahre Passwort und Schlüssel separat. Halte den alten Server unverändert, bis alle Daten geprüft sind.',
        'Back up folders, apps, VMs and finally settings on the old server to separate storage. Verify archives and keep the password and keys separately. Keep the old server intact until verification.',
      ),
    ],
    [
      t('Speicher einrichten', 'Prepare storage'),
      t(
        'Öffne auf dem neuen Server „Speicher“. Importiere vorhandene Pools ohne sie neu anzulegen. Verbinde die Sicherungsziele und prüfe die Ordnerpfade. Vermeide gleichzeitige Schreibzugriffe beider Server.',
        'On the new server open Storage. Import existing pools without recreating them. Connect backup targets and check folder paths. Avoid simultaneous writes from both servers.',
      ),
    ],
    [
      t('Einstellungen prüfen und übernehmen', 'Check and restore settings'),
      t(
        'Führe den Probelauf mit der .oraosbak-Datei aus. Prüfe die angezeigten Konten, Freigaben und Apps. Melde dich nach dem Neustart erneut an und öffne diesen Assistenten.',
        'Run the dry run for your .oraosbak file. Review accounts, shares and apps. Sign in again after the restart and return to this assistant.',
      ),
    ],
    [
      t('Dateien zurückholen', 'Recover files'),
      t(
        'Bereits importierte Daten können bleiben. Stelle fehlende Ordner in einem neuen Verzeichnis wieder her. Prüfe vor dem Start der Apps die Pfade ihrer freigegebenen Ordner.',
        'Keep data already imported. Recover missing folders into a new directory. Check shared folder paths before starting apps.',
      ),
    ],
    [
      t('App-Daten einspielen', 'Restore app data'),
      t(
        'Wähle die Sicherungsquelle und stelle zuerst benötigte Datenbanken und danach die übrigen Apps wieder her.',
        'Choose the source and restore required databases before the remaining apps.',
      ),
    ],
    [
      t('Virtuelle Maschinen einspielen', 'Restore virtual machines'),
      t(
        'Stelle die benötigten VMs wieder her. Prüfe vor dem ersten Start die Netzwerkzuordnung und verfügbare Ressourcen.',
        'Restore the required VMs. Check network mappings and available resources before the first start.',
      ),
    ],
    [
      t('Ergebnis prüfen', 'Verify migration'),
      t(
        'Vergleiche den Bestand mit dem alten Gerät. Teste Dateizugriff, Freigaben, Apps und VMs. Prüfe Zeitpläne, Passkeys und Energieoptionen. Lösche den alten Server erst nach erfolgreicher Prüfung.',
        'Compare with the old device. Test file access, shares, apps and VMs. Review schedules, passkeys and power settings. Keep the old server until you have verified the result.',
      ),
    ],
  ]
  return (
    <div className="space-y-5">
      <Card title={step + 1 + ' / ' + stages.length + ' · ' + stages[step][0]}>
        <div className="space-y-4">
          <progress className="bar" value={step + 1} max={stages.length} aria-label={t('Fortschritt', 'Progress')} />
          <p className="text-sm">{stages[step][1]}</p>
          <div className="flex flex-wrap gap-2">
            <Button disabled={!step} onClick={() => change(step - 1)}>
              {t('Zurück', 'Back')}
            </Button>
            <Button variant="primary" onClick={() => change((step + 1) % stages.length)}>
              {step === 6 ? t('Assistent abschließen', 'Finish assistant') : t('Weiter', 'Next')}
            </Button>
          </div>
        </div>
      </Card>
      {step === 0 && (
        <>
          <Inventory />
          <Alert tone="warn">
            {t(
              'Die Einstellungen allein enthalten keine Nutzdaten. Nutze alle benötigten Sicherungsarten.',
              'Settings alone do not include user data. Use all required backup types.',
            )}
          </Alert>
          <FolderBackups />
          {apps}
          <VmBackups />
          {settings}
        </>
      )}
      {step === 1 && <Inventory />}
      {step === 2 && (
        <>
          {settings}
          <BackupProtection />
        </>
      )}
      {step === 3 && <FolderBackups />}
      {step === 4 && apps}
      {step === 5 && <VmBackups />}
      {step === 6 && <Inventory />}
    </div>
  )
}
