// Virtuelle Maschinen: anlegen, bearbeiten, starten, bedienen und löschen. Der Dienst meldet
// den Zustand; die Seite fragt ihn regelmäßig ab, bei Übergängen häufiger und minimiert gar nicht.
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { flushSync } from 'react-dom'
import { api, ApiError, enc, errorText } from '../api/client'
import { useApi, useInterval } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { usePath } from '../lib/router'
import { bytes, cpuUsage, ramUsage } from '../lib/format'
import { baseName } from '../lib/fileRoots'
import { Alert, Badge, Button, Card, Details, Empty, ErrorText, KV, Loading, Spinner } from '../components/ui'
import { PanelHead } from './lxc/PanelHead'
import { VmBackupDialog } from './vms/Backups'
import { CloneVm } from './vms/CloneVm'
import { CreateVm } from './vms/CreateVm'
import { ConfirmVm } from './vms/ConfirmVm'
import { DevicesDialog } from './vms/Devices'
import { EditVm } from './vms/EditVm'
import { VmLimitsDialog } from './vms/Limits'
import { SnapshotsDialog } from './vms/Snapshots'
import { useLeaveWarning } from './vms/useLeaveWarning'
import { useVmConfirm, type AskAction } from './vms/useVmConfirm'
import { TemplateIcon } from './vms/TemplateIcon'
import { limitsLine } from './apps/limitFields'
import { VmConsole } from './vms/VmConsole'
import { ACTION_ICON, inTransit, isOff, memory, profileOf, stateView, storageLabel, storageOf, TEMPLATES, templateName, vmOffline, type Vm, type VmDraft, type VmList } from './vms/types'

const FAST = 2000
const SLOW = 8000

function without<V>(all: Record<string, V>, id: string): Record<string, V> {
  const rest = { ...all }
  delete rest[id]
  return rest
}

// shown = der Reiter „VMs“ ist zu sehen; sonst ruht die Abfrage.
export function VmsPage({ shown = true }: { shown?: boolean } = {}) {
  const { t, lang } = usePrefs()
  const front = usePath().replace(/\/+$/, '') === '/vms'
  const active = shown && front
  const list = useApi<VmList>('/vms')
  const [pending, setPending] = useState<Record<string, 'start' | 'shutdown'>>({})
  const [failed, setFailed] = useState<Record<string, string>>({})
  const [asked, setAsked] = useState<Record<string, true>>({}) // Herunterfahren angefordert
  const [consoleVm, setConsoleVm] = useState<Vm | null>(null)
  const [notice, setNotice] = useState('')
  const [createOpen, setCreateOpen] = useState(false)
  const [creating, setCreating] = useState<VmDraft | null>(null)
  const [createError, setCreateError] = useState('')
  const [noLink, setNoLink] = useState(false)
  const [formKey, setFormKey] = useState(0)
  const locked = useRef(new Set<string>()) // gegen doppeltes Auslösen, auch vor dem nächsten Rendern
  const refocus = useRef('')

  const data = list.data
  const items = data?.items ?? []
  const busy = items.some((v) => inTransit(v.state) || pending[v.id] || (asked[v.id] && v.state === 'running'))
  const sampling = !list.error && items.some((v) => v.usage?.cpuPending)
  // Die Verbindung bleibt beim Minimieren bestehen. Auch dann ein Herunterfahren erkennen.
  useInterval(() => void list.reload(), busy || sampling ? FAST : SLOW, active || consoleVm !== null)

  // Nach einer Aktion verschwindet oft der gedrückte Knopf. Damit die Tastatur
  // nicht am Seitenanfang landet, bekommt die Karte den Fokus.
  useEffect(() => {
    const id = refocus.current
    if (!id) return
    refocus.current = ''
    if (document.activeElement === document.body) document.getElementById('vm-card-' + id)?.focus({ preventScroll: true })
  }, [data])

  // Tab schließen bricht das Kopieren der ISO ab – vorher nachfragen
  const copying = creating !== null
  useLeaveWarning(copying)

  const done = (vm: Vm, action: AskAction) => {
    setFailed((f) => without(f, vm.id))
    setAsked((a) => without(a, vm.id))
    setNotice(
      action === 'delete'
        ? t(`„${vm.name}“ wurde gelöscht.`, `“${vm.name}” was deleted.`)
        : action === 'stop'
          ? t(`„${vm.name}“ wurde ausgeschaltet.`, `“${vm.name}” was switched off.`)
          : t(`Die ISO wurde aus „${vm.name}“ entfernt.`, `The ISO was removed from “${vm.name}”.`),
    )
    if (action === 'delete') document.getElementById('vm-new')?.focus()
    else refocus.current = vm.id
    void list.reload()
  }
  const confirm = useVmConfirm({ onDone: done, onFailed: () => void list.reload() })

  const saved = (vm: Vm) => {
    setFailed((f) => without(f, vm.id))
    setNotice(t(`„${vm.name}“ wurde gespeichert.`, `“${vm.name}” was saved.`))
    void list.reload()
  }

  const cloned = (from: Vm, vm: Vm) => {
    setNotice(t(`„${from.name}“ wurde als „${vm.name}“ geklont.`, `“${from.name}” was cloned as “${vm.name}”.`))
    refocus.current = vm.id
    void list.reload()
  }

  const run = async (vm: Vm, action: 'start' | 'shutdown') => {
    if (locked.current.has(vm.id)) return
    locked.current.add(vm.id)
    setPending((p) => ({ ...p, [vm.id]: action }))
    setFailed((f) => without(f, vm.id))
    if (action === 'start') setAsked((a) => without(a, vm.id))
    try {
      await api.post(`/vms/${enc(vm.id)}/action`, { action })
      if (action === 'shutdown') setAsked((a) => ({ ...a, [vm.id]: true }))
      setNotice(
        action === 'start' ? t(`„${vm.name}“ wurde gestartet.`, `“${vm.name}” was started.`) : t(`Herunterfahren von „${vm.name}“ angefordert.`, `Shutdown of “${vm.name}” requested.`),
      )
    } catch (e) {
      setFailed((f) => ({ ...f, [vm.id]: errorText(e) }))
    }
    refocus.current = vm.id
    await list.reload()
    locked.current.delete(vm.id)
    setPending((p) => without(p, vm.id))
  }

  const create = async (d: VmDraft) => {
    if (locked.current.has('new')) return
    locked.current.add('new')
    setCreating(d)
    setCreateError('')
    try {
      const vm = await api.post<Vm>('/vms', d)
      setCreateOpen(false)
      setFormKey((k) => k + 1)
      setNotice(t(`„${vm.name}“ wurde erstellt.`, `“${vm.name}” was created.`))
      refocus.current = vm.id
    } catch (e) {
      setNoLink(e instanceof ApiError && e.code === 'vm_download' && d.template === 'windows11' && d.iso.startsWith('auto'))
      setCreateError(errorText(e))
    }
    locked.current.delete('new')
    setCreating(null)
    await list.reload()
  }

  // Die Konsole gibt den Fokus an ihren Knopf zurück. Ist der weg (VM inzwischen
  // aus oder gelöscht), übernimmt die Karte bzw. „Neue VM“.
  const closeConsole = () => {
    flushSync(() => setConsoleVm(null))
    setNotice('')
    void list.reload()
    if (document.activeElement === document.body) (document.getElementById('vm-card-' + consoleVm?.id) ?? document.getElementById('vm-new'))?.focus()
  }

  const canCreate = Boolean(data?.available)
  const shownConsole = consoleVm && (items.find((v) => v.id === consoleVm.id) ?? { ...consoleVm, state: 'stopped' as const })

  return (
    <div>
      <PanelHead
        title={t('Virtuelle Maschinen', 'Virtual machines')}
        subtitle={t('Eigene Betriebssysteme in abgeschotteten Rechnern auf diesem Gerät.', 'Run separate operating systems in isolated machines on this device.')}
        actions={
          <Button id="vm-new" variant="primary" icon="plus" disabled={!canCreate} onClick={() => setCreateOpen(true)}>
            {t('Neue VM', 'New VM')}
          </Button>
        }
      />
      <p role="status" className="sr-only">
        {notice}
      </p>
      <div className="space-y-4">
        {list.error && (
          <Alert tone={data ? 'warn' : 'crit'} title={data ? t('Die Anzeige ist nicht aktuell', 'The view is out of date') : t('Virtuelle Maschinen konnten nicht geladen werden', 'Virtual machines could not be loaded')}>
            <p>{list.error}</p>
            <Button size="sm" icon="refresh" className="mt-3" onClick={() => void list.reload()}>
              {t('Erneut versuchen', 'Try again')}
            </Button>
          </Alert>
        )}
        {!data && list.loading && <Loading />}
        {data && !data.available && (
          <Alert tone="warn" title={t('Virtuelle Maschinen sind hier nicht verfügbar', 'Virtual machines are not available here')}>
            <p>{data.reason}</p>
            <Button size="sm" icon="refresh" className="mt-3" onClick={() => void list.reload()}>
              {t('Erneut prüfen', 'Check again')}
            </Button>
          </Alert>
        )}
        {data?.available && !data.kvm && (
          <Alert tone="warn" title={t('Ohne Hardware-Beschleunigung', 'No hardware acceleration')}>
            {t(
              'KVM steht nicht zur Verfügung. VMs laufen in langsamer Software-Emulation. Falls der Prozessor es unterstützt, bitte Intel VT-x oder AMD-V im BIOS einschalten.',
              'KVM is not available. VMs run in slow software emulation. If the processor supports it, enable Intel VT-x or AMD-V in the BIOS.',
            )}
          </Alert>
        )}
        {creating && !createOpen && (
          <Card>
            <div role="status" className="flex flex-wrap items-center gap-3">
              <Spinner />
              <p className="min-w-0 flex-1 font-medium break-words">{t(`„${creating.name}“ wird erstellt …`, `Creating “${creating.name}” …`)}</p>
              <Button size="sm" onClick={() => setCreateOpen(true)}>
                {t('Anzeigen', 'Show')}
              </Button>
            </div>
          </Card>
        )}
        {createError && !creating && !createOpen && (
          <Alert tone="crit" title={t('Die VM wurde nicht erstellt', 'The VM was not created')}>
            <p>{createError}</p>
            <div className="mt-3 flex flex-wrap gap-2">
              <Button size="sm" onClick={() => setCreateOpen(true)}>
                {t('Eingaben prüfen', 'Review entries')}
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setCreateError('')}>
                {t('Ausblenden', 'Dismiss')}
              </Button>
            </div>
          </Alert>
        )}
        {data?.available && items.length === 0 && !creating && (
          <Empty icon="vm" title={t('Noch keine virtuelle Maschine', 'No virtual machines yet')}>
            <p>
              {t(
                'Wähle Debian, Ubuntu, AlmaLinux oder Windows 11 für den automatischen ISO-Download oder bringe deine eigene ISO mit.',
                'Choose Debian, Ubuntu, AlmaLinux or Windows 11 for an automatic ISO download or supply your own ISO.',
              )}
            </p>
          </Empty>
        )}
        {data && items.length > 0 && (
          <ul className="grid gap-4 lg:grid-cols-2">
            {items.map((vm) => (
              <li key={vm.id} id={'vm-card-' + vm.id} tabIndex={-1} aria-label={vm.name} className="min-w-0 rounded-lg">
                <VmCard
                  vm={list.error ? { ...vm, usage: undefined } : vm}
                  list={data}
                  pending={pending[vm.id]}
                  error={failed[vm.id] ?? ''}
                  asked={Boolean(asked[vm.id])}
                  onRun={(a) => void run(vm, a)}
                  onAsk={(a) => confirm.ask(vm, a)}
                  onConsole={() => setConsoleVm(vm)}
                  onSaved={saved}
                  onCloned={(v) => cloned(vm, v)}
                  onChanged={() => void list.reload()}
                />
              </li>
            ))}
          </ul>
        )}
        {data?.available && (
          <Details summary={t('Gut zu wissen', 'Good to know')}>
            <div className="space-y-3">
              <KV
                items={[
                  [t('Je VM höchstens', 'Maximum per VM'), t(`${data.maxCpus} CPU-Kerne, ${memory(data.maxMemoryMiB, lang)} RAM`, `${data.maxCpus} CPU cores, ${memory(data.maxMemoryMiB, lang)} memory`)],
                  [t('Frei auf der Systemplatte', 'Free on the system disk'), bytes(data.freeBytes, lang)],
                  ...(data.singleDisk ? [[t(`Frei auf „${data.singleDisk.name}“`, `Free on “${data.singleDisk.name}”`), bytes(data.singleDisk.freeBytes, lang)] satisfies [string, ReactNode]] : []),
                ]}
              />
              <ul className="list-disc space-y-1 pl-5 text-stone-600 dark:text-stone-400">
                <li>{t('100 % CPU entsprechen einem ausgelasteten Kern. Der RAM-Wert zeigt den Speicherbedarf auf dem Server einschließlich QEMU. Die Balken beziehen sich auf die zugeteilte Ausstattung.', '100% CPU equals one fully used core. RAM shows memory used on the host including QEMU. Bars are relative to the allocated resources.')}</li>
                <li>{t('Mit NAT erreichen VMs das Netzwerk und das Internet, sind von außen aber nicht erreichbar. Mit LAN haben sie eine eigene IP-Adresse vom Router.', 'With NAT, VMs can reach the network and the internet but cannot be reached from outside. With LAN they get their own IP address from the router.')}</li>
                <li>{t('Dateien und Freigaben des Geräts sind in der VM nicht eingebunden.', 'Files and shares of this device are not mounted in the VM.')}</li>
                <li>{t('Bearbeiten und Snapshots gehen nur bei ausgeschalteten VMs. Snapshots liegen auf diesem Server, ersetzen keine Sicherung und werden mit der VM gelöscht.', 'Editing and snapshots require the VM to be off. Snapshots stay on this server, do not replace a backup and are deleted with the VM.')}</li>
                <li>{t('Sichere VMs hier oder nach Zeitplan unter „Sicherung → Sichern → VMs“, auch im laufenden Betrieb. Dort kannst du sie auch wiederherstellen.', 'Back up VMs here or on a schedule under “Backup → Back up → VMs”, even while they are running. You can restore them there too.')}</li>
                <li>{t('Fahre alle VMs vor dem Ausschalten oder Neustart des Servers herunter. VMs mit Autostart starten danach von selbst, alle anderen startest du von Hand.', 'Shut down all VMs before powering off or restarting the server. VMs with autostart then start on their own, all others are started manually.')}</li>
              </ul>
            </div>
          </Details>
        )}
      </div>
      {data && canCreate && <CreateVm key={formKey} open={createOpen} list={data} creating={copying} error={createError} noLink={noLink} clearError={() => setCreateError('')} onSubmit={(d) => void create(d)} onClose={() => setCreateOpen(false)} />}
      {confirm.asking && (
        <ConfirmVm
          key={confirm.asking.vm.id + confirm.asking.action}
          asking={confirm.asking}
          onConfirm={(name) => void confirm.confirm(name)}
          onRetry={confirm.retry}
          onClose={confirm.close}
        />
      )}
      {shownConsole && <VmConsole key={shownConsole.id} vm={shownConsole} onClose={closeConsole} />}
    </div>
  )
}

function VmUsage({ vm }: { vm: Vm }) {
  const { t, lang } = usePrefs()
  const { cpuPercent, cpuPending, memoryBytes } = vm.usage ?? {}
  if (!cpuPending && cpuPercent === undefined && memoryBytes === undefined) {
    return <p className="text-xs text-stone-600 dark:text-stone-400">{t('Verbrauch derzeit nicht verfügbar.', 'Usage currently unavailable.')}</p>
  }
  return (
    <dl aria-label={t('Aktueller Verbrauch', 'Current usage')} className="grid grid-cols-2 gap-4 text-sm tabular-nums">
      <div>
        <dt className="text-xs text-stone-600 dark:text-stone-400">CPU</dt>
        <dd className="font-semibold">
          {cpuPending ? t('Messung läuft …', 'Measuring …') : cpuUsage(cpuPercent, lang)}
          {cpuPercent !== undefined && <progress aria-hidden="true" className="bar mt-1.5 block" max={vm.cpus * 100} value={cpuPercent} />}
        </dd>
      </div>
      <div>
        <dt className="text-xs text-stone-600 dark:text-stone-400">{t('RAM (Server)', 'Host RAM')}</dt>
        <dd className="font-semibold">
          {ramUsage(memoryBytes, lang)}
          {memoryBytes !== undefined && <progress aria-hidden="true" className="bar mt-1.5 block" max={vm.memoryMiB * 1024 ** 2} value={memoryBytes} />}
        </dd>
      </div>
    </dl>
  )
}

function VmCard({
  vm,
  list,
  pending,
  error,
  asked,
  onRun,
  onAsk,
  onConsole,
  onSaved,
  onCloned,
  onChanged,
}: {
  vm: Vm
  list: VmList
  pending?: 'start' | 'shutdown'
  error: string
  asked: boolean
  onRun: (a: 'start' | 'shutdown') => void
  onAsk: (a: AskAction) => void
  onConsole: () => void
  onSaved: (vm: Vm) => void
  onCloned: (vm: Vm) => void
  onChanged: () => void
}) {
  const { t, lang } = usePrefs()
  const [dialog, setDialog] = useState<'' | 'edit' | 'devices' | 'clone' | 'snapshots' | 'backup' | 'limits'>('')
  const closeDialog = () => setDialog('')
  const view = stateView(vm.state, t)
  const missing = vmOffline(vm, list, t)
  if (vm.state === 'broken') {
    return (
      <Card icon="vm" title={vm.id}>
        <Alert tone="crit" title={view.label}>
          {missing || t('Prüfe die Datei config.json im VM-Ordner. Die virtuelle Platte bleibt unverändert.', 'Check config.json in the VM directory. The virtual disk is unchanged.')}
        </Alert>
      </Card>
    )
  }
  const off = isOff(vm.state)
  const running = vm.state === 'running'
  const locked = Boolean(pending)
  const profile = profileOf(vm)
  const limits = limitsLine({ cpuLimit: vm.cpuLimit, cpuPriority: vm.cpuPriority }, t)
  return (
    <Card
      title={
        <>
          <TemplateIcon template={profile} />
          <span className="min-w-0 break-words">{vm.name}</span>
        </>
      }
      actions={
        <Badge tone={view.tone}>
          {inTransit(vm.state) && <Spinner className="size-3" />}
          {view.label}
        </Badge>
      }
      className="flex h-full flex-col"
    >
      <div className="flex-1 space-y-4">
        <KV
          items={[
            [t('Profil', 'Profile'), `${templateName(profile, t)} · ${TEMPLATES[profile].machine}`],
            [t('Ausstattung', 'Hardware'), t(`${vm.cpus} CPU · ${memory(vm.memoryMiB, lang)} RAM · ${vm.diskGiB} GiB Platte`, `${vm.cpus} CPU · ${memory(vm.memoryMiB, lang)} memory · ${vm.diskGiB} GiB disk`)],
            [t('Speicher', 'Storage'), <span className="wrap-anywhere">{storageLabel(list, storageOf(vm.storage), t)}</span>],
            ...(limits ? [[t('Grenzen', 'Limits'), limits] satisfies [string, ReactNode]] : []),
            ['ISO', vm.iso ? <span className="break-all">{baseName(vm.iso)}</span> : t('Keine eingelegt', 'None inserted')],
            [t('Netzwerk', 'Network'), vm.lanInterface ? t(`LAN über ${vm.lanInterface}`, `LAN via ${vm.lanInterface}`) : 'NAT'],
            ...(vm.mac ? [[t('MAC-Adresse', 'MAC address'), <span className="font-mono">{vm.mac}</span>] satisfies [string, ReactNode]] : []),
            ...(vm.devices?.length ? [[t('Durchgereicht', 'Passed through'), t(`${vm.devices.length} ${vm.devices.length === 1 ? 'Gerät' : 'Geräte'}`, `${vm.devices.length} device${vm.devices.length === 1 ? '' : 's'}`)] satisfies [string, ReactNode]] : []),
            [
              t('Autostart', 'Autostart'),
              vm.autostart ? t(`An · Reihenfolge ${vm.startOrder ?? 0} · Wartezeit ${vm.startDelay ?? 0} s`, `On · order ${vm.startOrder ?? 0} · delay ${vm.startDelay ?? 0} s`) : t('Aus', 'Off'),
            ],
          ]}
        />
        {vm.iso && (off || running) && (
          <p className="text-xs leading-relaxed text-stone-600 dark:text-stone-400">
            {t(
              'Beim Einschalten startet zuerst die ISO. Nach der Installation die VM herunterfahren und die ISO entfernen.',
              'The ISO boots first when the VM is switched on. After installing, shut the VM down and remove the ISO.',
            )}
          </p>
        )}
        {running && <VmUsage vm={vm} />}
        {vm.state === 'failed' && !error && (
          <Alert tone="crit">{t('Die VM ist unerwartet ausgegangen. Sie lässt sich erneut starten.', 'The VM stopped unexpectedly. You can start it again.')}</Alert>
        )}
        {missing && <Alert tone="warn">{missing}</Alert>}
        {vm.state === 'unknown' && !missing && (
          <Alert tone="warn">{t('Der Zustand lässt sich gerade nicht feststellen. Die Anzeige wird laufend aktualisiert.', 'The state cannot be determined right now. The view keeps updating.')}</Alert>
        )}
        {asked && (running || vm.state === 'stopping') && (
          <Alert tone="info">
            {t('Herunterfahren angefordert. Reagiert das Betriebssystem nicht, hilft „Sofort ausschalten“.', 'Shutdown requested. If the operating system does not respond, use “Switch off immediately”.')}
          </Alert>
        )}
        <ErrorText error={error} />
      </div>
      {(off || running) && (
        <div role="group" aria-label={t(`Aktionen für ${vm.name}`, `Actions for ${vm.name}`)} className="mt-5 flex flex-wrap gap-2">
          {off && (
            <>
              <Button size="sm" variant="primary" icon={ACTION_ICON.start} busy={pending === 'start'} disabled={locked} onClick={() => onRun('start')}>
                {t('Starten', 'Start')}
              </Button>
              {vm.iso && (
                <Button size="sm" icon={ACTION_ICON.eject} disabled={locked} onClick={() => onAsk('eject')}>
                  {t('ISO entfernen', 'Remove ISO')}
                </Button>
              )}
              <Button size="sm" icon="edit" disabled={locked} onClick={() => setDialog('edit')}>
                {t('Bearbeiten', 'Edit')}
              </Button>
              <Button size="sm" icon="cpu" disabled={locked} onClick={() => setDialog('devices')}>
                {t('Geräte', 'Devices')}
              </Button>
              <Button size="sm" icon="copy" disabled={locked} onClick={() => setDialog('clone')}>
                {t('Klonen', 'Clone')}
              </Button>
              <Button size="sm" icon="camera" disabled={locked} onClick={() => setDialog('snapshots')}>
                {t('Snapshots', 'Snapshots')}
              </Button>
              <Button size="sm" icon="backup" disabled={locked} onClick={() => setDialog('backup')}>
                {t('Sichern', 'Back up')}
              </Button>
              <Button size="sm" icon="sort" disabled={locked} onClick={() => setDialog('limits')}>
                {t('Grenzen', 'Limits')}
              </Button>
              <Button size="sm" icon={ACTION_ICON.delete} disabled={locked} onClick={() => onAsk('delete')}>
                {t('Löschen', 'Delete')}
              </Button>
            </>
          )}
          {running && (
            <>
              <Button size="sm" variant="primary" icon="monitor" onClick={onConsole}>
                {t('Konsole', 'Console')}
              </Button>
              <Button size="sm" icon={ACTION_ICON.shutdown} busy={pending === 'shutdown'} disabled={locked} onClick={() => onRun('shutdown')}>
                {t('Herunterfahren', 'Shut down')}
              </Button>
              <Button size="sm" icon={ACTION_ICON.stop} disabled={locked} onClick={() => onAsk('stop')}>
                {t('Sofort ausschalten', 'Switch off immediately')}
              </Button>
              <Button size="sm" icon="backup" disabled={locked} onClick={() => setDialog('backup')}>
                {t('Sichern', 'Back up')}
              </Button>
              <Button size="sm" icon="sort" disabled={locked} onClick={() => setDialog('limits')}>
                {t('Grenzen', 'Limits')}
              </Button>
            </>
          )}
        </div>
      )}
      {dialog === 'edit' && (
        <EditVm
          vm={vm}
          list={list}
          onSaved={(v) => {
            closeDialog()
            onSaved(v)
          }}
          onClose={closeDialog}
        />
      )}
      {dialog === 'devices' && (
        <DevicesDialog
          vm={vm}
          list={list}
          onSaved={(v) => {
            closeDialog()
            onSaved(v)
          }}
          onClose={closeDialog}
        />
      )}
      {dialog === 'clone' && (
        <CloneVm
          vm={vm}
          list={list}
          onCloned={(v) => {
            closeDialog()
            onCloned(v)
          }}
          onClose={closeDialog}
        />
      )}
      {dialog === 'snapshots' && <SnapshotsDialog vm={vm} storages={list} onChanged={onChanged} onClose={closeDialog} />}
      {dialog === 'backup' && <VmBackupDialog vm={vm} onClose={closeDialog} />}
      {dialog === 'limits' && (
        <VmLimitsDialog
          vm={vm}
          maxCpus={list.maxCpus}
          onSaved={(v) => {
            closeDialog()
            onSaved(v)
          }}
          onClose={closeDialog}
        />
      )}
    </Card>
  )
}
