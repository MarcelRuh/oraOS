// ISO-Auswahl: wie die Ordnerauswahl, gewählt wird aber eine .iso-Datei.
import { useState, type ReactNode } from 'react'
import { enc, type S } from '../../api/client'
import { useApi } from '../../lib/useApi'
import { usePrefs } from '../../lib/prefs'
import { bytes } from '../../lib/format'
import { dataLocation, favView, join, parentOf, rootFor, rootIcon, rootLabel, storageRoots, type RootsResponse } from '../../lib/fileRoots'
import { Alert, Button, cx, IconButton, Loading, Modal } from '../../components/ui'
import { Icon, type IconName } from '../../components/icons'
import { FOLDER_TONE } from '../../components/FolderPicker'

const norm = (p: string) => (p.length > 1 ? p.replace(/\/+$/, '') : p)

function Row({ icon, tone, label, sub, chevron, onClick }: { icon: IconName; tone: string; label: string; sub?: string; chevron?: boolean; onClick: () => void }) {
  return (
    <li>
      <button
        type="button"
        onClick={onClick}
        className="ora-press flex min-h-11 w-full items-center gap-3 rounded-md px-3 py-2 text-left text-sm hover:bg-stone-100 dark:hover:bg-white/[0.05]"
      >
        <Icon name={icon} className={cx('size-5 shrink-0', tone)} />
        <span className="min-w-0 flex-1">
          <span className={cx('block font-medium', chevron ? 'truncate' : 'break-all')}>{label}</span>
          {sub && <span className="block truncate text-xs text-stone-500 dark:text-stone-400">{sub}</span>}
        </span>
        {chevron && <Icon name="chevron" className="size-4 shrink-0 text-stone-400" />}
      </button>
    </li>
  )
}

function Heading({ children }: { children: ReactNode }) {
  return <h3 className="px-3 pt-3 pb-1 text-xs font-semibold tracking-wide text-stone-500 uppercase dark:text-stone-400">{children}</h3>
}

export function IsoPicker({ start, onPick, onClose }: { start: string; onPick: (path: string, size: number) => void; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const roots = useApi<RootsResponse>('/files/roots')
  const [cur, setCur] = useState(start)
  const listing = useApi<S['FileListing']>(cur ? '/files?path=' + enc(cur) : null)

  const rootList = roots.data?.roots ?? []
  const favs = roots.data?.favorites ?? []
  const root = cur ? rootFor(cur, rootList) : undefined
  const shown = listing.data && norm(listing.data.path) === norm(cur) ? listing.data : undefined
  const visible = (shown?.entries ?? []).filter((e) => !e.name.startsWith('.'))
  const dirs = visible.filter((e) => e.kind === 'dir')
  const isos = visible.filter((e) => e.kind === 'file' && /\.iso$/i.test(e.name))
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
  const error = cur ? listing.error : roots.error
  const retry = () => void (cur ? listing.reload() : roots.reload())

  return (
    <Modal
      open
      onClose={onClose}
      title={t('ISO-Datei wählen', 'Choose ISO file')}
      footer={
        <Button onClick={onClose} className="grow sm:grow-0">
          {t('Abbrechen', 'Cancel')}
        </Button>
      }
    >
      <div className="space-y-3">
        <div className="flex items-center gap-1">
          <IconButton icon="up" label={t('Übergeordneter Ordner', 'Parent folder')} disabled={!cur} onClick={() => setCur(up)} data-autofocus />
          <nav aria-label={t('Ordnerpfad', 'Folder path')} className="flex min-w-0 flex-1 flex-wrap items-center text-sm">
            {crumbs.map((c, i) => (
              <span key={i} className="flex min-w-0 items-center">
                {i > 0 && <Icon name="chevron" className="size-3.5 shrink-0 text-stone-400" />}
                <button
                  type="button"
                  aria-current={i === crumbs.length - 1 ? 'location' : undefined}
                  onClick={() => setCur(c.to)}
                  className="min-h-9 truncate rounded px-1.5 py-1 text-stone-600 hover:bg-stone-100 hover:text-brand-600 pointer-coarse:min-h-11 dark:text-stone-300 dark:hover:bg-white/[0.05] dark:hover:text-white"
                >
                  {c.label}
                </button>
              </span>
            ))}
          </nav>
        </div>
        <div className="h-[min(28rem,50dvh)] overflow-y-auto rounded-md bg-stone-50 p-1 ring-1 ring-stone-200 dark:bg-ink/60 dark:ring-ora-purple/20">
          {error ? (
            <Alert tone="crit" title={t('Der Ordner lässt sich nicht öffnen', 'The folder cannot be opened')} className="m-2">
              <p>{error}</p>
              <Button size="sm" icon="refresh" className="mt-3" onClick={retry}>
                {t('Erneut versuchen', 'Try again')}
              </Button>
            </Alert>
          ) : cur ? (
            shown ? (
              dirs.length + isos.length ? (
                <ul>
                  {dirs.map((e) => (
                    <Row key={e.name} icon="folder" tone={FOLDER_TONE} label={e.name} chevron onClick={() => setCur(join(cur, e.name))} />
                  ))}
                  {isos.map((e) => (
                    <Row key={e.name} icon="disk" tone="text-brand-600 dark:text-brand-400" label={e.name} sub={bytes(e.size, lang)} onClick={() => onPick(join(cur, e.name), e.size)} />
                  ))}
                </ul>
              ) : (
                <p className="px-3 py-8 text-center text-sm text-stone-600 dark:text-stone-400">
                  {t('Hier liegen weder Ordner noch ISO-Dateien.', 'There are no folders or ISO files here.')}
                </p>
              )
            ) : (
              <div className="px-3">
                <Loading />
              </div>
            )
          ) : roots.loading ? (
            <div className="px-3">
              <Loading />
            </div>
          ) : (
            <>
              {favs.length > 0 && (
                <>
                  <Heading>{t('Favoriten', 'Favourites')}</Heading>
                  <ul>
                    {favs.map((f) => {
                      const v = favView(f, rootList, t)
                      return <Row key={f.path} icon={v.icon} tone={v.tone} label={v.label} chevron onClick={() => setCur(f.path)} />
                    })}
                  </ul>
                </>
              )}
              <Heading>{t('Speicher', 'Storage')}</Heading>
              <ul>
                {storageRoots(rootList).map((r) => (
                  <Row key={r.path} icon={rootIcon[r.kind].icon} tone={rootIcon[r.kind].tone} label={rootLabel(r, t)} sub={dataLocation(r, t) ?? r.path} chevron onClick={() => setCur(r.path)} />
                ))}
              </ul>
            </>
          )}
        </div>
        <p className="text-xs text-stone-600 dark:text-stone-400">
          {t('Angezeigt werden Ordner und Dateien mit der Endung .iso.', 'Folders and files ending in .iso are shown.')}
        </p>
      </div>
    </Modal>
  )
}
