// Reiter „Einstellungen“ einer eigenen App: Ordner, Ports und Variablen je
// Dienst aus der Compose-Datei. Geschrieben wird gezielt (composeDoc.ts);
// was sich nicht abbilden lässt, steht darunter und bleibt unberührt.
import { Alert } from '../../components/ui'
import { AddRow, EditSection, ExtraMount, ExtraPortRow, MountHead, newRowId, PathHint, type RowErrors, type T, VarRow } from './form'
import type { ComposeFile, ServiceRows } from './composeDoc'

function OnlyInFile({ items, t }: { items: string[]; t: T }) {
  if (items.length === 0) return null
  return (
    <div className="space-y-1 text-xs text-stone-500 dark:text-stone-400">
      <p>{t('Nur im Reiter „Docker Compose“ änderbar:', 'Only editable in the “Docker Compose” tab:')}</p>
      <ul className="space-y-1">
        {items.map((s, i) => (
          <li key={i} className="font-mono break-all">
            {s}
          </li>
        ))}
      </ul>
    </div>
  )
}

export function ComposeSettings({ file, rows, errors, onChange, t }: { file: ComposeFile; rows: ServiceRows[]; errors: RowErrors; onChange: (rows: ServiceRows[]) => void; t: T }) {
  if (file.error)
    return (
      <Alert tone="warn">
        {t('Die Compose-Datei lässt sich so nicht lesen. Bitte im Reiter „Docker Compose“ korrigieren:', 'The compose file cannot be read like this. Please fix it in the “Docker Compose” tab:')} <span className="font-mono text-xs break-all">{file.error}</span>
      </Alert>
    )
  const several = rows.length > 1
  return rows.map((s, i) => {
    const edit = (patch: Partial<ServiceRows>) => onChange(rows.map((r, k) => (k === i ? { ...r, ...patch } : r)))
    const swap = <R extends { id: string }>(list: R[], r: R) => list.map((o) => (o.id === r.id ? r : o))
    const drop = <R extends { id: string }>(list: R[], r: R) => list.filter((o) => o.id !== r.id)
    // Bei mehreren Diensten steht der Name dabei – auch für Screenreader.
    const title = (label: string) => (several ? `${label} (${s.name})` : label)
    return (
      <div key={i} className="space-y-4" data-service={s.name}>
        {several && (
          <div className="border-t border-stone-200 pt-4 dark:border-stone-800">
            <h3 className="font-semibold break-words">{s.name}</h3>
            {s.image && <p className="font-mono text-xs break-all text-stone-500 dark:text-stone-400">{s.image}</p>}
          </div>
        )}
        {s.locked ? (
          <p className="text-sm text-stone-500 dark:text-stone-400">{t('Diesen Dienst kannst du nur im Reiter „Docker Compose“ ändern.', 'This service can only be changed in the “Docker Compose” tab.')}</p>
        ) : (
          <>
            <EditSection
              title={t('Ordner', 'Folders')}
              hint={t(
                'Ordner auf dem Rechner, die die App sieht. Leer gelassen bekommt sie einen eigenen Ordner bei den App-Daten; fehlende Ordner legt oraOS an. Vorhandene Dateien werden nicht verschoben.',
                'Folders on the host that the app can see. Left empty, it gets its own folder in the app data; oraOS creates missing folders. Existing files are not moved.',
              )}
            >
              {s.folders.length > 0 && <MountHead t={t} />}
              {s.folders.map((f, n) => (
                <ExtraMount
                  key={f.id}
                  row={f}
                  n={n + 1}
                  title={title(t(`Ordner ${n + 1}`, `Folder ${n + 1}`))}
                  err={errors[f.id]}
                  t={t}
                  placeholder={t('Eigener Ordner bei den App-Daten', 'Own folder in the app data')}
                  onChange={(r) => edit({ folders: swap(s.folders, r) })}
                  onRemove={() => edit({ folders: drop(s.folders, f) })}
                />
              ))}
              {s.folders.length > 0 && <PathHint t={t} />}
              <OnlyInFile items={s.only.volumes} t={t} />
              {!s.fixed.volumes && <AddRow label={t('Ordner hinzufügen', 'Add folder')} onClick={() => edit({ folders: [...s.folders, { id: newRowId(), folder: '', path: '', readOnly: false }] })} />}
            </EditSection>
            <EditSection
              title="Ports"
              hint={s.hostNetwork ? undefined : t('Am Rechner der Port, über den du die App erreichst; im Container der Port, auf dem die App lauscht.', 'On the host the port you reach the app on; in the container the port the app listens on.')}
            >
              {s.ports.map((p, n) => (
                <ExtraPortRow
                  key={p.id}
                  row={p}
                  n={n + 1}
                  title={title(`Port ${n + 1}${p.ip ? ` · ${p.ip}` : ''}`)}
                  err={errors[p.id]}
                  t={t}
                  onChange={(r) => edit({ ports: swap(s.ports, r) })}
                  onRemove={() => edit({ ports: drop(s.ports, p) })}
                />
              ))}
              <OnlyInFile items={s.only.ports} t={t} />
              {s.hostNetwork ? (
                <p className="text-sm text-stone-500 dark:text-stone-400">
                  {t('Diese App nutzt das Netzwerk des Rechners direkt – alle ihre Ports sind ohne Freigabe erreichbar.', 'This app uses the host network directly – all its ports are reachable without mapping.')}
                </p>
              ) : (
                !s.fixed.ports && <AddRow label={t('Port hinzufügen', 'Add port')} onClick={() => edit({ ports: [...s.ports, { id: newRowId(), container: '', host: '', protocol: 'tcp' }] })} />
              )}
            </EditSection>
            <EditSection
              title={t('Umgebungsvariablen', 'Environment variables')}
              hint={t(
                'Werte, die die App beim Start bekommt. TZ, PUID, PGID, AppID und ORAOS_DATA sind vorbelegt – nutzbar als ${PUID} usw. Ein einzelnes $ schreibst du als $$.',
                'Values the app gets at start-up. TZ, PUID, PGID, AppID and ORAOS_DATA are preset – usable as ${PUID} etc. Write a single $ as $$.',
              )}
            >
              {s.vars.length > 0 && (
                <div className="grid gap-3 sm:grid-cols-2">
                  {s.vars.map((v) => (
                    <VarRow key={v.id} row={v} err={errors[v.id]} t={t} onChange={(r) => edit({ vars: swap(s.vars, r) })} onRemove={() => edit({ vars: drop(s.vars, v) })} />
                  ))}
                </div>
              )}
              {s.only.environment.length > 0 && (
                <p className="text-xs text-stone-500 dark:text-stone-400">
                  {t('Weitere Variablen kannst du im Reiter „Docker Compose“ ansehen und ändern.', 'View and edit additional variables in the “Docker Compose” tab.')}
                </p>
              )}
              {!s.fixed.environment && (
                <AddRow label={t('Variable hinzufügen', 'Add variable')} onClick={() => edit({ vars: [...s.vars, { id: newRowId(), key: '', value: '', catalog: false, locked: false }] })} />
              )}
            </EditSection>
          </>
        )}
      </div>
    )
  })
}
