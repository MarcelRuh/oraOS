// Gemeinsame Formular-Bausteine für Apps: Abschnitte, zusätzliche Ports,
// Ordnerzeilen (Rechner → Container) und Variablen – fürs Installieren,
// Bearbeiten und für eigene Apps.
import { useEffect, useId, useRef, useState } from 'react'
import type { S } from '../../api/client'
import { Alert, Button, cx, Field, IconButton, Input, Select, TextField } from '../../components/ui'
import { Icon } from '../../components/icons'
import { FOLDER_TONE, FolderPicker } from '../../components/FolderPicker'

export type T = (de: string, en: string) => string

// Speicherort „Systemplatte“ (statt eines ZFS-Pools), siehe apps.SystemDisk im
// Backend – nur noch für die Anzeige älterer Installationen.
export const SYSTEM_DISK = '@system'

// Ports wie im Backend (validPort): 1 bis 65535. Ob einer belegt ist, prüft der Server.
export const portOk = (v: string) => /^\d+$/.test(v) && Number(v) >= 1 && Number(v) <= 65535
export const portError = (v: string, t: T) => (portOk(v) ? undefined : t('Zahl von 1 bis 65535', 'Number from 1 to 65535'))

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
// ip und inherit gibt es nur in Compose-Dateien: die Adresse vor dem Port und
// eine Variable ohne Wert, den Compose dann selbst einsetzt.
export type XPort = { id: string; container: string; host: string; protocol: 'tcp' | 'udp'; ip?: string }
export type XFolder = { id: string; folder: string; path: string; readOnly: boolean }
export type XVar = { id: string; key: string; value: string; catalog: boolean; locked: boolean; inherit?: boolean }
export type Extras = { ports: XPort[]; folders: XFolder[]; vars: XVar[] }
export type RowErrors = Record<string, Record<string, string>>

let rowSeq = 0
export const newRowId = () => `n${++rowSeq}`
export const ENV_KEY = /^[A-Za-z_][A-Za-z0-9_]{0,63}$/
export const SYSTEM_PATH = /^\/(proc|sys|dev)(\/|$)|^\/(etc|bin|sbin|lib|usr|boot)$/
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

// Pfad im Container prüfen wie der Server – Doppelte prüft der Aufrufer.
export function pathError(v: string, t: T): string | undefined {
  const p = cleanPath(v)
  if (!p.startsWith('/') || /[\s:'"$\\]/.test(p) || p.length > 200) return t('Beginnt mit /, ohne Leerzeichen und ohne : $ \' " \\', 'Starts with /, without spaces or : $ \' " \\')
  if (p === '/' || SYSTEM_PATH.test(p)) return t('Dieser Pfad ist für das System reserviert.', 'This path is reserved for the system.')
  return undefined
}

// Pfade im Container für die Ordner der App selbst. edits = was im Feld steht;
// ein geleertes Feld lässt den bisherigen Pfad gelten (er steht dann als
// Platzhalter da). Ordner ohne bekannten Pfad sind nicht änderbar.
export type FolderTarget = { key: string; path?: string }
export const targetChanges = (folders: FolderTarget[], edits: Record<string, string>): Record<string, string> =>
  Object.fromEntries(
    folders.flatMap((f) => {
      const p = cleanPath(edits[f.key] ?? '')
      return !f.path || p === '' || p === cleanPath(f.path) ? [] : [[f.key, p]]
    }),
  )
export const targetPaths = (folders: FolderTarget[], edits: Record<string, string>): string[] => {
  const changed = targetChanges(folders, edits)
  return folders.flatMap((f) => (f.path ? [changed[f.key] ?? cleanPath(f.path)] : []))
}

// Auch bei wieder eingebundenen Ordnern das Ziel prüfen.
// Der bisherige Pfad kann inzwischen vergeben sein.
export function targetErrors(folders: FolderTarget[], edits: Record<string, string>, extra: XFolder[], t: T, restored: string[] = []): Record<string, string> {
  const all = [...targetPaths(folders, edits), ...extra.map((f) => cleanPath(f.path))]
  const changed = targetChanges(folders, edits)
  return Object.fromEntries(
    folders.flatMap((f) => {
      const p = changed[f.key] ?? (f.path && restored.includes(f.key) ? cleanPath(f.path) : '')
      if (!p) return []
      const e = (changed[f.key] ? pathError(p, t) : undefined) ?? (all.filter((o) => o === p).length > 1 ? t('Doppelt eingetragen.', 'Listed twice.') : undefined)
      return e ? [[f.key, e]] : []
    }),
  )
}

// Warum der Pfad im Container meist bleiben sollte – steht bei allen Ordnern.
export function PathHint({ t }: { t: T }) {
  return (
    <p className="text-xs text-stone-500 dark:text-stone-400">
      {t(
        'Tipp: Viele Images erwarten feste Pfade wie /config. Ändere den Pfad im Container nur, wenn die App ihn auch wirklich nutzt – sonst landen ihre Daten nicht in deinem Ordner.',
        'Tip: Many images expect fixed paths such as /config. Only change the path in the container if the app really uses it – otherwise its data does not end up in your folder.',
      )}
    </p>
  )
}

// Prüft die Zeilen wie der Server (der prüft danach noch belegte Pfade und
// Ports auf dem Rechner). taken = Host-Ports der festen Anschlüsse.
// folderOptional (eigene App): ein leerer Ordner wird ein eigener Ordner bei
// den App-Daten; eingetragene Ordner dürfen auch ./… und ${VAR} sein.
// keep = Ordner vom Server, die unverändert bleiben dürfen (ältere Angaben).
// paths = Pfade im Container, die die Ordner der App schon belegen.
export function extrasErrors(x: Extras, taken: string[], t: T, opts?: { folderOptional?: boolean; keep?: string[]; paths?: string[] }): RowErrors {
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
    const hostErr = portError(h, t)
    const contErr = portError(cn, t)
    if (hostErr) add(p.id, 'host', hostErr)
    else if (hosts.has(`${Number(h)}/${p.protocol}`)) add(p.id, 'host', t('Dieser Port ist schon vergeben.', 'This port is already in use.'))
    else hosts.add(`${Number(h)}/${p.protocol}`)
    if (contErr) add(p.id, 'container', contErr)
    else if (conts.has(`${Number(cn)}/${p.protocol}`)) add(p.id, 'container', twice)
    else conts.add(`${Number(cn)}/${p.protocol}`)
  }
  const paths = new Set(opts?.paths)
  for (const f of x.folders) {
    if (opts?.folderOptional) {
      if (f.folder.includes(':') || f.folder.length > 300) add(f.id, 'folder', t('Ohne : und höchstens 300 Zeichen.', 'Without : and at most 300 characters.'))
    } else {
      const e = hostError(f.folder, t, { required: true, keep: opts?.keep })
      if (e) add(f.id, 'folder', e)
    }
    const p = cleanPath(f.path)
    const e = pathError(p, t)
    if (e) add(f.id, 'path', e)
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

// Steuerzeichen (auch Zeilenumbrüche) haben in einem Pfad nichts verloren.
export const hasControl = (v: string) => [...v].some((c) => {
  const n = c.charCodeAt(0)
  return n < 32 || (n >= 127 && n <= 159)
})

// Pfad auf dem Rechner prüfen wie der Server. Der prüft danach noch, ob der
// Ordner in einem erlaubten Bereich liegt und keiner anderen App gehört.
// Leer = eigener Ordner bei den App-Daten (außer required).
export function hostError(v: string, t: T, opts?: { required?: boolean; keep?: string[] }): string | undefined {
  const p = v.trim()
  if (!p) return opts?.required ? t('Bitte einen Ordner angeben.', 'Please enter a folder.') : undefined
  if (opts?.keep?.includes(v)) return undefined
  if (!p.startsWith('/')) return t('Bitte einen vollständigen Pfad angeben, z. B. /DATA/Media.', 'Please enter a full path, e.g. /DATA/Media.')
  if (/[':]/.test(p) || hasControl(p)) return t("Ohne ' und : und ohne Steuerzeichen.", "Without ' and : and without control characters.")
  if (p.length > 300) return t('Höchstens 300 Zeichen.', 'At most 300 characters.')
  return undefined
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
        <IconButton icon="trash" label={removeLabel} className="shrink-0 hover:text-red-700 dark:hover:text-red-400" onClick={onRemove} />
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

export function VarRow({ row, err, onChange, onRemove, t }: { row: XVar; err?: Record<string, string>; onChange: (r: XVar) => void; onRemove: () => void; t: T }) {
  const sensitive = /(?:password|passwd|passphrase|secret|token|private_?key|api_?key|access_?key|(?:^|_)pass$)/i.test(row.key)
  if (row.catalog) {
    return (
      <TextField
        type={sensitive ? 'password' : 'text'}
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
          <TextField label={t('Wert', 'Value')} type={sensitive ? 'password' : 'text'} autoComplete={sensitive ? 'new-password' : 'off'} spellCheck={false} placeholder={row.inherit ? t('Wert aus .env oder Vorgabe', 'Value from .env or preset') : undefined} value={row.value} error={err?.value} onChange={(e) => onChange({ ...row, value: e.target.value })} />
        </div>
      </RowCard>
    </div>
  )
}

// Ordnerzeilen: links der Ordner auf dem Rechner (eintippen oder mit dem
// Ordner-Knopf wählen), rechts der Pfad im Container. Ab sm stehen die Zeilen
// als Tabelle untereinander, auf dem Handy als Karte mit sichtbaren Beschriftungen.
const MOUNT_GRID = 'sm:grid sm:grid-cols-[minmax(0,1fr)_1.25rem_minmax(0,1.15fr)] sm:items-start sm:gap-x-2'
const smallLabel = 'block text-xs font-medium text-stone-500 sm:sr-only dark:text-stone-400'
const errCls = 'text-xs font-medium text-red-700 dark:text-red-400'
const fixedCls =
  'block min-h-11 w-full min-w-0 truncate rounded-md border-0 bg-stone-100/80 px-3 py-2 font-mono text-base text-stone-600 ring-1 ring-stone-200 focus:ring-2 focus:ring-brand-500 focus:outline-none sm:text-sm dark:bg-white/[0.04] dark:text-stone-300 dark:ring-white/10'
const sqBtn = 'ora-press inline-flex size-10 shrink-0 items-center justify-center rounded-md'

export function MountHead({ t }: { t: T }) {
  return (
    <div aria-hidden="true" className={cx('hidden px-0.5 text-xs font-medium text-stone-500 dark:text-stone-400', MOUNT_GRID)}>
      <span>{t('Ordner auf dem Rechner', 'Folder on the host')}</span>
      <span />
      <span>{t('Pfad im Container', 'Path in the container')}</span>
    </div>
  )
}

type MountRowProps = {
  label?: string
  host: string
  placeholder: string
  onHost: (v: string) => void
  hostErr?: string
  container: string
  onContainer?: (v: string) => void // ohne = fester Pfad der App
  containerPlaceholder?: string
  containerErr?: string
  readOnly?: boolean
  onReadOnly?: (v: boolean) => void
  onRemove?: () => void
  removeLabel?: string
  t: T
}

export function MountRow({ label, host, placeholder, onHost, hostErr, container, onContainer, containerPlaceholder, containerErr, readOnly, onReadOnly, onRemove, removeLabel, t }: MountRowProps) {
  const id = useId()
  const [pick, setPick] = useState(false)
  const { show, touch } = useShown()
  const hErr = show('host', host || (onContainer ? container : ''), hostErr)
  const cErr = onContainer ? show('container', container, containerErr) : undefined
  const pre = label ? <span className="sr-only">{label}: </span> : null
  // Der Auswahldialog startet im eingetragenen Ordner – App-Daten-Ordner gibt
  // es vor der Installation oft noch nicht, dann bei den Orten.
  const start = host.startsWith('/') && !host.startsWith('/DATA/AppData/') ? cleanPath(host) : undefined
  return (
    <div className="space-y-2.5 rounded-lg bg-stone-50/80 p-3 ring-1 ring-stone-200/90 sm:space-y-1 sm:rounded-none sm:bg-transparent sm:p-0 sm:ring-0 dark:bg-white/[0.025] dark:ring-white/[0.07] sm:dark:bg-transparent">
      {label && <p className="truncate text-xs font-semibold text-stone-600 sm:px-0.5 sm:font-medium dark:text-stone-300">{label}</p>}
      <div className={cx('space-y-2.5 sm:space-y-0', MOUNT_GRID)}>
        <div className="min-w-0 space-y-1">
          <label htmlFor={`${id}-h`} className={smallLabel}>
            {pre}
            {t('Ordner auf dem Rechner', 'Folder on the host')}
          </label>
          <div
            className={cx(
              'flex min-h-11 items-center gap-1 rounded-md bg-white py-1 pr-1 pl-3 ring-1 transition-shadow focus-within:ring-2 dark:bg-ink/70',
              hErr ? 'ring-red-500 focus-within:ring-red-500 dark:ring-red-400' : 'ring-stone-300 focus-within:shadow-[0_0_0_4px_rgb(255_0_110/0.15)] focus-within:ring-brand-500 dark:ring-ora-purple/45',
            )}
          >
            <input
              id={`${id}-h`}
              value={host}
              placeholder={placeholder}
              title={host || placeholder}
              autoComplete="off"
              spellCheck={false}
              aria-invalid={hErr ? true : undefined}
              aria-describedby={hErr ? `${id}-he` : undefined}
              onChange={(e) => onHost(e.target.value)}
              onBlur={touch('host')}
              className="min-w-0 flex-1 bg-transparent py-1 font-mono text-base outline-none placeholder:text-stone-400 sm:text-sm dark:placeholder:text-stone-500"
            />
            <button
              type="button"
              aria-label={!label ? t('Ordner wählen', 'Choose folder') : /ordner|folder/i.test(label) ? t(`${label} wählen`, `Choose ${label}`) : t(`Ordner wählen: ${label}`, `Choose folder: ${label}`)}
              title={t('Ordner wählen', 'Choose folder')}
              onClick={() => setPick(true)}
              className={cx('ora-press inline-flex size-9 shrink-0 items-center justify-center rounded-md hover:bg-ora-purple/10 dark:hover:bg-ora-purple/15', FOLDER_TONE)}
            >
              <Icon name="folder" />
            </button>
          </div>
          {hErr && (
            <p id={`${id}-he`} className={errCls}>
              {hErr}
            </p>
          )}
        </div>
        <Icon name="arrow" aria-hidden="true" className="mt-3.5 hidden size-4 text-stone-400 sm:block dark:text-stone-500" />
        <div className="min-w-0 space-y-1">
          <label htmlFor={`${id}-c`} className={smallLabel}>
            {pre}
            {t('Pfad im Container', 'Path in the container')}
          </label>
          <div className="flex items-center gap-1">
            {onContainer ? (
              <Input
                id={`${id}-c`}
                value={container}
                placeholder={containerPlaceholder ?? '/media'}
                autoComplete="off"
                spellCheck={false}
                aria-invalid={cErr ? true : undefined}
                aria-describedby={cErr ? `${id}-ce` : undefined}
                onChange={(e) => onContainer(e.target.value)}
                onBlur={touch('container')}
                className="min-w-0 font-mono"
              />
            ) : (
              <input id={`${id}-c`} value={container} readOnly title={t('Fester Pfad der App', 'Fixed path of the app')} className={fixedCls} />
            )}
            {onReadOnly && (
              <button
                type="button"
                aria-pressed={!!readOnly}
                aria-label={t('Nur lesen', 'Read only')}
                title={readOnly ? t('Nur lesen (an)', 'Read only (on)') : t('Nur lesen (aus)', 'Read only (off)')}
                onClick={() => onReadOnly(!readOnly)}
                className={cx(
                  sqBtn,
                  readOnly
                    ? 'bg-ora-purple/12 text-ora-purple ring-1 ring-ora-purple/35 dark:text-[#a98bff]'
                    : 'text-stone-400 hover:bg-stone-200/70 hover:text-stone-700 dark:text-stone-500 dark:hover:bg-ora-purple/12 dark:hover:text-stone-200',
                )}
              >
                <Icon name="lock" />
              </button>
            )}
            {/* Der Entfernen-Knopf steht in allen Zeilen an derselben Stelle. */}
            {onRemove && !onReadOnly && <span aria-hidden="true" className="hidden w-10 shrink-0 sm:block" />}
            {onRemove && (
              <button type="button" data-folder-switch="" aria-label={removeLabel} title={removeLabel} onClick={onRemove} className={cx(sqBtn, 'text-stone-500 hover:bg-red-500/10 hover:text-red-700 dark:text-stone-400 dark:hover:text-red-400')}>
                <Icon name="trash" />
              </button>
            )}
            {!onReadOnly && !onRemove && <span aria-hidden="true" className="hidden w-[5.25rem] shrink-0 sm:block" />}
          </div>
          {cErr && (
            <p id={`${id}-ce`} className={errCls}>
              {cErr}
            </p>
          )}
        </div>
      </div>
      {pick && (
        <FolderPicker
          value={start}
          title={label}
          onClose={() => setPick(false)}
          onPick={(p) => {
            onHost(p)
            setPick(false)
          }}
        />
      )}
    </div>
  )
}

// Voreingestellter Ordner einer Store-App. Entfernt (off) bleibt er als schmale
// Zeile stehen, damit man ihn wieder einbinden kann. Nur Ordner mit bekanntem
// Pfad im Container (onContainer) lassen sich entfernen.
export function StoreMount({ off, onOff, label, path, t, ...row }: Omit<MountRowProps, 'onRemove' | 'removeLabel' | 'readOnly' | 'onReadOnly'> & { label: string; path?: string; off: boolean; onOff: (off: boolean) => void }) {
  const box = useRef<HTMLDivElement>(null)
  // Der gedrückte Knopf verschwindet mit dem Wechsel – der Fokus geht auf sein Gegenstück.
  const pressed = useRef(false)
  useEffect(() => {
    if (!pressed.current) return
    pressed.current = false
    box.current?.querySelector<HTMLElement>('[data-folder-switch]')?.focus()
  }, [off])
  const change = (v: boolean) => {
    pressed.current = true
    onOff(v)
  }
  return (
    <div ref={box}>
      {off ? (
        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 rounded-lg border border-dashed border-stone-300 px-3 py-2 dark:border-white/15">
          <div className="min-w-0">
            <p className="truncate text-xs font-semibold text-stone-600 dark:text-stone-300">{label}</p>
            <p className="text-xs wrap-anywhere text-stone-500 dark:text-stone-400">
              {t('Nicht eingebunden', 'Not mounted')}
              {path && <> · <span className="font-mono">{path}</span></>}
            </p>
          </div>
          <Button size="sm" icon="undo" data-folder-switch="" aria-label={t(`Wieder einbinden: ${label}`, `Mount again: ${label}`)} onClick={() => change(false)}>
            {t('Wieder einbinden', 'Mount again')}
          </Button>
        </div>
      ) : (
        <MountRow
          {...row}
          label={label}
          t={t}
          onRemove={row.onContainer ? () => change(true) : undefined}
          removeLabel={/ordner|folder/i.test(label) ? t(`${label} entfernen`, `Remove ${label}`) : t(`Ordner entfernen: ${label}`, `Remove folder: ${label}`)}
        />
      )}
    </div>
  )
}

// Was das Entfernen bedeutet. saved = ein Ordner fehlt schon in der
// gespeicherten App; sein früherer Ordner auf dem Rechner ist nicht mehr bekannt.
export function RemovedNote({ saved, t }: { saved?: boolean; t: T }) {
  return (
    <Alert tone="warn" title={t('Einbindung entfernt', 'Mount removed')}>
      {t(
        'Die Dateien auf dem Rechner bleiben erhalten. Ohne die Einbindung können neue Daten bei einem App-Update verloren gehen. Entfernst du /config, startet die App möglicherweise mit leeren Einstellungen.',
        'Files on the host are kept. Without the mount, new data can be lost when the app is updated. Removing /config may cause the app to start with default settings.',
      )}
      {saved && ` ${t('Beim Wiedereinbinden ist zuerst der Standardordner eingestellt.', 'When mounted again, it starts with the default folder.')}`}
    </Alert>
  )
}

// Zusätzlicher Ordner als Ordnerzeile mit „Nur lesen“ und Entfernen.
export function ExtraMount({ row, n, err, title, placeholder, onChange, onRemove, t }: { row: XFolder; n: number; err?: Record<string, string>; title?: string; placeholder: string; onChange: (r: XFolder) => void; onRemove: () => void; t: T }) {
  const name = title ?? t(`Zusätzlicher Ordner ${n}`, `Additional folder ${n}`)
  return (
    <MountRow
      t={t}
      label={name}
      host={row.folder}
      placeholder={placeholder}
      onHost={(v) => onChange({ ...row, folder: v })}
      hostErr={err?.folder}
      container={row.path}
      onContainer={(v) => onChange({ ...row, path: v })}
      containerErr={err?.path}
      readOnly={row.readOnly}
      onReadOnly={(v) => onChange({ ...row, readOnly: v })}
      onRemove={onRemove}
      removeLabel={t(`${name} entfernen`, `Remove ${name}`)}
    />
  )
}
