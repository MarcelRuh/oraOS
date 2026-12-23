// Benachrichtigungen: Wege (E-Mail, ntfy, Telegram) und letzte Meldungen.
import { useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { dateTime } from '../lib/format'
import { levelText, levelTone } from '../lib/labels'
import { Alert, Badge, Button, Card, Empty, ErrorText, Field, Loading, Modal, PageHeader, Select, Tabs, TextField, Toggle } from '../components/ui'
import { ConfirmDelete } from './Accounts'

type Tab = 'channels' | 'log'
type Kind = S['Channel']['kind']
type Level = S['Channel']['minLevel']

export function NotificationsPage() {
  const { t } = usePrefs()
  const [tab, setTab] = useState<Tab>('channels')
  return (
    <>
      <PageHeader title={t('Benachrichtigungen', 'Notifications')} subtitle={t('Lass dich informieren, wenn eine Festplatte Probleme macht, der Speicher voll wird oder ein Update bereitsteht.', 'Get notified when a disk has problems, storage fills up or an update is ready.')} />
      <Tabs<Tab>
        value={tab}
        onChange={setTab}
        tabs={[
          { id: 'channels', label: t('Wege', 'Channels') },
          { id: 'log', label: t('Letzte Meldungen', 'Recent messages') },
        ]}
      />
      {tab === 'channels' ? <Channels /> : <Log />}
    </>
  )
}

function kindName(k: Kind, t: (de: string, en: string) => string): string {
  return k === 'email' ? t('E-Mail', 'Email') : k === 'ntfy' ? t('ntfy (Push aufs Handy)', 'ntfy (phone push)') : 'Telegram'
}

function Channels() {
  const { t } = usePrefs()
  const ch = useApi<{ channels: S['Channel'][] }>('/notify/channels')
  const [edit, setEdit] = useState<S['Channel'] | 'new' | null>(null)
  const [del, setDel] = useState<S['Channel'] | null>(null)
  const [testing, setTesting] = useState(0)
  const [msg, setMsg] = useState<{ tone: 'ok' | 'crit'; text: string } | null>(null)

  const test = async (c: S['Channel']) => {
    setTesting(c.id)
    setMsg(null)
    try {
      await api.post(`/notify/channels/${c.id}/test`)
      setMsg({ tone: 'ok', text: t(`Testnachricht an „${c.name}“ verschickt. Kommt sie an?`, `Test message sent to “${c.name}”. Did it arrive?`) })
    } catch (e) {
      setMsg({ tone: 'crit', text: errorText(e) })
    } finally {
      setTesting(0)
      void ch.reload()
    }
  }

  if (ch.loading) return <Loading />
  if (ch.error && !ch.data) return <Alert tone="crit">{ch.error}</Alert>
  const list = ch.data?.channels ?? []
  return (
    <div className="space-y-4">
      <div className="flex justify-end">
        <Button variant="primary" icon="plus" onClick={() => setEdit('new')}>
          {t('Weg hinzufügen', 'Add channel')}
        </Button>
      </div>
      {msg && <Alert tone={msg.tone}>{msg.text}</Alert>}
      <ErrorText error={ch.error} />
      {list.length === 0 ? (
        <Empty icon="bell" title={t('Noch keine Benachrichtigungen eingerichtet', 'No notifications set up yet')}>
          {t('Wichtige Meldungen siehst du immer hier in der Oberfläche. Richte zusätzlich E-Mail, ntfy oder Telegram ein, um auch unterwegs Bescheid zu bekommen.', 'Important messages always appear here. Add email, ntfy or Telegram to be informed on the go.')}
        </Empty>
      ) : (
        <div className="grid gap-4 lg:grid-cols-2">
          {list.map((c) => (
            <Card key={c.id} title={c.name} icon="bell">
              <div className="space-y-3">
                <div className="flex flex-wrap gap-2">
                  <Badge>{kindName(c.kind, t)}</Badge>
                  <Badge tone={levelTone(c.minLevel)}>{t('ab', 'from')} {levelText(c.minLevel, t)}</Badge>
                  {!c.enabled && <Badge tone="warn">{t('Pausiert', 'Paused')}</Badge>}
                </div>
                <p className="text-sm break-all text-stone-500">{c.kind === 'email' ? c.config.to : c.kind === 'ntfy' ? `${c.config.server}/${c.config.topic}` : c.config.chatId}</p>
                {c.lastError && <Alert tone="warn">{c.lastError}</Alert>}
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" icon="play" busy={testing === c.id} disabled={testing !== 0} onClick={() => void test(c)}>
                    {t('Test senden', 'Send test')}
                  </Button>
                  <Button size="sm" icon="edit" onClick={() => setEdit(c)}>
                    {t('Ändern', 'Edit')}
                  </Button>
                  <Button size="sm" variant="danger" icon="trash" onClick={() => setDel(c)}>
                    {t('Löschen', 'Delete')}
                  </Button>
                </div>
              </div>
            </Card>
          ))}
        </div>
      )}
      {edit && <ChannelModal channel={edit === 'new' ? null : edit} onClose={() => setEdit(null)} onDone={() => void ch.reload()} />}
      {del && (
        <ConfirmDelete
          title={t(`„${del.name}“ löschen?`, `Delete “${del.name}”?`)}
          text={t('Über diesen Weg kommen dann keine Meldungen mehr.', 'No more messages will be sent this way.')}
          path={`/notify/channels/${del.id}`}
          onClose={() => setDel(null)}
          onDone={() => void ch.reload()}
        />
      )}
    </div>
  )
}

function ChannelModal({ channel, onClose, onDone }: { channel: S['Channel'] | null; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [kind, setKind] = useState<Kind>(channel?.kind ?? 'ntfy')
  const [name, setName] = useState(channel?.name ?? '')
  const [minLevel, setMinLevel] = useState<Level>(channel?.minLevel ?? 'warning')
  const [enabled, setEnabled] = useState(channel?.enabled ?? true)
  const [cfg, setCfg] = useState<Record<string, string>>(channel?.config ?? {})
  const [secret, setSecret] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const set = (k: string) => (e: { target: { value: string } }) => setCfg({ ...cfg, [k]: e.target.value })
  const keep = channel?.hasSecret ? t('Leer lassen, um das gespeicherte zu behalten.', 'Leave empty to keep the stored one.') : undefined

  const keys: Record<Kind, string[]> = { email: ['host', 'port', 'security', 'username', 'from', 'to'], ntfy: ['server', 'topic'], telegram: ['chatId'] }

  const save = async () => {
    setBusy(true)
    setErr('')
    const config = Object.fromEntries(keys[kind].filter((k) => (cfg[k] ?? '').trim() !== '').map((k) => [k, cfg[k].trim()]))
    const body: S['ChannelInput'] = { kind, name: name.trim(), minLevel, enabled, config, ...(secret ? { secret } : {}) }
    try {
      if (channel) await api.put(`/notify/channels/${channel.id}`, body)
      else await api.post('/notify/channels', body)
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
      closeDisabled={busy}
      onClose={onClose}
      title={channel ? t('Benachrichtigung ändern', 'Edit notification') : t('Benachrichtigung hinzufügen', 'Add notification')}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" busy={busy} disabled={name.trim() === ''} onClick={() => void save()}>
            {t('Speichern', 'Save')}
          </Button>
        </>
      }
    >
      <Field label={t('Art', 'Type')} htmlFor="ch-kind">
        <Select id="ch-kind" value={kind} disabled={!!channel} onChange={(e) => setKind(e.target.value as Kind)}>
          <option value="ntfy">{kindName('ntfy', t)}</option>
          <option value="email">{kindName('email', t)}</option>
          <option value="telegram">Telegram</option>
        </Select>
      </Field>
      <TextField label={t('Name', 'Name')} placeholder={t('z. B. Mein Handy', 'e.g. My phone')} maxLength={60} value={name} onChange={(e) => setName(e.target.value)} />
      <Field label={t('Melden ab', 'Notify from')} htmlFor="ch-level" hint={t('„Warnung“ ist für die meisten richtig: Probleme ja, Kleinigkeiten nein.', '“Warning” suits most people: problems yes, trivia no.')}>
        <Select id="ch-level" value={minLevel} onChange={(e) => setMinLevel(e.target.value as Level)}>
          <option value="info">{t('Info – alles', 'Info – everything')}</option>
          <option value="warning">{t('Warnung', 'Warning')}</option>
          <option value="critical">{t('Nur Wichtiges', 'Critical only')}</option>
        </Select>
      </Field>

      {kind === 'ntfy' && (
        <>
          <Alert tone="info">{t('Installiere die kostenlose App „ntfy“ auf dem Handy und abonniere dort dasselbe Thema. Wähle ein schwer zu erratendes Thema – jeder, der es kennt, kann mitlesen.', 'Install the free “ntfy” app on your phone and subscribe to the same topic. Pick a hard-to-guess topic – anyone who knows it can read along.')}</Alert>
          <TextField label={t('Thema', 'Topic')} placeholder="oraos-x7k2p9" maxLength={64} value={cfg.topic ?? ''} onChange={set('topic')} />
          <TextField label={t('Server (optional)', 'Server (optional)')} placeholder="https://ntfy.sh" value={cfg.server ?? ''} onChange={set('server')} />
          <TextField label={t('Zugangs-Token (optional)', 'Access token (optional)')} type="password" autoComplete="off" hint={keep} value={secret} onChange={(e) => setSecret(e.target.value)} />
        </>
      )}
      {kind === 'telegram' && (
        <>
          <Alert tone="info">{t('Lege bei @BotFather einen Bot an und kopiere das Token. Schreibe dem Bot eine Nachricht; deine Chat-ID verrät dir z. B. @userinfobot.', 'Create a bot with @BotFather and copy the token. Send the bot a message; @userinfobot tells you your chat ID.')}</Alert>
          <TextField label={t('Bot-Token', 'Bot token')} type="password" autoComplete="off" placeholder="123456:ABC…" hint={keep} value={secret} onChange={(e) => setSecret(e.target.value)} />
          <TextField label={t('Chat-ID', 'Chat ID')} placeholder="123456789" value={cfg.chatId ?? ''} onChange={set('chatId')} />
        </>
      )}
      {kind === 'email' && (
        <>
          <TextField label={t('Empfänger', 'Recipients')} hint={t('Mehrere Adressen mit Komma trennen.', 'Separate several addresses with commas.')} value={cfg.to ?? ''} onChange={set('to')} />
          <TextField label={t('Absender', 'Sender')} placeholder="oraos@example.org" value={cfg.from ?? ''} onChange={set('from')} />
          <TextField label={t('Mailserver (SMTP)', 'Mail server (SMTP)')} placeholder="smtp.example.org" value={cfg.host ?? ''} onChange={set('host')} />
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('Verschlüsselung', 'Encryption')} htmlFor="ch-sec">
              <Select id="ch-sec" value={cfg.security ?? 'starttls'} onChange={set('security')}>
                <option value="starttls">STARTTLS (587)</option>
                <option value="tls">TLS (465)</option>
                <option value="none">{t('Keine (25, nicht empfohlen)', 'None (25, not recommended)')}</option>
              </Select>
            </Field>
            <TextField label={t('Port (optional)', 'Port (optional)')} inputMode="numeric" value={cfg.port ?? ''} onChange={set('port')} />
          </div>
          <TextField label={t('Benutzername', 'Username')} autoComplete="off" value={cfg.username ?? ''} onChange={set('username')} />
          <TextField label={t('Passwort', 'Password')} type="password" autoComplete="new-password" hint={keep} value={secret} onChange={(e) => setSecret(e.target.value)} />
        </>
      )}
      <Toggle checked={enabled} onChange={setEnabled} label={t('Aktiv', 'Enabled')} />
      <p className="text-xs text-stone-500">{t('Passwörter und Tokens werden verschlüsselt gespeichert und nie wieder angezeigt.', 'Passwords and tokens are stored encrypted and never shown again.')}</p>
      <ErrorText error={err} />
    </Modal>
  )
}

function Log() {
  const { t, lang } = usePrefs()
  const log = useApi<{ notifications: S['Notification'][] }>('/notify/log?limit=100')
  useEvents(['notification'], () => void log.reload())
  if (log.loading) return <Loading />
  if (log.error && !log.data) return <Alert tone="crit">{log.error}</Alert>
  const list = log.data?.notifications ?? []
  if (list.length === 0) return <Empty icon="check" title={t('Keine Meldungen', 'No messages')}>{t('Alles ruhig.', 'All quiet.')}</Empty>
  return (
    <Card>
      <ul className="divide-y divide-stone-200 dark:divide-stone-800">
        {list.map((n) => (
          <li key={n.id} className="flex flex-col gap-1 py-3 sm:flex-row sm:items-start sm:gap-4">
            <span className="w-40 shrink-0 text-sm text-stone-500">{dateTime(n.at, lang)}</span>
            <span className="shrink-0">
              <Badge tone={levelTone(n.level)}>{levelText(n.level, t)}</Badge>
            </span>
            <span className="min-w-0">
              <span className="block font-medium">{n.title}</span>
              <span className="block text-sm text-stone-600 dark:text-stone-400">{n.message}</span>
            </span>
          </li>
        ))}
      </ul>
    </Card>
  )
}
