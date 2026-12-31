import { useState } from 'react'
import { FileProtection, RecoveryDialog, type RecoverChoice } from './FileProtection'
import { DriveKeys } from './DriveKeys'
import { DriveOverview } from './DriveOverview'
import { RescueAssistant } from './RescueAssistant'
import type { S } from '../api/client'
import { Badge, Button, Card, ErrorText, Loading, TextField } from '../components/ui'
import { bytes } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { useApi } from '../lib/useApi'

const detail = 'text-xs text-stone-600 dark:text-stone-400'
type Route = S['SyncInventory']['routes'][number]

function RouteRow({route: r,group,choose}: {route: Route;group?:Route[];choose:(choice:RecoverChoice)=>void}) {
  const { t, lang } = usePrefs()
  const stamp = (ts?: number) => ts ? new Date(ts * 1000).toLocaleString(lang) : '–'
  const kind = r.kind === 'disk' ? 'USB' : r.kind === 'nas' ? 'NAS' : r.kind === 'folder' ? t('Ordner', 'Folder') : t('Extern','External')
  return <li className="space-y-2 py-4 first:pt-1 last:pb-1">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <strong className="wrap-anywhere">{r.plan}</strong>
      <Badge tone={r.failed || r.overdue ? 'warn' : r.online ? 'ok' : 'neutral'}>{r.online ? 'Online' : 'Offline'}{r.overdue && t(' · überfällig',' · overdue')}</Badge>
    </div>
    <div className="grid grid-cols-[minmax(0,1fr)_12%_minmax(0,1fr)] items-center gap-2 rounded-lg bg-stone-100/80 p-3 wrap-anywhere dark:bg-white/[0.045]">
      <div><p className={detail}>{t('Quelle','Source')}</p>{r.source}</div>
      <svg aria-hidden="true" className={r.online ? 'w-full text-fuchsia-700 dark:text-fuchsia-300' : 'w-full text-stone-500'} viewBox="0 0 64 24" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round">
        {r.mode === 'both' ? <path d="M12 4 3 12l9 8" /> : <circle cx="6" cy="12" r="4" />}<path d="M10 12H59" strokeDasharray={r.online ? undefined : '5 6'} /><path d="m51 4 9 8-9 8" />
      </svg>
      <div><p className={detail}>{t('Ziel','Target')} · {kind}</p>{r.name}</div>
    </div>
    {r.held ? <p>{t('Automatik angehalten. Bitte Plan prüfen.', 'Automation paused. Check the plan.')}</p> : r.failed && <p className="text-amber-800 dark:text-amber-300">{t('Letzter Auftrag fehlgeschlagen. Details im Verlauf.', 'Last job failed. See history for details.')}</p>}
    {r.missing && !r.online && <p className="text-amber-800 dark:text-amber-300">{t('Diese Platte fehlt seit längerem. Bitte anschließen und abgleichen.', 'This drive has been missing for a while. Connect it and run a sync.')}</p>}
    <div className={detail + ' flex flex-wrap gap-x-5 gap-y-1 tabular-nums'}>
      {r.mode && <span>{r.mode === 'both' ? t('Beide Richtungen','Both ways') : r.mode === 'mirror' ? t('Spiegeln','Mirror') : t('Kopieren','Copy')}</span>}
      <span>{t('Letzter Erfolg' ,'Last successful sync')} · {stamp(r.success)}</span>
      <span>{t('Prüfung','Verified')} · {stamp(r.verified)}</span>
      {r.catalog && <span>{r.stamp ? t('Katalog','Catalog') + ' · ' + stamp(r.stamp) + ' · ' + r.files.toLocaleString(lang) + t(' Dateien',' files') + ' · ' + bytes(r.bytes,lang) : t('Katalog ausstehend','Catalog pending')}</span>}
      {!!r.drillAt && <span>{t('Probewiederherstellung','Test restore')} · {stamp(r.drillAt)} · {t(`${(r.drillFiles ?? 0).toLocaleString(lang)} Dateien geprüft`,`${(r.drillFiles ?? 0).toLocaleString(lang)} files checked`)}</span>}
      {r.portableHash && <span className="wrap-anywhere">{t('Katalog auf der Platte, SHA-256','Catalog on the drive, SHA-256')} · <code>{r.portableHash}</code></span>}
      {r.remind && <span>{t('Erinnerung aktiv','Reminder on')}</span>}
    </div>
    {r.online && r.catalog && r.stamp && r.revision && !r.held ? <div className="flex flex-wrap gap-2">
      {(['folder','heal','merge'] as const).map(mode=>mode==='merge' && (!group || group.length<2) ? null :
        <Button key={mode} size="sm" onClick={()=>choose({route:mode==='merge'?{...r,name:r.plan}:r,mode,sources:mode==='merge'?group?.map(d=>d.target):undefined,match:{revision:r.revision,target:r.target,path:'.',bytes:r.bytes,stamp:r.stamp,digest:''}})}>
          {mode==='folder'?t('Gesamte Sicherung wiederherstellen','Restore entire backup'):mode==='heal'?t('Ziel prüfen und reparieren','Check and repair target'):t('Sicherungen zusammensetzen','Combine backups')}
        </Button>)}
    </div> : null}
  </li>
}

export function DriveAtlas({onSetup}: {onSetup: () => void}) {
  const {t, lang} = usePrefs()
  const [input, setInput] = useState('')
  const [choice,choose]=useState<RecoverChoice>()
  const [generation,refreshProtection] = useState(0)
  const [query, search] = useState('')
  const {data, error, loading, reload} = useApi<S['SyncInventory']>('/file-sync/catalog' + (query ? '?q=' + encodeURIComponent(query) : ''))
  const routes = new Map(data?.routes.map(r => [r.revision + ':' + r.target,r]))
  return <div className="space-y-4 pb-4 text-sm">
    <Card title={t('Datei auf Sicherungsplatte finden','Find a file on a backup drive')}>
      <p className="mb-3">{t('Aktiviere den Offline-Dateikatalog im Synchronisationsplan. Nach einem vollständigen Abgleich findest du die gespeicherten Pfade auch bei abgezogener Platte.', 'Enable the offline catalog in a sync plan. After a full sync, you can search saved paths even when the drive is disconnected.')}</p>
      <form className="flex flex-wrap items-end gap-2" onSubmit={e => { e.preventDefault(); if (query === input.trim()) void reload(); else search(input.trim()) }}>
        <div className="min-w-0 flex-1 basis-60"><TextField type="search" autoComplete="off" maxLength={128} label={t('Dateiname oder Pfad','Filename or path')} placeholder="Urlaub/2026" value={input} onChange={e => setInput(e.target.value)} /></div>
        <Button type="submit" variant="primary" disabled={!input.trim()}>{t('Suchen','Search')}</Button>
        {query && <Button onClick={() => {setInput('');search('')}}>{t('Zurücksetzen','Clear')}</Button>}
      </form>
      {loading && <Loading />}
      {error && <ErrorText error={error} />}
      {data && query && <>
        <p role="status" className="mt-4 wrap-anywhere">{data.limited ? t('Erste 100 Treffer','First 100 matches') : data.matches.length + t(' Treffer',' matches')} · {query}</p>
        <ul tabIndex={0} aria-label={t("Treffer","Results")} className="max-h-80 divide-y divide-stone-400/30 overflow-auto wrap-anywhere">
          {data.matches.map(m => {
            const r = routes.get(m.revision + ':' + m.target)
            return <li key={m.revision + ':' + m.target + ':' + m.path} className="py-2">
              <p>{m.path}</p><p className={detail}>{r?.name} · {r?.online ? 'Online' : 'Offline'} · {bytes(m.bytes, lang)} · {r?.plan}</p>
              {r && m.revision && (r.online ? <div className="mt-2 flex flex-wrap gap-2">
                <Button size="sm" onClick={()=>choose({match:m,route:r,mode:'recover'})}>{t('Wiederherstellen','Restore')}</Button>
                <Button size="sm" onClick={()=>choose({match:m,route:r,mode:'folder'})}>{t('Ordner wiederherstellen','Restore folder')}</Button>
                <Button size="sm" onClick={()=>choose({match:m,route:r,mode:'repair'})}>{t('Kopie reparieren','Repair copy')}</Button>
              </div> : <p className={detail}>{t('Zum Wiederherstellen dieses Ziel verbinden.', 'Connect this destination to restore.')}</p>)}
            </li>
          })}
        </ul>
      </>}
    </Card>
    {data && <DriveOverview inventory={data} query={query}/>}
    {data && <RescueAssistant inventory={data} done={()=>{refreshProtection(n => n + 1);void reload()}}/>}
    {data?.activeRevision && !!data.rescue?.length && <RescueDisks key={JSON.stringify(data.rescue)} disks={data.rescue} revision={data.activeRevision} choose={choose}/>}
    {choice && <RecoveryDialog choice={choice} close={()=>{choose(undefined);refreshProtection(n => n + 1);void reload()}}/>}
    {data && <FileProtection key={generation + ':' + query} routes={data.routes} query={query}/>}
    <DriveKeys changed={()=>{refreshProtection(n => n + 1);void reload()}}/>
    <Card title={t('Datenwege','Data routes')}>
      <div className="mb-3 flex flex-wrap gap-2">
        <Button onClick={onSetup}>{t('Synchronisation öffnen','Open sync')}</Button>
        <Button icon="refresh" onClick={() => void reload()}>{t('Aktualisieren','Refresh')}</Button>
      </div>
      {data && (!data.routes.length ? <p>{t('Noch keine Ziele eingerichtet.', 'No targets configured yet.')}</p> :
        <ul className="divide-y divide-stone-400/30">{data.routes.map(r => <RouteRow key={r.source + ':' + r.target} route={r} group={data.routes.find(v=>v.revision===r.revision && v.online && v.stamp)===r ? data.routes.filter(v=>v.revision===r.revision):undefined} choose={choose} />)}</ul>)}
    </Card>
    <SpaceByAccount />
  </div>
}

function SpaceByAccount() {
  const {t,lang} = usePrefs()
  const {data,error,loading,reload} = useApi<S['ShareUsage']>('/shares/usage')
  return <Card title={t('Speicher nach Freigabe und Konto','Storage by share and account')}>
    {loading && <Loading />}
    {error && <ErrorText error={error} />}
    {data && <div className="space-y-4 wrap-anywhere">
      {!data.shares.length && <p>{t('Noch keine Freigaben eingerichtet.','No shares configured yet.')}</p>}
      <ul className="grid gap-4 @2xl:grid-cols-2">{data.shares.map(sh => <li key={sh.name}>
        <strong>{sh.name}</strong> · {sh.folderPath || sh.dataset}
        {sh.known ? <>
          <div className="my-1.5 h-1.5 overflow-hidden rounded-full bg-stone-200 dark:bg-white/10"><div className="h-full bg-fuchsia-700 dark:bg-fuchsia-300" style={{width: 100 * sh.used / Math.max(1,sh.used+sh.free) + '%'}} /></div>
          <p className={detail}>{bytes(sh.used,lang)} {t('belegt','used')} · {bytes(sh.free,lang)} {t('frei','free')}</p>
        </> : <p>{t('Belegung unbekannt','Usage unknown')}</p>}
      </li>)}</ul>
      <p>{t('Pro Konto siehst du die Belegung der zugänglichen Freigaben. Samba schreibt unter einem gemeinsamen Benutzer. Persönliche Anteile sind deshalb unbekannt. Kontowerte können sich überschneiden.', 'Each account shows the space used by accessible shares. Samba writes as a shared user, so individual ownership is unknown. Account totals may overlap.')}</p>
      <ul className="divide-y divide-stone-400/30">{data.users.map(u => <li key={u.name} className="flex flex-wrap items-center justify-between gap-2 py-2">
        <div><strong>{u.name}</strong><p className={detail}>{u.shares.join(' · ') || t('Keine Freigaben','No shares')}</p></div>
        <span className="tabular-nums">{u.unknown && t('mind. ','at least ')}{bytes(u.used,lang)}</span>
      </li>)}</ul>
    </div>}
    <Button icon="refresh" onClick={() => void reload()}>{t('Belegung aktualisieren','Refresh usage')}</Button>
  </Card>
}

function RescueDisks({disks,revision,choose}:{disks:NonNullable<S['SyncInventory']['rescue']>;revision:string;choose:(choice:RecoverChoice)=>void}){
  const {t}=usePrefs()
  const [picked,setPicked]=useState<string[]>([])
  return <Card title={t('Notfallrettung ohne Katalog','Emergency recovery without a catalog')}>
    <fieldset className="space-y-2 text-sm">
      <legend>{t('Eingehängte Platten mit einem Ordner „oraos-sync“. Bis zu acht Quellen auswählen.', 'Mounted drives with an “oraos-sync” folder. Select up to eight sources.')}</legend>
      {disks.map(d=><label key={d.id} className="flex items-center gap-2 py-2">
        <input type="checkbox" checked={picked.includes(d.id)} disabled={picked.length>=8 && !picked.includes(d.id)}
          onChange={e=>setPicked(e.target.checked?[...picked,d.id]:picked.filter(id=>id!==d.id))}/>
        <span className="wrap-anywhere">{d.name}</span>
      </label>)}
      <Button disabled={!picked.length} onClick={()=>choose({mode:'emergency',disks:picked,sources:picked,
        route:{name:disks.filter(d=>picked.includes(d.id)).map(d=>d.name).join(' · '),source:''},
        match:{revision,target:'',path:'.',digest:'',bytes:0,stamp:0}})}>{t('Daten retten','Recover data')}</Button>
    </fieldset>
  </Card>
}
