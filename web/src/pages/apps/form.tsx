// Gemeinsame Formular-Bausteine für Apps: Abschnitte, zusätzliche Ports,
// Ordner und Variablen (Installieren, Bearbeiten, eigene App) und die Auswahl
// des Speicherorts.
import { useId, useState } from 'react'
import type { S } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { cx, Field, IconButton, Select, TextField, Toggle } from '../../components/ui'
import { Icon } from '../../components/icons'
import { FolderField } from '../../components/FolderPicker'

export type T = (de: string, en: string) => string

// Speicherort „Systemplatte“ (statt eines ZFS-Pools), siehe apps.SystemDisk im Backend.
export const SYSTEM_DISK = '@system'

export const portOk = (v: string) => /^\d+$/.test(v) && Number(v) >= 1024 && Number(v) <= 65535

export function EditSection({ title, hint, children }: { title: string; hint?: string; children: React.ReactNode }) {
  return (
    <section className="space-y-3">
      <div>
        <h3 className="text-xs font-semibold tracking-wide text-stone-500 uppercase dark:text-stone-400">{title}</h3>
        {hint && <p className="mt-0.5 text-xs text-stone-500 dark:text-stone-400">{hint}</p>}
      </div>
      {children}
    </section>
  )
}

// Zusätzliche Ports, Ordner und Variablen im Formular. Zeilen vom Server
// bekommen feste ids (p0, f0, v0 …), neue Zeilen fortlaufende (n1, n2 …).
export type XPort = { id: string; container: string; host: string; protocol: 'tcp' | 'udp' }
export type XFolder = { id: string; folder: string; path: string; readOnly: boolean }
export type XVar = { id: string; key: string; value: string; catalog: boolean; locked: boolean }
export type Extras = { ports: XPort[]; folders: XFolder[]; vars: XVar[] }
export type RowErrors = Record<string, Record<string, string>>

let rowSeq = 0
export const newRowId = () => `n${++rowSeq}`
export const ENV_KEY = /^[A-Za-z_][A-Za-z0-9_]{0,63}$/
export const SYSTEM_PATH = /^\/(proc|sys|dev)(\/|$)|^\/(etc|bin|sbin|lib|usr|boot)$/
export const numIn = (v: string) => /^\d+$/.test(v) && Number(v) >= 1 && Number(v) <= 65535
export const cleanPath = (p: string) => p.trim().replace(/\/+/g, '/').replace(/(.)\/$/, '$1')
export const blankVar = (v: XVar) => !v.catalog && v.key.trim() === '' && v.value === ''
export const MAX_EXTRA_PORTS = 20
export const MAX_EXTRA_FOLDERS = 20
export const MAX_VARS = 100

export function extrasFrom(c: S['AppConfig']): Extras {
  return {
    ports: (c.extraPorts ?? []).map((p, i) => ({ id: `p${i}`, container: String(p.container), host: String(p.host), protocol: p.protocol === 'udp' ? 'udp' : 'tcp' })),
    folders: (c.extraFolders ?? []).map((f, i) => ({ id: `f${i}`, folder: f.folder, path: f.path, readOnly: !!f.readOnly })),
    vars: (c.variables ?? []).map((v, i) => ({ id: `v${i}`, key: v.key, value: v.value, catalog: !!v.catalog, locked: !!v.locked })),
  }
}

// Vergleichswert ohne ids – so zählt nur, was sich wirklich geändert hat.
export const extrasKey = (x: Extras) =>
  JSON.stringify([
    x.ports.map((p) => [p.container.trim(), p.host.trim(), p.protocol]),
    x.folders.map((f) => [f.folder, cleanPath(f.path), f.readOnly]),
    x.vars.filter((v) => !blankVar(v)).map((v) => [v.key.trim(), v.value]),
  ])

// Hinweis im Fußbereich: warum „Installieren“ bzw. „Speichern“ gesperrt ist,
// solange eine Zeile noch leer oder fehlerhaft ist.
export function RowsHint({ show, t }: { show: boolean; t: T }) {
  if (!show) return null
  return (
    <p role="status" className="mr-auto self-center text-xs text-stone-500 dark:text-stone-400">
      {t('Unvollständige Zeilen ausfüllen oder entfernen.', 'Complete or remove unfinished rows.')}
    </p>
  )
}

// Prüft die Zeilen wie der Server (der prüft danach noch belegte Pfade und
// Ports auf dem Rechner). taken = Host-Ports der festen Anschlüsse.
// folderOptional (eigene App): ein leerer Ordner wird ein eigener Ordner bei
// den App-Daten; eingetragene Ordner dürfen kein : enthalten.
export function extrasErrors(x: Extras, taken: string[], t: T, opts?: { folderOptional?: boolean }): RowErrors {
  const out: RowErrors = {}
  const add = (id: string, field: string, msg: string) => {
    out[id] ??= {}
    out[id][field] ??= msg
  }
  const twice = t('Doppelt eingetragen.', 'Listed twice.')
  const hosts = new Set(taken)
  const conts = new Set<string>()
  for (const p of x.ports) {
    const h = p.host.trim()
    const cn = p.container.trim()
    if (!numIn(h)) add(p.id, 'host', t('Zahl von 1 bis 65535', 'Number from 1 to 65535'))
    else if (hosts.has(`${Number(h)}/${p.protocol}`)) add(p.id, 'host', t('Dieser Port ist schon vergeben.', 'This port is already in use.'))
    else hosts.add(`${Number(h)}/${p.protocol}`)
    if (!numIn(cn)) add(p.id, 'container', t('Zahl von 1 bis 65535', 'Number from 1 to 65535'))
    else if (conts.has(`${Number(cn)}/${p.protocol}`)) add(p.id, 'container', twice)
    else conts.add(`${Number(cn)}/${p.protocol}`)
  }
  const paths = new Set<string>()
  for (const f of x.folders) {
    if (opts?.folderOptional) {
      if (f.folder.includes(':') || f.folder.length > 300) add(f.id, 'folder', t('Ohne : und höchstens 300 Zeichen.', 'Without : and at most 300 characters.'))
    } else if (!f.folder) add(f.id, 'folder', t('Bitte einen Ordner auswählen.', 'Please choose a folder.'))
    const p = cleanPath(f.path)
    if (!p.startsWith('/') || /[\s:'"$\\]/.test(p) || p.length > 200) add(f.id, 'path', t('Beginnt mit /, ohne Leerzeichen und ohne : $ \' " \\', 'Starts with /, without spaces or : $ \' " \\'))
    else if (p === '/' || SYSTEM_PATH.test(p)) add(f.id, 'path', t('Dieser Pfad ist für das System reserviert.', 'This path is reserved for the system.'))
    else if (paths.has(p)) add(f.id, 'path', twice)
    else paths.add(p)
  }
  const keys = new Set<string>()
  for (const v of x.vars) {
    if (blankVar(v)) continue
    const k = v.key.trim()
    if (!v.catalog && !ENV_KEY.test(k)) add(v.id, 'key', t('Buchstaben, Ziffern und _, nicht mit einer Ziffer am Anfang.', 'Letters, digits and _, not starting with a digit.'))
    else if (keys.has(k)) add(v.id, 'key', twice)
    else keys.add(k)
    if (v.value.length > 4096) add(v.id, 'value', t('Höchstens 4096 Zeichen.', 'At most 4096 characters.'))
  }
  return out
}

export const rowCls = 'rounded-lg bg-stone-50/80 p-3 ring-1 ring-stone-200/90 dark:bg-white/[0.025] dark:ring-white/[0.07]'

export function AddRow({ label, onClick, disabled }: { label: string; onClick: () => void; disabled?: boolean }) {
  return (
    <button
      type="button"
      disabled={disabled}
      onClick={onClick}
      className="ora-press flex min-h-11 w-full items-center justify-center gap-2 rounded-lg border border-dashed border-ora-purple/40 px-3 py-2.5 text-sm font-medium text-brand-700 hover:bg-ora-purple/10 disabled:opacity-50 sm:w-auto sm:justify-start dark:text-brand-400"
    >
      <Icon name="plus" className="size-4" />
      {label}
    </button>
  )
}

// Karte für eine zusätzliche Zeile: Titel links, Entfernen rechts – so bleibt
// der Knopf auch auf dem Handy oben und nimmt keine eigene Zeile ein.
export function RowCard({ title, removeLabel, onRemove, children }: { title: string; removeLabel: string; onRemove: () => void; children: React.ReactNode }) {
  return (
    <div className={cx(rowCls, 'space-y-2.5')}>
      <div className="-my-1 -mr-1.5 flex items-center justify-between gap-2">
        <span className="truncate text-xs font-semibold text-stone-600 dark:text-stone-300">{title}</span>
        <IconButton icon="trash" label={removeLabel} className="shrink-0 hover:text-red-600 dark:hover:text-red-400" onClick={onRemove} />
      </div>
      {children}
    </div>
  )
}

// Fehler einer frisch hinzugefügten, noch leeren Zeile erst zeigen, wenn das
// Feld verlassen wurde – sonst ist die neue Zeile sofort rot.
function useShown() {
  const [seen, setSeen] = useState<Record<string, boolean>>({})
  return {
    show: (field: string, value: string, err?: string) => (value.trim() !== '' || seen[field] ? err : undefined),
    touch: (field: string) => () => setSeen((s) => (s[field] ? s : { ...s, [field]: true })),
  }
}

export function ExtraPortRow({ row, n, err, title, onChange, onRemove, t }: { row: XPort; n: number; err?: Record<string, string>; title?: string; onChange: (r: XPort) => void; onRemove: () => void; t: T }) {
  const id = useId()
  const name = title ?? t(`Zusätzlicher Port ${n}`, `Additional port ${n}`)
  const remove = title ? t(`${title} entfernen`, `Remove ${title}`) : t(`Zusätzlichen Port ${n} entfernen`, `Remove additional port ${n}`)
  const { show, touch } = useShown()
  return (
    <RowCard title={name} removeLabel={remove} onRemove={onRemove}>
      <div className="grid grid-cols-2 items-start gap-3 sm:grid-cols-[1fr_1fr_8rem]">
        <TextField label={t('Am Rechner', 'On the host')} inputMode="numeric" placeholder="8080" value={row.host} error={show('host', row.host, err?.host)} onBlur={touch('host')} onChange={(e) => onChange({ ...row, host: e.target.value })} />
        <TextField label={t('Im Container', 'In the container')} inputMode="numeric" placeholder="80" value={row.container} error={show('container', row.container, err?.container)} onBlur={touch('container')} onChange={(e) => onChange({ ...row, container: e.target.value })} />
        <div className="col-span-2 sm:col-span-1">
          <Field label={t('Protokoll', 'Protocol')} htmlFor={id}>
            <Select id={id} value={row.protocol} onChange={(e) => onChange({ ...row, protocol: e.target.value === 'udp' ? 'udp' : 'tcp' })}>
              <option value="tcp">TCP</option>
              <option value="udp">UDP</option>
            </Select>
          </Field>
        </div>
      </div>
    </RowCard>
  )
}

export function ExtraFolderRow({ row, n, err, title, empty, onChange, onRemove, t }: { row: XFolder; n: number; err?: Record<string, string>; title?: string; empty?: string; onChange: (r: XFolder) => void; onRemove: () => void; t: T }) {
  const name = title ?? t(`Zusätzlicher Ordner ${n}`, `Additional folder ${n}`)
  const remove = title ? t(`${title} entfernen`, `Remove ${title}`) : t(`Zusätzlichen Ordner ${n} entfernen`, `Remove additional folder ${n}`)
  const { show, touch } = useShown()
  return (
    <RowCard title={name} removeLabel={remove} onRemove={onRemove}>
      <FolderField label={t('Ordner aus „Dateien“', 'Folder from “Files”')} empty={empty ?? t('Noch kein Ordner gewählt', 'No folder chosen yet')} value={row.folder} error={show('path', row.folder || row.path, err?.folder)} onChange={(v) => onChange({ ...row, folder: v })} />
      <div className="grid items-start gap-3 sm:grid-cols-[1fr_auto]">
        <TextField
          label={t('Pfad im Container', 'Path in the container')}
          placeholder="/media"
          autoComplete="off"
          spellCheck={false}
          className="font-mono"
          value={row.path}
          error={show('path', row.path, err?.path)}
          onBlur={touch('path')}
          onChange={(e) => onChange({ ...row, path: e.target.value })}
        />
        <div className="sm:pt-8">
          <Toggle checked={row.readOnly} onChange={(v) => onChange({ ...row, readOnly: v })} label={t('Nur lesen', 'Read only')} />
        </div>
      </div>
    </RowCard>
  )
}

export function VarRow({ row, err, onChange, onRemove, t }: { row: XVar; err?: Record<string, string>; onChange: (r: XVar) => void; onRemove: () => void; t: T }) {
  if (row.catalog) {
    return (
      <TextField
        label={row.key}
        autoComplete="off"
        spellCheck={false}
        disabled={row.locked}
        hint={row.locked ? t('Setzt oraOS selbst – nicht änderbar.', 'Set by oraOS – cannot be changed.') : undefined}
        value={row.value}
        error={err?.value}
        onChange={(e) => onChange({ ...row, value: e.target.value })}
      />
    )
  }
  return (
    <div className="sm:col-span-2">
      <RowCard
        title={t('Eigene Variable', 'Own variable')}
        removeLabel={row.key.trim() ? t(`Variable ${row.key.trim()} entfernen`, `Remove variable ${row.key.trim()}`) : t('Variable entfernen', 'Remove variable')}
        onRemove={onRemove}
      >
        <div className="grid items-start gap-3 sm:grid-cols-[minmax(0,14rem)_1fr]">
          <TextField label={t('Name', 'Name')} placeholder="MEINE_VARIABLE" autoComplete="off" spellCheck={false} className="font-mono" value={row.key} error={err?.key} onChange={(e) => onChange({ ...row, key: e.target.value })} />
          <TextField label={t('Wert', 'Value')} autoComplete="off" spellCheck={false} value={row.value} error={err?.value} onChange={(e) => onChange({ ...row, value: e.target.value })} />
        </div>
      </RowCard>
    </div>
  )
}

// Auswahl, wo die App ihre Daten ablegt: ein Speicher-Pool oder die Systemplatte.
export function StoragePicker({ id, pools, value, onChange }: { id: string; pools: string[]; value: string; onChange: (v: string) => void }) {
  const { t } = usePrefs()
  const options = [...pools, SYSTEM_DISK]
  return (
    <>
      <Field label={t('Daten speichern auf', 'Store data on')} htmlFor={id}>
        <Select id={id} value={value} onChange={(e) => onChange(e.target.value)}>
          {options.map((p) => (
            <option key={p} value={p}>
              {p === SYSTEM_DISK ? t('Systemplatte', 'System disk') : p}
            </option>
          ))}
        </Select>
      </Field>
      {value === SYSTEM_DISK && (
        <p className="text-xs text-stone-500">
          {t('Auf der Systemplatte gibt es keine Schnappschüsse und keine Ausfallsicherheit – für wichtige Daten besser einen Speicher-Pool nutzen.', 'The system disk has no snapshots and no redundancy – better use a storage pool for important data.')}
        </p>
      )}
    </>
  )
}
