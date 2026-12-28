import { useEffect, useId, useRef, useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { FolderPicker } from '../components/FolderPicker'
import { Alert, Badge, Button, Card, ErrorText, Field, Modal, TextArea, TextField } from '../components/ui'
import { isActive, type SyncView } from '../lib/fileSync'
import { bytes } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { addFolders, complete, duration, IMPORTANT, insideOf, inspectBody, planGroups, pointInTime, priorityFolders, recoverable, reportText, resumeBody, salvageBody, sha256, type Rescue, type Session, type Strategy } from '../lib/rescue'
import { useInterval } from '../lib/useApi'
import { ReplacementDisk } from './FileProtection'
import { SyncProgress } from './FileSyncProgress'
import { RescueSessions } from './RescueSessions'

const detail = 'text-xs text-stone-600 dark:text-stone-400'
const option = 'flex min-h-11 items-start gap-3 rounded-lg border border-stone-400/40 p-3'
const mark = 'mt-0.5 size-4 shrink-0 accent-brand-600'
const MAX_DISKS = 8
type Inventory = S['SyncInventory']

export function RescueAssistant({ inventory, done }: { inventory: Inventory; done: () => void }) {
  const { t } = usePrefs()
  const [open, show] = useState(false)
  const [session, resume] = useState<Session>()
  const save = () => {
    const link = document.createElement('a')
    link.download = `${t('oraOS-Notfallbericht', 'oraOS-emergency-report')}-${new Date().toISOString().slice(0, 10)}.txt`
    // BOM: Auch ältere Editoren erkennen damit die Umlaute.
    link.href = URL.createObjectURL(new Blob(['\uFEFF' + reportText(inventory, t)], { type: 'text/plain;charset=utf-8' }))
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href), 30_000)
  }
  return <Card title={t('Notfallassistent', 'Emergency assistant')}>
    <p>{t('Führt Schritt für Schritt durch eine Rettung: Quelle wählen, getrenntes Ziel wählen, Vorschau prüfen, bestätigen.', 'Guides you through a recovery: choose a source, choose a separate destination, review the preview, confirm.')}</p>
    <div className="mt-3 flex flex-wrap gap-2">
      <Button variant="primary" onClick={() => show(true)}>{t('Assistent starten', 'Start assistant')}</Button>
      <Button onClick={save}>{t('Notfallbericht speichern', 'Save emergency report')}</Button>
    </div>
    <p className={detail + ' mt-2'}>{t('Der Bericht enthält Ordner- und Plattennamen. Vertraulich und getrennt vom Server aufbewahren.', 'The report contains folder and drive names. Keep it confidential and apart from the server.')}</p>
    <RescueSessions inventory={inventory} resume={resume} />
    {(open || session) && <Assistant inventory={inventory} session={session} close={() => { show(false); resume(undefined); done() }} />}
  </Card>
}

/** Mit session wird eine begonnene Rettung fortgesetzt: Quelle, Ziel und Reihenfolge stehen dann fest. */
function Assistant({ inventory, session, close }: { inventory: Inventory; session?: Session; close: () => void }) {
  const { t, lang } = usePrefs()
  // Stand beim Öffnen: Eine Aktualisierung im Hintergrund darf die Auswahl nicht verändern.
  const [{ groups, disks }] = useState(() => ({ groups: planGroups(inventory.routes), disks: inventory.activeRevision ? inventory.rescue ?? [] : [] }))
  const [step, setStep] = useState(0)
  const [plan, setPlan] = useState(() => groups.find(g => g.online.length)?.revision ?? '')
  const [when, setWhen] = useState('')
  const [picked, setPicked] = useState<string[]>([])
  const [strategy, setStrategy] = useState<Strategy>('both')
  const [hash, setHash] = useState('')
  const [external, setExternal] = useState('')
  const [folder, setFolder] = useState('')
  const [first, setFirst] = useState('')
  const [picking, pick] = useState(false)
  const [confirmed, confirm] = useState(false)
  const [pending, send] = useState(false)
  const [error, fail] = useState('')
  const [lost, lose] = useState('') // Verbindung kurz weg: weiter abfragen
  const [checked, setChecked] = useState<S['SyncRecovery']>()
  const [job, update] = useState<SyncView>()
  const names = useId()
  const heading = useRef<HTMLHeadingElement>(null)
  const seen = useRef(step)
  useEffect(() => {
    if (seen.current !== step) heading.current?.focus()
    seen.current = step
  }, [step])

  const status = job?.status
  const working = isActive(status?.phase)
  const saving = step === 2 && checked?.mode === 'salvage'
  const rescue = status?.phase === 'done' ? status.rescue : undefined
  const group = groups.find(g => g.revision === plan)
  const byDisk = !group
  const at = pointInTime(when)
  const known = sha256(hash)
  const priority = priorityFolders(first)
  const priorityError = priority.bad !== undefined ? t(`Ungültiger Ordner: ${priority.bad}. Bitte relativ zum gesicherten Ordner angeben, ohne „/“ am Anfang und ohne „..“.`, `Invalid folder: ${priority.bad}. Enter it relative to the backed-up folder, without a leading “/” or “..”.`)
    : priority.many ? t('Höchstens 16 Ordner.', 'Up to 16 folders.') : ''
  const diskName = (id: string) => disks.find(d => d.id === id)?.name ?? inventory.routes.find(r => r.target === id)?.name ?? id

  // Jede Änderung macht die Prüfung ungültig, sonst würde etwas anderes gerettet als angezeigt.
  const edit = (change: () => void) => {
    change()
    setChecked(undefined)
    update(undefined)
    confirm(false)
    fail('')
  }

  useInterval(() => void (async () => {
    try {
      const current = await api.get<SyncView>('/file-sync')
      // Die Rettung lässt den aktiven Plan unverändert; er kann ein anderer sein als der gewählte.
      if (current.plan.revision !== job?.plan.revision || current.status.started !== status?.started) {
        update(undefined)
        fail(t('Ein anderer Auftrag ist aktiv. Bitte den Verlauf prüfen.', 'Another job has started. Check history.'))
        return
      }
      lose('')
      update(current)
    } catch (e) { lose(errorText(e)) }
  })(), 1500, working)

  const submit = async (body: S['SyncRecovery']) => {
    if (pending || working) return
    send(true)
    fail('')
    lose('')
    confirm(false)
    setChecked(body)
    update(undefined)
    try { update(await api.post<SyncView>('/file-sync/recover', body)) }
    catch (e) { fail(errorText(e)) }
    finally { send(false) }
  }
  const inspect = () => {
    if (session) {
      setStep(2)
      void submit(resumeBody(session, picked))
      return
    }
    const revision = group?.revision ?? inventory.activeRevision
    if (!revision || at === undefined || known === undefined || priorityError) return
    setStep(2)
    void submit(inspectBody({ revision, folder: external || folder, strategy, priority: priority.folders, ...(byDisk ? { disks: picked, portableHash: known } : { at }) }))
  }
  const cancel = async () => {
    if (!job) return
    send(true)
    try { update(await api.post<SyncView>('/file-sync/cancel', { revision: job.plan.revision })) }
    catch (e) { fail(errorText(e)) }
    finally { send(false) }
  }
  const move = (id: string, by: number) => edit(() => {
    const next = picked.filter(x => x !== id)
    next.splice(picked.indexOf(id) + by, 0, id)
    setPicked(next)
  })

  if (picking) return <FolderPicker purpose="sync" title={t('Zielordner', 'Destination folder')} value={folder}
    onClose={() => pick(false)} onPick={path => { edit(() => setFolder(path)); pick(false) }} />

  const originals = group ? [group.source, ...group.routes.map(r => r.target)] : []
  const same = !external && !!folder && insideOf(folder, originals)
  const sourceReady = byDisk ? picked.length > 0 && known !== undefined : group.online.length > 0 && at !== undefined
  // Beim Fortsetzen steht das Ziel fest; der Schritt „Ziel“ entfällt.
  const steps = [session ? t('Rettung', 'Recovery') : t('Quelle', 'Source'), ...(session ? [] : [t('Ziel', 'Destination')]), t('Prüfen', 'Check'), t('Retten', 'Recover')]
  const current = (saving ? 3 : step) - (session && step ? 1 : 0)
  const titles = [
    session ? t('Rettung fortsetzen', 'Continue recovery') : t('Woraus soll gerettet werden?', 'What do you want to recover from?'),
    ...(session ? [] : [t('Wohin sollen die Dateien?', 'Where should the files go?')]),
    t('Was lässt sich retten?', 'What can be recovered?'),
    t('Rettung', 'Recovery'),
  ]
  const fixed = session?.request.disks ?? []
  const extra = fixed.length ? disks.filter(d => !fixed.includes(d.id) && d.id !== session?.request.folder) : []
  // Mit Teilkopie gibt es eine begonnene Rettung. Erneutes Prüfen würde sonst einen zweiten Ordner anlegen.
  const partial = saving && !working && !!status?.recovered && status.phase !== 'done'
  const hashFailed = !!checked?.portableHash && !!rescue && rescue.portableHash !== checked.portableHash

  return <Modal open wide onClose={close} title={t('Notfallassistent', 'Emergency assistant')} footer={<>
    <Button disabled={pending} onClick={close}>{t('Schließen', 'Close')}</Button>
    {step > 0 && !(saving && status?.phase === 'done') && <Button disabled={pending || working} onClick={() => setStep(session ? 0 : step - 1)}>{t('Zurück', 'Back')}</Button>}
    {working && <Button disabled={pending} onClick={() => void cancel()}>{t('Auftrag abbrechen', 'Cancel job')}</Button>}
    {step === 0 && session && <Button variant="primary" busy={pending} onClick={inspect}>{t('Rettung prüfen', 'Check recovery')}</Button>}
    {step === 0 && !session && <Button variant="primary" disabled={!sourceReady} onClick={() => setStep(1)}>{t('Weiter', 'Next')}</Button>}
    {step === 1 && (rescue ? <Button variant="primary" onClick={() => setStep(2)}>{t('Weiter', 'Next')}</Button>
      : <Button variant="primary" busy={pending} disabled={(!external && !folder) || same || !sourceReady || !!priorityError} onClick={inspect}>{t('Rettung prüfen', 'Check recovery')}</Button>)}
    {step === 2 && !working && !pending && (saving ? status?.phase !== 'done' && (session || !partial) : true) && <Button onClick={inspect}>{t('Erneut prüfen', 'Check again')}</Button>}
    {step === 2 && !saving && rescue && <Button variant="primary" busy={pending} disabled={!confirmed || !rescue.spaceOK || !recoverable(rescue)}
      onClick={() => { if (checked) void submit(salvageBody(checked, rescue.token)) }}>{t('Jetzt retten', 'Recover now')}</Button>}
  </>}>
    <div className="space-y-4 text-sm wrap-anywhere">
      <ol aria-label={t('Schritte', 'Steps')} className="grid grid-cols-4 gap-2">
        {steps.map((name, i) => <li key={name} aria-current={i === current ? 'step' : undefined}
          className={`border-t-4 pt-1 text-xs ${i <= current ? 'border-brand-600 font-semibold' : 'border-stone-400/40 text-stone-600 dark:text-stone-400'}`}>{i + 1}. {name}</li>)}
      </ol>
      <h3 ref={heading} tabIndex={-1} className="text-base font-semibold outline-none">{titles[current]}</h3>

      {step === 0 && session && <>
        <Alert tone="info">{t('oraOS prüft vorhandene Dateien und kopiert nur, was noch fehlt. Ziel, Quelle und Reihenfolge bleiben wie beim ersten Mal.', 'oraOS verifies existing files and copies only what is still missing. Destination, source and order stay as they were.')}</Alert>
        <dl className="space-y-2">
          <div><dt className={detail}>{t('Begonnen', 'Started')}</dt><dd>{new Date(session.created * 1000).toLocaleString(lang)}</dd></div>
          <div><dt className={detail}>{t('Rettungsordner', 'Recovery folder')}</dt><dd>{session.recovered}</dd></div>
          <div><dt className={detail}>{t('Quelle', 'Source')}</dt><dd>{fixed.length ? fixed.map(diskName).join(' · ') : groups.find(g => g.revision === session.request.revision)?.name ?? '–'}</dd></div>
          {!!session.request.at && <div><dt className={detail}>{t('Stand', 'State')}</dt><dd>{new Date(session.request.at * 1000).toLocaleString(lang)}</dd></div>}
          {!!session.request.priority?.length && <div><dt className={detail}>{t('Zuerst gerettet', 'Recovered first')}</dt><dd>{session.request.priority.join(' · ')}</dd></div>}
        </dl>
        {!!fixed.length && (extra.length ? <fieldset className="space-y-2">
          <legend className="mb-2 font-medium">{t('Weitere Platten hinzunehmen (optional)', 'Add more drives (optional)')}</legend>
          {extra.map(d => <label key={d.id} className={option}>
            <input type="checkbox" className={mark} checked={picked.includes(d.id)} disabled={fixed.length + picked.length >= MAX_DISKS && !picked.includes(d.id)}
              onChange={e => edit(() => setPicked(e.target.checked ? [...picked, d.id] : picked.filter(id => id !== d.id)))} />
            <span className="min-w-0">{d.name}</span>
          </label>)}
        </fieldset> : <p className={detail}>{t('Fehlt noch etwas, eine weitere Sicherungsplatte anschließen, Dialog schließen und die Datenwege aktualisieren.', 'If something is missing, connect another backup drive, close this dialog and refresh the data routes.')}</p>)}
      </>}

      {step === 0 && !session && <>
        <Alert tone="warn">{t('Bis zum Ende der Rettung nichts auf die Originale oder Sicherungsplatten schreiben.', 'Do not write to the originals or backup drives until the recovery is done.')}</Alert>
        {!groups.length && !disks.length && <p>{t('Kein Plan mit Dateikatalog und keine eingehängte Platte mit dem Ordner „oraos-sync“ gefunden. Platte anschließen, einhängen und die Datenwege aktualisieren.', 'No plan with a file catalog and no mounted drive with an “oraos-sync” folder found. Connect and mount a drive, then refresh the data routes.')}</p>}
        <fieldset className="space-y-2">
          <legend className="mb-2 font-medium">{t('Quelle der Rettung', 'Recovery source')}</legend>
          {groups.map(g => <label key={g.revision} className={option}>
            <input type="radio" className={mark} name={names + 'plan'} checked={plan === g.revision} disabled={!g.online.length} onChange={() => edit(() => { setPlan(g.revision); setWhen('') })} />
            <span className="min-w-0 space-y-1">
              <strong className="block">{g.name}</strong>
              <span className={detail + ' block'}>{t('Erreichbar', 'Available')}: {g.online.map(r => r.name).join(' · ') || t('kein Ziel. Bitte eine Platte anschließen.', 'no target. Please connect a drive.')}</span>
              {!!g.offline.length && <span className={detail + ' block'}>{t('Nicht erreichbar', 'Unavailable')}: {g.offline.map(r => r.name).join(' · ')}</span>}
            </span>
          </label>)}
          {!!disks.length && <label className={option}>
            <input type="radio" className={mark} name={names + 'plan'} checked={byDisk} onChange={() => edit(() => setPlan(''))} />
            <span className="min-w-0"><strong className="block">{t('Platten ohne Plan', 'Drives without a plan')}</strong>
              <span className={detail}>{t('Wenn Server oder Plan verloren sind. Vergleicht die Platten untereinander.', 'If the server or plan is lost. Compares the drives with each other.')}</span></span>
          </label>}
        </fieldset>
        {group && <TextField type="datetime-local" label={t('Stand zu einem früheren Zeitpunkt (optional)', 'State at an earlier point in time (optional)')} value={when} onChange={e => edit(() => setWhen(e.target.value))}
          error={at === undefined ? t('Bitte einen vollständigen Zeitpunkt in der Vergangenheit wählen.', 'Choose a complete date and time in the past.') : undefined}
          hint={t('Leer lassen für den neuesten Stand. Frühere Stände gibt es nur, solange ihr Katalog aufbewahrt wird.', 'Leave empty for the latest state. Earlier states are only available while their catalog is kept.')} />}
        {byDisk && !!disks.length && <>
          <fieldset className="space-y-2">
            <legend className="mb-2 font-medium">{t('Sicherungsplatten (höchstens acht)', 'Backup drives (up to eight)')}</legend>
            {disks.map(d => <label key={d.id} className={option}>
              <input type="checkbox" className={mark} checked={picked.includes(d.id)} disabled={picked.length >= MAX_DISKS && !picked.includes(d.id)}
                onChange={e => edit(() => { setPicked(e.target.checked ? [...picked, d.id] : picked.filter(id => id !== d.id)); if (external === d.id) setExternal('') })} />
              <span className="min-w-0">{d.name}</span>
            </label>)}
          </fieldset>
          {picked.length > 1 && <>
            <div>
              <h4 className="font-medium">{t('Reihenfolge', 'Order')}</h4>
              <p className={detail}>{t('Die neueste oder zuverlässigste Platte nach oben.', 'Put the most recent or most reliable drive first.')}</p>
              <ol className="mt-1 divide-y divide-stone-400/30">{picked.map((id, i) => <li key={id} className="flex flex-wrap items-center justify-between gap-2 py-2">
                <span className="min-w-0">{i + 1}. {diskName(id)}</span>
                <span className="flex gap-2">
                  <Button className="min-h-11" disabled={!i} aria-label={`${t('Höher', 'Move up')}: ${diskName(id)}`} onClick={() => move(id, -1)}>{t('Höher', 'Up')}</Button>
                  <Button className="min-h-11" disabled={i === picked.length - 1} aria-label={`${t('Tiefer', 'Move down')}: ${diskName(id)}`} onClick={() => move(id, 1)}>{t('Tiefer', 'Down')}</Button>
                </span>
              </li>)}</ol>
            </div>
            <fieldset className="space-y-2">
              <legend className="mb-2 font-medium">{t('Unterschiedliche Fassungen derselben Datei', 'Different versions of the same file')}</legend>
              {([['both', t('Beide behalten', 'Keep both'), t('Speichert alle Fassungen nebeneinander.', 'Saves all versions side by side.')],
                ['first', t('Erste Platte bevorzugen', 'Prefer the first drive'), t('Nimmt nur die Fassung der obersten Platte, auf der die Datei liegt. Das kann eine ältere sein.', 'Uses only the version from the topmost drive that has the file. It may be an older one.')]] as const).map(([id, label, hint]) =>
                <label key={id} className={option}>
                  <input type="radio" className={mark} name={names + 'strategy'} checked={strategy === id} onChange={() => edit(() => setStrategy(id))} />
                  <span className="min-w-0"><strong className="block">{label}</strong><span className={detail}>{hint}</span></span>
                </label>)}
            </fieldset>
          </>}
          <TextField label={t('SHA-256 aus dem Notfallbericht (optional)', 'SHA-256 from the emergency report (optional)')} value={hash} autoComplete="off" spellCheck={false} maxLength={100} onChange={e => edit(() => setHash(e.target.value))}
            error={known === undefined ? t('Die Prüfsumme besteht aus 64 Zeichen von 0 bis 9 und a bis f.', 'The checksum has 64 characters from 0 to 9 and a to f.') : undefined}
            hint={t('Bestätigt den Katalog auf der Platte. Ohne diese Angabe lässt sich nicht nachweisen, dass alle Dateien vorhanden sind.', 'Confirms the catalog on the drive. Without it there is no proof that all files are present.')} />
        </>}
      </>}

      {step === 1 && <>
        <p>{t('oraOS legt am Ziel einen neuen Ordner an. Originale und Sicherungen bleiben unverändert.', 'oraOS creates a new folder at the destination. Originals and backups stay untouched.')}</p>
        <ReplacementDisk value={external} sources={group ? group.routes.map(r => r.target) : picked} disabled={pending} change={id => edit(() => setExternal(id))} />
        {!external && <div className="space-y-2">
          <p>{t('Zielordner', 'Destination folder')}: {folder || t('noch nicht gewählt', 'not chosen yet')}</p>
          <Button onClick={() => pick(true)}>{t('Ordner wählen', 'Choose folder')}</Button>
          {same && <ErrorText error={t('Der Ordner liegt in der Quelle oder einem Sicherungsziel. Bitte einen getrennten Ordner wählen.', 'The folder is inside the source or a backup target. Choose a separate folder.')} />}
        </div>}
        <Field htmlFor={names + 'first'} label={t('Zuerst retten (optional)', 'Recover first (optional)')} error={priorityError || undefined}
          hint={t('Ein Ordner pro Zeile, relativ zum gesicherten Ordner, zum Beispiel Familie/Fotos. Höchstens 16. Danach folgt der Rest.', 'One folder per line, relative to the backed-up folder, for example Family/Photos. Up to 16. Everything else follows.')}>
          <TextArea id={names + 'first'} rows={3} spellCheck={false} value={first} aria-invalid={priorityError ? true : undefined} aria-describedby={names + 'first' + (priorityError ? '-error' : '-hint')} onChange={e => edit(() => setFirst(e.target.value))} />
        </Field>
        <div className="flex flex-wrap gap-2">
          <Button onClick={() => edit(() => setFirst(addFolders(first, IMPORTANT.documents)))}>{t('Dokumente zuerst', 'Documents first')}</Button>
          <Button onClick={() => edit(() => setFirst(addFolders(first, IMPORTANT.photos)))}>{t('Fotos zuerst', 'Photos first')}</Button>
        </div>
        <p className={detail}>{t('Die Prüfung schreibt nichts. Sie liest alle Dateien und kann bei großen Platten lange dauern.', 'The check writes nothing. It reads all files and can take a long time on large drives.')}</p>
      </>}

      {step === 2 && <>
        {(working || (pending && !job)) && <p role="status">{saving
          ? t('Dateien werden kopiert und geprüft.', 'Copying and verifying files.')
          : t('Platten werden gelesen und verglichen. Es wird nichts geschrieben.', 'Reading and comparing drives. Nothing is written.')}
          {' '}{t('Du kannst den Dialog schließen. Der Auftrag läuft auf dem Server weiter.', 'You can close this dialog. The job continues on the server.')}
          {status?.phase === 'scanning' && !!status.total && ` ${status.done.toLocaleString(lang)} / ${status.total.toLocaleString(lang)}`}</p>}
        {working && status && <SyncProgress status={status} />}
        {working && lost && <Alert tone="warn">{lost} {t('Der Stand wird weiter abgefragt.', 'Still checking for updates.')}</Alert>}
        {(error || status?.phase === 'error') && <ErrorText error={error || status?.message || t('Auftrag fehlgeschlagen', 'Job failed')} />}
        {status?.phase === 'cancelled' && <Alert tone="warn">{t('Abgebrochen.', 'Cancelled.')}</Alert>}
        {status?.phase === 'done' && !rescue && !saving && <ErrorText error={t('Die Prüfung lieferte kein Ergebnis. Bitte erneut prüfen.', 'The check returned no result. Please check again.')} />}
        {saving && status?.phase === 'done' && <Alert tone={rescue && complete(rescue) ? 'ok' : 'warn'} title={rescue && complete(rescue) ? t('Rettung abgeschlossen', 'Recovery finished') : t('Teilrettung abgeschlossen', 'Partial recovery finished')}>
          {rescue && complete(rescue) ? t('Alle Dateien des geprüften Datenstands wurden gerettet.', 'All files of the verified state were recovered.')
            : t('Die gefundenen Dateien wurden kopiert. Ob weitere fehlen, ist nicht ausgeschlossen. Unter „Bisherige Rettungen“ lässt sich Fehlendes später nachholen.', 'The files found were copied. Others may still be missing. You can fetch them later under “Previous recoveries”.')}</Alert>}
        {partial && !session && <Alert tone="info">{t('Bereits gerettete Dateien bleiben erhalten. Dialog schließen und unter „Bisherige Rettungen“ fortsetzen.', 'Files recovered so far are kept. Close this dialog and continue under “Previous recoveries”.')}</Alert>}
        {status?.recovered && <p role="status"><strong>{status.phase === 'done' ? saving ? t('Gespeichert unter', 'Saved to') : t('Rettungsordner', 'Recovery folder') : t('Teilkopie unter', 'Partial copy in')}:</strong> {status.recovered}</p>}
        {rescue && <Result key={rescue.token} rescue={rescue} name={diskName} saved={saving} />}
        {hashFailed && <Alert tone="warn">{t('Die eingegebene Prüfsumme wurde nicht bestätigt. Der Katalog auf der Platte kann verändert oder veraltet sein.', 'The checksum you entered was not confirmed. The catalog on the drive may be modified or outdated.')}</Alert>}
        {!saving && rescue && recoverable(rescue) && rescue.spaceOK && <label className={option}>
          <input type="checkbox" className={mark} checked={confirmed} disabled={pending} onChange={e => confirm(e.target.checked)} />
          <span className="min-w-0">{session
            ? complete(rescue) ? t('Umfang geprüft. Diese Rettung jetzt im vorhandenen Ordner abschließen.', 'Scope checked. Finish this recovery in the existing folder now.')
              : t('Mir ist klar, dass weiterhin Dateien fehlen können. Die gefundenen Dateien jetzt in den vorhandenen Rettungsordner kopieren.', 'I understand that files may still be missing. Copy the files found into the existing recovery folder now.')
            : complete(rescue)
            ? t('Ziel und Umfang geprüft. Dateien jetzt in einen neuen Ordner kopieren.', 'Destination and scope checked. Copy the files into a new folder now.')
            : t('Mir ist klar, dass Dateien fehlen können. Die gefundenen Dateien jetzt in einen neuen Ordner kopieren.', 'I understand that files may be missing. Copy the files found into a new folder now.')}</span>
        </label>}
      </>}
    </div>
  </Modal>
}

function Result({ rescue: r, name, saved }: { rescue: Rescue; name: (id: string) => string; saved: boolean }) {
  const { t, lang } = usePrefs()
  const n = (x: number) => x.toLocaleString(lang)
  const facts: [string, string][] = [
    [t('Kopien', 'Copies'), `${n(r.files)} · ${bytes(r.bytes, lang)}`],
    [t('Frei am Ziel', 'Free at destination'), bytes(r.free, lang)],
    ...(r.already ? [[t('Bereits gerettet', 'Already recovered'), n(r.already)] as [string, string]] : []),
    ...(saved || !r.files ? [] : [[t('Dauer, aus gemessenem Lesetempo', 'Time, from measured read speed'), duration(r.seconds, t)] as [string, string]]),
    [t('Datenstand', 'Data state'), r.stamp ? new Date(r.stamp * 1000).toLocaleString(lang) : t('unbekannt', 'unknown')],
    [t('Fehlende Dateien', 'Missing files'), r.verified ? n(r.missing) : r.missing ? t(`mindestens ${n(r.missing)}`, `at least ${n(r.missing)}`) : t('nicht feststellbar', 'cannot be determined')],
    [t('Konflikte', 'Conflicts'), n(r.conflicts)],
    ...(r.damaged ? [[t('Beschädigte Kopien', 'Damaged copies'), n(r.damaged)] as [string, string]] : []),
  ]
  return <div className="space-y-3">
    <dl className="grid gap-x-6 gap-y-2 @2xl:grid-cols-2">{facts.map(([label, value]) => <div key={label} className="flex flex-wrap justify-between gap-x-3 border-b border-stone-400/30 pb-1">
      <dt className="text-stone-600 dark:text-stone-400">{label}</dt><dd className="font-medium tabular-nums">{value}</dd>
    </div>)}</dl>
    {!saved && (complete(r) ? <Alert tone="ok">{t('Alle Dateien dieses Datenstands sind vorhanden und geprüft.', 'All files of this state are present and verified.')}</Alert>
      : !r.verified && <Alert tone="warn">{t('Kein bestätigter Katalog: oraOS sieht nur, was auf den Platten liegt. Ob Dateien fehlen, ist unbekannt.', 'No confirmed catalog: oraOS only sees what is on the drives. Whether files are missing is unknown.')}</Alert>)}
    {!!r.damaged && <Alert tone="warn">{t('Bei diesen Dateien war mindestens eine Kopie beschädigt. oraOS verwendet nur Kopien mit passender Prüfsumme und sucht auf allen anderen Platten. Einzelheiten stehen im Rettungsprotokoll.', 'At least one copy of these files was damaged. oraOS only uses copies with a matching checksum and searches all other drives. See the recovery log for details.')}</Alert>}
    {!saved && !r.files && recoverable(r) && <Alert tone="info">{t('Alles, was auf den Platten gefunden wurde, liegt schon im Rettungsordner.', 'Everything found on the drives is already in the recovery folder.')}</Alert>}
    {!recoverable(r) && <Alert tone="crit">{t('Es wurden keine Dateien gefunden, die sich retten lassen.', 'No recoverable files were found.')}</Alert>}
    {!r.spaceOK && !saved && <Alert tone="crit">{t('Am Ziel ist zu wenig Platz. Bitte ein anderes Ziel wählen.', 'Not enough space at the destination. Choose another one.')}</Alert>}
    {!!r.offline?.length && <Alert tone="warn">{t('Nicht erreichbar', 'Unavailable')}: {r.offline.map(name).join(' · ')}. {t('Nach dem Anschließen erneut prüfen.', 'Connect and check again.')}</Alert>}
    {r.portableHash && <p className={detail}>{t('SHA-256 des verwendeten Katalogs', 'SHA-256 of the catalog used')}: <code>{r.portableHash}</code></p>}
    {(r.missing > 0 || r.conflicts > 0) && <Details token={r.token} name={name} />}
  </div>
}

function Details({ token, name }: { token: string; name: (id: string) => string }) {
  const { t, lang } = usePrefs()
  const [rows, setRows] = useState<S['RescuePage']['rows']>([])
  const [more, setMore] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, fail] = useState('')
  const load = async () => {
    if (busy) return
    setBusy(true)
    fail('')
    try {
      const page = await api.get<S['RescuePage']>('/file-sync/rescue?' + new URLSearchParams({ token, offset: String(rows.length) }))
      setRows([...rows, ...page.rows])
      setMore(page.more && page.rows.length > 0)
    } catch (e) { fail(errorText(e)) }
    finally { setBusy(false) }
  }
  return <section aria-label={t('Fehlende Dateien und Konflikte', 'Missing files and conflicts')} className="space-y-2">
    {!!rows.length && <ul tabIndex={0} aria-label={t('Betroffene Dateien', 'Affected files')} className="max-h-80 divide-y divide-stone-400/30 overflow-auto pr-2">
      {rows.map((row, i) => <li key={i} className="space-y-1 py-2">
        <Badge tone={row.kind === 'missing' ? 'crit' : 'warn'}>{row.kind === 'missing' ? t('Fehlt', 'Missing') : t('Konflikt', 'Conflict')}</Badge>
        <p>{row.path}</p>
        {!!row.variants?.length && <ul className={detail + ' space-y-1 border-l-2 border-stone-400/50 pl-3'}>{row.variants.map((v, k) => <li key={k}>
          <strong>{name(v.source)}</strong> · {bytes(v.bytes, lang)} · {v.mtime ? new Date(v.mtime * 1000).toLocaleString(lang) : '–'} · SHA-256 <code title={v.digest}>{v.digest.slice(0, 12)}</code>
        </li>)}</ul>}
      </li>)}
    </ul>}
    {error && <ErrorText error={error} />}
    {more ? <Button busy={busy} onClick={() => void load()}>{rows.length ? t('Weitere laden', 'Load more') : t('Betroffene Dateien anzeigen', 'Show affected files')}</Button>
      : <p role="status" className={detail}>{t(`Alle ${rows.length} Einträge geladen.`, `All ${rows.length} entries loaded.`)}</p>}
  </section>
}
