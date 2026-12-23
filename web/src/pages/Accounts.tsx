// Benutzer und Gruppen verwalten (nur Admins).
import { useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { useSession } from '../lib/session'
import { dateTime } from '../lib/format'
import { Alert, Badge, Button, Card, ErrorText, Field, Loading, Modal, PageHeader, Select, Tabs, TextField, Toggle } from '../components/ui'

type Tab = 'users' | 'groups'
const nameRe = /^[a-z][a-z0-9_-]{0,31}$/

export function AccountsPage() {
  const { t } = usePrefs()
  const [tab, setTab] = useState<Tab>('users')
  const users = useApi<{ users: S['Account'][] }>('/users')
  const groups = useApi<{ groups: S['Group'][] }>('/groups')
  const reload = () => {
    void users.reload()
    void groups.reload()
  }
  return (
    <>
      <PageHeader title={t('Benutzer', 'Users')} subtitle={t('Wer sich anmelden und auf Netzlaufwerke zugreifen darf.', 'Who may sign in and access network drives.')} />
      <Tabs<Tab>
        value={tab}
        onChange={setTab}
        tabs={[
          { id: 'users', label: t('Benutzer', 'Users'), count: users.data?.users.length },
          { id: 'groups', label: t('Gruppen', 'Groups'), count: groups.data?.groups.length },
        ]}
      />
      {(users.loading || groups.loading) && <Loading />}
      {(users.error || groups.error) && <Alert tone="crit">{users.error || groups.error}</Alert>}
      {users.data && groups.data && tab === 'users' && <UsersTab users={users.data.users} groups={groups.data.groups} reload={reload} />}
      {users.data && groups.data && tab === 'groups' && <GroupsTab users={users.data.users} groups={groups.data.groups} reload={reload} />}
    </>
  )
}

function GroupPicker({ groups, value, onChange }: { groups: S['Group'][]; value: number[]; onChange: (v: number[]) => void }) {
  const { t } = usePrefs()
  if (groups.length === 0) return null
  return (
    <fieldset className="space-y-2">
      <legend className="text-sm font-medium">{t('Gruppen', 'Groups')}</legend>
      <div className="flex flex-wrap gap-2">
        {groups.map((g) => (
          <label key={g.id} className="flex cursor-pointer items-center gap-2 rounded-lg px-3 py-1.5 text-sm ring-1 ring-stone-200 dark:ring-stone-700">
            <input
              type="checkbox"
              className="size-4 accent-brand-600"
              checked={value.includes(g.id)}
              onChange={(e) => onChange(e.target.checked ? [...value, g.id] : value.filter((x) => x !== g.id))}
            />
            {g.name}
          </label>
        ))}
      </div>
    </fieldset>
  )
}

function UsersTab({ users, groups, reload }: { users: S['Account'][]; groups: S['Group'][]; reload: () => void }) {
  const { t, lang } = usePrefs()
  const { user: me } = useSession()
  const [edit, setEdit] = useState<S['Account'] | 'new' | null>(null)
  const [del, setDel] = useState<S['Account'] | null>(null)
  const gname = (id: number) => groups.find((g) => g.id === id)?.name ?? '#' + id
  return (
    <div className="space-y-4">
      <div className="flex justify-end">
        <Button variant="primary" icon="plus" onClick={() => setEdit('new')}>
          {t('Benutzer anlegen', 'Add user')}
        </Button>
      </div>
      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {users.map((u) => (
          <Card key={u.id}>
            <div className="space-y-3">
              <div className="flex flex-wrap items-center gap-2">
                <p className="text-lg font-semibold">{u.name}</p>
                {u.role === 'admin' ? <Badge tone="info">{t('Verwaltung', 'Admin')}</Badge> : <Badge>{t('Benutzer', 'User')}</Badge>}
                {u.disabled && <Badge tone="warn">{t('Gesperrt', 'Disabled')}</Badge>}
                {u.id === me.id && <Badge tone="ok">{t('Du', 'You')}</Badge>}
              </div>
              <p className="text-sm text-stone-600 dark:text-stone-400">
                {u.groups.length > 0 ? u.groups.map(gname).join(', ') : t('Keine Gruppe', 'No group')} · {t('seit', 'since')} {dateTime(u.createdAt, lang)}
              </p>
              <div className="flex justify-end gap-2">
                <Button size="sm" icon="edit" onClick={() => setEdit(u)}>
                  {t('Bearbeiten', 'Edit')}
                </Button>
                <Button size="sm" variant="danger" icon="trash" disabled={u.id === me.id} onClick={() => setDel(u)}>
                  {t('Löschen', 'Delete')}
                </Button>
              </div>
            </div>
          </Card>
        ))}
      </div>
      {edit && <UserModal user={edit === 'new' ? null : edit} groups={groups} self={edit !== 'new' && edit.id === me.id} onClose={() => setEdit(null)} onSaved={reload} />}
      {del && (
        <ConfirmDelete
          title={t(`Benutzer „${del.name}“ löschen?`, `Delete user “${del.name}”?`)}
          text={t('Die Person kann sich danach nicht mehr anmelden und verliert den Zugriff auf alle Netzlaufwerke. Ihre Dateien bleiben erhalten.', 'The person can no longer sign in and loses access to all network drives. Their files are kept.')}
          path={`/users/${del.id}`}
          onClose={() => setDel(null)}
          onDone={reload}
        />
      )}
    </div>
  )
}

function UserModal({ user, groups, self, onClose, onSaved }: { user: S['Account'] | null; groups: S['Group'][]; self: boolean; onClose: () => void; onSaved: () => void }) {
  const { t } = usePrefs()
  const [name, setName] = useState(user?.name ?? '')
  const [password, setPassword] = useState('')
  const [role, setRole] = useState<'admin' | 'user'>(user?.role ?? 'user')
  const [disabled, setDisabled] = useState(user?.disabled ?? false)
  const [gs, setGs] = useState<number[]>(user?.groups ?? [])
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const nameOk = user !== null || nameRe.test(name)
  const pwOk = (user && password === '') || [...password].length >= 10

  const save = async () => {
    setBusy(true)
    setErr('')
    try {
      if (user) {
        const body: S['AccountUpdate'] = { role, disabled, groups: gs }
        if (password) body.password = password
        await api.patch(`/users/${user.id}`, body)
      } else {
        await api.post('/users', { name, password, role, groups: gs })
      }
      onSaved()
      onClose()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={user ? t(`„${user.name}“ bearbeiten`, `Edit “${user.name}”`) : t('Benutzer anlegen', 'Add user')}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" busy={busy} disabled={!nameOk || !pwOk} onClick={() => void save()}>
            {t('Speichern', 'Save')}
          </Button>
        </>
      }
    >
      {!user && (
        <TextField
          label={t('Anmeldename', 'User name')}
          hint={t('Kleinbuchstaben, Ziffern, - und _; beginnt mit einem Buchstaben.', 'Lowercase letters, digits, - and _; starts with a letter.')}
          value={name}
          maxLength={32}
          autoComplete="off"
          onChange={(e) => setName(e.target.value.toLowerCase())}
          error={name && !nameOk ? t('Dieser Name ist nicht erlaubt.', 'This name is not allowed.') : undefined}
          data-autofocus
        />
      )}
      <TextField
        label={user ? t('Neues Passwort (optional)', 'New password (optional)') : t('Passwort', 'Password')}
        hint={
          user
            ? t('Mindestens 10 Zeichen. Das neue Passwort gilt auch für Netzlaufwerke und entfernt alle Passkeys dieses Kontos.', 'At least 10 characters. Setting a new password also updates network drives and removes all passkeys for this account.')
            : t('Mindestens 10 Zeichen. Gilt auch für die Netzlaufwerke.', 'At least 10 characters. Also used for network drives.')
        }
        type="password"
        autoComplete="new-password"
        value={password}
        onChange={(e) => setPassword(e.target.value)}
        error={password && !pwOk ? t('Zu kurz – mindestens 10 Zeichen.', 'Too short – at least 10 characters.') : undefined}
      />
      <Field label={t('Rolle', 'Role')} htmlFor="user-role" hint={t('Verwaltung darf alles einstellen, Benutzer nur Netzlaufwerke nutzen und das eigene Passwort ändern.', 'Admins can change everything; users can only use network drives and change their own password.')}>
        <Select id="user-role" value={role} disabled={self} onChange={(e) => setRole(e.target.value as 'admin' | 'user')}>
          <option value="user">{t('Benutzer', 'User')}</option>
          <option value="admin">{t('Verwaltung', 'Admin')}</option>
        </Select>
      </Field>
      <GroupPicker groups={groups} value={gs} onChange={setGs} />
      {user && !self && <Toggle checked={disabled} onChange={setDisabled} label={t('Konto sperren', 'Disable account')} hint={t('Gesperrte Konten können sich nicht anmelden.', 'Disabled accounts cannot sign in.')} />}
      <ErrorText error={err} />
    </Modal>
  )
}

function GroupsTab({ users, groups, reload }: { users: S['Account'][]; groups: S['Group'][]; reload: () => void }) {
  const { t } = usePrefs()
  const [edit, setEdit] = useState<S['Group'] | 'new' | null>(null)
  const [del, setDel] = useState<S['Group'] | null>(null)
  const uname = (id: number) => users.find((u) => u.id === id)?.name ?? '#' + id
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-stone-600 dark:text-stone-400">{t('Mit Gruppen (z. B. „familie“) vergibst du Zugriff für mehrere Personen auf einmal.', 'Groups (e.g. “family”) let you grant access to several people at once.')}</p>
        <Button variant="primary" icon="plus" onClick={() => setEdit('new')}>
          {t('Gruppe anlegen', 'Add group')}
        </Button>
      </div>
      {groups.length === 0 && <p className="text-sm text-stone-500">{t('Noch keine Gruppen.', 'No groups yet.')}</p>}
      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {groups.map((g) => (
          <Card key={g.id}>
            <div className="space-y-3">
              <p className="text-lg font-semibold">{g.name}</p>
              <p className="text-sm text-stone-600 dark:text-stone-400">{g.members.length > 0 ? g.members.map(uname).join(', ') : t('Keine Mitglieder', 'No members')}</p>
              <div className="flex justify-end gap-2">
                <Button size="sm" icon="edit" onClick={() => setEdit(g)}>
                  {t('Bearbeiten', 'Edit')}
                </Button>
                <Button size="sm" variant="danger" icon="trash" onClick={() => setDel(g)}>
                  {t('Löschen', 'Delete')}
                </Button>
              </div>
            </div>
          </Card>
        ))}
      </div>
      {edit && <GroupModal group={edit === 'new' ? null : edit} users={users} onClose={() => setEdit(null)} onSaved={reload} />}
      {del && (
        <ConfirmDelete
          title={t(`Gruppe „${del.name}“ löschen?`, `Delete group “${del.name}”?`)}
          text={t('Die Mitglieder bleiben erhalten, verlieren aber die Zugriffe, die nur über diese Gruppe vergeben waren.', 'Members are kept but lose access that was granted only through this group.')}
          path={`/groups/${del.id}`}
          onClose={() => setDel(null)}
          onDone={reload}
        />
      )}
    </div>
  )
}

function GroupModal({ group, users, onClose, onSaved }: { group: S['Group'] | null; users: S['Account'][]; onClose: () => void; onSaved: () => void }) {
  const { t } = usePrefs()
  const [name, setName] = useState(group?.name ?? '')
  const [members, setMembers] = useState<number[]>(group?.members ?? [])
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const ok = nameRe.test(name)
  const save = async () => {
    setBusy(true)
    setErr('')
    try {
      if (group) await api.put(`/groups/${group.id}`, { name, members })
      else await api.post('/groups', { name, members })
      onSaved()
      onClose()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={group ? t(`Gruppe „${group.name}“`, `Group “${group.name}”`) : t('Gruppe anlegen', 'Add group')}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" busy={busy} disabled={!ok} onClick={() => void save()}>
            {t('Speichern', 'Save')}
          </Button>
        </>
      }
    >
      <TextField
        label={t('Name', 'Name')}
        value={name}
        maxLength={32}
        onChange={(e) => setName(e.target.value.toLowerCase())}
        error={name && !ok ? t('Kleinbuchstaben, Ziffern, - und _; beginnt mit einem Buchstaben.', 'Lowercase letters, digits, - and _; starts with a letter.') : undefined}
        data-autofocus={!group || undefined}
      />
      <fieldset className="space-y-2">
        <legend className="text-sm font-medium">{t('Mitglieder', 'Members')}</legend>
        <div className="flex flex-wrap gap-2">
          {users.map((u) => (
            <label key={u.id} className="flex cursor-pointer items-center gap-2 rounded-lg px-3 py-1.5 text-sm ring-1 ring-stone-200 dark:ring-stone-700">
              <input
                type="checkbox"
                className="size-4 accent-brand-600"
                checked={members.includes(u.id)}
                onChange={(e) => setMembers(e.target.checked ? [...members, u.id] : members.filter((x) => x !== u.id))}
              />
              {u.name}
            </label>
          ))}
        </div>
      </fieldset>
      <ErrorText error={err} />
    </Modal>
  )
}

export function ConfirmDelete({ title, text, path, onClose, onDone }: { title: string; text: string; path: string; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const run = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.del(path)
      onDone()
      onClose()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={title}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="danger" busy={busy} onClick={() => void run()}>
            {t('Löschen', 'Delete')}
          </Button>
        </>
      }
    >
      <p>{text}</p>
      <ErrorText error={err} />
    </Modal>
  )
}
