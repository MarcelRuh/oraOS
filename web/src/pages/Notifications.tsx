// Benachrichtigungen: Wege (E-Mail, ntfy, Telegram) und letzte Meldungen.
import { useId, useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { dateTime } from '../lib/format'
import { targetFor } from '../lib/activity'
import { Link, navigate, useQuery } from '../lib/router'
import { phoneErrors, phoneInput, phoneReach, randomTopic, type PhoneForm } from '../lib/deviceGuide'
import { levelText, levelTone } from '../lib/labels'
import { Alert, Badge, Button, Card, CopyText, cx, Empty, ErrorText, Field, Loading, Modal, PageHeader, Select, Tabs, TextField, Toggle } from '../components/ui'
import { ConfirmDelete } from './Accounts'

type Tab = 'channels' | 'log'
type Kind = S['Channel']['kind']
type Level = S['Channel']['minLevel']
type Category = 'backup' | 'storage' | 'apps' | 'update' | 'system'
type Channel = S['Channel'] & { categories?: Category[] }

const categories: Category[] = ['backup', 'storage', 'apps', 'update', 'system']

function categoryText(c: Category, t: (de: string, en: string) => string): string {
  return {
    backup: t('Sicherungen', 'Backups'), storage: t('Speicher', 'Storage'), apps: 'Apps', update: 'Updates', system: 'System',
  }[c]
}

export function NotificationsPage() {
  const { t } = usePrefs()
  const requested = useQuery('tab')
  const [chosen, choose] = useState<Tab>('channels')
  // Hinweise verlinken diese Reiter direkt.
  const linked = requested === 'channels' || requested === 'log'
  const tab = linked ? requested : chosen
  const setTab = (next: Tab) => {
    choose(next)
    if (linked) navigate('/notifications', true)
  }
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
  const ch = useApi<{ channels: Channel[] }>('/notify/channels')
  const [edit, setEdit] = useState<Channel | 'new' | null>(null)
  const [del, setDel] = useState<Channel | null>(null)
  const [phone, setPhone] = useState(false)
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
      <PhoneCard channels={list} onSetup={() => setPhone(true)} />
      <div className="flex justify-end">
        <Button icon="plus" onClick={() => setEdit('new')}>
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
                {!!c.categories?.length && c.categories.length < categories.length && (
                  <p className="text-sm">{t('Nur: ', 'Only: ')}{c.categories.map((x) => categoryText(x, t)).join(', ')}</p>
                )}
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
      {phone && <PhoneModal onClose={() => setPhone(false)} onSaved={() => void ch.reload()} />}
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

const successNote = (t: (de: string, en: string) => string) => t(
  'Dateiabgleich und Sicherungen von Apps, VMs, LXC und Ordnern melden auch erfolgreiche Läufe.',
  'File sync and backups of apps, VMs, LXC containers and folders also report successful runs.',
)

/** Zeigt, was von den Sicherungen auf dem Handy ankommt, und führt zur kurzen Einrichtung. */
function PhoneCard({ channels, onSetup }: { channels: Channel[]; onSetup: () => void }) {
  const { t } = usePrefs()
  const reach = phoneReach(channels)
  const text = {
    none: t('Erfahre auf dem Handy, wenn eine Sicherung fehlschlägt, auf Wunsch auch bei Erfolg.', 'Get told on your phone when a backup fails, or also when it succeeds.'),
    filtered: t('Dein Handy bekommt keine Meldungen zu Sicherungen. Wähle beim Weg unten das Thema „Sicherungen“ aus.', 'Your phone gets no messages about backups. Select the topic “Backups” for the channel below.'),
    critical: t('Dein Handy bekommt nur Wichtiges. Die meisten Sicherungsprobleme sind Warnungen und fehlen dort. Stelle den Weg unten auf „Warnung“.', 'Your phone only gets critical messages. Most backup problems are warnings and are missing there. Set the channel below to “Warning”.'),
    problems: t('Dein Handy meldet sich, wenn eine Sicherung Probleme hat.', 'Your phone is notified when a backup has problems.'),
    all: `${t('Dein Handy meldet sich bei Problemen und Erfolgen.', 'Your phone is notified of problems and successes.')} ${successNote(t)}`,
  }[reach]
  return (
    <Card title={t('Sicherungen aufs Handy', 'Backups on your phone')} icon="bell">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between" data-phone-reach={reach}>
        <p className="text-sm">{text}</p>
        <Button className="shrink-0" variant={reach === 'none' ? 'primary' : undefined} icon="plus" onClick={onSetup}>
          {reach === 'none' ? t('Handy einrichten', 'Set up phone') : t('Weiteres Handy', 'Another phone')}
        </Button>
      </div>
    </Card>
  )
}

function Choice<V extends string>({ legend, value, options, onChange }: { legend: string; value: V; options: { id: V; label: string; hint: string }[]; onChange: (v: V) => void }) {
  const name = useId()
  return (
    <fieldset className="space-y-2">
      <legend className="mb-1 text-sm font-medium">{legend}</legend>
      {options.map((o) => (
        <label key={o.id} className={cx('flex cursor-pointer items-start gap-3 rounded-xl p-3 text-sm ring-1', o.id === value ? 'bg-brand-50 ring-brand-500 dark:bg-brand-950/40' : 'ring-stone-200 dark:ring-stone-800')}>
          <input type="radio" name={name} className="mt-0.5 size-4 shrink-0 accent-brand-600" checked={o.id === value} onChange={() => onChange(o.id)} />
          <span className="min-w-0">
            <span className="block font-medium">{o.label}</span>
            <span className="block text-stone-600 dark:text-stone-400">{o.hint}</span>
          </span>
        </label>
      ))}
    </fieldset>
  )
}

function PhoneModal({ onClose, onSaved }: { onClose: () => void; onSaved: () => void }) {
  const { t } = usePrefs()
  const [form, setForm] = useState<PhoneForm>(() => ({ kind: 'ntfy', successes: true, name: t('Mein Handy', 'My phone'), topic: randomTopic(), server: '', token: '', chatId: '' }))
  const [tried, setTried] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [saved, setSaved] = useState<Channel | null>(null)
  const [sent, setSent] = useState(false)
  const set = (change: Partial<PhoneForm>) => setForm({ ...form, ...change })
  const errors = phoneErrors(form, t)
  const shown = tried ? errors : {}

  const run = async (work: () => Promise<void>) => {
    setBusy(true)
    setErr('')
    try {
      await work()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const save = () => {
    setTried(true)
    if (Object.keys(errors).length) return
    void run(async () => {
      setSaved(await api.post<S['Channel']>('/notify/channels', phoneInput(form)))
      onSaved()
    })
  }
  const test = (id: number) => {
    setSent(false)
    void run(async () => {
      await api.post(`/notify/channels/${id}/test`)
      setSent(true)
    })
  }

  if (saved) {
    return (
      <Modal
        key="saved"
        open
        closeDisabled={busy}
        onClose={onClose}
        title={t('Handy einrichten', 'Set up phone')}
        footer={
          <>
            <Button disabled={busy} onClick={onClose}>{t('Fertig', 'Done')}</Button>
            <Button variant="primary" icon="play" busy={busy} onClick={() => test(saved.id)}>{t('Test senden', 'Send test')}</Button>
          </>
        }
      >
        <h3 tabIndex={-1} data-autofocus className="font-semibold">{t(`„${saved.name}“ ist gespeichert.`, `“${saved.name}” is saved.`)}</h3>
        <p className="text-sm">{t('Schick dir jetzt eine Testnachricht. Erst wenn sie ankommt, ist alles richtig eingerichtet.', 'Send yourself a test message now. Everything is set up correctly only once it arrives.')}</p>
        {sent && <Alert tone="ok">{t('Testnachricht verschickt. Kommt sie nicht an, prüfe Thema oder Chat-ID und ob das Handy Mitteilungen der App erlaubt.', 'Test message sent. If it does not arrive, check the topic or chat ID and whether your phone allows notifications from the app.')}</Alert>}
        <ErrorText error={err} />
      </Modal>
    )
  }
  return (
    <Modal
      key="form"
      open
      closeDisabled={busy}
      onClose={onClose}
      title={t('Handy einrichten', 'Set up phone')}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" busy={busy} onClick={save}>{t('Speichern', 'Save')}</Button>
        </>
      }
    >
      <Choice
        legend={t('App auf dem Handy', 'App on the phone')}
        value={form.kind}
        onChange={(kind) => set({ kind })}
        options={[
          { id: 'ntfy', label: 'ntfy', hint: t('Am schnellsten: kostenlose App, kein Konto nötig.', 'Fastest: free app, no account needed.') },
          { id: 'telegram', label: 'Telegram', hint: t('Wenn du Telegram schon benutzt. Du brauchst einen eigenen Bot.', 'If you already use Telegram. You need your own bot.') },
        ]}
      />
      {form.kind === 'ntfy' ? (
        <>
          <ol className="list-decimal space-y-2 pl-5 text-sm">
            <li>{t('Installiere auf dem Handy die App „ntfy“ und erlaube ihr Mitteilungen.', 'Install the “ntfy” app on your phone and allow its notifications.')}</li>
            <li>
              {t('Abonniere dort mit + dieses Thema:', 'Tap + there and subscribe to this topic:')}
              <div className="mt-1"><CopyText text={form.topic.trim()} /></div>
            </li>
            <li>{t('Speichere hier und sende danach den Test.', 'Save here, then send the test.')}</li>
          </ol>
          <TextField label={t('Thema', 'Topic')} hint={t('Wer das Thema kennt, kann mitlesen. Das vorgeschlagene ist zufällig und nicht zu erraten.', 'Anyone who knows the topic can read along. The suggested one is random and cannot be guessed.')} error={shown.topic} maxLength={64} autoComplete="off" value={form.topic} onChange={(e) => set({ topic: e.target.value })} />
          <TextField label={t('Eigener Server (optional)', 'Your own server (optional)')} hint={t('Ohne Angabe laufen die Meldungen über ntfy.sh im Internet. Trage denselben Server auch in der App ein.', 'If left empty, messages go through ntfy.sh on the internet. Enter the same server in the app as well.')} error={shown.server} placeholder="https://ntfy.sh" value={form.server} onChange={(e) => set({ server: e.target.value })} />
        </>
      ) : (
        <>
          <ol className="list-decimal space-y-2 pl-5 text-sm">
            <li>{t('Schreibe in Telegram an @BotFather „/newbot“ und kopiere das Token.', 'Send “/newbot” to @BotFather in Telegram and copy the token.')}</li>
            <li>{t('Öffne deinen neuen Bot und tippe auf „Starten“. Sonst darf er dir nicht schreiben.', 'Open your new bot and tap “Start”. Otherwise it may not message you.')}</li>
            <li>{t('Deine Chat-ID verrät dir zum Beispiel @userinfobot.', '@userinfobot, for example, tells you your chat ID.')}</li>
          </ol>
          <TextField label={t('Bot-Token', 'Bot token')} type="password" autoComplete="off" error={shown.token} value={form.token} onChange={(e) => set({ token: e.target.value })} />
          <TextField label={t('Chat-ID', 'Chat ID')} autoComplete="off" placeholder="123456789" error={shown.chatId} value={form.chatId} onChange={(e) => set({ chatId: e.target.value })} />
        </>
      )}
      <Choice
        legend={t('Was soll ankommen?', 'What should arrive?')}
        value={form.successes ? 'all' : 'problems'}
        onChange={(v) => set({ successes: v === 'all' })}
        options={[
          { id: 'all', label: t('Erfolg und Fehler', 'Success and failure'), hint: `${successNote(t)} ${t('Auch andere Infos von oraOS kommen dann an.', 'Other oraOS info messages will arrive too.')}` },
          { id: 'problems', label: t('Nur Fehler und Warnungen', 'Only failures and warnings'), hint: t('Ruhiger: Das Handy meldet sich nur, wenn etwas zu tun ist.', 'Quieter: your phone only speaks up when something needs attention.') },
        ]}
      />
      <TextField label={t('Name', 'Name')} maxLength={60} error={shown.name} value={form.name} onChange={(e) => set({ name: e.target.value })} />
      <ErrorText error={err} />
    </Modal>
  )
}

function Topics({ value, onChange }: { value: Category[]; onChange: (v: Category[]) => void }) {
  const { t } = usePrefs()
  const id = useId()
  const hints: Record<Category, string> = {
    backup: t('Alle Sicherungen, Dateiabgleich und Sicherungsübersicht', 'All backups, file sync and the backup overview'),
    storage: t('Festplatten, Speicherverbund und freier Platz', 'Disks, storage pools and free space'),
    apps: t('Zustand, Probleme und Updates der Apps', 'Health, problems and updates of apps'),
    update: t('Updates von oraOS und dem System', 'Updates of oraOS and the system'),
    system: t('Stromversorgung, Systemdienste und alles Übrige', 'Power supply, system services and everything else'),
  }
  return (
    <fieldset aria-describedby={id}>
      <legend className="mb-1 text-sm font-medium">{t('Themen', 'Topics')}</legend>
      <div className="grid sm:grid-cols-2 sm:gap-x-4">
        {categories.map((c) => (
          <label key={c} className="flex min-h-11 cursor-pointer items-start gap-3 py-1.5 text-sm">
            <input type="checkbox" className="mt-0.5 size-5 shrink-0 accent-brand-600" checked={value.includes(c)} onChange={(e) => onChange(categories.filter((x) => (x === c ? e.target.checked : value.includes(x))))} />
            <span className="min-w-0">
              <span className="block font-medium">{categoryText(c, t)}</span>
              <span className="block text-stone-600 dark:text-stone-400">{hints[c]}</span>
            </span>
          </label>
        ))}
      </div>
      <p id={id} className={cx('mt-1 text-sm', value.length === 0 ? 'text-red-700 dark:text-red-300' : 'text-stone-600 dark:text-stone-400')}>
        {value.length === 0 ? t('Wähle mindestens ein Thema aus.', 'Select at least one topic.') : t('Testnachrichten kommen immer an.', 'Test messages always arrive.')}
      </p>
    </fieldset>
  )
}

function ChannelModal({ channel, onClose, onDone }: { channel: Channel | null; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [kind, setKind] = useState<Kind>(channel?.kind ?? 'ntfy')
  const [name, setName] = useState(channel?.name ?? '')
  const [minLevel, setMinLevel] = useState<Level>(channel?.minLevel ?? 'warning')
  const [topics, setTopics] = useState<Category[]>(channel?.categories?.length ? channel.categories : categories)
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
    const body: S['ChannelInput'] & { categories: Category[] } = { kind, name: name.trim(), minLevel, categories: topics, enabled, config, ...(secret ? { secret } : {}) }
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
          <Button variant="primary" busy={busy} disabled={name.trim() === '' || topics.length === 0} onClick={() => void save()}>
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
      <Topics value={topics} onChange={setTopics} />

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
  useEvents(['notification', 'ws.reconnected'], () => void log.reload())
  if (log.loading) return <Loading />
  if (log.error && !log.data) return <Alert tone="crit">{log.error}</Alert>
  const list = log.data?.notifications ?? []
  if (list.length === 0) return <Empty icon="check" title={t('Keine Meldungen', 'No messages')}>{t('Alles ruhig.', 'All quiet.')}</Empty>
  return (
    <Card>
      <ul className="divide-y divide-stone-200 dark:divide-stone-800">
        {list.map((n) => {
          const to = targetFor(n.source ?? '', n.title)
          return <li key={n.id} className="flex flex-col gap-1 py-3 sm:flex-row sm:items-start sm:gap-4">
            <span className="w-40 shrink-0 text-sm text-stone-500">{dateTime(n.at, lang)}</span>
            <span className="shrink-0">
              <Badge tone={levelTone(n.level)}>{levelText(n.level, t)}</Badge>
            </span>
            <span className="min-w-0">
              <span className="block font-medium">
                {n.level !== 'info' && to !== '/notifications'
                  ? <Link className="inline-flex min-h-9 items-center underline underline-offset-2 pointer-coarse:min-h-11" to={to}>{n.title}</Link>
                  : n.title}
              </span>
              <span className="block text-sm text-stone-600 dark:text-stone-400">{n.message}</span>
            </span>
          </li>
        })}
      </ul>
    </Card>
  )
}
