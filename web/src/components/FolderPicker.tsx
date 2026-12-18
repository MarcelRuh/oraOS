// Ordnerauswahl wie in „Dateien“: erst Favoriten und Speicher, dann Ordner
// für Ordner hinein. Gewählt wird der gerade geöffnete Ordner. Genutzt beim
// Installieren und Bearbeiten von Apps (geteilte Ordner wie Medien).
import { useId, useState, type ReactNode } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { bytes } from '../lib/format'
import { favView, join, parentOf, rootFor, rootIcon, rootLabel, type RootsResponse } from '../lib/fileRoots'
import { Button, cx, ErrorText, Field, IconButton, Input, Loading, Modal } from './ui'
import { Icon, type IconName } from './icons'

const FOLDER_TONE = 'text-ora-purple dark:text-[#a98bff]'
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

export function FolderPicker({ value, title, onPick, onClose }: { value?: string; title?: string; onPick: (path: string) => void; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const roots = useApi<RootsResponse>('/files/roots')
  const [cur, setCur] = useState(value?.startsWith('/') ? value : '')
  const listing = useApi<S['FileListing']>(cur ? '/files?path=' + enc(cur) : null)
  const [mk, setMk] = useState<string | null>(null) // Name des neuen Ordners; null = Eingabe zu
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  const rootList = roots.data?.roots ?? []
  const favs = roots.data?.favorites ?? []
  const root = cur ? rootFor(cur, rootList) : undefined
  // useApi behält beim Wechsel die alten Daten, bis die neuen da sind.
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

  const go = (p: string) => {
    setCur(p)
    setMk(null)
    setErr('')
  }
  const create = async () => {
    const name = (mk ?? '').trim()
    if (!name) return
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
      onClose={onClose}
      title={title ? t(`Ordner wählen: ${title}`, `Choose folder: ${title}`) : t('Ordner wählen', 'Choose folder')}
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
              t('Öffne den Ordner, den die App nutzen soll.', 'Open the folder the app should use.')
            )}
          </p>
          <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" icon="check" disabled={!shown} onClick={() => onPick(norm(cur))}>
            {t('Diesen Ordner wählen', 'Choose this folder')}
          </Button>
        </>
      }
    >
      <nav aria-label={t('Pfad', 'Path')} className="flex items-center gap-1">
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
        {shown && (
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
          <Input autoFocus aria-label={t('Name des neuen Ordners', 'Name of the new folder')} placeholder={t('Name des neuen Ordners', 'Name of the new folder')} maxLength={255} value={mk} onChange={(e) => setMk(e.target.value)} />
          <Button type="submit" variant="primary" busy={busy} disabled={!mk.trim()}>
            {t('Anlegen', 'Create')}
          </Button>
        </form>
      )}
      <div className="h-[min(28rem,55dvh)] overflow-y-auto rounded-md bg-stone-50 p-1 ring-1 ring-stone-200 dark:bg-ink/60 dark:ring-ora-purple/20">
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
                {rootList.map((r) => (
                  <Row
                    key={r.path}
                    icon={rootIcon[r.kind].icon}
                    tone={rootIcon[r.kind].tone}
                    label={rootLabel(r, t)}
                    sub={r.totalBytes > 0 ? t(`${bytes(r.availableBytes, lang)} frei von ${bytes(r.totalBytes, lang)}`, `${bytes(r.availableBytes, lang)} free of ${bytes(r.totalBytes, lang)}`) : r.path}
                    onClick={() => go(r.path)}
                  />
                ))}
              </ul>
            </>
          )
        ) : !shown ? (
          listing.error ? null : <Loading />
        ) : dirs.length === 0 ? (
          <p className="grid h-full place-items-center p-6 text-center text-sm text-stone-500 dark:text-stone-400">
            {t('Keine Unterordner. Du kannst diesen Ordner wählen oder einen neuen anlegen.', 'No subfolders. You can choose this folder or create a new one.')}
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

// FolderField: Feld mit dem gewählten Ordner und einem Knopf, der die
// Ordnerauswahl öffnet. Leer = Standard (empty beschreibt ihn).
export function FolderField({ label, hint, empty, value, onChange, error }: { label: string; hint?: ReactNode; empty: string; value: string; onChange: (v: string) => void; error?: string }) {
  const { t } = usePrefs()
  const id = useId()
  const [open, setOpen] = useState(false)
  const action = value ? t('Ändern', 'Change') : t('Auswählen', 'Choose')
  return (
    <Field label={label} hint={hint} error={error} htmlFor={id}>
      <div className="flex min-h-11 items-center gap-2 rounded-md bg-white py-1 pr-1 pl-3 ring-1 ring-stone-300 dark:bg-ink/70 dark:ring-ora-purple/45">
        <Icon name="folder" className={cx('size-5 shrink-0', value ? FOLDER_TONE : 'text-stone-400')} />
        <span id={`${id}-v`} className={cx('min-w-0 flex-1 truncate text-sm', value ? 'font-mono' : 'text-stone-500 dark:text-stone-400')} title={value || empty}>
          {value || empty}
        </span>
        {value && <IconButton icon="x" label={t('Auswahl entfernen', 'Clear selection')} className="size-9" onClick={() => onChange('')} />}
        <Button id={id} size="sm" aria-label={`${action}: ${label}`} aria-describedby={`${id}-v`} onClick={() => setOpen(true)}>
          {action}
        </Button>
      </div>
      {open && (
        <FolderPicker
          value={value}
          title={label}
          onClose={() => setOpen(false)}
          onPick={(p) => {
            onChange(p)
            setOpen(false)
          }}
        />
      )}
    </Field>
  )
}
