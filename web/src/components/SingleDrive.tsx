// Einzellaufwerk unter „Speicher“: freie Platte einrichten, danach auf Wunsch
// ganz /DATA dorthin und wieder zurück umziehen, jeweils erst beim nächsten Neustart.
import { useId, useState, type FormEvent } from 'react'
import { api, errorText, type S } from '../api/client'
import { rootLabel } from '../lib/fileRoots'
import { bytes } from '../lib/format'
import type { Tone } from '../lib/labels'
import { usePrefs } from '../lib/prefs'
import { Link } from '../lib/router'
import { moveOffer, moveRequest, nameProblem, SINGLE_NAME, singleStage, wipeKey, type Move, type SingleDisk, type SingleView } from '../lib/singleStorage'
import { diskLabel } from '../pages/Disks'
import { Icon } from './icons'
import { DiskReview } from './PoolWizard'
import { openPower } from './Power'
import { Capacity, FolderLink, SetupCard } from './StorageOverview'
import { Alert, Badge, Button, cx, ErrorText, Modal, TextField } from './ui'

type T = (de: string, en: string) => string

const muted = 'text-stone-600 dark:text-stone-400'

function badge(d: SingleDisk, t: T): { tone: Tone; text: string } {
  if (!d.online) return { tone: d.state === 'active' ? 'crit' : 'warn', text: t('Nicht verbunden', 'Not connected') }
  switch (singleStage(d)) {
    case 'pending': return { tone: 'info', text: t('Umzug vorgemerkt', 'Move scheduled') }
    case 'returning': return { tone: 'info', text: t('Rückumzug vorgemerkt', 'Move back scheduled') }
    case 'active': return { tone: 'ok', text: t('/DATA liegt hier', 'Holds /DATA') }
    case 'failed': return { tone: 'warn', text: t('Umzug fehlgeschlagen', 'Move failed') }
    case 'return-failed': return { tone: 'warn', text: t('Rückumzug fehlgeschlagen', 'Move back failed') }
    default: return { tone: 'ok', text: t('Bereit', 'Ready') }
  }
}

export function SingleDrive({ view, disks, onSetup, onView }: {
  view: SingleView
  /** Platten, die sich einrichten lassen; undefined, solange die Plattenliste fehlt. */
  disks: S['Disk'][] | undefined
  onSetup: () => void
  onView: (view: SingleView) => void
}) {
  const { t } = usePrefs()
  const id = useId()
  const [moving, setMoving] = useState<Move>()
  const drive = view.disks[0]
  if (!drive) return (
    <SetupCard icon="disk" title={t('Einzellaufwerk', 'Single drive')} data-single="none"
      action={<Button size="sm" icon="plus" disabled={!disks?.length} onClick={onSetup}>{t('Laufwerk einrichten', 'Set up drive')}</Button>}>
      <p>{t('Eine einzelne SSD oder Festplatte ohne ZFS und RAID, zum Beispiel für Dateien und Apps.', 'One SSD or hard disk without ZFS or RAID, for example for files and apps.')}</p>
      {disks?.length === 0 && <p>{t('Dafür brauchst du ein freies Laufwerk, das kein System und keinen Speicher enthält.', 'You need an available drive that is not used by the system or another storage.')}</p>}
      {!!disks?.length && disks.every((d) => d.hasData) && <p>{t('Auf jedem freien Laufwerk sind noch Daten. Beim Einrichten kannst du ein Laufwerk auswählen und löschen.', 'Every available drive still contains data. You can choose and erase a drive during setup.')}</p>}
    </SetupCard>
  )

  const state = badge(drive, t)
  const stage = singleStage(drive)
  const offer = moveOffer(drive)
  // Gilt auch, solange ein Rückumzug nur vorgemerkt oder fehlgeschlagen ist.
  const holdsData = drive.online && drive.state === 'active'
  const own = rootLabel({ kind: 'single', name: drive.name, dataDrive: drive.name }, t)
  return (
    <section aria-labelledby={id} data-single={stage} className="ora-panel @container rounded-lg px-4 py-3">
      <div className="grid grid-cols-[1fr_auto] items-center gap-x-2 gap-y-1 @lg:grid-cols-[35%_1fr_auto] @2xl:gap-x-5">
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
          <h3 id={id} className="flex min-w-0 items-center gap-2 text-sm font-semibold">
            <Icon name="disk" className="size-5 shrink-0 text-ora-green" /><span className="wrap-anywhere">{drive.name}</span>
          </h3>
          <Badge tone={state.tone}>{state.text}</Badge>
        </div>
        {drive.online && <>
          <div className="col-start-1 @lg:col-start-2 @lg:row-start-1">
            <Capacity space={{ size: drive.totalBytes, free: drive.availableBytes, used: drive.totalBytes - drive.availableBytes }} />
          </div>
          <div className="col-start-2 row-span-2 row-start-1 @lg:col-start-3 @lg:row-span-1">
            <FolderLink root={{ kind: 'single', name: drive.name, path: holdsData ? '/DATA' : drive.path }} />
          </div>
        </>}
      </div>
      <div className="mt-2 space-y-2 text-sm">
        {stage === 'offline' ? (
          <Alert tone={state.tone} title={drive.state === 'active'
            ? t('Dateien und Apps aus /DATA sind gerade nicht erreichbar.', 'Files and apps in /DATA are currently unavailable.')
            : t('Das Laufwerk ist nicht erreichbar.', 'The drive is not reachable.')}>
            <p>{t('Schalte das Gerät aus, prüfe Kabel und Einschub und starte es neu. Formatiere das Laufwerk nicht neu, die Daten können noch darauf sein.', 'Shut the device down, check the cable and bay, then start it again. Do not reformat the drive, your data may still be on it.')}</p>
            {drive.error && <p>{drive.error}</p>}
          </Alert>
        ) : stage === 'pending' || stage === 'returning' ? (
          <Alert tone="info" title={stage === 'pending'
            ? t('/DATA zieht beim nächsten Neustart um.', '/DATA moves on the next restart.')
            : t('/DATA zieht beim nächsten Neustart auf die Systemplatte zurück.', '/DATA moves back to the system disk on the next restart.')}>
            <p>{t('Bis dahin kannst du alles normal weiter nutzen. Beim Neustart kopiert und prüft oraOS alle Dateien. Das kann je nach Datenmenge Stunden dauern, so lange ist das Gerät nicht erreichbar. Schalte es dabei nicht aus.', 'Until then you can keep using everything as usual. During the restart oraOS copies and verifies every file. Depending on the amount of data this can take hours, and the device is unavailable meanwhile. Do not switch it off.')}</p>
            <Button size="sm" icon="refresh" className="mt-2" onClick={() => openPower('reboot')}>{t('Jetzt neu starten …', 'Restart now …')}</Button>
          </Alert>
        ) : stage === 'active' ? (
          <p className={muted}>{t('Dateien und AppData aus /DATA liegen auf diesem Laufwerk. Die alten Daten sind als Kopie auf der Systemplatte geblieben und belegen dort weiter Platz.', 'Files and AppData in /DATA are on this drive. The old data remains as a copy on the system disk and still takes up space there.')}</p>
        ) : stage === 'return-failed' ? (
          <Alert tone="warn" title={t('Der Rückumzug von /DATA ist fehlgeschlagen.', '/DATA could not be moved back to the system disk.')}>
            <p>{drive.error}</p>
            <p>{t(`Deine Daten liegen weiter auf „${drive.name}“ und werden dort genutzt.`, `Your data is still on “${drive.name}” and used from there.`)}</p>
          </Alert>
        ) : stage === 'returned' ? (
          <p className={muted}>{t('/DATA liegt wieder auf der Systemplatte und wird nur dort genutzt. Die frühere Fassung ist als Kopie auf diesem Laufwerk geblieben und belegt weiter Platz.', '/DATA is back on the system disk and only used from there. The earlier version remains as a copy on this drive and still takes up space.')}</p>
        ) : stage === 'failed' ? (
          <Alert tone="warn" title={t('Der Umzug von /DATA hat nicht geklappt.', 'Moving /DATA did not work.')}>
            {drive.error && <p>{drive.error}</p>}
            <p>{t('Deine Daten liegen unverändert auf der Systemplatte und werden dort weiter genutzt.', 'Your data is unchanged on the system disk and still used from there.')}</p>
          </Alert>
        ) : (
          <p className={muted}>{t('Eigene Ablage in „Dateien“. Apps und persönliche Ordner in /DATA liegen noch auf der Systemplatte.', 'Separate storage in “Files”. Apps and personal folders in /DATA are still on the system disk.')}</p>
        )}
        {offer === 'here' && (
          <Button size="sm" icon={stage === 'failed' ? 'refresh' : 'arrow'} onClick={() => setMoving(offer)}>
            {stage === 'failed' ? t('Umzug erneut versuchen …', 'Try the move again …') : t('/DATA hierher umziehen …', 'Move /DATA here …')}
          </Button>
        )}
        {holdsData && (
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
            <Link to={'/files?path=' + encodeURIComponent(drive.path)} className="inline-flex min-h-11 min-w-0 items-center gap-1 font-medium text-brand-700 hover:underline dark:text-brand-400"><span className="wrap-anywhere">{t(`„${own}“ öffnen`, `Open “${own}”`)}</span> <Icon name="arrow" className="size-4 shrink-0" /></Link>
            {offer === 'back' && (
              <Button size="sm" icon={stage === 'return-failed' ? 'refresh' : undefined} onClick={() => setMoving(offer)}>
                {stage === 'return-failed' ? t('Rückumzug wiederholen …', 'Try moving back again …') : t('Zurück auf die Systemplatte …', 'Move back to system disk …')}
              </Button>
            )}
          </div>
        )}
      </div>
      {moving && moving === offer && <MoveDataModal view={view} drive={drive} move={moving} onClose={() => setMoving(undefined)} onDone={(next) => { onView(next); setMoving(undefined) }} />}
    </section>
  )
}

export function MoveDataModal({ view, drive, move, onClose, onDone }: { view: SingleView; drive: SingleDisk; move: Move; onClose: () => void; onDone: (view: SingleView) => void }) {
  const { t, lang } = usePrefs()
  const form = useId()
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const ready = typed.trim() === drive.name
  const back = move === 'back'
  const [from, to] = back ? [drive, view.system] : [view.system, drive]
  const used = from.totalBytes - from.availableBytes
  const tight = to.totalBytes > 0 && used > to.availableBytes
  const usedText = bytes(used, lang)
  const freeText = bytes(to.availableBytes, lang)
  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!ready || busy) return
    setBusy(true)
    setError('')
    try {
      onDone(await api.post<SingleView>(...moveRequest(drive, move)))
    } catch (e) {
      setError(errorText(e))
      setBusy(false)
    }
  }
  return (
    <Modal
      open onClose={onClose} closeDisabled={busy}
      title={back
        ? t(`/DATA von „${drive.name}“ zurück auf die Systemplatte`, `Move /DATA from “${drive.name}” back to the system disk`)
        : t(`/DATA auf „${drive.name}“ umziehen`, `Move /DATA to “${drive.name}”`)}
      footer={<>
        <Button className="grow sm:grow-0" disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
        <Button type="submit" form={form} variant="primary" className="grow sm:grow-0" busy={busy} disabled={!ready}>{back ? t('Rückumzug vormerken', 'Schedule move back') : t('Umzug vormerken', 'Schedule move')}</Button>
      </>}
    >
      <form id={form} className="space-y-4" onSubmit={(event) => void submit(event)}>
        <p tabIndex={-1} data-autofocus className="text-sm">{t('Alles in /DATA zieht um, auch AppData mit den Einstellungen und Daten deiner Apps.', 'Everything in /DATA moves, including AppData with your apps’ settings and data.')}</p>
        <ul className={cx('list-disc space-y-1 pl-5 text-sm', muted)}>
          <li>{t('Kopiert wird erst beim nächsten Neustart. Bis dahin läuft alles normal weiter, einen Neustart löst oraOS nicht selbst aus.', 'Copying only starts on the next restart. Until then everything keeps running, and oraOS does not restart by itself.')}</li>
          <li>{t('Der Neustart kann je nach Datenmenge Stunden dauern. So lange ist das Gerät nicht erreichbar.', 'Depending on the amount of data the restart can take hours. The device is unavailable meanwhile.')}</li>
          {back ? <>
            <li>{t('Die Systemplatte braucht Platz für eine vollständige Kopie von /DATA.', 'The system disk needs space for a full copy of /DATA.')}{to.totalBytes > 0 && !tight && ' ' + t(`Frei sind dort ${freeText}.`, `${freeText} are free there.`)}</li>
            <li>{t(`Übernommen wird der aktuelle Stand von „${drive.name}“. Die alte Kopie auf der Systemplatte bleibt zusätzlich liegen und wird nicht wieder benutzt.`, `The current data on “${drive.name}” is what moves. The old copy on the system disk is kept as well and not used again.`)}</li>
            <li>{t(`Auf „${drive.name}“ bleibt ebenfalls eine Kopie, dort wird kein Platz frei. Deine Dateien außerhalb von /DATA bleiben, wo sie sind.`, `A copy also stays on “${drive.name}”, so no space is freed there. Your files outside /DATA stay where they are.`)}</li>
          </> : <>
            <li>{t('Die alten Daten bleiben auf der Systemplatte erhalten. Dort wird also kein Platz frei.', 'The old data stays on the system disk, so no space is freed there.')}</li>
            <li>{t('ZFS-Speicher und Docker-Images ziehen nicht mit um.', 'ZFS pools and Docker images do not move.')}</li>
            <li>{t('Ein einzelnes Laufwerk schützt nicht vor einem Ausfall. Sichere wichtige Daten zusätzlich.', 'A single drive does not protect against failure. Back up important data as well.')}</li>
          </>}
        </ul>
        {tight && (
          <Alert tone="warn" title={t('Der Platz reicht vielleicht nicht.', 'There may not be enough space.')}>
            {back
              ? t(`Auf „${drive.name}“ sind ${usedText} belegt, auf der Systemplatte sind ${freeText} frei. Passt /DATA nicht, bleibt alles auf „${drive.name}“.`, `${usedText} are used on “${drive.name}”, ${freeText} are free on the system disk. If /DATA does not fit, everything stays on “${drive.name}”.`)
              : t(`Auf der Systemplatte sind ${usedText} belegt, auf „${drive.name}“ sind ${freeText} frei. Passt /DATA nicht, bleibt alles auf der Systemplatte.`, `${usedText} are used on the system disk, ${freeText} are free on “${drive.name}”. If /DATA does not fit, everything stays on the system disk.`)}
          </Alert>
        )}
        <TextField
          label={t(`Zur Bestätigung „${drive.name}“ eingeben`, `Type “${drive.name}” to confirm`)}
          value={typed} disabled={busy} autoComplete="off" autoCapitalize="off" spellCheck={false}
          onChange={(event) => setTyped(event.target.value)}
        />
        <ErrorText error={error} />
      </form>
    </Modal>
  )
}

export function SingleSetupModal({ disks, taken, busy, error, onClose, onPlan }: {
  disks: S['Disk'][]
  taken: string[]
  busy: boolean
  error: string
  onClose: () => void
  /** approved: Zustimmung zum Löschen (wipeKey), leer ohne Zustimmung. */
  onPlan: (disk: S['Disk'], name: string, approved: string) => Promise<void>
}) {
  const { t, lang } = usePrefs()
  const form = useId()
  const [picked, setPicked] = useState('')
  const [approved, setApproved] = useState('')
  const [name, setName] = useState(SINGLE_NAME)
  const [review, setReview] = useState(false)
  const pick = (byId: string) => { setPicked(byId); setApproved('') }
  // Von selbst ausgewählt wird nur eine leere Platte, nie eine mit Daten.
  const empty = disks.filter((d) => !d.hasData)
  const disk = picked ? disks.find((d) => d.byId === picked) : empty.length === 1 ? empty[0] : undefined
  const clean = name.trim()
  const problem = nameProblem(clean, taken, t)
  const ready = !!disk && !problem && (!disk.hasData || approved === wipeKey(disk))
  // Verschwindet die gewählte Platte oder ändert sich ihr Befund, geht es zurück zur Auswahl.
  if (picked && !disk) pick('')
  if (approved && (!disk?.hasData || approved !== wipeKey(disk))) {
    setApproved('')
    setReview(false)
  } else if (review && !ready) setReview(false)
  const title = t('Einzellaufwerk einrichten', 'Set up single drive')
  if (review && ready) return (
    <DiskReview
      key={disk.byId} title={title} disks={[disk]} busy={busy} error={error}
      step={t('Schritt 2 von 2 · SMART-Zustand', 'Step 2 of 2 · SMART health')}
      summary={t(`„${clean}“ · ext4, ohne Ausfallschutz`, `“${clean}” · ext4, no redundancy`)}
      onBack={() => setReview(false)} onClose={onClose} onPreview={() => void onPlan(disk, clean, approved)}
    />
  )
  return (
    <Modal
      open wide title={title} onClose={onClose}
      footer={<>
        <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
        <Button type="submit" form={form} variant="primary" disabled={!ready}>{t('Weiter', 'Next')}</Button>
      </>}
    >
      <form id={form} className="space-y-4" onSubmit={(event) => { event.preventDefault(); if (ready) { setPicked(disk.byId); setReview(true) } }}>
        <div>
          <h3 tabIndex={-1} data-autofocus className="font-semibold">{t('Schritt 1 von 2 · Laufwerk und Name', 'Step 1 of 2 · Drive and name')}</h3>
          <p className={cx('text-sm', muted)}>{t('Das Laufwerk wird mit ext4 formatiert und erscheint danach in „Dateien“. /DATA und deine Apps bleiben vorerst, wo sie sind.', 'The drive is formatted with ext4 and then appears in “Files”. /DATA and your apps stay where they are for now.')}</p>
        </div>
        {disks.length === 0 ? <Alert tone="info">{t('Kein freies Laufwerk vorhanden.', 'No drive available.')}</Alert> : (
          <fieldset className="space-y-2">
            <legend className="mb-2 text-sm font-medium">{t('Freies Laufwerk', 'Available drive')}</legend>
            {disks.map((d) => (
              <label key={d.byId} className={cx('flex min-h-11 cursor-pointer items-center gap-3 rounded-xl px-3 py-2 ring-1', d === disk ? 'bg-brand-50 ring-brand-500 dark:bg-brand-950/40' : 'ring-stone-200 hover:bg-stone-50 dark:ring-stone-800 dark:hover:bg-stone-800/50')}>
                <input type="radio" name="single-disk" className="size-4 shrink-0 accent-brand-600" value={d.byId} checked={d === disk} onChange={() => pick(d.byId)} />
                <span className="min-w-0 flex-1 wrap-anywhere">
                  <span className="block font-medium">{diskLabel(d, lang)}</span>
                  <span className={cx('block text-xs', muted)}>{t('Seriennr.', 'Serial')} <span className="font-mono">{d.serial}</span></span>
                </span>
                <Badge tone={d.hasData ? 'warn' : 'ok'}>{d.hasData ? t('Enthält Daten', 'Contains data') : t('Leer', 'Empty')}</Badge>
              </label>
            ))}
          </fieldset>
        )}
        {disk?.hasData && (
          <Alert key={disk.byId} tone="crit" title={t('Alle Daten auf diesem Laufwerk werden gelöscht', 'All data on this drive will be erased')}>
            <ul className="wrap-anywhere">
              <li className="font-medium">{diskLabel(disk, lang)}</li>
              <li>{t('Seriennr.', 'Serial')} <span className="font-mono">{disk.serial}</span></li>
              <li>{disk.dataHints?.length
                ? t('Befund: ', 'Findings: ') + disk.dataHints.join(' · ')
                : t('Es sind Daten darauf, deren Art oraOS nicht erkennt.', 'It contains data of a type oraOS does not recognize.')}</li>
            </ul>
            <p className="mt-2">{t('Das lässt sich nicht rückgängig machen. Sichere vorher alles, was du noch brauchst.', 'This cannot be undone. First back up anything you still need.')}</p>
            <label className="mt-1 flex min-h-11 cursor-pointer items-center gap-2 font-medium">
              <input type="checkbox" className="size-4 shrink-0 accent-brand-600" checked={approved === wipeKey(disk)} onChange={(event) => setApproved(event.target.checked ? wipeKey(disk) : '')} />
              {t('Ja, alle Daten auf diesem Laufwerk löschen.', 'Yes, erase all data on this drive.')}
            </label>
          </Alert>
        )}
        <TextField label={t('Name', 'Name')} hint={t('So heißt das Laufwerk in „Dateien“ und auf der Startseite.', 'This is what the drive is called in “Files” and on the home page.')}
          error={problem} value={name} autoComplete="off" spellCheck={false} onChange={(event) => setName(event.target.value)} />
        <Alert tone="warn" title={t('Kein Schutz vor einem Ausfall', 'No protection against failure')}>
          {t('Fällt das Laufwerk aus, sind die Daten darauf weg. Sichere Wichtiges zusätzlich an einem anderen Ort. In dieser Version ist ein Einzellaufwerk möglich.', 'If the drive fails, the data on it is lost. Back up anything important elsewhere. This version supports one single drive.')}
        </Alert>
      </form>
    </Modal>
  )
}
