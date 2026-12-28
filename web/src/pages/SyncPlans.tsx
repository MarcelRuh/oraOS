import { useState } from 'react'
import type { S } from '../api/client'
import { FolderPicker } from '../components/FolderPicker'
import { Button, Card, Details, ErrorText, Loading, Modal, Select, TextField, Toggle } from '../components/ui'
import { dateTime } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { useApi } from '../lib/useApi'
import { canEncrypt, canPermissions, canPortable, groupTitle, isDrive, placeName, type Drive, type Plan } from '../lib/fileSync'
import type { FileSyncState } from '../lib/useFileSync'

type Options = { plan: Plan; change: (patch: Partial<Plan>) => void; locked: boolean }
export function SyncOptions({ plan, change, locked, nas }: Options & { nas?: boolean }) {
  const { t } = usePrefs()
  return <Card title={t('Übertragung und Schutz', 'Transfer and protection')} className="@3xl:col-span-2">
    <div className="grid gap-4 text-sm @3xl:grid-cols-2">
      <TextField label={t('Planname', 'Plan name')} maxLength={60} disabled={locked} value={plan.name || ''} placeholder={t('z. B. Filme auf USB', 'e.g. Movies to USB')} onChange={e => change({ name: e.target.value })} />
      <TextField label={t('Tempolimit in MiB/s', 'Speed limit in MiB/s')} type="number" disabled={locked} min={0} max={4096} placeholder={t('Ohne Limit', 'Unlimited')} value={plan.limitMiB || ''} onChange={e => change({ limitMiB: Number(e.target.value) })} />
      <Toggle checked={!!plan.catalog} disabled={locked} label={t('Offline-Dateikatalog', 'Offline file catalog')} onChange={catalog => change({catalog})}
        hint={t('Speichert Pfade, Größen und Prüfsummen lokal für Admins. Die Vorschau erfasst die Quelle, ein vollständiger Abgleich die Ziele. Deaktivieren entfernt den Katalog beim Speichern.', 'Saves paths, sizes and checksums locally for admins. Preview indexes the source and a full sync indexes targets. Disable and save to remove the catalog.')} />
      <TextField label={t('Versionen und Papierkorb in Tagen', 'Versions and trash retention in days')} type="number" min={1} max={365} placeholder="30" value={plan.trashDays || ''} disabled={locked} onChange={e => change({ trashDays: Number(e.target.value) })} hint={t('1 bis 365 Tage, standardmäßig 30. Frühere Versionen und entfernte Dateien belegen weiterhin Platz.', '1 to 365 days, default 30. Previous versions and removed files keep using space.')} />
      <div className="@3xl:col-span-2">
        <Details summary={groupTitle(t('Tempo und Neustart', 'Speed and restart'), [!!plan.streamMiB && t('Medienlimit', 'media limit'), plan.fixedSpeed && t('festes Tempo', 'fixed speed'),
          plan.mode === 'copy' && plan.resume && t('Fortsetzen', 'resume'), plan.mode === 'copy' && plan.quick && t('Schnellabgleich', 'quick comparison')])}>
          <div className="grid gap-4 @3xl:grid-cols-2">
            <TextField type="number" min={0} max={4096} label={t('Bei Medienverbindungen (MiB/s)', 'During media connections (MiB/s)')} disabled={locked} value={plan.streamMiB || ''} placeholder={t('Aus', 'Off')} onChange={e => change({ streamMiB: Number(e.target.value) })}
              hint={t('Begrenzt Lesen und Kopieren bei erkannten TCP-Verbindungen auf 8096, 8920 oder 32400. Auch eine offene Mediathek kann das Limit auslösen.', 'Limits reads and copies when TCP connections on 8096, 8920 or 32400 are detected. Browsing a library may also trigger the limit.')} />
            <Toggle checked={!plan.fixedSpeed} disabled={locked} label={t('Tempo automatisch anpassen', 'Adapt speed automatically')} onChange={enabled => change({fixedSpeed:!enabled})}
              hint={t('Bei hoher CPU- oder Laufwerkslast und wenig freiem RAM liest und kopiert oraOS langsamer. Kleinere eigene Limits bleiben wirksam.', 'Slow down reads and copies when CPU or disk load is high or available RAM is low. Lower custom limits still apply.')} />
            {plan.mode === 'copy' && <>
              <Toggle label={t('Nach Neustart fortsetzen', 'Resume after restart')} checked={!!plan.resume} disabled={locked} onChange={resume => change({ resume })} hint={t('Prüft erneut. Ab 8 MiB nutzt oraOS passende Blöcke einer Teilkopie weiter, wenn das Ziel einen privaten Ordner unterstützt.', 'Rechecks files. For files of at least 8 MiB, reuses matching blocks if the target supports a private folder.')} />
              <Toggle label={t('Schnellabgleich', 'Quick comparison')} checked={!!plan.quick} disabled={locked || plan.catalog || plan.eject} onChange={quick => change({ quick })} hint={t('Verwendet Prüfsummen unveränderter lokaler Dateien für höchstens sieben Tage. Externe Platten werden vollständig gelesen.', 'Reuses checksums of unchanged local files for up to seven days. External disks are always read in full.')} />
            </>}
          </div>
        </Details>
      </div>
      <div className="@3xl:col-span-2">
        <Details summary={groupTitle(t('Prüfung und Rettung', 'Verification and recovery'), [plan.catalog && !!plan.checkDays && t('Zielprüfung', 'target check'),
          plan.fullDrill ? t('Probe aller Dateien', 'test restore of all files') : plan.catalog && plan.drill && t('Probewiederherstellung', 'test restore'),
          plan.permissions && t('Dateirechte', 'file permissions'), plan.portable && t('Prüfsummen auf der Platte', 'checksums on the drive'),
          plan.requireEncrypted && t('nur verschlüsselt', 'encrypted only'), !!plan.reportFolder && t('Notfallbericht', 'emergency report')])}>
          <div className="grid gap-4 @3xl:grid-cols-2">
            {plan.catalog && <TextField type="number" min={0} max={365} disabled={locked} value={plan.checkDays || ''} onChange={e => change({checkDays:Number(e.target.value)})} placeholder={t('Nur manuell', 'Manual only')}
              label={t('Zielprüfung alle … Tage', 'Verify targets every … days')} hint={t('Liest die Zieldateien und vergleicht sie mit dem Katalog. Keine Reparatur oder Änderung.', 'Reads target files and compares them with the catalog. No changes or repairs.')} />}
            {plan.catalog && <Toggle checked={!!plan.drill} disabled={locked} label={t('Automatische Probewiederherstellung', 'Automatic test restore')} onChange={drill => change(drill ? {drill} : {drill, fullDrill:false})}
              hint={plan.fullDrill ? t('Stellt nach jedem erfolgreichen Abgleich Dateien vom Ziel probeweise wieder her und vergleicht die Prüfsummen.', 'After each successful sync, restores files from the target as a test and compares checksums.')
                : t('Stellt nach jedem erfolgreichen Abgleich einige Dateien vom Ziel probeweise wieder her und vergleicht die Prüfsummen. Das ist eine Stichprobe.', 'After each successful sync, restores a few files from the target as a test and compares checksums. This only covers a sample.')} />}
            {(plan.catalog && plan.drill || plan.fullDrill) && <Toggle checked={!!plan.fullDrill} disabled={locked} label={t('Alle Dateien probeweise wiederherstellen', 'Test restore all files')} onChange={fullDrill => change({fullDrill})}
              hint={t('Prüft jede Datei statt drei Stichproben. Das liest nach jedem Abgleich das ganze Ziel, dauert bei großen Platten Stunden und belastet sie.', 'Tests every file instead of three samples. This reads the entire target after each sync, takes hours on large drives and puts load on them.')
                + (plan.permissions ? ' ' + t('Prüft dabei auch Kontenzuordnung und Dateirechte in einem privaten Bereich.', 'Also checks account mapping and file permissions in a private area.') : '')} />}
            {(canPermissions(plan) || plan.permissions) && <Toggle checked={!!plan.permissions} disabled={locked} label={t('Dateirechte im Katalog sichern', 'Save file permissions in the catalog')} onChange={permissions => change({permissions})}
              hint={t('Sichert Eigentümer, Gruppen und POSIX-Zugriffslisten von Dateien und Unterordnern samt Standard-ACLs. Du entscheidest bei der Rettung, ob oraOS die Rechte übernimmt.', 'Saves ownership, groups and POSIX access lists for files and subfolders, including default ACLs. You choose whether to apply them during recovery.')
                + (plan.portable ? ' ' + t('Mit Prüfsummenkatalog stehen sie unverschlüsselt auf der Platte.', 'With the checksum catalog, they are stored unencrypted on the drive.') : '')} />}
            {plan.catalog && !nas && (canPortable(plan) || plan.portable) && <Toggle checked={!!plan.portable} disabled={locked} label={t('Prüfsummenkatalog auf der Platte', 'Checksum catalog on the drive')} onChange={portable => change({portable})}
              hint={t('Achtung: Dateinamen, Pfade und Prüfsummen liegen unverschlüsselt auf jeder Platte. Wer sie anschließt, kann sie lesen. Mit dem Katalog prüfst du eine Rettung auch ohne diesen oraOS-Server.', 'Warning: file names, paths and checksums are stored unencrypted on every drive. Anyone who connects it can read them. The catalog lets you verify a recovery without this oraOS server.')} />}
            {((!nas && canEncrypt(plan)) || plan.requireEncrypted) && <Toggle checked={!!plan.requireEncrypted} disabled={locked} label={t('Nur verschlüsselte Platten', 'Encrypted drives only')} onChange={requireEncrypted => change({requireEncrypted})}
              hint={t('Sichert nur auf USB-Platten, die mit LUKS2 verschlüsselt und geöffnet sind. oraOS formatiert keine Platte. Passwort und Wiederherstellungsschlüssel getrennt von Platte und Server aufbewahren.', 'Backs up only to USB drives that are encrypted with LUKS2 and unlocked. oraOS never formats a drive. Keep the password and recovery key apart from the drive and the server.')} />}
            <ReportFolder plan={plan} locked={locked} change={change}/>
          </div>
        </Details>
      </div>
      <div className="@3xl:col-span-2">
        <Details summary={groupTitle(t('Ausnahmen und Ordnerregeln', 'Exclusions and folder rules'), [plan.exclude?.some(x => x.trim()) && t('Ausnahmen', 'exclusions'), plan.fillOnly && t('nur Fehlendes', 'missing files only'),
          !!plan.rules?.length && t('Ordnerregeln', 'folder rules')])}>
          <div className="grid gap-4 @3xl:grid-cols-2">
            <label className="space-y-1 @3xl:col-span-2">
              <span>{t('Ausnahmen auf beiden Seiten', 'Exclusions on both sides')}</span>
              <textarea disabled={locked} rows={2} className="block w-full rounded-md border border-stone-400/60 bg-transparent p-2" placeholder={'*.tmp\nFilme/Entwürfe'} value={plan.exclude?.join('\n') || ''} onChange={e => change({ exclude: e.target.value.split('\n') })} />
              <span className="text-xs">{t('Ein Name, relativer Pfad oder Muster pro Zeile. Ausnahmen bleiben beim Spiegeln erhalten.', 'One name, relative path or pattern per line. Mirroring keeps excluded items.')}</span>
            </label>
            {((plan.onConnect && plan.mode==='copy' && !plan.spread) || plan.fillOnly) &&
              <Toggle label={t('Nur fehlende Dateien nachsichern','Only fill missing files')} checked={!!plan.fillOnly} onChange={fillOnly=>change({fillOnly})} disabled={locked}
                hint={t('Beim Anschließen und bei jedem weiteren Lauf. Abweichende Dateien bleiben erhalten und erscheinen als Konflikt.', 'On connection and every other run. Differing files stay untouched and appear as conflicts.')} />}
            <RuleEditor plan={plan} locked={locked} change={change}/>
          </div>
        </Details>
      </div>
    </div>
  </Card>
}

function ReportFolder({plan, locked, change}: Options) {
  const {t} = usePrefs()
  const [picking, pick] = useState(false)
  const label = t('Automatischer Notfallbericht', 'Automatic emergency report')
  return <div role="group" aria-label={label} className="min-w-0 space-y-2">
    <p className="font-medium">{label}</p>
    <p className="wrap-anywhere">{plan.reportFolder || t('Aus. Kein Ordner gewählt.', 'Off. No folder chosen.')}</p>
    <div className="flex flex-wrap gap-2">
      <Button disabled={locked} onClick={() => pick(true)}>{plan.reportFolder ? t('Berichtsordner ändern', 'Change report folder') : t('Berichtsordner wählen', 'Choose report folder')}</Button>
      {plan.reportFolder && <Button disabled={locked} onClick={() => change({reportFolder: ''})}>{t('Bericht ausschalten', 'Turn report off')}</Button>}
    </div>
    <p className="text-xs text-stone-600 dark:text-stone-400">{t('Ein lokaler Ordner außerhalb von Quelle und Zielen. Der Bericht enthält Ordner- und Plattennamen. Vertraulich behandeln und eine Kopie getrennt vom Server aufbewahren.', 'A local folder outside the source and targets. The report contains folder and drive names. Keep it confidential and store a copy apart from the server.')}</p>
    {picking && <FolderPicker purpose="sync" title={t('Ordner für den Notfallbericht', 'Emergency report folder')} value={plan.reportFolder || ''} onClose={() => pick(false)} onPick={reportFolder => { change({reportFolder}); pick(false) }} />}
  </div>
}

function RuleEditor({plan, locked, change}: Options) {
  const {t}=usePrefs()
  const rules=plan.rules ?? []
  if (!rules.length && (plan.mode!=='copy' || plan.rotate || plan.spread)) return null
  return <fieldset disabled={locked} className="min-w-0 space-y-2 @3xl:col-span-2">
    <legend className="font-medium">{t('Sicherungsregeln pro Ordner', 'Copy rules by folder')}</legend>
    <p className="text-xs">{t('Das Original zählt mit. Für drei Exemplare kopiert oraOS auf die ersten zwei Ziele. Ohne Regel gelten alle Ziele. Der genaueste Ordner gewinnt, ein Punkt gilt für alles. Früher erstellte Kopien bleiben erhalten.', 'The original counts. For three copies oraOS uses the first two targets. All targets apply by default. The most specific folder wins. A dot matches everything. Existing copies are kept.')}</p>
    {rules.map((r,i)=><div key={i} className="flex flex-wrap items-end gap-2">
      <div className="min-w-0 flex-1 basis-44"><TextField label={t('Relativer Ordner','Relative folder')+' '+(i+1)} value={r.folder} maxLength={512} placeholder="Fotos/Urlaub"
        onChange={e=>change({rules:rules.map((v,j)=>j===i?{...v,folder:e.target.value}:v)})}/></div>
      <label>{t('Exemplare','Copies')}<Select value={r.copies} onChange={e=>change({rules:rules.map((v,j)=>i===j?{...v,copies:Number(e.target.value)}:v)})}>
        {Array.from({length:Math.max(plan.targets.length,r.copies-1)},(_,k)=><option key={k} value={k+2}>{k+2}</option>)}
      </Select></label>
      <Button onClick={()=>change({rules:rules.filter((_,j)=>i!==j)})}>{t('Regel entfernen','Remove rule')}</Button>
    </div>)}
    <Button disabled={!plan.catalog || plan.targets.length<2 || rules.length>=32} onClick={()=>change({rules:[...rules,{folder:'',copies:2}]})}>{t('Regel hinzufügen','Add rule')}</Button>
    {(!plan.catalog || plan.targets.length<2) && <p className="text-xs">{t('Dafür den Offline-Katalog aktivieren und mindestens zwei Ziele wählen.', 'Enable the offline catalog and select at least two destinations.')}</p>}
  </fieldset>
}

export function SyncCalendar({ plan, change, locked }: Options) {
  const { t } = usePrefs()
  const f = plan.frequency || 'daily'
  const days = t('Mo Di Mi Do Fr Sa So', 'Mon Tue Wed Thu Fri Sat Sun').split(' ')
  return <>
    <label className="block">{t('Intervall', 'Interval')}
      <Select disabled={locked} value={f} onChange={e => change({ frequency: e.target.value as Plan['frequency'], day: 1 })}>
        <option value="daily">{t('Täglich', 'Daily')}</option><option value="weekly">{t('Wöchentlich', 'Weekly')}</option><option value="monthly">{t('Monatlich', 'Monthly')}</option>
      </Select>
    </label>
    {f !== 'daily' && <label className="block">{f === 'weekly' ? t('Wochentag', 'Weekday') : t('Tag im Monat, spätestens Monatsende', 'Day of month, capped at month end')}
      <Select disabled={locked} value={plan.day || 1} onChange={e => change({ day: Number(e.target.value) })}>
        {Array.from({ length: f === 'weekly' ? 7 : 31 }, (_, i) => <option key={i} value={i + 1}>{f === 'weekly' ? days[i] : i + 1}</option>)}
      </Select>
    </label>}
  </>
}

type Toolbar = { sync: FileSyncState; locked: boolean; drives: Drive[]; reset: () => void }
export function SyncPlans({ sync, locked, drives, reset }: Toolbar) {
  const { t, lang } = usePrefs()
  const [dialog, show] = useState<'history' | 'trash' | 'remove' | 'versions'>()
  const [filter,setFilter]=useState('')
  const [term,search]=useState('')
  const versions=dialog==='versions'
  const [removal, setRemoval] = useState<Plan>()
  const [pages, setPages] = useState<string[]>([])
  const [restored, setRestored] = useState('')
  const cursor = pages.at(-1)
  const log = useApi<S['FileSyncPage']>(dialog && dialog !== 'remove' ? '/file-sync/' + (versions?'trash':dialog) + '?' + new URLSearchParams({...(versions?{versions:'1',q:term}:{}),...(cursor?{before:cursor}:{})}) : null)
  const view = sync.data!
  const plan = view.plan
  const plans = view.plans ?? [plan]
  const act = async (action: 'new' | 'select' | 'remove' | 'restore', token?: string) => {
    if (await sync.act(action, plan.revision, token)) {
      reset()
      if (action === 'restore') await log.reload()
      else show(undefined)
      return true
    }
    return false
  }
  const labels = new Map([
    ['copy', t('Kopiert', 'Copied')], ['mkdir', t('Ordner erstellt', 'Folder created')], ['delete', t('Entfernt', 'Removed')],
    ['version',t('Frühere Version', 'Previous version')], ['trash', t('Papierkorb', 'Trash')], ['restore', t('Wiederhergestellt', 'Restored')], ['preview', t('Vorschau', 'Preview')],
    ['verify',t('Katalogprüfung','Catalog check')], ['started', t('Gestartet', 'Started')], ['run', t('Manuell', 'Manual')], ['auto', t('Automatisch', 'Automatic')], ['restart', t('Wiederaufnahme', 'Restart')],
    ['done', t('Fertig', 'Done')], ['conflict', t('Konflikt','Conflict')], ['cancelled', t('Abgebrochen', 'Canceled')], ['error', t('Fehler', 'Error')],
  ])
  const history = t('Verlauf', 'History')
  const trash = t('Papierkorb', 'Trash')
  const timeline=t('Zeitleiste','Version timeline')
  const close = () => { setFilter('');search('');show(undefined); setPages([]); setRestored('') }
  return <div className="flex flex-wrap items-end gap-2 text-sm">
    <label className="min-w-0 flex-1 basis-52">{t('Synchronisationsplan', 'Sync plan')}
      <Select disabled={locked || plans.length < 2} value={plan.revision} onChange={e => void act('select', e.target.value)}>
        {plans.map(p => <option key={p.revision} value={p.revision}>{p.name || (p.source ? p.source + ' → ' + placeName(p.targets[0], drives, t) : t('Neuer Plan', 'New plan'))}</option>)}
      </Select>
    </label>
    <Button disabled={locked || plans.length >= 16 || plans.some(p => !p.source)} onClick={() => void act('new')}>{t('Neuer Plan', 'New plan')}</Button>
    {plans.length > 1 && <Button disabled={locked} onClick={() => { setRemoval(plan); show('remove') }}>{t('Plan entfernen', 'Remove plan')}</Button>}
    <Button onClick={() => show('history')}>{history}</Button>
    <Button onClick={() => show('versions')}>{timeline}</Button>
    <Button onClick={() => show('trash')}>{trash}</Button>
    {plan.catalog && !plan.held && !plan.replaces && <Button disabled={locked} onClick={() => void sync.act('verify', plan.revision)}>{t('Ziel nur prüfen','Verify only')}</Button>}
    <DiskChange key={plan.revision} sync={sync} locked={locked} drives={drives} reset={reset} />
    {dialog === 'remove' && <Modal open onClose={close} title={t('Plan entfernen?', 'Remove plan?')} footer={<><Button onClick={close}>{t('Abbrechen', 'Cancel')}</Button><Button disabled={locked || plan.revision !== removal?.revision} variant="danger" onClick={() => void act('remove')}>{t('Entfernen', 'Remove')}</Button></>}>
      <p className="wrap-anywhere">{removal?.name || removal?.source} · {t('Kopien und Papierkorb bleiben erhalten.', 'Copies and trash are retained.')}</p>
      {plan.revision !== removal?.revision && <p role="alert">{t('Plan geändert. Öffne den Dialog erneut.', 'Plan changed. Open the dialog again.')}</p>}
      {sync.error && <ErrorText error={sync.error} />}
    </Modal>}
    {(dialog === 'history' || dialog === 'trash' || versions) && <Modal open onClose={close} title={versions?timeline:dialog === 'trash' ? trash : history} footer={<>
      {pages.length > 0 && <Button onClick={() => setPages(pages.slice(0, -1))}>{t('Neuere', 'Newer')}</Button>}
      {log.data?.next && <Button onClick={() => setPages([...pages, log.data!.next!])}>{t('Ältere', 'Older')}</Button>}
      <Button onClick={close}>{t('Schließen', 'Close')}</Button>
    </>}>
      <p className="mb-3 text-sm">{versions?t('Aufbewahrte Dateistände aller Pläne, neueste zuerst. Beim Wiederherstellen bleibt die aktuelle Datei erhalten.', 'Retained file versions across plans, newest first. Restoring keeps the current file intact.'):dialog === 'trash' ? t('Alle Pläne. Gelöschte Dateien erhalten ihren ursprünglichen Namen, frühere Versionen den angezeigten Ersatznamen. Vor dem nächsten Spiegeln separat sichern.', 'All plans. Deleted files return under their original names, previous versions under the alternative names shown. Save them separately before mirroring again.') : t('Alle Pläne der letzten 90 Tage, neueste Einträge zuerst.', 'All plans over the last 90 days, newest first.')}</p>
      {versions && <form className="mb-3 flex flex-wrap items-end gap-2" onSubmit={e=>{e.preventDefault();setPages([]);search(filter.trim())}}>
        <div className="min-w-0 flex-1 basis-44"><TextField label={t('Datei oder Pfad','File or path')} type="search" maxLength={128} value={filter} onChange={e=>setFilter(e.target.value)}/></div>
        <Button type="submit">{t('Filtern','Filter')}</Button>
      </form>}
      {log.loading && <Loading />}
      {(log.error || sync.error) && <ErrorText error={log.error || sync.error} />}
      {restored && <p role="status" className="wrap-anywhere">{t('Wiederhergestellt', 'Restored')} · {restored}</p>}
      {log.data?.rows.length === 0 && <p>{t('Keine Einträge.', 'No entries.')}</p>}
      <ul className="divide-y divide-stone-400/30 text-sm">{log.data?.rows.map(r => <li key={r.id} className={'space-y-1 py-3 wrap-anywhere '+(versions?'relative ms-2 border-s-2 border-brand-500 ps-4':'')}>
        {versions && <span aria-hidden="true" className="absolute top-4 -start-1.5 size-2.5 rounded-full bg-brand-500"/>}
        <p className="text-xs">{dateTime(r.at, lang)} · {r.plan} · {r.action.split(' · ').map(s => labels.get(s) || s).join(' · ')}</p>
        <p className="font-medium">{r.action === 'copy' && r.from && placeName(r.from, drives, t) + ' → '}{r.to && placeName(r.to, drives, t)}{r.to && r.path && ' / '}{r.path}</p>
        {r.message && <p>{r.action === 'version' && t('Neuer Name', 'New name')}{r.action === 'version' && ' · '}{r.message}</p>}
        {r.expires && (versions || dialog === 'trash') && <div className="flex flex-wrap items-center justify-between gap-2"><span>{r.expires.startsWith('9999-') ? t('Aus Systemkopie · Kein automatisches Löschen', 'From system backup · No automatic removal') : t('Bis ', 'Until ') + dateTime(r.expires, lang)}</span>
          <Button disabled={locked} onClick={async () => { if (await act('restore', r.id)) setRestored(r.action === 'version' && r.message ? r.message : r.path) }}>{t('Wiederherstellen', 'Restore')}</Button></div>}
      </li>)}</ul>
    </Modal>}
  </div>
}

function DiskChange({sync, locked, drives, reset}: Toolbar) {
  const { t } = usePrefs()
  const [open, show] = useState(false)
  const [id, choose] = useState('')
  const {plan, plans = [plan], status} = sync.data!
  const old = plans.find(p => p.revision === plan.replaces)
  const pending = !!plan.replaces
  if (plan.held || plan.targets.length !== 1 || !isDrive(plan.targets[0]) || plan.mode === 'both' || drives.some(d => d.id === plan.targets[0] && d.kind === 'nas')) return null
  const options = drives.filter(d => d.kind === 'disk' && !plans.some(p => p.targets.includes(d.id)))
  const verified = !!old && status.phase === 'done' && !status.checking && !status.conflicts
  const allowed = pending ? verified : options.some(d => d.id === id)
  const apply = async () => {
    if (!allowed || locked) return
    const next = await sync.act(pending ? 'adopt' : 'replace', plan.revision, plan.replaces || id)
    if (!next) return
    reset()
    show(false)
    if (!pending) await sync.act('preview', next.plan.revision)
  }
  const title = pending ? t('Neue Platte übernehmen', 'Switch to new disk') : t('Platte wechseln', 'Replace disk')
  return <>
    {pending && <p className="basis-full font-medium" role="status">{!old ? t('Der alte Plan wurde geändert. Bitte den Wechselplan entfernen und neu beginnen.', 'Original plan changed. Remove this temporary plan and start again.') : verified ? t('Kopie geprüft. Jetzt kannst du das Ziel wechseln.', 'Copy verified. You can now switch disks.') : t('Plattenwechsel · Vorschau prüfen und Kopie starten. Der bisherige Plan bleibt erhalten.', 'Disk replacement · Review the preview and start the copy. The old plan remains in place.')}</p>}
    <Button disabled={locked || (pending ? !verified : plans.length >= 16 || plans.some(p => p.replaces === plan.revision))} onClick={() => show(true)}>{title}</Button>
    {open && <Modal open onClose={() => show(false)} title={title} footer={<>
      <Button onClick={() => show(false)}>{t('Abbrechen','Cancel')}</Button>
      <Button variant="primary" disabled={!allowed || locked} onClick={() => void apply()}>{pending ? title : t('Wechselplan anlegen und prüfen','Create plan and preview')}</Button>
    </>}>
      <div className="space-y-3 text-sm wrap-anywhere">
        <p>{t('Quelle','Source')} · {plan.source}</p>
        {pending ? <>
          <p>{placeName(old?.targets[0] ?? '', drives, t)} → {placeName(plan.targets[0], drives, t)}</p>
          <p>{t('Der bisherige Plan und seine Automatik wechseln auf dieses Ziel. Der alte Offline-Katalog wird entfernt. Dateien und ältere Versionen bleiben auf der bisherigen Platte.', 'The original plan and its automation switch to this target. The old offline catalog is removed. Files and previous versions remain on the old disk.')}</p>
          {old?.mode === 'mirror' && <p role="alert">{t('Beim nächsten Spiegeln werden zusätzliche Dateien auf dem neuen Ziel entfernt.', 'The next mirror run removes extra files from the new target.')}</p>}
        </> : <>
          <p>{t('Wähle eine andere Platte ohne Ordner oraos-sync. Kopiert wird der aktuelle Stand der Quelle. Alte Versionen und Papierkorb bleiben auf der bisherigen Platte. Erst nach geprüfter Kopie und Bestätigung wird der Plan umgestellt.', 'Choose another disk without an oraos-sync folder. Copies the current source. Older versions and trash remain on the original drive. The plan changes only after verification and your confirmation.')}</p>
          {options.length ? <label className="block">{t('Neue Platte','New disk')}
            <Select value={id} onChange={e => choose(e.target.value)}><option value="">{t('Bitte wählen','Select a disk')}</option>{options.map(d => <option key={d.id} value={d.id}>{d.name}</option>)}</Select>
          </label> : <p>{t('Verbinde eine freie Platte und binde sie unter Speicher ein.', 'Connect a spare disk and mount it in Storage.')}</p>}
        </>}
        {sync.error && <ErrorText error={sync.error} />}
      </div>
    </Modal>}
  </>
}
