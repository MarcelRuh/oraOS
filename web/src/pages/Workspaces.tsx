// Schreibtischprofile: Umschalter über den Karten und Verwaltung im Dialog.
import { useState, type FormEvent } from 'react'
import { api, enc } from '../api/client'
import { Icon } from '../components/icons'
import { Alert, Button, IconButton, Modal, TextField, cx } from '../components/ui'
import { usePrefs } from '../lib/prefs'
import { DEFAULT_WORKSPACE, MAX_WORKSPACES, NAME_LENGTH, nameProblem, workspaceError, workspaceList, workspaceName, type Workspace, type Workspaces } from '../lib/workspaces'

const path = '/home/workspaces'

export type WorkspaceChange = 'renamed' | 'copied' | 'switched'

/** Beim Anpassen steht nur der Weg zur Verwaltung da: Umschalten verwürfe die offenen Änderungen. */
export function WorkspaceBar({ data, editing, onChange }: { data: Workspaces; editing: boolean; onChange: (next: Workspaces, change: WorkspaceChange) => Promise<void> }) {
  const { t } = usePrefs()
  const { active, items } = workspaceList(data)
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  if (!editing && items.length < 2) return null

  async function run(key: string, change: WorkspaceChange, request: () => Promise<Workspaces>): Promise<boolean> {
    if (busy) return false
    setBusy(key)
    setError('')
    try {
      await onChange(await request(), change)
      return true
    } catch (e) {
      setError(workspaceError(e, t))
      return false
    } finally {
      setBusy('')
    }
  }
  const current = items.find((w) => w.id === active)

  return (
    <div className="space-y-2">
      <div className="flex items-center gap-2">
        {editing ? (
          <p className="min-w-0 flex-1 truncate text-sm text-stone-600 dark:text-stone-300">
            {t('Profil', 'Profile')}: <span className="font-medium text-stone-900 dark:text-stone-100">{current && workspaceName(current, t)}</span>
          </p>
        ) : (
          <div role="group" aria-label={t('Schreibtischprofil', 'Desktop profile')} className="scroll-thin -m-1 flex min-w-0 flex-1 gap-1 overflow-x-auto p-1">
            {items.map((w) => (
              <button
                key={w.id}
                type="button"
                aria-pressed={w.id === active}
                disabled={busy !== ''}
                onClick={() => { if (w.id !== active) void run(w.id, 'switched', () => api.post<Workspaces>(`${path}/${enc(w.id)}/activate`)) }}
                className={cx(
                  'ora-press min-h-9 max-w-48 shrink-0 cursor-pointer truncate rounded-lg px-3 text-sm font-medium transition-colors disabled:cursor-default pointer-coarse:min-h-11',
                  w.id === active
                    ? 'bg-ora-purple/12 text-stone-900 ring-1 ring-ora-purple/50 dark:bg-ora-purple/25 dark:text-white dark:ring-[#a98bff]/60'
                    : 'text-stone-600 hover:bg-stone-200/70 dark:text-stone-300 dark:hover:bg-white/10',
                  busy === w.id && 'opacity-60',
                )}
              >
                {workspaceName(w, t)}
              </button>
            ))}
          </div>
        )}
        <Button size="sm" variant="ghost" icon="monitor" onClick={() => { setError(''); setOpen(true) }}>
          {t('Profile', 'Profiles')}
        </Button>
      </div>
      {error && !open && <Alert tone="crit">{error}</Alert>}
      <Modal
        open={open}
        onClose={() => setOpen(false)}
        closeDisabled={busy !== ''}
        title={t('Schreibtischprofile', 'Desktop profiles')}
        footer={<Button disabled={busy !== ''} onClick={() => setOpen(false)}>{t('Fertig', 'Done')}</Button>}
      >
        <p className="text-sm text-stone-600 dark:text-stone-300">
          {t('Jedes Profil merkt sich eine eigene Anordnung der Karten. Nur du siehst deine Profile.', 'Each profile keeps its own card layout. Only you can see your profiles.')}
        </p>
        <ul className="divide-y divide-stone-200 dark:divide-white/10">
          {items.map((w) => (
            <Row
              key={w.id + w.name}
              item={w}
              items={items}
              active={w.id === active}
              // Vor dem ersten eigenen Profil gibt es auf dem Server noch nichts umzubenennen.
              editable={data.items.length > 0}
              locked={busy !== ''}
              discards={editing && w.id === active}
              onRename={(name) => run(w.id, 'renamed', () => api.put<Workspaces>(`${path}/${enc(w.id)}`, { name }))}
              onDelete={() => run(w.id, w.id === active ? 'switched' : 'renamed', () => api.del<Workspaces>(`${path}/${enc(w.id)}`))}
            />
          ))}
        </ul>
        <Create items={items} busy={busy === 'new'} locked={busy !== ''} onCreate={(name) => run('new', 'copied', () => api.post<Workspaces>(path, { name, source: active }))} />
        {error && <Alert tone="crit">{error}</Alert>}
      </Modal>
    </div>
  )
}

function Row({ item, items, active, editable, locked, discards, onRename, onDelete }: {
  item: Workspace
  items: Workspace[]
  active: boolean
  editable: boolean
  locked: boolean
  discards: boolean
  onRename: (name: string) => Promise<boolean>
  onDelete: () => Promise<boolean>
}) {
  const { t } = usePrefs()
  const [mode, setMode] = useState<'' | 'rename' | 'delete'>('')
  const [name, setName] = useState('')
  const [problem, setProblem] = useState('')
  const label = workspaceName(item, t)

  async function rename(e: FormEvent) {
    e.preventDefault()
    const found = nameProblem(name, items, t, item.id)
    setProblem(found)
    if (!found && (await onRename(name.trim()))) setMode('')
  }

  if (mode === 'rename') return (
    <li className="py-3">
      <form className="space-y-3" onSubmit={(e) => void rename(e)}>
        <TextField label={t('Neuer Name', 'New name')} value={name} maxLength={NAME_LENGTH} error={problem} autoFocus onChange={(e) => { setName(e.target.value); setProblem('') }} />
        <div className="flex flex-wrap justify-end gap-2">
          <Button size="sm" disabled={locked} onClick={() => setMode('')}>{t('Abbrechen', 'Cancel')}</Button>
          <Button size="sm" type="submit" variant="primary" disabled={locked}>{t('Umbenennen', 'Rename')}</Button>
        </div>
      </form>
    </li>
  )
  if (mode === 'delete') return (
    <li className="space-y-3 py-3">
      <p className="text-sm wrap-anywhere">
        {t(`„${label}“ löschen? Die Anordnung dieses Profils geht verloren.`, `Delete “${label}”? This profile’s layout will be lost.`)}
        {discards && ' ' + t('Auch deine offenen Änderungen werden verworfen.', 'Your unsaved changes will be discarded too.')}
      </p>
      <div className="flex flex-wrap justify-end gap-2">
        <Button size="sm" disabled={locked} onClick={() => setMode('')}>{t('Abbrechen', 'Cancel')}</Button>
        <Button size="sm" variant="danger" disabled={locked} onClick={() => void onDelete().then((ok) => { if (!ok) setMode('') })}>{t('Löschen', 'Delete')}</Button>
      </div>
    </li>
  )
  return (
    <li className="flex min-h-14 items-center gap-2 py-1">
      <span className="min-w-0 flex-1 wrap-anywhere">{label}</span>
      {active && (
        <span className="flex shrink-0 items-center gap-1 text-sm text-emerald-700 dark:text-emerald-400">
          <Icon name="check" className="size-4" />{t('Aktiv', 'Active')}
        </span>
      )}
      {editable && <IconButton icon="edit" label={t(`${label} umbenennen`, `Rename ${label}`)} disabled={locked} onClick={() => { setName(label); setProblem(''); setMode('rename') }} />}
      {item.id !== DEFAULT_WORKSPACE && <IconButton icon="trash" label={t(`${label} löschen`, `Delete ${label}`)} disabled={locked} onClick={() => setMode('delete')} />}
    </li>
  )
}

function Create({ items, busy, locked, onCreate }: { items: Workspace[]; busy: boolean; locked: boolean; onCreate: (name: string) => Promise<boolean> }) {
  const { t } = usePrefs()
  const [name, setName] = useState('')
  const [problem, setProblem] = useState('')
  if (items.length >= MAX_WORKSPACES) return <p className="text-sm text-stone-600 dark:text-stone-300">{t(`Mehr als ${MAX_WORKSPACES} Profile sind nicht möglich.`, `You can have up to ${MAX_WORKSPACES} profiles.`)}</p>

  async function submit(e: FormEvent) {
    e.preventDefault()
    const found = nameProblem(name, items, t)
    setProblem(found)
    if (!found && (await onCreate(name.trim()))) setName('')
  }
  return (
    <form className="space-y-3 border-t border-stone-200 pt-4 dark:border-white/10" onSubmit={(e) => void submit(e)}>
      <TextField
        label={t('Neues Profil', 'New profile')}
        hint={t('Startet mit der aktuellen Anordnung und ist sofort aktiv.', 'Starts with the current layout and becomes active right away.')}
        value={name}
        maxLength={NAME_LENGTH}
        error={problem}
        onChange={(e) => { setName(e.target.value); setProblem('') }}
      />
      <Button type="submit" icon="plus" busy={busy} disabled={locked}>{t('Anlegen', 'Create')}</Button>
    </form>
  )
}
