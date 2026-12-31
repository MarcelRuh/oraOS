// Ordnerauswahl wie in „Dateien“: erst Favoriten und Speicher, dann Ordner
// für Ordner hinein. Gewählt wird der gerade geöffnete Ordner. Genutzt beim
// Installieren und Bearbeiten von Apps (geteilte Ordner wie Medien).
// Nur beim Übernehmen einer App (purpose="import") stehen auch verbundene externe
// Laufwerke zur Wahl. Der Ordner ist dort die Quelle: Hier wird nichts angelegt.
import { useContext, useEffect, useState, type ReactNode } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { useApi, useInterval } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { bytes } from '../lib/format'
import { WindowActive } from '../lib/windowActive'
import { dataLocation, favView, inside, join, parentOf, rootFor, rootIcon, rootLabel, storageRoots, usbRoots, type Root, type RootsResponse } from '../lib/fileRoots'
import { Button, cx, ErrorText, IconButton, Input, Loading, Modal } from './ui'
import { Icon, type IconName } from './icons'

export const FOLDER_TONE = 'text-ora-purple dark:text-[#a98bff]'
const DRIVES_POLL_MS = 15_000
const norm = (p: string) => (p.length > 1 ? p.replace(/\/+$/, '') : p)

function Row({ icon, tone, label, sub, lock, onClick }: { icon: IconName; tone: string; label: string; sub?: string; lock?: string; onClick: () => void }) {
  return (
    <li>
      <button
        type="button"
        onClick={onClick}
        className="ora-press flex min-h-11 w-full items-center gap-3 rounded-md px-3 py-2 text-left text-sm hover:bg-stone-100 dark:hover:bg-white/[0.05]"
      >
        <Icon name={icon} className={cx('size-5 shrink-0', tone)} />
        <span className="min-w-0 flex-1">
          <span className="block truncate font-medium">{label}</span>
          {sub && <span className="block truncate text-xs text-stone-500 dark:text-stone-400">{sub}</span>}
        </span>
        {lock && (
          <span title={lock} className="shrink-0 text-amber-600 dark:text-amber-300">
            <Icon name="lock" className="size-4" />
          </span>
        )}
        <Icon name="chevron" className="size-4 shrink-0 text-stone-400" />
      </button>
    </li>
  )
}

function Heading({ children }: { children: ReactNode }) {
  return <h3 className="px-3 pt-3 pb-1 text-xs font-semibold tracking-wide text-stone-500 uppercase dark:text-stone-400">{children}</h3>
}

/** onPick nennt neben dem Pfad das externe Laufwerk, wenn der Ordner darauf liegt. */
export function FolderPicker({ value, title, purpose, onPick, onClose }: { purpose?: 'sync' | 'import'; value?: string; title?: string; onPick: (path: string, drive?: Root) => void; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const importing = purpose === 'import'
  const roots = useApi<RootsResponse>('/files/roots')
  // Eigene Abfrage: Sie fasst die Pools nicht an und darf für sich scheitern.
  const external = useApi<RootsResponse>(importing ? '/files/roots?usb=only' : null)
  const [cur, setCur] = useState(value?.startsWith('/') ? value : '')
  const [drive, setDrive] = useState<Root>() // zuletzt geöffnetes Laufwerk, auch wenn es inzwischen fehlt
  const drives = usbRoots(external.data?.roots ?? [])
  const rootList = [...(roots.data?.roots ?? []), ...drives]
  const found = cur ? rootFor(cur, rootList) : undefined
  if (found?.kind === 'usb' && found.path !== drive?.path) setDrive(found)
  const root = found ?? (drive && inside(cur, drive.path) ? drive : undefined)
  // Das Laufwerk ist getrennt. Ohne Abfrage ist nichts wählbar; kommt es zurück, wird frisch geladen.
  const gone = importing && !!cur && !found && !!external.data && (!!root || !!roots.data)
  const listing = useApi<S['FileListing']>(cur && !gone ? '/files?path=' + enc(cur) : null)
  const [mk, setMk] = useState<string | null>(null) // Name des neuen Ordners; null = Eingabe zu
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  const favs = roots.data?.favorites ?? []
  const shown = listing.data && norm(listing.data.path) === norm(cur) ? listing.data : undefined
  const dirs = (shown?.entries ?? []).filter((e) => e.kind === 'dir' && !e.name.startsWith('.'))
  const up = !root || norm(cur) === norm(root.path) ? '' : parentOf(cur)
  const parts = root && norm(cur) !== norm(root.path) ? cur.slice(root.path.length).split('/').filter(Boolean) : []
  const crumbs = [
    { label: t('Orte', 'Places'), to: '' },
    ...(root
      ? [{ label: rootLabel(root, t), to: root.path }, ...parts.map((p, i) => ({ label: p, to: join(root.path, parts.slice(0, i + 1).join('/')) }))]
      : cur
        ? [{ label: cur, to: cur }]
        : []),
  ]

  // Externe Laufwerke kommen und gehen. Was zuletzt scheiterte, wird dabei gleich mit neu geladen.
  const refresh = () => {
    void external.reload()
    if (roots.error) void roots.reload()
    if (listing.error) void listing.reload()
  }
  useInterval(refresh, DRIVES_POLL_MS, useContext(WindowActive) && importing)
  const { reload: findDrives } = external
  useEffect(() => {
    if (!importing) return
    const changed = () => void findDrives()
    document.addEventListener('oraos:drives-changed', changed)
    return () => document.removeEventListener('oraos:drives-changed', changed)
  }, [importing, findDrives])
  // Lässt sich ein Ordner dort nicht öffnen, wurde das Laufwerk vielleicht gerade getrennt.
  const unreadable = found?.kind === 'usb' && !!listing.error
  useEffect(() => {
    if (unreadable) void findDrives()
  }, [unreadable, findDrives])

  const space = (r: Root) => (r.totalBytes > 0 ? t(`${bytes(r.availableBytes, lang)} frei von ${bytes(r.totalBytes, lang)}`, `${bytes(r.availableBytes, lang)} free of ${bytes(r.totalBytes, lang)}`) : r.path)
  const go = (p: string) => {
    setCur(p)
    setMk(null)
    setErr('')
  }
  const create = async () => {
    const name = (mk ?? '').trim()
    if (busy || !name) return
    setBusy(true)
    setErr('')
    try {
      const r = await api.post<S['FilePath']>('/files/folder', { path: cur, name })
      go(r.path)
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      open
      wide
      closeDisabled={busy}
      onClose={onClose}
      title={!title ? t('Ordner wählen', 'Choose folder') : /ordner|folder/i.test(title) ? t(`${title} wählen`, `Choose ${title}`) : t(`Ordner wählen: ${title}`, `Choose folder: ${title}`)}
      footer={
        <>
          <p className="mr-auto flex min-w-0 basis-full items-center gap-2 self-center text-sm text-stone-600 sm:basis-0 sm:grow dark:text-stone-400">
            {cur ? (
              <>
                <Icon name="folder" className={cx('size-4 shrink-0', FOLDER_TONE)} />
                <span className="truncate font-mono text-xs" title={cur}>
                  {cur}
                </span>
              </>
            ) : (
              purpose === 'sync'
                ? t('Öffne den Ordner für den Abgleich.', 'Open the folder to sync.')
                : importing
                  ? t('Öffne den Ordner mit der Compose-Datei.', 'Open the folder with the Compose file.')
                  : t('Öffne den Ordner, den die App nutzen soll.', 'Open the folder the app should use.')
            )}
          </p>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" icon="check" disabled={busy || !shown} onClick={() => onPick(norm(cur), found?.kind === 'usb' ? found : undefined)}>
            {t('Diesen Ordner wählen', 'Choose this folder')}
          </Button>
        </>
      }
    >
      <nav inert={busy} aria-label={t('Pfad', 'Path')} className="flex items-center gap-1">
        <IconButton icon="up" label={t('Eine Ebene höher', 'Up one level')} disabled={!cur} onClick={() => go(up)} />
        <ol className="flex min-w-0 flex-1 flex-wrap items-center gap-0.5 text-sm">
          {crumbs.map((c, i) => (
            <li key={i + c.to} className="flex min-w-0 items-center gap-0.5">
              {i > 0 && <Icon name="chevron" className="size-3.5 shrink-0 text-stone-400" />}
              {i === crumbs.length - 1 ? (
                <span aria-current="location" className="truncate px-1.5 font-semibold">
                  {c.label}
                </span>
              ) : (
                <button type="button" onClick={() => go(c.to)} className="truncate rounded px-1.5 py-1 text-stone-600 hover:bg-stone-100 hover:text-brand-600 dark:text-stone-300 dark:hover:bg-white/[0.05] dark:hover:text-brand-400">
                  {c.label}
                </button>
              )}
            </li>
          ))}
        </ol>
        {shown && !importing && (
          <Button size="sm" icon="plus" onClick={() => setMk(mk === null ? '' : null)}>
            {t('Neuer Ordner', 'New folder')}
          </Button>
        )}
      </nav>
      {mk !== null && (
        <form
          className="flex gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            void create()
          }}
        >
          <Input disabled={busy} autoFocus aria-label={t('Name des neuen Ordners', 'Name of the new folder')} placeholder={t('Name des neuen Ordners', 'Name of the new folder')} maxLength={255} value={mk} onChange={(e) => setMk(e.target.value)} />
          <Button type="submit" variant="primary" busy={busy} disabled={!mk.trim()}>
            {t('Anlegen', 'Create')}
          </Button>
        </form>
      )}
      <div inert={busy} className="h-[min(28rem,55dvh)] overflow-y-auto rounded-md bg-stone-50 p-1 ring-1 ring-stone-200 dark:bg-ink/60 dark:ring-ora-purple/20">
        {!cur && importing && (
          <>
            <div className="flex items-center justify-between gap-2 pr-1">
              <Heading>{t('Externe Laufwerke', 'External drives')}</Heading>
              <Button size="sm" variant="ghost" icon="refresh" onClick={refresh}>
                {t('Aktualisieren', 'Refresh')}
              </Button>
            </div>
            {drives.length > 0 ? (
              <ul>
                {drives.map((r) => (
                  <Row key={r.path} icon={rootIcon.usb.icon} tone={rootIcon.usb.tone} label={rootLabel(r, t)} sub={space(r)} onClick={() => go(r.path)} />
                ))}
              </ul>
            ) : (
              !external.error && (
                <p role="status" className="px-3 py-2 text-sm text-stone-600 dark:text-stone-400">
                  {external.data
                    ? t('Kein externes Laufwerk verbunden. Schließe es an und verbinde es unter „Externe Speicher“.', 'No external drive connected. Plug it in and connect it under “External storage”.')
                    : t('Externe Laufwerke werden gesucht …', 'Looking for external drives …')}
                </p>
              )
            )}
            {external.error && (
              <div className="p-2">
                <ErrorText error={external.error} />
              </div>
            )}
          </>
        )}
        {!cur ? (
          !roots.data ? (
            roots.error ? null : <Loading />
          ) : (
            <>
              {favs.length > 0 && (
                <>
                  <Heading>{t('Favoriten', 'Favorites')}</Heading>
                  <ul>
                    {favs.map((f) => {
                      const v = favView(f, rootList, t)
                      return <Row key={f.path} icon={v.icon} tone={v.tone} label={v.label} sub={f.path} onClick={() => go(f.path)} />
                    })}
                  </ul>
                </>
              )}
              <Heading>{t('Speicher', 'Storage')}</Heading>
              <ul>
                {storageRoots(rootList).map((r) => (
                  <Row
                    key={r.path}
                    icon={rootIcon[r.kind].icon}
                    tone={rootIcon[r.kind].tone}
                    label={rootLabel(r, t)}
                    sub={dataLocation(r, t) ?? space(r)}
                    onClick={() => go(r.path)}
                  />
                ))}
              </ul>
            </>
          )
        ) : gone ? (
          <p role="alert" className="grid h-full place-items-center p-6 text-center text-sm text-stone-600 dark:text-stone-400">
            {root
              ? t(`Das externe Laufwerk „${root.name}“ ist nicht mehr verbunden. Verbinde es wieder oder wähle einen anderen Ort.`, `The external drive “${root.name}” is no longer connected. Reconnect it or choose another place.`)
              : t('Das Laufwerk mit diesem Ordner ist nicht mehr verbunden. Verbinde es wieder oder wähle einen anderen Ort.', 'The drive with this folder is no longer connected. Reconnect it or choose another place.')}
          </p>
        ) : !shown ? (
          listing.error ? null : <Loading />
        ) : dirs.length === 0 ? (
          <p className="grid h-full place-items-center p-6 text-center text-sm text-stone-500 dark:text-stone-400">
            {importing
              ? t('Keine Unterordner. Du kannst diesen Ordner wählen.', 'No subfolders. You can choose this folder.')
              : t('Keine Unterordner. Du kannst diesen Ordner wählen oder einen neuen anlegen.', 'No subfolders. You can choose this folder or create a new one.')}
          </p>
        ) : (
          <ul>
            {dirs.map((e) => (
              <Row
                key={e.name}
                icon="folder"
                tone={FOLDER_TONE}
                label={e.name}
                lock={e.protected ? t('Wird von oraOS verwaltet', 'Managed by oraOS') : undefined}
                onClick={() => go(join(cur, e.name))}
              />
            ))}
          </ul>
        )}
      </div>
      {shown?.truncated && <p className="text-xs text-stone-500">{t('Es werden nicht alle Ordner angezeigt.', 'Not all folders are shown.')}</p>}
      <ErrorText error={err || (cur ? (shown ? '' : listing.error) : roots.error)} />
    </Modal>
  )
}
