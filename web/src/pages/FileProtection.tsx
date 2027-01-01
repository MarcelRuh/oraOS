import { useBackupTargets } from './BackupTarget'
import { useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { FolderPicker } from '../components/FolderPicker'
import { Alert, Badge, Button, Card, ErrorText, Loading, Modal, Select, TextField } from '../components/ui'
import { isActive, type SyncView } from '../lib/fileSync'
import { bytes } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { useApi, useInterval } from '../lib/useApi'

const detail = 'text-xs text-stone-600 dark:text-stone-400'
type Route = S['SyncInventory']['routes'][number]
export type RecoverChoice = {match:S['SyncInventory']['matches'][number]; route:Pick<Route,'name'|'source'>; mode:S['SyncRecovery']['mode']; disks?:string[]; sources?:string[]}

export function RecoveryDialog({choice, close}: {choice:RecoverChoice; close:()=>void}) {
  const {t,lang}=usePrefs()
  const {match,route,mode}=choice
  const heal=mode==='heal'
  const merge=mode==='merge'
  const emergency=mode==='emergency'
  const repair=mode==='repair'||heal
  const tree=mode==='folder'||merge||emergency
  const bulk=heal||merge||emergency
  const needsConfirmation=tree||heal
  const parents=match.path.split('/').slice(0,-1)
  const folders=['.',...parents.map((_,i)=>parents.slice(0,i+1).join('/'))]
  const [prefix,setPrefix]=useState(folders.at(-1)!)
  const [external,disk]=useState('')
  const [confirmed,confirm]=useState(false)
  const [folder,choose]=useState(route.source)
  const [picking,pick]=useState(false)
  const [pending,send]=useState(false)
  const [error,fail]=useState('')
  const [lost,lose]=useState('') // Verbindung kurz weg: weiter abfragen
  const [job,update]=useState<SyncView>()
  const status=job?.status
  const working=isActive(status?.phase)
  useInterval(async ()=>{
    try {
      const current=await api.get<SyncView>('/file-sync')
      if (current.plan.revision!==match.revision || current.status.started!==status?.started){
        fail(t('Ein anderer Auftrag ist aktiv. Bitte den Verlauf prüfen.', 'Another job has started. Check history.'))
        return
      }
      lose('')
      update(current)
    } catch (e) {lose(errorText(e))}
  },1500,working && !error)
  const submit=async ()=>{
    if (pending || job || (needsConfirmation && !confirmed) || (tree && !folder && !external)) return
    send(true)
    fail('')
    const body:S['SyncRecovery']={revision:match.revision, target:match.target, digest:match.digest, path:match.path, stamp:match.stamp, mode, confirm:true, ...(repair?{}:{folder:external || folder}),...(tree||heal?{prefix}:{}),...(emergency?{disks:choice.disks}:{})}
    try {update(await api.post<SyncView>('/file-sync/recover',body))}
    catch(e){fail(errorText(e))}
    finally{send(false)}
  }
  if(picking) return <FolderPicker purpose="sync" title={t('Zielordner','Destination folder')} value={folder}
    onClose={()=>pick(false)} onPick={path=>{choose(path);pick(false)}}/>
  return <Modal open onClose={close} title={emergency?t('Notfallrettung','Emergency recovery'):merge?t('Sicherungen zusammensetzen','Combine backups'):heal?t('Gesamtes Ziel reparieren?', 'Repair entire target?'):tree?t('Ordner wiederherstellen','Restore folder'):repair?t('Kopie reparieren?', 'Repair copy?'):t('Datei wiederherstellen?', 'Restore file?')}
    footer={<>
      <Button data-autofocus disabled={pending} onClick={close}>{job?t('Schließen','Close'):t('Zurück','Back')}</Button>
      {!job && <Button variant={repair?'danger':'primary'} busy={pending} disabled={(needsConfirmation && !confirmed) || (tree && !folder && !external)} onClick={()=>void submit()}>{tree?t('Als neuen Ordner speichern','Save as a new folder'):repair?t('Prüfen und reparieren','Verify and repair'):t('Als neue Datei speichern','Save as a new file')}</Button>}
    </>}>
    <div className="space-y-3 text-sm wrap-anywhere">
      {bulk ? <strong>{route.name}</strong> : tree ? <label className="block">{t('Ordner aus der Sicherung','Folder from backup')}
        <Select disabled={pending || !!job} value={prefix} onChange={e=>{setPrefix(e.target.value);confirm(false)}}>
          {folders.map(f=><option key={f} value={f}>{f==='.'?t('Gesamte Sicherung','Entire backup'):f}</option>)}
        </Select>
      </label> : <strong>{match.path}</strong>}
      {!emergency && <p>{!bulk && route.name+' · '}{!tree && bytes(match.bytes,lang)+' · '} {new Date(match.stamp*1000).toLocaleString(lang)}</p>}
      {emergency && <Alert tone="warn">{t('Ohne alten Katalog lässt sich nur die Übertragung prüfen. Abweichende Inhalte am selben Pfad stoppen die Rettung. In diesem Fall jede Platte einzeln retten.', 'Without the old catalog only the transfer can be verified. Conflicting files at the same path stop recovery. In that case recover one drive at a time.')}</Alert>}
      {merge && <p>{t('Alle Ziele anschließen. Für jede Datei aus dem letzten Quellkatalog sucht oraOS eine passende Prüfsumme. Ohne vollständigen Satz startet keine Kopie.', 'Connect every target. Each file in the latest source catalog needs a matching checksum on at least one drive before copying starts.')}</p>}
      {heal && !job && <><p>{t('Prüft alle erfassten Dateien dieses Ziels. Bei einem Fehler bleiben abgeschlossene Reparaturen erhalten.', 'Checks every indexed file on this target. Completed repairs are kept if an error occurs.')}</p>
        <label className="block"><input type="checkbox" checked={confirmed} disabled={pending} onChange={e=>confirm(e.target.checked)}/> {t('Abweichende Dateien durch geprüfte Kopien ersetzen und fehlende ergänzen','Replace differing files with verified copies and restore missing files')}</label></>}
      {!job && (repair ? <Alert tone="warn">{t('Auch eine absichtliche Änderung kann die Abweichung erklären. Nur wenn eine andere Datei zur gespeicherten Prüfsumme passt, ersetzt oraOS die Kopie am Ziel. Die bisherige Datei kommt in den Papierkorb.', 'An intentional edit can also cause a mismatch. Only a file matching the saved checksum can replace the target copy. The previous file goes to the trash.')}</Alert> :
        <>{emergency || merge ? <p>{t('Legt einen neuen Ordner „Recovered-…“ an. Bei Abbruch können Teilkopien bleiben.', 'Creates a new “Recovered-…” folder. Partial copies may remain after cancellation.')}</p> : tree ? <p>{t('Alle erfassten Dateien und Unterordner werden geprüft und als neuer Ordner „Recovered-…“ angelegt. Nach einem Abbruch können bereits kopierte Dateien dort verbleiben.', 'Checks all indexed files and subfolders and creates a new “Recovered-…” folder. Partial results may remain if interrupted.')}</p> : <p>{t('Nach der Prüfung legt oraOS eine neue Datei mit dem Präfix „Recovered-“ an. Bestehende Dateien bleiben erhalten.', 'After verification oraOS creates a new file prefixed with “Recovered-”. Existing files are kept.')}</p>}
          {tree && <ReplacementDisk value={external} sources={choice.sources ?? [match.target]} disabled={pending} change={id=>{disk(id);confirm(false)}}/>}
          {!external && <><p>{t('Zielordner','Destination folder')} · {folder}</p>
          <Button disabled={pending} onClick={()=>{confirm(false);pick(true)}}>{t('Anderen Ordner wählen','Choose another folder')}</Button></>}
          {tree && <label className="block"><input type="checkbox" checked={confirmed} disabled={pending} onChange={e=>confirm(e.target.checked)}/> {t('Quellordner und Ziel geprüft','Source folder and destination checked')}</label>}</>)}
      {working && !error && <p role="status">{t('Daten werden geprüft und übertragen. Du kannst den Dialog schließen und den Auftrag unter Synchronisation verfolgen.', 'Verifying and transferring. You can close the dialog and follow progress under Sync.')}</p>}
      {working && !error && lost && <Alert tone="warn">{lost} {t('Der Stand wird weiter abgefragt.', 'Still checking for updates.')}</Alert>}
      {status?.phase==='done' && <Alert tone="ok"><p>{heal?t('Ziel geprüft. Reparierte Dateien','Target checked. Repaired files')+' · '+status.copies+' — '+t('Katalog erneut prüfen.','Verify the catalog again.'):tree?t('Ordner wiederhergestellt','Folder restored'):repair?t('Kopie repariert. Prüfe den vollständigen Katalog erneut.','Copy repaired. Verify the full catalog again.'):t('Datei wiederhergestellt','File restored')}</p>{status.recovered}</Alert>}
      {tree && status?.recovered && status.phase!=='done' && <p>{t('Teilkopie','Partial copy')} · {status.recovered}</p>}
      {status?.phase==='cancelled' && <p>{t('Abgebrochen','Cancelled')}</p>}
      {(error || status?.phase==='error') && <ErrorText error={error || status?.message || t('Auftrag fehlgeschlagen','Job failed')}/>}
    </div>
  </Modal>
}

export function ReplacementDisk({value,sources,change,disabled}:{value:string;sources:string[];change:(id:string)=>void;disabled:boolean}){
  const {t}=usePrefs()
  const targets=useBackupTargets()
  return <label className="block">{t('Wiederherstellungsziel','Restore destination')}
    <Select disabled={disabled} value={value} onChange={e=>change(e.target.value)}>
      <option value="">{t('Lokaler Ordner','Local folder')}</option>
      {targets.items.filter(d=>d.kind==='disk' && !sources.includes(d.id)).map(d=><option key={d.id} value={d.id}>{d.name}</option>)}
    </Select>
    {targets.error && <ErrorText error={targets.error}/>}
  </label>
}

export function FileProtection({routes,query}:{routes:Route[];query:string}){
  const {t,lang}=usePrefs()
  const plans=Array.from(new Map(routes.filter(r=>r.catalog && !r.held && r.revision).map(r=>[r.revision,r])).values())
  const [failed,simulate]=useState('')
  const [riskOnly,filterRisk]=useState(false)
  const [selected,select]=useState('')
  const [pages,setPages]=useState<string[]>([])
  const revision=plans.find(p=>p.revision===selected)?.revision || plans[0]?.revision
  const after=pages.at(-1) || ''
  const {data,error,loading,reload}=useApi<S['ProtectionPage']>(revision?'/file-sync/protection?'+new URLSearchParams({revision,q:query,after,...(failed?{failed,riskOnly:String(riskOnly)}:{})}):null)
  const targets=new Map(routes.map(r=>[r.target,r.name]))
  targets.set('source',t('Quelle','Source'))
  if (!revision) return null
  return <Card title={t('Schutz pro Datei','File protection')}>
    <div className="space-y-3 text-sm">
      <label className="block min-w-0">
        <span className={detail}>{t('Quellkatalog','Source catalog')}</span>
        <Select value={revision} onChange={e=>{select(e.target.value);simulate("");setPages([])}}>
          {plans.map(r=><option key={r.revision} value={r.revision}>{r.plan} · {r.source}</option>)}
        </Select>
      </label>
      <CatalogCharts key={revision} revision={revision}/>
      <label className="block min-w-0">
        <span className="font-medium">{t('Ausfallsimulation','Drive failure simulation')}</span>
        <Select value={failed} onChange={e=>{simulate(e.target.value);setPages([])}}>
          <option value="">{t('Normalbetrieb','Normal operation')}</option>
          <option value="source">{t('Ausfall der Quelle','Source unavailable')}</option>
          {routes.filter(r=>r.revision===revision).map(r=><option key={r.target} value={r.target}>{t('Ausfall von ','Failure of ')}{r.name || r.target}</option>)}
          <optgroup label={t('Quelle und Ziel gleichzeitig','Source and target together')}>
            {routes.filter(r=>r.revision===revision).map(r=><option key={r.target} value={'source+'+r.target}>{t('Ausfall von Quelle und ','Failure of source and ')}{r.name || r.target}</option>)}
          </optgroup>
        </Select>
      </label>
      {failed && <label className="flex items-center gap-2"><input type="checkbox" checked={riskOnly} onChange={e=>{filterRisk(e.target.checked);setPages([])}}/>
        {t('Nur gefährdete Dateien anzeigen','Show only files at risk')}</label>}
      {failed && <p className={detail}>{t('Simuliert den Ausfall des gesamten Speicherbereichs samt überlappender Laufwerke. Die Suche grenzt die Ergebnisse ein. Es wird nichts verändert.', 'Models loss of the entire volume and overlapping drives. Search narrows the results. No changes are made.')}
        {failed.startsWith('source+') && ' ' + t('Hier fallen die Quelle und das gewählte Ziel zusammen aus.', 'Here the source and the chosen target fail together.')}</p>}
      <p>{t('Die letzte Vorschau oder Synchronisation liefert den Quellstand. Gezählt werden Kopien mit gleicher Prüfsumme in den Zielkatalogen aller Pläne dieser Quelle, auch offline.', 'The latest preview or sync provides the source snapshot. Copies with matching checksums are counted across all destination catalogs for this source, including offline drives.')}</p>
      <p className={detail}>{t('Unabhängig bedeutet, dass sich Quelle und Kopien nachweislich keine Laufwerke teilen. Ein RAID zählt als eine Kopie. Unbekannte Datenträger bleiben unbestätigt.', 'Independent copies have no known drive in common with the source or one another. A RAID counts as one copy. Unknown devices remain unconfirmed.')}</p>
      {loading && <Loading/>}
      {error && <ErrorText error={error}/>}
      {data && (data.stamp ? <>
        <p className={detail}>{new Date(data.stamp*1000).toLocaleString(lang)}{query && ' · '+query}</p>
        {data.unverified && <Alert tone="warn">{t('Ungeprüfte Ziele sind ausgenommen. Bitte die Katalogprüfung wiederholen.', 'Unverified destinations are excluded. Verify the catalogs again.')}</Alert>}
        {data.loss && <div role="status" className="space-y-2">
          <Alert tone={data.loss.risk || data.loss.unknown ? 'warn':'ok'}>
            <strong>{data.loss.risk} / {data.loss.total} {t('ohne bestätigtes Exemplar', 'without a confirmed surviving copy')} · {bytes(data.loss.bytes,lang)}</strong>
            <p>{data.loss.below} {t('unter dem Sicherungsziel, einschließlich gefährdeter Dateien.', 'below the copy goal, including files at risk.')}</p>
            {data.loss.unknown && <p>{t('Unbekannte Laufwerke verhindern eine sichere Aussage. Eine unbestätigte Kopie kann noch vorhanden sein.', 'Unknown drives prevent a definitive result. Unconfirmed copies may still exist.')}</p>}
          </Alert>
        </div>}
        {!data.rows.length && !data.loss && <p>{t('Keine passenden Quelldateien.', 'No matching source files.')}</p>}
        {!!data.rows.length && <ul aria-label={t('Quelldateien','Source files')} tabIndex={0} className="max-h-96 divide-y divide-stone-400/30 overflow-auto">
          {data.rows.map(f=><li key={f.path} className="flex flex-wrap items-center justify-between gap-2 py-3 wrap-anywhere">
            <div className="min-w-0 flex-1 basis-56"><strong>{f.path}</strong><p className={detail}>{bytes(f.bytes,lang)} {f.targets.map(x=>targets.get(x)||x).join(' · ')}</p></div>
            <div className="max-w-full space-y-1">
              <p className="font-medium">{data.loss?t('Verbleibende Exemplare','Surviving copies'):t('Exemplare mit Quelle','Copies including source')} · {f.independent+(data.loss?0:1)} / {f.required}</p>
              {data.loss ? <Badge tone={f.independent?'neutral':'warn'}>{f.independent?t('Unter Sicherungsziel','Below goal'):t('Gefährdet','At risk')}</Badge> : <Badge tone={f.independent+1>=f.required?'ok':f.copies?'neutral':'warn'}>{f.copies ? t('Kopien','Copies')+' · '+f.copies : t('Keine Kopie im Katalog','No cataloged copy')}</Badge>}
              {f.missing?.map(id=><p key={id} className={detail}>
                {routes.some(r=>r.revision===revision && r.target===id && r.kind==='disk' && !r.online)
                  ? t('Platte anschließen und prüfen','Connect drive and check')
                  : t('Kein passender Katalogeintrag','No matching catalog entry')} · {targets.get(id)||id}
              </p>)}
              {!data.loss && !!f.copies && <p className={detail}>{t('Unabhängig bestätigt','Confirmed independent')} · {f.independent}{f.unknown && t(' · Zuordnung unvollständig',' · Incomplete mapping')}</p>}
            </div>
          </li>)}
        </ul>}
      </>:<p>{t('Erstelle eine neue Vorschau für diesen Plan, um die Quelle zu erfassen.', 'Create a new preview to index this source.')}</p>)}
      <div className="flex flex-wrap gap-2">
        {!!pages.length && <Button onClick={()=>setPages(p=>p.slice(0,-1))}>{t('Zurück','Previous')}</Button>}
        {data?.more && <Button onClick={()=>setPages(p=>[...p,data.rows[data.rows.length-1].path])}>{t('Weitere Dateien','More files')}</Button>}
        <Button icon="refresh" onClick={()=>void reload()}>{t('Schutz aktualisieren','Refresh protection')}</Button>
      </div>
    </div>
  </Card>
}

function CatalogCharts({revision}:{revision:string}) {
  const {t,lang}=usePrefs()
  const [analysis,choose]=useState('')
  const {data,error,loading}=useApi<S['ProtectionPage']>(analysis?'/file-sync/protection?'+new URLSearchParams({revision,analysis}):null)
  const groups=data?.analysis ?? []
  const size=(g:typeof groups[number])=>g.other?(g.count-1)*g.bytes:g.bytes
  const max=Math.max(1,...groups.map(size))
  return <div className="space-y-2">
    <label className="block min-w-0"><span className="font-medium">{t('Speicheranalyse','Storage analysis')}</span>
      <Select value={analysis} onChange={e=>choose(e.target.value)}>
        <option value="">{t('Ansicht wählen','Choose a view')}</option>
        <option value="space">{t('Größte Hauptordner','Largest top-level folders')}</option>
        <option value="largest">{t('Größte Dateien','Largest files')}</option>
        <option value="duplicates">{t('Inhaltsgleiche Dateien','Duplicate contents')}</option>
      </Select>
    </label>
    {analysis && <>
      {analysis==='duplicates' && <DuplicateSearch revision={revision}/>}
      <p className={detail}>{t('Gesamter Quellkatalog · bis zu 30 Ergebnisse', 'Entire source catalog · up to 30 results')}
        {analysis==='duplicates' && t(' · Gleiche Größe und SHA-256-Prüfsumme. Je Gruppe zwei Beispiele und die logische Größe zusätzlicher Exemplare.', ' · Equal size and SHA-256. Two examples per group with logical size of extra copies.')}</p>
      {error && <ErrorText error={error}/>}
      {loading ? <Loading/> : data && (!data.stamp ? <p>{t('Bitte zuerst eine Vorschau erstellen.','Create a preview first.')}</p> : !groups.length ? <p>{t('Keine Treffer','No matches')}</p> :
        <ol tabIndex={0} aria-label={t('Größenvergleich','Size comparison')} className="max-h-80 space-y-3 overflow-auto rounded-lg bg-stone-500/5 p-3">
          {groups.map(g=><li key={g.name} className="wrap-anywhere"><div className="flex flex-wrap justify-between gap-1">
            <span>{g.name}{g.other && <><br/>{g.other}</>}</span><strong>{bytes(size(g),lang)}</strong>
          </div>
          {analysis!=='largest' && <p className={detail}>{g.count} {t('Dateien','files')}</p>}
          <progress aria-label={g.name} className="block h-2 w-full" value={size(g)} max={max}/></li>)}
        </ol>)}
    </>}
  </div>
}

function DuplicateSearch({revision}:{revision:string}) {
  const {t,lang}=usePrefs()
  const [open,show]=useState(false)
  const [input,edit]=useState('')
  const [q,search]=useState('')
  const [pages,setPages]=useState<string[]>([])
  const after=pages.at(-1) || ''
  const {data,error,loading}=useApi<S['ProtectionPage']>(open?'/file-sync/protection?'+new URLSearchParams({revision,analysis:'duplicateFiles',q,after}):null)
  const rows=data?.analysis ?? []
  const title=t('Alle Fundstellen durchsuchen','Search all duplicate paths')
  return <>
    <Button onClick={()=>show(true)}>{title}</Button>
    {open && <Modal open onClose={()=>show(false)} title={title} footer={<>
      {!!pages.length && <Button disabled={loading} onClick={()=>setPages(p=>p.slice(0,-1))}>{t('Zurück','Previous')}</Button>}
      {data?.more && !!rows.length && <Button disabled={loading} onClick={()=>setPages(p=>[...p,rows[rows.length-1].name])}>{t('Weitere Dateien','More files')}</Button>}
      <Button onClick={()=>show(false)}>{t('Schließen','Close')}</Button>
    </>}>
      <form className="mb-3 flex flex-wrap items-end gap-2" onSubmit={e=>{e.preventDefault();setPages([]);search(input.trim())}}>
        <div className="min-w-0 flex-1 basis-44"><TextField label={t('Datei oder Pfad','File or path')} type="search" maxLength={128} value={input} onChange={e=>edit(e.target.value)}/></div>
        <Button type="submit">{t('Filtern','Filter')}</Button>
      </form>
      {error && <ErrorText error={error}/>}
      {loading ? <Loading/> : data && (!rows.length ? <p>{t('Keine Treffer','No matches')}</p> :
        <ul className="divide-y divide-stone-400/30 text-sm">{rows.map(g=><li className="py-2 wrap-anywhere" key={g.name}>
          <strong>{g.name}</strong> · {bytes(g.bytes,lang)}
          <p>{g.count} {t('Exemplare, darunter','copies, including')} {g.other}</p>
        </li>)}</ul>)}
    </Modal>}
  </>
}
