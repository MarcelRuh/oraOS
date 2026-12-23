// Öffentliche Freigabelinks: je Link genau eine Datei, nur zum Herunterladen, immer mit
// Ablaufdatum. Der Link steht nur direkt nach dem Anlegen da, später kennt ihn auch oraOS nicht.
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { api, ApiError, enc, errorText, type S } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { useApi } from '../../lib/useApi'
import { dateTime } from '../../lib/format'
import { Alert, Badge, Button, CopyText, Empty, ErrorText, Field, Loading, Modal, Select, TextField, Toggle } from '../../components/ui'

const DAY = 24 * 60 * 60 * 1000
const MIN_PASSWORD = 10 // wie auth.MinPasswordRunes
type Term = '1' | '7' | '30' | 'date'

// Wert für <input type="datetime-local"> in Ortszeit
const localValue = (d: Date) => new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)

export function ShareLinkDialog({ path, name, onList, onClose }: { path: string; name: string; onList: () => void; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const [protect, setProtect] = useState(true)
  const [password, setPassword] = useState('')
  const [term, setTerm] = useState<Term>('7')
  const [date, setDate] = useState(() => localValue(new Date(Date.now() + 7 * DAY)))
  const [limits] = useState(() => ({ min: localValue(new Date()), max: localValue(new Date(Date.now() + 365 * DAY - 60_000)) }))
  const [checked, setChecked] = useState(false)
  const [refused, setRefused] = useState({ code: '', text: '' })
  const [busy, setBusy] = useState(false)
  const [made, setMade] = useState<{ link: S['FileLink']; token: string } | null>(null)
  const sent = useRef(false) // gegen doppelte Links, auch vor dem nächsten Rendern
  const result = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (made || refused.text) result.current?.focus()
  }, [made, refused])

  const badPassword = protect && [...password].length < MIN_PASSWORD ? t(`Das Passwort braucht mindestens ${MIN_PASSWORD} Zeichen.`, `The password needs at least ${MIN_PASSWORD} characters.`) : ''
  const badDate = term === 'date' && (!date || date <= limits.min || date > limits.max) ? t('Wähle einen Zeitpunkt in der Zukunft, höchstens ein Jahr entfernt.', 'Choose a time in the future, at most one year away.') : ''

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setChecked(true)
    if (sent.current) return
    if (badPassword || badDate) {
      document.getElementById(badPassword ? 'share-password' : 'share-date')?.focus()
      return
    }
    sent.current = true
    setBusy(true)
    setRefused({ code: '', text: '' })
    const expires = term === 'date' ? new Date(date) : new Date(Date.now() + Number(term) * DAY)
    try {
      setMade(await api.post<{ link: S['FileLink']; token: string }>('/files/links', { path, expiresAt: expires.toISOString(), ...(protect && { password }) }))
    } catch (e) {
      setRefused({ code: e instanceof ApiError ? e.code : '', text: errorText(e) })
    } finally {
      sent.current = false
      setBusy(false)
    }
  }

  if (made) {
    return (
      <Modal
        open
        onClose={onClose}
        title={t('Link teilen', 'Share link')}
        footer={
          <>
            <Button onClick={onList} className="grow sm:grow-0">
              {t('Alle Freigabelinks', 'All share links')}
            </Button>
            <Button variant="primary" onClick={onClose} className="grow sm:grow-0">
              {t('Fertig', 'Done')}
            </Button>
          </>
        }
      >
        <div ref={result} tabIndex={-1} className="space-y-4 outline-none">
          <Alert tone="ok" title={t('Der Link ist aktiv.', 'The link is active.')}>
            {t('Kopiere ihn jetzt. Er wird später nicht noch einmal angezeigt.', 'Copy it now. It will not be shown again.')}
          </Alert>
          <div className="rounded-md bg-stone-50 px-3 py-2 ring-1 ring-stone-200 dark:bg-ink/60 dark:ring-ora-purple/20">
            <CopyText text={`${location.origin}/share#${made.token}`} />
          </div>
        </div>
        <ul className="list-disc space-y-1 pl-5 text-sm text-stone-600 dark:text-stone-400">
          <li>{t(`Gültig bis ${dateTime(made.link.expiresAt, lang)}.`, `Valid until ${dateTime(made.link.expiresAt, lang)}.`)}</li>
          <li>
            {made.link.password
              ? t('Schick das Passwort getrennt vom Link.', 'Send the password separately from the link.')
              : t('Ohne Passwort kann jeder mit dem Link die Datei herunterladen.', 'Without a password, anyone with the link can download the file.')}
          </li>
          <li>{t(`Der Empfänger muss ${location.host} erreichen können.`, `The recipient must be able to reach ${location.host}.`)}</li>
        </ul>
      </Modal>
    )
  }

  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t('Link teilen', 'Share link')}
      footer={
        <>
          <Button onClick={onList} disabled={busy} className="grow sm:mr-auto sm:grow-0">
            {t('Alle Freigabelinks', 'All share links')}
          </Button>
          <Button type="submit" form="share-link" variant="primary" icon="link" busy={busy} className="grow sm:grow-0">
            {t('Link erstellen', 'Create link')}
          </Button>
        </>
      }
    >
      <p className="text-sm font-semibold [overflow-wrap:anywhere]">{name}</p>
      <p className="text-sm text-stone-600 dark:text-stone-400">
        {t('Wer den Link hat, kann genau diese Datei ohne Konto herunterladen. Spätere Änderungen an der Datei sind darüber ebenfalls sichtbar.', 'Anyone with the link can download exactly this file without an account. Later changes to the file are visible through it as well.')}
      </p>
      <div ref={result} tabIndex={-1} className="outline-none empty:hidden">
        {refused.text && refused.code !== 'weak_password' && refused.code !== 'link_expiry' && <ErrorText error={refused.text} />}
      </div>
      <form id="share-link" noValidate className="space-y-4" onSubmit={(e) => void submit(e)}>
        <Toggle checked={protect} onChange={setProtect} disabled={busy} label={t('Mit Passwort schützen', 'Protect with a password')} />
        {protect && (
          <TextField
            id="share-password"
            label={t('Passwort für den Link', 'Password for the link')}
            hint={t(`Mindestens ${MIN_PASSWORD} Zeichen. Nimm keins, das du sonst benutzt.`, `At least ${MIN_PASSWORD} characters. Do not reuse one of your own.`)}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            error={(checked && badPassword) || (refused.code === 'weak_password' ? refused.text : '')}
            disabled={busy}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            required
            data-autofocus
          />
        )}
        <Field label={t('Gültig für', 'Valid for')} htmlFor="share-term">
          <Select id="share-term" value={term} disabled={busy} onChange={(e) => setTerm(e.target.value as Term)}>
            <option value="1">{t('1 Tag', '1 day')}</option>
            <option value="7">{t('7 Tage', '7 days')}</option>
            <option value="30">{t('30 Tage', '30 days')}</option>
            <option value="date">{t('Bis zu einem Datum', 'Until a date')}</option>
          </Select>
        </Field>
        {term === 'date' && (
          <TextField
            id="share-date"
            type="datetime-local"
            label={t('Läuft ab am', 'Expires on')}
            min={limits.min}
            max={limits.max}
            value={date}
            onChange={(e) => setDate(e.target.value)}
            error={(checked && badDate) || (refused.code === 'link_expiry' ? refused.text : '')}
            disabled={busy}
            required
          />
        )}
      </form>
    </Modal>
  )
}

export function LinksDialog({ onClose }: { onClose: () => void }) {
  const { t, lang } = usePrefs()
  const links = useApi<{ items: S['FileLink'][] }>('/files/links')
  const [ask, setAsk] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const result = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (error) result.current?.focus()
  }, [error])

  const revoke = async (id: string) => {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await api.del('/files/links/' + enc(id))
    } catch (e) {
      // schon weg (abgelaufen oder in einem anderen Fenster widerrufen): Ziel erreicht
      if (!(e instanceof ApiError && e.code === 'link_not_found')) setError(errorText(e))
    }
    await links.reload()
    setAsk('')
    setBusy(false)
  }

  return (
    <Modal open wide onClose={onClose} closeDisabled={busy} title={t('Freigabelinks', 'Share links')}>
      <p className="text-sm text-stone-600 dark:text-stone-400">
        {t('Diese Dateien kann jeder herunterladen, der den passenden Link hat. Abgelaufene Links verschwinden von selbst.', 'Anyone with the matching link can download these files. Expired links disappear on their own.')}
      </p>
      <div ref={result} tabIndex={-1} className="outline-none empty:hidden">
        {error && <ErrorText error={error} />}
      </div>
      {links.loading && <Loading />}
      {links.error && <ErrorText error={links.error} />}
      {links.data?.items.length === 0 && (
        <Empty icon="link" title={t('Keine Freigabelinks', 'No share links')}>
          {t('Wähle bei einer Datei „Link teilen“, um einen zu erstellen.', 'Choose “Share link” on a file to create one.')}
        </Empty>
      )}
      {!!links.data?.items.length && (
        <ul className="divide-y divide-stone-200 dark:divide-ora-purple/15">
          {links.data.items.map((l) => (
            <li key={l.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3">
              <div className="min-w-0 grow basis-56 space-y-1">
                <p className="font-medium [overflow-wrap:anywhere]">{l.name}</p>
                <p className="text-xs text-stone-600 [overflow-wrap:anywhere] dark:text-stone-400">{l.path}</p>
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-stone-600 dark:text-stone-400">
                  <Badge tone={l.password ? 'ok' : 'warn'}>{l.password ? t('Mit Passwort', 'Password') : t('Ohne Passwort', 'No password')}</Badge>
                  {!l.active && <Badge tone="crit">{t('Nicht nutzbar', 'Not usable')}</Badge>}
                  <span>{t(`bis ${dateTime(l.expiresAt, lang)} · von ${l.createdBy}`, `until ${dateTime(l.expiresAt, lang)} · by ${l.createdBy}`)}</span>
                </div>
                {!l.active && l.problem && <p className="text-xs text-stone-600 dark:text-stone-400">{l.problem}</p>}
              </div>
              {ask === l.id ? (
                <div className="flex flex-wrap items-center gap-2">
                  <Button onClick={() => setAsk('')} disabled={busy}>
                    {t('Behalten', 'Keep')}
                  </Button>
                  <Button variant="danger" busy={busy} autoFocus onClick={() => void revoke(l.id)} aria-label={t(`Link für „${l.name}“ endgültig widerrufen`, `Revoke link for “${l.name}” permanently`)}>
                    {t('Endgültig widerrufen', 'Revoke permanently')}
                  </Button>
                </div>
              ) : (
                <Button onClick={() => setAsk(l.id)} disabled={busy} aria-label={t(`Link für „${l.name}“ widerrufen`, `Revoke link for “${l.name}”`)}>
                  {t('Widerrufen', 'Revoke')}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </Modal>
  )
}
