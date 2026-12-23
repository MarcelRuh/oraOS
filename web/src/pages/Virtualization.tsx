// Virtualisierung: VMs, LXC-Container und deren Sicherungen in einem Fenster. /vms öffnet sie wie zuletzt,
// /vms?tab=vms|lxc|backups einen bestimmten Reiter. Was nicht zu sehen ist, fragt auch nichts ab.
import { useState } from 'react'
import { PageHeader, Tabs } from '../components/ui'
import { WindowActive } from '../lib/windowActive'
import { usePrefs } from '../lib/prefs'
import { navigate, usePath, useQuery } from '../lib/router'
import { LxcBackups } from './lxc/LxcBackups'
import { LxcPanel } from './lxc/LxcPanel'
import { LxcTerminal } from './lxc/LxcTerminal'
import { PanelHead } from './lxc/PanelHead'
import { cardId, useLxc, useRefocus } from './lxc/useLxc'
import { VmBackups } from './vms/Backups'
import { VmsPage } from './Vms'

type Tab = 'vms' | 'lxc' | 'backups'
const isTab = (value: string): value is Tab => value === 'vms' || value === 'lxc' || value === 'backups'
const atHome = () => location.pathname.replace(/\/+$/, '') === '/vms'

export function VirtualizationPage() {
  const { t } = usePrefs()
  const front = usePath().replace(/\/+$/, '') === '/vms'
  const query = useQuery('tab')
  const [followed, setFollowed] = useState(query)
  const [tab, setTab] = useState<Tab>(isTab(query) ? query : 'vms')
  const [seen, setSeen] = useState({ vms: tab === 'vms', lxc: tab !== 'vms', panel: tab === 'lxc' })
  const [terminal, setTerminal] = useState<string | null>(null)
  if (query !== followed) {
    setFollowed(query)
    if (isTab(query)) setTab(query)
  }
  // Einmal geöffnete Reiter bleiben bestehen, damit laufende Dialoge und Eingaben nicht verschwinden.
  if ((tab === 'vms' && !seen.vms) || (tab !== 'vms' && !seen.lxc) || (tab === 'lxc' && !seen.panel)) {
    setSeen({ vms: seen.vms || tab === 'vms', lxc: seen.lxc || tab !== 'vms', panel: seen.panel || tab === 'lxc' })
  }

  const lxc = useLxc(seen.lxc, front && tab !== 'vms')
  useRefocus(lxc.op, front && tab !== 'vms', (body) => (tab === 'backups' ? ['virtualization-backups'] : [cardId(body.action === 'clone' && body.target ? body.target : body.name), 'lxc-new']))

  const tabs: { id: Tab; label: string }[] = [
    { id: 'vms', label: 'VMs' },
    { id: 'lxc', label: t('LXC-Container', 'LXC containers') },
    { id: 'backups', label: t('Sicherungen', 'Backups') },
  ]
  const choose = (next: Tab) => {
    setTab(next)
    if (atHome()) navigate(`/vms?tab=${next}`, true)
  }

  return (
    <div>
      <PageHeader title={t('Virtualisierung', 'Virtualization')} subtitle={t('Eigene Systeme auf diesem Gerät: ganze Rechner als VM oder schlanke Linux-Container.', 'Your own systems on this device: full machines as VMs or lightweight Linux containers.')} />
      <Tabs tabs={tabs} value={tab} onChange={choose} />
      {seen.vms && (
        <div role="tabpanel" aria-label="VMs" hidden={tab !== 'vms'}>
          <WindowActive.Provider value={front && tab === 'vms'}>
            <VmsPage shown={tab === 'vms'} />
          </WindowActive.Provider>
        </div>
      )}
      {seen.panel && (
        <div role="tabpanel" aria-label={tabs[1].label} hidden={tab !== 'lxc'}>
          <WindowActive.Provider value={front && tab === 'lxc'}>
            <LxcPanel lxc={lxc} onTerminal={setTerminal} />
            {terminal !== null && <LxcTerminal name={terminal} onClose={() => setTerminal(null)} />}
          </WindowActive.Provider>
        </div>
      )}
      {tab === 'backups' && (
        <div role="tabpanel" id="virtualization-backups" tabIndex={-1} aria-label={tabs[2].label} className="space-y-10">
          <LxcBackups lxc={lxc} />
          <section aria-label={t('VM-Sicherungen', 'VM backups')}>
            <PanelHead title={t('Virtuelle Maschinen', 'Virtual machines')} />
            <VmBackups />
          </section>
        </div>
      )}
    </div>
  )
}
