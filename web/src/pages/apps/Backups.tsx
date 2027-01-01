// Bereich „App-Daten“ im Programm „Sicherung“: Speicherort, Zeitplan (Uhrzeit,
// Aufbewahrung), Update-Schutz, Discord-Benachrichtigung und die vorhandenen Sicherungen mit
// Wiederherstellen/Löschen. Die Webhook-Adresse kommt nie zurück in die
// Oberfläche – sichtbar ist nur, ob eine gespeichert ist.
import { useId, useState, type ReactNode } from 'react'
import { api, enc, errorText, type S } from '../../api/client'
import { useApi } from '../../lib/useApi'
import { useEvents } from '../../lib/events'
import { usePrefs, type Lang } from '../../lib/prefs'
import { bytes, dateTime } from '../../lib/format'
import { Alert, Badge, Button, Card, cx, Empty, ErrorText, Field, IconButton, Input, Loading, Modal, Select, Toggle } from '../../components/ui'
import { Icon } from '../../components/icons'
import { JobProgress } from '../../components/JobProgress'
import { BackupBadges, BackupCheckButton, BackupCheckDialog, BackupCheckLine, useBackupChecks } from '../BackupProtection'
import { SourceField, TargetField, useBackupTargets, type Targets } from '../BackupTarget'
import { BackupPlanError } from '../BackupPlanError'
import type { T } from './form'

type App = S['App']
type Settings = S['BackupSettings']
type Info = S['AppBackupInfo']
type Picked = { b: Info; folder: string }
type Discord = Settings['discord']
type Form = Pick<Settings, 'revision' | 'enabled' | 'protectUpdates' | 'folder' | 'time' | 'keep' | 'stop' | 'apps' | 'discord'> & { webhook: string; dropWebhook: boolean }

const unixDate = (n: number | undefined, lang: Lang, tz?: string) => {
  if (!n) return '–'
  const d = new Date(n * 1000)
  if (tz) {
    try {
      return d.toLocaleString(lang === 'en' ? 'en-GB' : 'de-DE', { dateStyle: 'medium', timeStyle: 'short', timeZone: tz })
    } catch {
      /* unbekannte Zeitzone – Browserzeit nehmen */
    }
  }
  return dateTime(d.toISOString(), lang)
}
const formOf = (s: Settings): Form => ({ revision: s.revision, enabled: s.enabled, protectUpdates: s.protectUpdates, folder: s.folder, time: s.time, keep: s.keep, stop: s.stop, apps: s.apps ?? [], discord: s.discord, webhook: '', dropWebhook: false })
// Die Webhook-Eingabe zählt eigens, sie steht nie im gespeicherten Stand.
const samePlan = (a: Form, b: Form) => JSON.stringify({ ...a, webhook: '', dropWebhook: false }) === JSON.stringify({ ...b, webhook: '', dropWebhook: false })

export function Backups({ apps, onChanged }: { apps: App[]; onChanged: () => void }) {
  const { t, lang } = usePrefs()
  const settings = useApi<Settings>('/app-backups/settings')
  const targets = useBackupTargets()
  // Für die Liste geöffneter Ordner; ohne eigene Wahl der aus dem Zeitplan.
  const [path, setPath] = useState<string>()
  const folder = path ?? settings.data?.folder ?? ''
  const list = useApi<{ folder: string; backups: Info[] }>(folder ? `/app-backups?folder=${enc(folder)}` : null)
  useEvents(['backups', 'apps.changed', 'job', 'ws.reconnected'], (m) => {
    if (m.type === 'job' && (m.data as { state?: string } | undefined)?.state === 'running') return
    if (m.type === 'backups' || m.type === 'ws.reconnected') void settings.reload()
    void list.reload()
  })
  // Ein wieder eingehängtes Ziel soll auch die Liste zurückbringen.
  const refreshed: Targets = { ...targets, refresh: () => targets.refresh().then(list.reload) }

  if (settings.loading && !settings.data) return <Loading />
  if (settings.error && !settings.data)
    return (
      <Alert tone="crit">
        <p>{settings.error}</p>
        <Button size="sm" icon="refresh" onClick={() => void settings.reload()}>
          {t('Erneut versuchen', 'Try again')}
        </Button>
      </Alert>
    )
  const s = settings.data
  if (!s) return null

  return (
    <div className="grid gap-6 @4xl:grid-cols-[minmax(0,1fr)_20rem]">
      <div className="min-w-0 space-y-6">
        <ScheduleForm
          initial={s}
          apps={apps}
          targets={refreshed}
          onSaved={settings.set}
          t={t}
        />
        <BackupList
          s={s}
          apps={apps}
          folder={folder}
          source={<SourceField path={path} plan={s.folder} onChange={setPath} targets={targets} onRefresh={() => void refreshed.refresh()} />}
          list={list.data?.backups}
          loading={list.loading}
          error={list.error}
          reload={() => void list.reload()}
          onChanged={onChanged}
          t={t}
          lang={lang}
        />
      </div>
      <div className="min-w-0 space-y-6">
        <Status s={s} t={t} lang={lang} />
      </div>
    </div>
  )
}

/* ---------------------------------------------------------------- Zeitplan */

function ScheduleForm({ initial, apps, targets, onSaved, t }: { initial: Settings; apps: App[]; targets: Targets; onSaved: (s: Settings) => void; t: T }) {
  // base = der Stand, von dem die Eingaben ausgehen; f = was gerade im Formular steht.
  const [base, setBase] = useState<Form>(() => formOf(initial))
  const [f, setF] = useState<Form>(base)
  const [busy, setBusy] = useState<'' | 'save' | 'test' | 'run'>('')
  const [err, setErr] = useState<unknown>()
  const [msg, setMsg] = useState('')
  const [runFeedback, setRunFeedback] = useState(false)
  const ids = { time: useId(), keep: useId(), discord: useId(), hook: useId() }
  const set = (p: Partial<Form>) => {
    setF((o) => ({ ...o, ...p }))
    setMsg('')
  }

  const keepOk = Number.isInteger(f.keep) && f.keep >= 1 && f.keep <= 365
  const timeOk = /^([01]\d|2[0-3]):[0-5]\d$/.test(f.time)
  const hookTyped = f.webhook.trim()
  const hookOk = !hookTyped || /^https:\/\/(?:(?:ptb|canary)\.)?discord(?:app)?\.com\/api\/(?:v\d+\/)?webhooks\/\d+\/[\w-]+$/.test(hookTyped)
  const folderErr = (f.enabled || f.protectUpdates) && !f.folder.trim() ? t('Bitte einen Ordner wählen.', 'Please choose a folder.') : ''
  const valid = keepOk && timeOk && hookOk && !folderErr
  const dirty = !samePlan(base, f) || !!hookTyped || f.dropWebhook

  // Woanders geändert: Ohne eigene Eingaben gilt der neue Stand. Ein Entwurf
  // bleibt samt alter Revision stehen, sein Speichern lehnt der Server ab (409).
  const fresh = formOf(initial)
  if (!busy && !dirty && !samePlan(base, fresh)) {
    setBase(fresh)
    setF(fresh)
    setErr('')
  }

  const run = async (kind: 'save' | 'test' | 'run', fn: () => Promise<void>) => {
    setBusy(kind)
    setRunFeedback(kind === 'run')
    setErr('')
    setMsg('')
    try {
      await fn()
    } catch (e) {
      setErr(e)
    } finally {
      setBusy('')
    }
  }

  const save = () =>
    run('save', async () => {
      const body: Record<string, unknown> = { revision: f.revision, enabled: f.enabled, protectUpdates: f.protectUpdates, folder: f.folder, time: f.time, keep: f.keep, stop: f.stop, apps: f.apps, discord: f.discord }
      if (hookTyped) body.webhook = hookTyped
      else if (f.dropWebhook) body.webhook = ''
      const r = await api.put<Settings>('/app-backups/settings', body)
      // Während des Speicherns Geändertes bleibt stehen.
      setBase(formOf(r))
      setF((now) => (now === f ? formOf(r) : { ...now, revision: r.revision }))
      setMsg(t('Gespeichert.', 'Saved.'))
      onSaved(r)
    })

  const reload = () =>
    run('save', async () => {
      const current = await api.get<Settings>('/app-backups/settings')
      setBase(formOf(current))
      setF(formOf(current))
      onSaved(current)
    })

  const test = () =>
    run('test', async () => {
      await api.post('/app-backups/test-webhook', { webhook: hookTyped })
      setMsg(t('Testnachricht an Discord geschickt.', 'Test message sent to Discord.'))
    })

  const runNow = () =>
    run('run', async () => {
      await api.post('/app-backups/run')
      setMsg(t('Sicherung läuft – den Fortschritt siehst du unter „Status“.', 'Backup running – see the status for progress.'))
    })

  const toggleApp = (id: string) => set({ apps: f.apps.includes(id) ? f.apps.filter((a) => a !== id) : [...f.apps, id] })
  const known = new Set(apps.map((a) => a.id))
  const gone = f.apps.filter((id) => !known.has(id))
  const feedback = (
    <>
      <BackupPlanError error={err} reload={() => void reload()} />
      {msg && <Alert tone="ok">{msg}</Alert>}
    </>
  )

  return (
    <form
      className="space-y-6"
      onSubmit={(e) => {
        e.preventDefault()
        if (!busy && valid && dirty) void save()
      }}
    >
      <Card
        title={t('Speicherort', 'Storage location')}
        icon="storage"
        actions={
          <Button icon="backup" busy={busy === 'run'} disabled={!!busy || initial.running || !initial.folder || dirty} onClick={() => void runNow()} title={dirty ? t('Erst speichern', 'Save first') : undefined}>
            {t('Jetzt sichern', 'Back up now')}
          </Button>
        }
      >
        {runFeedback && feedback}
        {dirty ? (
          <p className="mb-3 text-sm">{t('Speichere deine Änderungen vor dem Start.', 'Save your changes before starting.')}</p>
        ) : initial.folder && (
          <p className="mb-3 text-sm">
            {f.apps.length ? t(`${f.apps.length} ausgewählt`, `${f.apps.length} selected`) : t('Alle installierten Apps', 'All installed apps')}
            {f.stop && t(' · Apps werden kurz angehalten', ' · Apps will pause briefly')}
          </p>
        )}
        <TargetField
          value={f.folder}
          onChange={(folder) => set({ folder })}
          targets={targets}
          error={folderErr}
          hint={t('Am besten ein Ordner auf einem anderen Speicher als die Apps.', 'Ideally a folder on a different storage than the apps.')}
          placeholder="/Speicher/Sicherung"
          pickTitle={t('Zielordner für Sicherungen', 'Target folder for backups')}
        />
      </Card>

      <Card title={t('Zeitplan', 'Schedule')} icon="backup">
        <div className="space-y-5">
          <Toggle
            checked={f.enabled}
            onChange={(v) => set({ enabled: v })}
            label={t('Jeden Tag automatisch sichern', 'Back up automatically every day')}
            hint={t('Gesichert werden Einstellungen und Daten der Apps. Ältere Sicherungen werden automatisch aufgeräumt.', 'App settings and data are backed up. Older backups are cleaned up automatically.')}
          />

          <div className="grid gap-4 @md:grid-cols-2">
            <Field label={t('Uhrzeit', 'Time')} htmlFor={ids.time} error={timeOk ? '' : t('Bitte eine Uhrzeit angeben.', 'Please enter a time.')} hint={t(`Zeitzone: ${initial.timezone}`, `Time zone: ${initial.timezone}`)}>
              <Input id={ids.time} type="time" required value={f.time} onChange={(e) => set({ time: e.target.value })} />
            </Field>
            <Field label={t('Aufbewahren', 'Keep')} htmlFor={ids.keep} error={keepOk ? '' : t('Zwischen 1 und 365.', 'Between 1 and 365.')} hint={t('Sicherungen je App, die neuesten bleiben.', 'Backups per app, the newest stay.')}>
              <Input id={ids.keep} type="number" inputMode="numeric" min={1} max={365} value={Number.isNaN(f.keep) ? '' : f.keep} onChange={(e) => set({ keep: e.target.valueAsNumber })} />
            </Field>
          </div>

          <Toggle
            checked={f.stop}
            onChange={(v) => set({ stop: v })}
            label={t('Apps während der Sicherung kurz anhalten', 'Pause apps during the backup')}
            hint={t('Empfohlen für Apps mit Datenbank – so bleibt die Sicherung stimmig. Danach laufen sie wieder.', 'Recommended for apps with a database to keep the backup consistent. They start again afterwards.')}
          />

          <fieldset className="space-y-2">
            <legend className="text-sm font-medium">{t('Welche Apps?', 'Which apps?')}</legend>
            <p className="text-xs text-stone-500 dark:text-stone-400">{f.apps.length === 0 ? t('Keine Auswahl – alle installierten Apps werden gesichert.', 'Nothing selected – all installed apps are backed up.') : t(`${f.apps.length} ausgewählt`, `${f.apps.length} selected`)}</p>
            {apps.length === 0 ? (
              <p className="text-sm text-stone-500">{t('Noch keine Apps installiert.', 'No apps installed yet.')}</p>
            ) : (
              <ul className="grid grid-cols-[repeat(auto-fill,minmax(11rem,1fr))] gap-2">
                {apps.map((a) => (
                  <li key={a.id}>
                    <label className="flex min-h-11 cursor-pointer items-center gap-3 rounded-md px-3 py-2 ring-1 ring-stone-200 hover:bg-stone-50 has-checked:ring-brand-500/60 dark:ring-ora-purple/20 dark:hover:bg-ora-purple/8 dark:has-checked:ring-brand-500/60">
                      <input type="checkbox" className="size-4 accent-brand-600" checked={f.apps.includes(a.id)} onChange={() => toggleApp(a.id)} />
                      <span className="min-w-0 truncate text-sm">{a.name}</span>
                    </label>
                  </li>
                ))}
              </ul>
            )}
            {gone.length > 0 && (
              <p className="text-xs text-amber-700 dark:text-amber-300">
                {t(`Nicht mehr installiert: ${gone.join(', ')}`, `No longer installed: ${gone.join(', ')}`)}{' '}
                <button type="button" className="underline" onClick={() => set({ apps: f.apps.filter((id) => known.has(id)) })}>
                  {t('Entfernen', 'Remove')}
                </button>
              </p>
            )}
          </fieldset>
        </div>
      </Card>

      <details className="space-y-3">
        <summary className="cursor-pointer rounded-md py-3 text-sm font-medium">
          {t('Update-Schutz und Discord', 'Update protection and Discord')}
          {f.protectUpdates && <span className="ml-2 text-xs">{t('Update-Schutz aktiv', 'Update protection on')}</span>}
          {!hookOk && <span className="ml-2 text-xs text-red-700 dark:text-red-400">{t('Webhook prüfen', 'Check webhook')}</span>}
        </summary>
        <Card title={t('Update-Schutz', 'Update protection')} icon="shield">
          <div className="space-y-3">
            <Toggle
              checked={f.protectUpdates}
              onChange={(v) => set({ protectUpdates: v })}
              label={t('Vor jedem App-Update sichern', 'Back up before every app update')}
              hint={t(
                'Gilt für manuelle und automatische Updates, auch ohne Zeitplan. Laufende Apps werden dafür kurz angehalten. Klappt die Sicherung nicht, wird nicht aktualisiert.',
                'Applies to manual and automatic updates, even without a schedule. Running apps are paused briefly. If the backup fails, the app is not updated.',
              )}
            />
            <p className="text-xs text-stone-500 dark:text-stone-400">
              {t('Nach erfolgreichem Update bleiben je App 3 Schutzsicherungen, unabhängig von „Aufbewahren“. Zurück geht es über „Vorhandene Sicherungen“.', 'After a successful update, 3 protection backups per app are kept, regardless of “Keep”. Use “Existing backups” to go back.')}
            </p>
            {f.protectUpdates && folderErr && <p className="text-xs font-medium text-red-700 dark:text-red-400">{t('Wähle dafür oben einen Speicherort.', 'Choose a storage location above first.')}</p>}
          </div>
        </Card>

        <Card title={t('Discord-Benachrichtigung', 'Discord notification')} icon="bell">
          <div className="space-y-4">
            <div className="grid gap-4 @md:grid-cols-2">
              <Field label={t('Nachricht schicken', 'Send message')} htmlFor={ids.discord}>
                <Select id={ids.discord} value={f.discord} onChange={(e) => set({ discord: e.target.value as Discord })}>
                  <option value="always">{t('Nach jeder Sicherung', 'After every backup')}</option>
                  <option value="errors">{t('Nur bei Fehlern', 'Only on errors')}</option>
                  <option value="off">{t('Nie', 'Never')}</option>
                </Select>
              </Field>
              <div className="flex items-end">
                {initial.hasWebhook && !f.dropWebhook ? (
                  <Badge tone="ok">
                    <Icon name="check" className="size-3.5" />
                    {t('Webhook gespeichert', 'Webhook saved')}
                  </Badge>
                ) : f.dropWebhook ? (
                  <Badge tone="warn">{t('Wird beim Speichern entfernt', 'Removed on save')}</Badge>
                ) : (
                  <Badge>{t('Kein Webhook', 'No webhook')}</Badge>
                )}
              </div>
            </div>
            <Field
              label={t('Webhook-Adresse', 'Webhook URL')}
              htmlFor={ids.hook}
              error={hookOk ? '' : t('Das ist keine Discord-Webhook-Adresse (https://discord.com/api/webhooks/…).', 'This is not a Discord webhook URL (https://discord.com/api/webhooks/…).')}
              hint={t('In Discord: Kanal bearbeiten → Integrationen → Webhooks → Webhook-URL kopieren. Die Adresse wird verschlüsselt gespeichert und nicht mehr angezeigt.', 'In Discord: Edit channel → Integrations → Webhooks → Copy webhook URL. It is stored encrypted and never shown again.')}
            >
              <Input
                id={ids.hook}
                type="password"
                autoComplete="off"
                spellCheck={false}
                placeholder={initial.hasWebhook && !f.dropWebhook ? t('Gespeichert – leer lassen zum Behalten', 'Saved – leave empty to keep') : 'https://discord.com/api/webhooks/…'}
                value={f.webhook}
                onChange={(e) => set({ webhook: e.target.value, dropWebhook: false })}
              />
            </Field>
            <div className="flex flex-wrap gap-2">
              <Button icon="bell" busy={busy === 'test'} disabled={!!busy || !hookOk || (!hookTyped && (!initial.hasWebhook || f.dropWebhook))} onClick={() => void test()}>
                {t('Test senden', 'Send test')}
              </Button>
              {initial.hasWebhook && !f.dropWebhook && (
                <Button variant="ghost" icon="trash" onClick={() => set({ dropWebhook: true, webhook: '' })}>
                  {t('Webhook entfernen', 'Remove webhook')}
                </Button>
              )}
            </div>
          </div>
        </Card>
      </details>

      <div className="space-y-3">
        {!runFeedback && feedback}
        <div className="flex flex-col @md:flex-row @md:justify-end">
          <Button type="submit" variant="primary" icon="check" busy={busy === 'save'} disabled={!!busy || !valid || !dirty}>
            {t('Speichern', 'Save')}
          </Button>
        </div>
      </div>
    </form>
  )
}

/* ---------------------------------------------------------------- Status */

function Status({ s, t, lang }: { s: Settings; t: T; lang: Lang }) {
  const last = s.last
  return (
    <Card title={t('Status', 'Status')} icon="info">
      <dl className="space-y-3 text-sm">
        <div>
          <dt className="text-xs text-stone-500 dark:text-stone-400">{t('Gerade', 'Now')}</dt>
          <dd className="mt-0.5">
            {s.running ? (
              <span className="inline-flex items-center gap-2 font-medium text-brand-600 dark:text-brand-400">
                <span className="size-2 animate-pulse rounded-full bg-current" aria-hidden="true" />
                {t('Sicherung läuft …', 'Backup running …')}
              </span>
            ) : (
              t('Bereit', 'Idle')
            )}
          </dd>
        </div>
        <div>
          <dt className="text-xs text-stone-500 dark:text-stone-400">{t('Nächste Sicherung', 'Next backup')}</dt>
          <dd className="mt-0.5 font-medium">{s.enabled && s.nextRun ? unixDate(s.nextRun, lang, s.timezone) : t('Keine geplant', 'None scheduled')}</dd>
        </div>
        <div>
          <dt className="text-xs text-stone-500 dark:text-stone-400">{t('Letzte Sicherung', 'Last backup')}</dt>
          <dd className="mt-0.5">
            {!last?.lastRun ? (
              t('Noch keine', 'None yet')
            ) : (
              <div className="space-y-2">
                <p className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{unixDate(last.lastRun, lang, s.timezone)}</span>
                  {last.error || (last.failed ?? 0) > 0 ? <Badge tone="crit">{t('Mit Fehlern', 'With errors')}</Badge> : <Badge tone="ok">{t('Erfolgreich', 'Successful')}</Badge>}
                  <Badge>{last.scheduled ? t('geplant', 'scheduled') : t('von Hand', 'manual')}</Badge>
                </p>
                <p className="text-xs text-stone-500 dark:text-stone-400">
                  {t(`${last.ok ?? 0} gesichert · ${last.failed ?? 0} fehlgeschlagen · ${last.pruned ?? 0} alte entfernt`, `${last.ok ?? 0} saved · ${last.failed ?? 0} failed · ${last.pruned ?? 0} old removed`)}
                </p>
                {last.error && <p className="text-xs text-red-700 dark:text-red-300">{last.error}</p>}
                {(last.items?.length ?? 0) > 0 && (
                  <ul className="space-y-1.5">
                    {last.items!.map((it, i) => (
                      <li key={(it.app ?? '') + i} className="flex items-start gap-2 text-xs">
                        <Icon name={it.ok ? 'check' : 'alert'} className={cx('mt-0.5 size-3.5 shrink-0', it.ok ? 'text-emerald-600 dark:text-emerald-400' : 'text-red-700 dark:text-red-400')} />
                        <span className="min-w-0">
                          <span className="font-medium">{it.name || it.app}</span>
                          {it.ok ? <span className="text-stone-500 dark:text-stone-400"> · {bytes(it.size, lang)}</span> : <span className="block break-words text-red-700 dark:text-red-300">{it.error}</span>}
                        </span>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            )}
          </dd>
        </div>
      </dl>
    </Card>
  )
}

/* ---------------------------------------------------------------- Liste */

function BackupList({
  s,
  apps,
  folder,
  source,
  list,
  loading,
  error,
  reload,
  onChanged,
  t,
  lang,
}: {
  s: Settings
  apps: App[]
  folder: string
  source: ReactNode
  list?: Info[]
  loading: boolean
  error: string
  reload: () => void
  onChanged: () => void
  t: T
  lang: Lang
}) {
  // Der Ordner gehört zur Auswahl: Ein offener Dialog darf nicht auf einen anderen umspringen.
  const [restore, setRestore] = useState<Picked | null>(null)
  const [remove, setRemove] = useState<Picked | null>(null)
  const [check, setCheck] = useState<Picked | null>(null)
  const checks = useBackupChecks()
  const sorted = [...(list ?? [])].sort((a, b) => a.name.localeCompare(b.name) || b.createdAt.localeCompare(a.createdAt))

  return (
    <Card title={t('Vorhandene Sicherungen', 'Existing backups')} icon="download">
      <div className="mb-4">{source}</div>
      {!folder ? (
        <Empty icon="folder" title={t('Noch kein Speicherort', 'No storage location yet')}>
          {t('Lege oben einen Speicherort fest und speichere, oder öffne hier vorhandene Sicherungen.', 'Set and save a storage location above, or open existing backups here.')}
        </Empty>
      ) : loading && !list ? (
        <Loading />
      ) : error ? (
        <Alert tone="crit">{error}</Alert>
      ) : sorted.length === 0 ? (
        <Empty icon="backup" title={folder === s.folder ? t('Noch keine Sicherungen', 'No backups yet') : t('Keine App-Sicherungen gefunden', 'No app backups found')}>
          {folder === s.folder && t('Mit „Jetzt sichern“ legst du sofort eine an.', 'Use “Back up now” to create one right away.')}
        </Empty>
      ) : (
        <ul className="divide-y divide-stone-200 dark:divide-ora-purple/15">
          {sorted.map((b) => (
            <li key={b.file} className="flex flex-wrap items-center gap-x-3 gap-y-2 py-3 first:pt-0 last:pb-0">
              <div className="min-w-0 flex-1 basis-48">
                <p className="flex flex-wrap items-center gap-2">
                  <span className="truncate font-medium">{b.name}</span>
                  {b.version && <span className="text-xs text-stone-500 dark:text-stone-400">{b.version}</span>}
                  {!b.installed && <Badge tone="info">{t('nicht installiert', 'not installed')}</Badge>}
                  {b.updateProtection && (
                    <Badge tone="ok">
                      <Icon name="shield" className="size-3.5" />
                      {t('Vor Update', 'Before update')}
                    </Badge>
                  )}
                  {b.custom && <Badge>{t('eigene App', 'custom app')}</Badge>}
                  <BackupBadges backup={b} />
                </p>
                <p className="mt-0.5 text-xs text-stone-500 dark:text-stone-400">
                  {dateTime(b.createdAt, lang)} · {bytes(b.size, lang)}
                  {b.hasData === false && !b.problem && ` · ${t('ohne Daten', 'without data')}`}
                </p>
                <BackupCheckLine kind="app" folder={folder} backup={b} checks={checks} />
              </div>
              <div className="flex shrink-0 items-center gap-1">
                <Button size="sm" icon="undo" disabled={s.running || !!b.problem} onClick={() => setRestore({ b, folder })}>
                  {t('Wiederherstellen', 'Restore')}
                </Button>
                <BackupCheckButton name={b.name} date={b.createdAt} disabled={b.problem === 'backup_key_missing'} onClick={() => setCheck({ b, folder })} />
                <IconButton icon="trash" label={t(`Sicherung von ${b.name} löschen`, `Delete backup of ${b.name}`)} className="hover:text-red-700! dark:hover:text-red-400!" onClick={() => setRemove({ b, folder })} />
              </div>
            </li>
          ))}
        </ul>
      )}

      {restore && (
        <RestoreModal
          {...restore}
          autoUpdate={!!apps.find((a) => a.id === restore.b.app)?.autoUpdate}
          onClose={() => setRestore(null)}
          onDone={() => {
            reload()
            onChanged()
          }}
          t={t}
          lang={lang}
        />
      )}
      {check && <BackupCheckDialog kind="app" folder={check.folder} file={check.b.file} name={check.b.name} checks={checks} onClose={() => setCheck(null)} />}
      {remove && (
        <DeleteModal
          {...remove}
          onClose={() => setRemove(null)}
          onDone={() => {
            setRemove(null)
            reload()
          }}
          t={t}
          lang={lang}
        />
      )}
    </Card>
  )
}

export function RestoreModal({ b, folder, autoUpdate, onClose, onDone, t, lang }: Picked & { autoUpdate: boolean; onClose: () => void; onDone: () => void; t: T; lang: Lang }) {
  const [job, setJob] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [finished, setFinished] = useState(false)
  const start = async () => {
    setBusy(true)
    setErr('')
    try {
      const r = await api.post<{ jobId: string }>('/app-backups/restore', { folder, file: b.file })
      setJob(r.jobId)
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
      title={t(`${b.name} wiederherstellen`, `Restore ${b.name}`)}
      footer={
        job ? (
          <Button variant={finished ? 'primary' : 'secondary'} onClick={onClose}>
            {finished ? t('Fertig', 'Done') : t('Im Hintergrund weiter', 'Continue in background')}
          </Button>
        ) : (
          <>
            <Button variant="ghost" disabled={busy} onClick={onClose}>
              {t('Abbrechen', 'Cancel')}
            </Button>
            <Button variant="primary" icon="undo" busy={busy} onClick={() => void start()}>
              {t('Wiederherstellen', 'Restore')}
            </Button>
          </>
        )
      }
    >
      {job ? (
        <JobProgress
          jobId={job}
          onDone={() => {
            setFinished(true)
            onDone()
          }}
        />
      ) : (
        <>
          {b.updateProtection && <p>{t('Diese Sicherung entstand direkt vor einem Update.', 'This backup was made right before an update.')}</p>}
          <p>
            {b.installed
              ? t(
                  `Einstellungen und Daten von ${b.name} werden durch den Stand vom ${dateTime(b.createdAt, lang)} ersetzt. Alles, was danach geändert wurde, geht verloren.`,
                  `Settings and data of ${b.name} are replaced with the state from ${dateTime(b.createdAt, lang)}. Everything changed since then is lost.`,
                )
              : t(`${b.name} wird mit dem Stand vom ${dateTime(b.createdAt, lang)} neu eingerichtet.`, `${b.name} is set up again with the state from ${dateTime(b.createdAt, lang)}.`)}
          </p>
          {b.installed && <Alert tone="warn">{t('Die App wird dafür kurz angehalten. Schlägt etwas fehl, kommt der vorherige Stand automatisch zurück.', 'The app is paused for this. If anything fails, the previous state is restored automatically.')}</Alert>}
          {b.updateProtection && autoUpdate && (
            <Alert tone="warn">{t('Automatische Updates sind für diese App an. Schalte sie aus, sonst kann das Update gleich wieder installiert werden.', 'Automatic updates are on for this app. Turn them off, or the update may be installed again right away.')}</Alert>
          )}
          <ErrorText error={err} />
        </>
      )}
    </Modal>
  )
}

function DeleteModal({ b, folder, onClose, onDone, t, lang }: Picked & { onClose: () => void; onDone: () => void; t: T; lang: Lang }) {
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const del = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.del(`/app-backups?folder=${enc(folder)}&file=${enc(b.file)}`)
      onDone()
    } catch (e) {
      setErr(errorText(e))
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t('Sicherung löschen?', 'Delete backup?')}
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {t('Abbrechen', 'Cancel')}
          </Button>
          <Button variant="danger" icon="trash" busy={busy} onClick={() => void del()}>
            {t('Löschen', 'Delete')}
          </Button>
        </>
      }
    >
      <p>{t(`Die Sicherung von ${b.name} vom ${dateTime(b.createdAt, lang)} wird endgültig gelöscht.`, `The backup of ${b.name} from ${dateTime(b.createdAt, lang)} is deleted permanently.`)}</p>
      <p className="font-mono text-xs break-all text-stone-500 dark:text-stone-400">{b.file}</p>
      <ErrorText error={err} />
    </Modal>
  )
}
