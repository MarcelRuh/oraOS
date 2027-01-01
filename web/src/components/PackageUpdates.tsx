// Updates für Debian und ZFS unter System → Updates: suchen, Plan ansehen, bewusst bestätigen.
import { useEffect, useId, useRef, useState } from 'react'
import { api, errorText } from '../api/client'
import { useEvents } from '../lib/events'
import { dateTime } from '../lib/format'
import { installable, packageCounts, packageProblem, packagesBusy, packagesFresh, packagesPending, splitPackages, type PackageChange, type PackageStatus } from '../lib/packageUpdates'
import { usePrefs } from '../lib/prefs'
import { useApi } from '../lib/useApi'
import { useStatusPoll } from '../lib/useStatusPoll'
import { PackageProgress } from './PackageProgress'
import { openPower } from './Power'
import { Alert, Button, Card, Details, ErrorText, KV, Loading, Modal, Spinner } from './ui'

type Plan = PackageStatus & { plan: string }

function PackageList({ packages }: { packages: PackageChange[] }) {
  const { t } = usePrefs()
  const { debian, zfs } = splitPackages(packages)
  return (
    <div className="space-y-4 text-sm">
      {([['ZFS', zfs], ['Debian', debian]] as const).map(([name, list]) => list.length > 0 && (
        <div key={name}>
          <h3 className="font-semibold">{name} ({list.length})</h3>
          <ul className="divide-y divide-stone-200 dark:divide-white/10">
            {list.map((p) => (
              <li key={p.name} className="py-2 [overflow-wrap:anywhere]">
                <span className="block font-medium">{p.name}</span>
                <span className="block font-mono text-xs text-stone-600 dark:text-stone-400">
                  {p.current ? (
                    <>
                      <span className="sr-only">{t('von', 'from')} </span>{p.current}
                      <span aria-hidden="true"> → </span><span className="sr-only"> {t('auf', 'to')} </span>{p.version}
                    </>
                  ) : <>{t('neu:', 'new:')} {p.version}</>}
                </span>
              </li>
            ))}
          </ul>
        </div>
      ))}
    </div>
  )
}

/** plan ist der Stand beim Öffnen. Nur genau diese Liste wird bestätigt und gesendet. */
function ConfirmPackages({ plan, current, onClose, onStarted, onFailed }: { plan: Plan; current: boolean; onClose: () => void; onStarted: (status: PackageStatus) => void; onFailed: () => Promise<void> }) {
  const { t } = usePrefs()
  const listId = useId()
  const [accepted, setAccepted] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const added = plan.packages.filter((p) => !p.current).length
  const kernel = plan.packages.some((p) => p.name.startsWith('linux-image-'))
  const n = plan.packages.length
  const install = async () => {
    setBusy(true)
    setErr('')
    try {
      onStarted(await api.post<PackageStatus>('/system/packages', { action: 'install', plan: plan.plan }))
    } catch (e) {
      setErr(errorText(e))
      // Der Dienst kann den Auftrag trotz verlorener Antwort ausführen.
      await onFailed()
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t('Debian- und ZFS-Updates installieren', 'Install Debian and ZFS updates')}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" icon="download" busy={busy} disabled={!accepted || !current} onClick={() => void install()}>
            {n === 1 ? t('1 Paket installieren', 'Install 1 package') : t(`${n} Pakete installieren`, `Install ${n} packages`)}
          </Button>
        </>
      }
    >
      <p id={listId}>
        {packageCounts(plan.packages, t)}
        {added > 0 && <span className="block text-sm">{added === 1 ? t('1 Paket davon ist neu.', '1 of these packages is new.') : t(`${added} Pakete davon sind neu.`, `${added} of these packages are new.`)}</span>}
      </p>
      <div role="region" aria-labelledby={listId} tabIndex={0} className="scroll-thin max-h-60 overflow-y-auto rounded-md px-4 py-3 ring-1 ring-stone-200 dark:ring-white/15">
        <PackageList packages={plan.packages} />
      </div>
      <Alert tone="warn" title={t('Vor der Installation', 'Before you install')}>
        <ul className="list-disc space-y-1 pl-5">
          <li>{t('Sichere deine wichtigen Daten.', 'Back up your important data.')}</li>
          <li>{t('Oberfläche, Freigaben, Apps und VMs können zeitweise ausfallen. Lass dein Gerät eingeschaltet.', 'The interface, shares, apps and VMs may be unavailable for a while. Keep your device switched on.')}</li>
          <li>
            {kernel
              ? t('Der neue Kernel läuft erst nach einem Neustart. Den startest du selbst.', 'The new kernel only runs after a restart. You start that yourself.')
              : t('Danach kann ein Neustart nötig sein. Den startest du selbst.', 'A restart may be needed afterwards. You start that yourself.')}
          </li>
          <li>{t('Deine ZFS-Pools behalten ihr Format.', 'Your ZFS pools keep their format.')}</li>
        </ul>
      </Alert>
      <label className="flex min-h-11 cursor-pointer items-center gap-3 text-sm font-medium">
        <input type="checkbox" className="size-5 shrink-0 accent-brand-600" disabled={busy || !current} checked={accepted} onChange={(e) => setAccepted(e.target.checked)} />
        {t('Ich habe die Liste geprüft und meine Daten gesichert.', 'I have reviewed the list and backed up my data.')}
      </label>
      {!current && !busy && (
        <Alert tone="warn" title={t('Diese Liste gilt nicht mehr.', 'This list is no longer valid.')}>
          {t('Der Stand hat sich geändert. Schließe das Fenster und prüfe die Updates noch einmal.', 'The status has changed. Close this window and review the updates again.')}
        </Alert>
      )}
      <ErrorText error={err} reveal />
    </Modal>
  )
}

export function PackageUpdates({ focus }: { focus: boolean }) {
  const { t, lang } = usePrefs()
  const pk = useApi<PackageStatus>('/system/packages')
  const box = useRef<HTMLDivElement>(null)
  const [confirming, setConfirming] = useState<Plan>()
  const [checking, setChecking] = useState(false)
  const [err, setErr] = useState('')
  const { data, reload } = pk
  const working = !!data && packagesBusy(data)
  useEvents(['packages', 'ws.open'], () => void reload())
  useStatusPoll(working, reload, 2000)
  // Läuft die Installation schon, ist die Rückfrage erledigt – auch wenn die Antwort verloren ging.
  if (confirming && data?.state === 'installing') setConfirming(undefined)
  // Der Hinweis auf der Startseite führt direkt hierher, auf dem Handy unter die oraOS-Karte.
  const arrived = focus && !pk.loading
  useEffect(() => {
    if (!arrived) return
    box.current?.scrollIntoView({ block: 'start' })
    box.current?.focus({ preventScroll: true })
  }, [arrived])
  const check = async () => {
    setChecking(true)
    setErr('')
    try {
      pk.set(await api.post<PackageStatus>('/system/packages', { action: 'check' }))
    } catch (e) {
      setErr(errorText(e))
      await reload()
    } finally {
      setChecking(false)
    }
  }
  const started = (status: PackageStatus) => {
    setErr('')
    setConfirming(undefined)
    pk.set(status)
    // Der auslösende Knopf ist weg. Der Fokus bleibt bei dieser Karte.
    requestAnimationFrame(() => box.current?.focus())
  }
  const content = () => {
    if (pk.loading) return <Loading />
    const problem = data && packageProblem(data, t)
    const report = data && (
      <>
        <PackageProgress data={data} t={t} offline={!!pk.error} />
        {problem && (
          <Alert tone={problem.tone} title={problem.title}>
            <p>{problem.text}</p>
            {problem.command && <code className="block py-1 break-all">{problem.command}</code>}
          </Alert>
        )}
      </>
    )
    if (!data || (pk.error && !working)) return (
      <div className="space-y-4">
        <Alert tone="crit" title={t('Der Stand von Debian und ZFS konnte nicht geladen werden.', 'Could not load the Debian and ZFS status.')}>
          <p>{pk.error}</p>
          <Button size="sm" onClick={() => void reload()}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>
        {/* Ein gemeldeter Fehler und die Warnung vor einem Neustart gelten auch ohne Verbindung weiter. */}
        {data?.state === 'failed' && report}
      </div>
    )
    if (data.state === 'disabled') return (
      <Alert tone="info">{t('Im Entwicklungsmodus sucht und installiert oraOS keine Pakete.', 'In development mode oraOS does not check for or install packages.')}</Alert>
    )
    const fresh = packagesFresh(data)
    const pending = packagesPending(data)
    const { debian, zfs } = splitPackages(data.packages)
    const count = (n: number) => {
      if (!fresh && !pending) return '–'
      return n === 0 ? t('keine Updates', 'no updates') : n === 1 ? t('1 Paket', '1 package') : t(`${n} Pakete`, `${n} packages`)
    }
    const held = data.held ?? 0
    return (
      <div className="space-y-4">
        <KV
          items={[
            ['Debian', count(debian.length)],
            ['ZFS', count(zfs.length)],
            // Während einer Suche und nach einem Fehler nennt der Dienst keinen Zeitpunkt. „Noch nie“ wäre dann falsch.
            ...(data.checkedAt || data.state === 'idle'
              ? [[t('Letzte erfolgreiche Suche', 'Last successful check'), data.checkedAt ? dateTime(data.checkedAt, lang) : t('noch nie', 'never')] as [string, string]]
              : []),
          ]}
        />
        {working && (
          <div className="flex items-center gap-3" role="status">
            <Spinner />
            <span>
              {(!pk.error || !data.progress) && (data.state === 'checking'
                ? t('Suche nach Debian- und ZFS-Updates …', 'Checking for Debian and ZFS updates …')
                : data.progress
                  ? t('Paketupdate läuft. Lass dein Gerät eingeschaltet.', 'Package update in progress. Keep your device switched on.')
                  : t('Pakete werden installiert. Lass dein Gerät eingeschaltet …', 'Installing packages. Keep your device switched on …'))}
              {pk.error && data.progress && data.state === 'installing' && t('Lass dein Gerät eingeschaltet.', 'Keep your device switched on.')}
              {pk.error && <span className="block text-sm">{t('Verbindung unterbrochen. Der Status wird erneut abgefragt.', 'Connection interrupted. Retrying status check.')}</span>}
            </span>
          </div>
        )}
        {report}
        {data.state === 'done' && !problem && <Alert tone="ok">{t('Die Pakete sind installiert.', 'The packages are installed.')}</Alert>}
        {/* Vor einem Neustart muss ein gescheiterter Paketvorgang geklärt sein. */}
        {data.rebootRequired && !working && problem?.tone !== 'crit' && (
          <Alert tone="warn" title={t('Neustart nötig', 'Restart needed')}>
            <p className="mb-2">{t('Einige Updates wirken erst nach einem Neustart. oraOS startet nicht von selbst neu.', 'Some updates only take effect after a restart. oraOS does not restart by itself.')}</p>
            <Button size="sm" icon="refresh" onClick={() => openPower('reboot')}>{t('Neu starten …', 'Restart …')}</Button>
          </Alert>
        )}
        {fresh && !pending && (
          <Alert tone={held > 0 ? 'info' : 'ok'}>{t('Bei der letzten Suche gab es keine Updates zum Installieren.', 'The last check found no updates to install.')}</Alert>
        )}
        {held > 0 && (
          <p className="text-sm text-stone-600 dark:text-stone-400">
            {held === 1
              ? t('1 Paket wird zurückgehalten und bleibt unverändert.', '1 package is held back and stays unchanged.')
              : t(`${held} Pakete werden zurückgehalten und bleiben unverändert.`, `${held} packages are held back and stay unchanged.`)}
          </p>
        )}
        {pending && (
          <Details summary={t('Pakete und Versionen', 'Packages and versions')}>
            <PackageList packages={data.packages} />
          </Details>
        )}
        <ErrorText error={err} />
        <div className="flex flex-wrap gap-3">
          <Button icon="refresh" busy={checking} disabled={working || checking} onClick={() => void check()}>
            {t('Nach Paketupdates suchen', 'Check for package updates')}
          </Button>
          {installable(data) && (
            <Button variant="primary" icon="download" disabled={checking} onClick={() => setConfirming(data)}>
              {t('Prüfen und installieren', 'Review and install')}
            </Button>
          )}
        </div>
      </div>
    )
  }
  return (
    <div ref={box} tabIndex={-1} role="group" aria-label={t('Debian und ZFS aktualisieren', 'Update Debian and ZFS')} className="min-w-0 scroll-mt-4 rounded-xl">
      <Card title={t('Debian und ZFS aktualisieren', 'Update Debian and ZFS')} icon="server">{content()}</Card>
      {confirming && (
        <ConfirmPackages
          key={confirming.plan}
          plan={confirming}
          current={!!data && installable(data) && data.plan === confirming.plan}
          onClose={() => setConfirming(undefined)}
          onStarted={started}
          onFailed={reload}
        />
      )}
    </div>
  )
}
