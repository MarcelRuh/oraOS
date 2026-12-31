// Reiter „LXC-Container“: Liste, Aktionen und eigene Vorlagen.
import { type ReactNode, useState } from 'react'
import { flushSync } from 'react-dom'
import { Alert, Badge, Button, Card, CopyText, Details, Empty, KV, Loading, Spinner } from '../../components/ui'
import { cpuUsage, ramUsage } from '../../lib/format'
import { usePrefs } from '../../lib/prefs'
import { memory } from '../vms/types'
import { ConfirmLxc } from './ConfirmLxc'
import { LxcForm } from './LxcForm'
import { LxcIcon } from './LxcIcon'
import { LxcSnapshots } from './LxcSnapshots'
import { NameDialog } from './NameDialog'
import { PanelHead } from './PanelHead'
import { type Action, type Container, CUSTOM, freeName, isLan, type LxcList, measured, networkLabel, poolLabel, poolMissing, stateView, type Template, templateLabel, unlimited } from './types'
import { cardId, focusFirst, type Lxc } from './useLxc'

const NEW = 'lxc-new'

export function LxcPanel({ lxc, onTerminal }: { lxc: Lxc; onTerminal: (name: string) => void }) {
  const { t } = usePrefs()
  const { list } = lxc
  const [open, setOpen] = useState(false)
  const [formKey, setFormKey] = useState(0)
  const [template, setTemplate] = useState<Template | null>(null)
  const canCreate = Boolean(list?.available && list.templates.length > 0 && list.pools.length > 0)
  const own = list?.templates.filter((x) => x.id.startsWith(CUSTOM)) ?? []
  const failedCreate = lxc.failure?.body.action === 'create' && !open

  return (
    <>
      <PanelHead
        title={t('LXC-Container', 'LXC containers')}
        subtitle={t('Kleine Linux-Systeme, die sich den Kern mit diesem Gerät teilen. Sie starten schnell und brauchen wenig Speicher.', 'Small Linux systems that share the kernel with this device. They start quickly and need little memory.')}
        actions={
          <Button id={NEW} variant="primary" icon="plus" disabled={!canCreate} onClick={() => setOpen(true)}>
            {t('Neuer Container', 'New container')}
          </Button>
        }
      />
      <div className="space-y-4">
        <LxcStatus lxc={lxc} />
        {failedCreate && lxc.failure && (
          <Alert tone="crit" title={t('Der Container wurde nicht erstellt', 'The container was not created')}>
            <p>{lxc.failure.text}</p>
            <div className="mt-3 flex flex-wrap gap-2">
              <Button size="sm" onClick={() => setOpen(true)}>
                {t('Eingaben prüfen', 'Check entries')}
              </Button>
              <Button size="sm" variant="ghost" onClick={lxc.dismiss}>
                {t('Ausblenden', 'Dismiss')}
              </Button>
            </div>
          </Alert>
        )}
        {list && list.containers.length > 0 && (
          <ul aria-label={t('LXC-Container', 'LXC containers')} className="grid gap-4 lg:grid-cols-2">
            {list.containers.map((ct) => (
              <li key={ct.name} id={cardId(ct.name)} tabIndex={-1} aria-label={ct.name} className="min-w-0 rounded-lg">
                <LxcCard ct={ct} list={list} lxc={lxc} onTerminal={onTerminal} />
              </li>
            ))}
          </ul>
        )}
        {list?.available && list.containers.length === 0 && (
          <Empty icon="vm" title={t('Noch keine Container', 'No containers yet')}>
            {t('Ein Container eignet sich für einzelne Dienste wie einen Webserver oder eine Datenbank. Mit „Neuer Container“ geht es los.', 'A container is a good fit for single services such as a web server or a database. Start with “New container”.')}
          </Empty>
        )}
        {own.length > 0 && (
          <Card title={t('Eigene Vorlagen', 'Own templates')}>
            <ul className="divide-y divide-stone-200 dark:divide-ora-purple/15">
              {own.map((x) => (
                <li key={x.id} className="flex flex-wrap items-center gap-3 py-3 first:pt-0 last:pb-0">
                  <LxcIcon template={x.id} />
                  <p className="min-w-0 flex-1 font-medium break-words">{x.label}</p>
                  <Button size="sm" variant="ghost" icon="trash" disabled={lxc.busy} aria-label={t(`Vorlage ${x.label} löschen`, `Delete template ${x.label}`)} onClick={() => setTemplate(x)}>
                    {t('Löschen', 'Delete')}
                  </Button>
                </li>
              ))}
            </ul>
          </Card>
        )}
        {list && (
          <Details summary={t('Gut zu wissen', 'Good to know')}>
            <ul className="list-disc space-y-1.5 pl-5 text-stone-600 dark:text-stone-400">
              <li>{t('Container teilen sich den Linux-Kern mit diesem Gerät. Für fremde oder unsichere Software ist eine VM besser abgeschottet.', 'Containers share the Linux kernel with this device. A VM isolates unknown or unsafe software better.')}</li>
              <li>{t('Bearbeiten, Klonen, Snapshots und Vorlagen gehen nur, wenn der Container aus ist. Sichern geht immer.', 'Editing, cloning, snapshots and templates only work while the container is off. Backups always work.')}</li>
              <li>{t('Beim Speichern und beim Start über die Oberfläche prüft oraOS feste IPs auch bei gestoppten Containern. Im Heimnetz fragt es zusätzlich die gewünschte Adresse ab. Geräte, die nicht antworten, können unentdeckt bleiben. Nimm eine freie Adresse außerhalb des DHCP-Bereichs deines Routers.', 'When you save or start a container here, oraOS checks for fixed IPs even on stopped containers. It also checks the requested address on the home network. Devices that do not respond may go undetected. Choose an unused address outside your router’s DHCP range.')}</li>
              <li>{t('Sicherungen liegen unverschlüsselt auf der Systemplatte dieses Geräts. Sie schützen nicht, wenn diese Platte ausfällt.', 'Backups are stored unencrypted on this device’s system disk. They do not protect you if that disk fails.')}</li>
            </ul>
          </Details>
        )}
      </div>
      {list && canCreate && (
        <LxcForm
          key={formKey}
          list={list}
          lxc={lxc}
          open={open}
          onClose={() => setOpen(false)}
          onDone={() => {
            setOpen(false)
            setFormKey((n) => n + 1)
          }}
        />
      )}
      {template && <ConfirmLxc body={{ action: 'delete-template', name: template.id }} label={template.id.slice(CUSTOM.length)} lxc={lxc} onClose={() => setTemplate(null)} />}
    </>
  )
}

// Laden, Störungen und was gerade läuft – in beiden Reitern gleich.
export function LxcStatus({ lxc }: { lxc: Lxc }) {
  const { t } = usePrefs()
  const { list, failure } = lxc
  return (
    <>
      {!list && lxc.loading && <Loading label={t('Container werden geladen …', 'Loading containers …')} />}
      {lxc.error && (
        <Alert tone={list ? 'warn' : 'crit'} title={list ? t('Der angezeigte Stand kann veraltet sein', 'What you see may be out of date') : t('Die Container konnten nicht geladen werden', 'The containers could not be loaded')}>
          <p>{lxc.error}</p>
          <Button size="sm" icon="refresh" className="mt-3" onClick={() => void lxc.reload()}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        </Alert>
      )}
      {list && !list.available && <Alert tone="warn" title={t('LXC-Container sind gerade nicht verfügbar', 'LXC containers are not available right now')}>{list.reason === 'LXC ist im Entwicklungsmodus ausgeschaltet.' ? t(list.reason, 'LXC is disabled in development mode.') : list.reason}</Alert>}
      {list?.error && <Alert tone="warn" title={t('Nicht alles ließ sich abfragen', 'Not everything could be read')}>{list.error}</Alert>}
      {/* Immer im Dokument, sonst überhören Screenreader die erste Meldung. */}
      <div role="status" className="empty:hidden">
        {lxc.op ? (
          <Card>
            <div className="flex items-center gap-3">
              <Spinner className="size-5 shrink-0" />
              <p className="min-w-0 flex-1 font-medium break-words">{lxc.progress}</p>
            </div>
          </Card>
        ) : list?.busy ? (
          <Card>
            <div className="flex items-center gap-3">
              <Spinner className="size-5 shrink-0" />
              <p className="min-w-0 flex-1 break-words">{t('Es läuft gerade eine andere Aktion, zum Beispiel die nächtliche Sicherung. Danach sind die Knöpfe wieder frei.', 'Another action is running, for example the nightly backup. The buttons will be available again afterwards.')}</p>
            </div>
          </Card>
        ) : lxc.notice ? (
          <p className="text-sm font-medium text-stone-700 dark:text-stone-300">{lxc.notice}</p>
        ) : null}
      </div>
      {failure && failure.owner === null && failure.body.action !== 'create' && <Failure lxc={lxc} />}
    </>
  )
}

// Liegt es an der festen Adresse, führt onEdit direkt zu ihrem Feld.
function Failure({ lxc, onEdit }: { lxc: Lxc; onEdit?: () => void }) {
  const { t } = usePrefs()
  return (
    <Alert tone="crit" title={t('Das hat nicht geklappt', 'That did not work')}>
      <p>{lxc.failure?.text}</p>
      <div className="mt-3 flex flex-wrap gap-2">
        {onEdit && lxc.failure?.code === 'ip' && (
          <Button size="sm" onClick={onEdit}>
            {t('Adresse ändern', 'Change address')}
          </Button>
        )}
        <Button size="sm" variant="ghost" onClick={lxc.dismiss}>
          {t('Ausblenden', 'Dismiss')}
        </Button>
      </div>
    </Alert>
  )
}

type Dialog = 'edit' | 'snapshots' | 'clone' | 'publish' | 'force' | 'delete'

function LxcCard({ ct, list, lxc, onTerminal }: { ct: Container; list: LxcList; lxc: Lxc; onTerminal: (name: string) => void }) {
  const { t, lang } = usePrefs()
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const view = stateView(ct, t)
  const working = lxc.op?.name === ct.name
  const locked = lxc.busy || view.moving || !list.available
  const off = !ct.running
  const run = (action: Action) => void lxc.run({ action, name: ct.name })
  // Der Knopf, der den Dialog geöffnet hat, kann inzwischen fehlen.
  const close = () => {
    flushSync(() => setDialog(null))
    focusFirst([cardId(ct.name), NEW])
  }
  const keys = (
    <Alert tone="warn">
      {t('Auch Passwörter, Schlüssel und Zugangsdaten werden mitkopiert. Bitte ändere sie in der Kopie, bevor sie ans Netz geht.', 'Passwords, keys and credentials are copied as well. Please change them in the copy before it goes online.')}
    </Alert>
  )
  const address = ct.address ? <CopyText text={ct.address} /> : ct.ip || (ct.running ? t('Noch keine Adresse', 'No address yet') : t('Kommt beim Start', 'Assigned at start'))
  const missing = poolMissing(ct.pool, list)
  const items: [string, ReactNode][] = [
    [t('System', 'System'), templateLabel(ct.template, list.templates)],
    [t('Leistung', 'Resources'), `${ct.cores === 1 ? t('1 Kern', '1 core') : t(`${ct.cores} Kerne`, `${ct.cores} cores`)} · ${memory(ct.memory, lang)}`],
    [t('Speicher', 'Storage'), missing ? poolLabel(ct.pool, list, t) : unlimited(ct.pool) || ct.disk === 0 ? t(`${poolLabel(ct.pool, list, t)}, ohne Größengrenze`, `${poolLabel(ct.pool, list, t)}, no size limit`) : `${ct.disk} GiB · ${poolLabel(ct.pool, list, t)}`],
    [t('Netzwerk', 'Network'), networkLabel(ct.network, t)],
    [t('Adresse', 'Address'), address],
    [t('Automatisch', 'Automatic'), [ct.auto && t('startet mit dem Gerät', 'starts with the device'), ct.daily && t('jede Nacht gesichert', 'backed up every night')].filter(Boolean).join(', ') || t('Nichts', 'Nothing')],
  ]

  return (
    <>
      <Card
        title={
          <>
            <LxcIcon template={ct.template} />
            <span className="min-w-0 break-words">{ct.name}</span>
          </>
        }
        actions={
          <Badge tone={working ? 'warn' : view.tone}>
            {(working || view.moving) && <Spinner className="size-3" />}
            {working ? t('Einen Moment', 'One moment') : view.label}
          </Badge>
        }
        className="flex h-full flex-col"
      >
        <div className="flex-1 space-y-4">
          <KV items={items} />
          {missing && <Alert tone="warn">{t('Die Einzelfestplatte dieses Containers ist nicht verfügbar. Schließe sie wieder an, um ihn zu nutzen.', 'The single drive of this container is not available. Reconnect it to use the container.')}</Alert>}
          {ct.running && <Usage ct={ct} />}
          {lxc.failure?.owner === ct.name && dialog === null && <Failure lxc={lxc} onEdit={off && !locked ? () => setDialog('edit') : undefined} />}
        </div>
        <div role="group" aria-label={t(`Aktionen für ${ct.name}`, `Actions for ${ct.name}`)} className="mt-5 flex flex-wrap gap-2">
          {off ? (
            <>
              <Button size="sm" variant="primary" icon="play" disabled={locked} onClick={() => run('start')}>
                {t('Starten', 'Start')}
              </Button>
              <Button size="sm" icon="edit" disabled={locked} onClick={() => setDialog('edit')}>
                {t('Bearbeiten', 'Edit')}
              </Button>
            </>
          ) : (
            <>
              <Button size="sm" variant="primary" icon="terminal" onClick={() => onTerminal(ct.name)}>
                Terminal
              </Button>
              <Button size="sm" icon="stop" disabled={locked} onClick={() => run('stop')}>
                {t('Herunterfahren', 'Shut down')}
              </Button>
              <Button size="sm" icon="refresh" disabled={locked} onClick={() => run('restart')}>
                {t('Neu starten', 'Restart')}
              </Button>
            </>
          )}
          <Button size="sm" icon="camera" disabled={!list.available} onClick={() => setDialog('snapshots')}>
            Snapshots
          </Button>
          <Button size="sm" icon="backup" disabled={locked} onClick={() => run('backup')}>
            {t('Sichern', 'Back up')}
          </Button>
          {off ? (
            <>
              <Button size="sm" icon="copy" disabled={locked} onClick={() => setDialog('clone')}>
                {t('Klonen', 'Clone')}
              </Button>
              <Button size="sm" icon="upload" disabled={locked} onClick={() => setDialog('publish')}>
                {t('Als Vorlage', 'As template')}
              </Button>
              <Button size="sm" variant="ghost" icon="trash" disabled={locked} onClick={() => setDialog('delete')}>
                {t('Löschen', 'Delete')}
              </Button>
            </>
          ) : (
            <Button size="sm" variant="ghost" icon="power" disabled={lxc.busy || !list.available} onClick={() => setDialog('force')}>
              {t('Sofort ausschalten', 'Turn off now')}
            </Button>
          )}
        </div>
      </Card>
      {dialog === 'edit' && <LxcForm ct={ct} list={list} lxc={lxc} open onClose={close} onDone={close} />}
      {dialog === 'snapshots' && <LxcSnapshots ct={ct} lxc={lxc} onClose={close} />}
      {(dialog === 'force' || dialog === 'delete') && <ConfirmLxc body={{ action: dialog, name: ct.name }} label={ct.name} lxc={lxc} onClose={close} />}
      {dialog === 'clone' && (
        <NameDialog
          title={t(`„${ct.name}“ klonen`, `Clone “${ct.name}”`)}
          label={t('Name des Klons', 'Name of the clone')}
          hint={t('Kleinbuchstaben, Ziffern und Bindestriche', 'Lowercase letters, digits and hyphens')}
          action={t('Klonen', 'Clone')}
          initial={freeName(`${ct.name.slice(0, 30)}-${t('kopie', 'copy')}`, list.containers.map((c) => c.name))}
          taken={list.containers.map((c) => c.name)}
          build={(target) => ({ action: 'clone', name: ct.name, target })}
          lxc={lxc}
          onClose={close}
        >
          {isLan(ct.network) && (
            <Alert tone="info">
              {t(`Der Klon kommt ins private Netz, damit ${ct.ip} nicht doppelt vergeben ist. Unter „Bearbeiten“ gibst du ihm eine eigene Adresse im Heimnetz.`, `The clone joins the private network so that ${ct.ip} is not used twice. Use “Edit” to give it its own address on the home network.`)}
            </Alert>
          )}
          {keys}
        </NameDialog>
      )}
      {dialog === 'publish' && (
        <NameDialog
          title={t(`Vorlage aus „${ct.name}“`, `Template from “${ct.name}”`)}
          label={t('Name der Vorlage', 'Name of the template')}
          hint={t('Kleinbuchstaben, Ziffern und Bindestriche. Neue Container können damit starten.', 'Lowercase letters, digits and hyphens. New containers can start from it.')}
          action={t('Vorlage erstellen', 'Create template')}
          initial={freeName(ct.name, list.templates.map((x) => x.id.replace(CUSTOM, '')))}
          taken={list.templates.filter((x) => x.id.startsWith(CUSTOM)).map((x) => x.id.slice(CUSTOM.length))}
          build={(target) => ({ action: 'publish', name: ct.name, target })}
          lxc={lxc}
          onClose={close}
        >
          {keys}
        </NameDialog>
      )}
    </>
  )
}

function Usage({ ct }: { ct: Container }) {
  const { t, lang } = usePrefs()
  const { cpu, ram } = measured(ct)
  return (
    <dl aria-label={t('Aktueller Verbrauch', 'Current usage')} className="grid grid-cols-2 gap-4 text-sm tabular-nums">
      <div>
        <dt className="text-xs text-stone-600 dark:text-stone-400">CPU</dt>
        <dd className="font-semibold">
          {ct.cpuPending ? t('Messung läuft …', 'Measuring …') : cpuUsage(cpu, lang)}
          {cpu !== undefined && <progress aria-hidden="true" className="bar mt-1.5 block" max={Math.max(1, ct.cores) * 100} value={cpu} />}
        </dd>
      </div>
      <div>
        <dt className="text-xs text-stone-600 dark:text-stone-400">RAM</dt>
        <dd className="font-semibold">
          {ramUsage(ram, lang)}
          {ram !== undefined && <progress aria-hidden="true" className="bar mt-1.5 block" max={Math.max(1, ct.memory) * 1024 ** 2} value={ram} />}
        </dd>
      </div>
    </dl>
  )
}
