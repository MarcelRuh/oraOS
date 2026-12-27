// „Updates und Schutz“ einer App: Zeitplan für automatische Updates, Warnungen
// bei hohem Verbrauch, Rückkehr nach einem missglückten Update sowie Sichern und
// Zurückholen einer früheren Version über den vorhandenen Update-Schutz.
import { useId, useState } from 'react'
import { api, enc, errorText, type S } from '../../api/client'
import { type AppCare, CARE_DEFAULT, careAdvice, careBody, careStatus, DAYS, sameCare, validTime } from '../../lib/appCare'
import { bytes, cpuUsage, dateTime, ramUsage } from '../../lib/format'
import { usePrefs } from '../../lib/prefs'
import { Link } from '../../lib/router'
import { useApi } from '../../lib/useApi'
import { useAppUsage } from '../../lib/useAppUsage'
import { Alert, Badge, Button, cx, ErrorText, Field, Input, Loading, Modal, Select, TextField, Toggle } from '../../components/ui'
import { BackupBadges } from '../BackupProtection'
import { RestoreModal } from './Backups'
import { limitText, parseLimit } from './limitFields'

type App = S['App']
type Info = S['AppBackupInfo']

const EVERY_DAY = [1, 2, 3, 4, 5, 6, 7]
// Wie der Server; kleinere Zahlen als hier wären ständig überschritten.
const MAX_CPU = 100_000
const MAX_RAM = 1 << 30
const SHOWN_BACKUPS = 4
// Der 1. Januar 2024 war ein Montag.
const dayName = (i: number, lang: string) => new Date(Date.UTC(2024, 0, 1 + i)).toLocaleDateString(lang, { weekday: 'long', timeZone: 'UTC' })

export function CareModal({
  app,
  autoBusy,
  onAutoUpdate,
  onLimits,
  onClose,
  onChanged,
}: {
  app: App
  autoBusy: boolean
  onAutoUpdate: () => void
  onLimits: (suggest?: number) => void
  onClose: () => void
  onChanged: () => void
}) {
  const { t, lang } = usePrefs()
  const ids = { mode: useId(), time: useId(), days: useId() }
  const [saved] = useState<AppCare>(() => careBody(app.care ?? CARE_DEFAULT))
  const [fixed, setFixed] = useState(saved.time !== '')
  const [time, setTime] = useState(saved.time || '03:30')
  const [days, setDays] = useState(saved.days.length ? saved.days : EVERY_DAY)
  const [cpu, setCpu] = useState(limitText(saved.cpu))
  const [ram, setRam] = useState(limitText(saved.ramMiB))
  const [rollback, setRollback] = useState(saved.rollback)
  const [autoRestart, setAutoRestart] = useState(saved.autoRestart)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const plan = useApi<S['BackupSettings']>('/app-backups/settings')
  const usage = useAppUsage(true).items?.find((x) => x.id === app.id)

  const cpuLimit = parseLimit(cpu, 1, MAX_CPU)
  const ramMiB = parseLimit(ram, 1, MAX_RAM)
  const timeOk = !fixed || (time !== '' && validTime(time))
  const valid = timeOk && days.length > 0 && cpuLimit !== null && ramMiB !== null
  const next = valid ? careBody({ time: fixed ? time : '', days, cpu: cpuLimit, ramMiB, rollback, autoRestart }) : undefined
  const guarded = !!plan.data?.protectUpdates && !!plan.data.folder

  const save = async () => {
    if (!next || busy) return
    setBusy(true)
    setErr('')
    try {
      await api.put(`/apps/${enc(app.id)}/care`, next)
      onChanged()
      onClose()
    } catch (e) {
      setErr(errorText(e))
      setBusy(false)
    }
  }

  const status = careStatus(app.care?.status, t)
  const advice = careAdvice({ care: app.care, limits: app.limits, usage, containers: app.containers.length })
  const whole = t('Bitte eine ganze Zahl eingeben.', 'Please enter a whole number.')

  return (
    <Modal
      open
      wide
      onClose={onClose}
      closeDisabled={busy}
      title={t(`Updates und Schutz: ${app.name}`, `Updates and protection: ${app.name}`)}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>
            {t('Abbrechen', 'Cancel')}
          </Button>
          <Button variant="primary" busy={busy} disabled={!next || sameCare(next, saved)} onClick={() => void save()}>
            {t('Speichern', 'Save')}
          </Button>
        </>
      }
    >
      <div className="@container space-y-6">
        {(status || usage) && (
          <p className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-sm text-stone-600 dark:text-stone-400">
            {status && <Badge tone={status.tone}>{status.text}</Badge>}
            {status && app.care?.checkedAt ? <span>{t('geprüft', 'checked')} {dateTime(new Date(app.care.checkedAt * 1000).toISOString(), lang)}</span> : null}
            {usage && (
              <span>
                {t('Gerade', 'Now')}: CPU {cpuUsage(usage.cpuPercent, lang)} · RAM {ramUsage(usage.memoryBytes, lang, usage.memoryEstimated)}
              </span>
            )}
          </p>
        )}

        <Group title={t('Automatische Updates', 'Automatic updates')}>
          {!app.autoUpdate && (
            <Alert>
              <p>{t('Automatische Updates sind für diese App aus. Der Zeitplan gilt, sobald du sie einschaltest.', 'Automatic updates are off for this app. The schedule applies once you turn them on.')}</p>
              <Button size="sm" className="mt-2" busy={autoBusy} disabled={app.busy} onClick={onAutoUpdate}>
                {t('Automatische Updates einschalten', 'Turn on automatic updates')}
              </Button>
            </Alert>
          )}
          <div className="grid gap-4 @md:grid-cols-2">
            <Field label={t('Zeitpunkt', 'When')} htmlFor={ids.mode}>
              <Select id={ids.mode} disabled={busy} value={fixed ? 'time' : 'check'} onChange={(e) => setFixed(e.target.value === 'time')}>
                <option value="check">{t('Bei der täglichen Prüfung', 'During the daily check')}</option>
                <option value="time">{t('Zu einer festen Uhrzeit', 'At a fixed time')}</option>
              </Select>
            </Field>
            {fixed && (
              <Field
                label={t('Uhrzeit', 'Time')}
                htmlFor={ids.time}
                hint={plan.data?.timezone ? t(`Serverzeit (${plan.data.timezone})`, `Server time (${plan.data.timezone})`) : t('Serverzeit', 'Server time')}
                error={timeOk ? undefined : t('Bitte eine Uhrzeit wählen.', 'Please choose a time.')}
              >
                <Input id={ids.time} type="time" disabled={busy} value={time} aria-invalid={!timeOk} onChange={(e) => setTime(e.target.value)} />
              </Field>
            )}
          </div>
          <fieldset disabled={busy} aria-describedby={days.length ? undefined : ids.days}>
            <legend className="mb-1.5 text-sm font-medium">{t('Wochentage', 'Weekdays')}</legend>
            <div className="flex flex-wrap gap-1.5">
              {DAYS.map(([de, en], i) => {
                const d = i + 1
                const on = days.includes(d)
                return (
                  <label
                    key={d}
                    className={cx(
                      'inline-flex min-h-9 min-w-11 cursor-pointer items-center justify-center rounded-md px-2.5 text-sm font-medium ring-1 has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-brand-500 pointer-coarse:min-h-11',
                      on ? 'bg-ora-purple text-white ring-ora-purple' : 'text-stone-700 ring-stone-300 hover:bg-stone-100 dark:text-stone-300 dark:ring-white/15 dark:hover:bg-white/[0.06]',
                    )}
                  >
                    <input type="checkbox" className="sr-only" aria-label={dayName(i, lang)} checked={on} onChange={() => setDays((x) => (on ? x.filter((v) => v !== d) : [...x, d]))} />
                    {t(de, en)}
                  </label>
                )
              })}
            </div>
            {days.length === 0 && (
              <p id={ids.days} role="alert" className="mt-1.5 text-xs font-medium text-red-600 dark:text-red-400">
                {t('Wähle mindestens einen Tag.', 'Choose at least one day.')}
              </p>
            )}
          </fieldset>
        </Group>

        <Group title={t('Warnung bei hohem Verbrauch', 'Warn about high usage')} hint={t('Du bekommst eine Nachricht, wenn ein Wert 3 Minuten lang überschritten bleibt. Leer = aus. Die App läuft dabei weiter.', 'You get a notification when a value stays exceeded for 3 minutes. Empty = off. The app keeps running.')}>
          <div className="grid gap-4 @md:grid-cols-2">
            <TextField
              label={t('CPU ab (%)', 'CPU from (%)')}
              inputMode="numeric"
              autoComplete="off"
              disabled={busy}
              value={cpu}
              placeholder={t('aus', 'off')}
              hint={t('100 % ist ein voller Kern, 200 % sind zwei.', '100% is one full core, 200% is two.')}
              error={cpuLimit === null ? whole : undefined}
              onChange={(e) => setCpu(e.target.value)}
            />
            <TextField
              label={t('RAM ab (MiB)', 'RAM from (MiB)')}
              inputMode="numeric"
              autoComplete="off"
              disabled={busy}
              value={ram}
              placeholder={t('aus', 'off')}
              hint={app.care?.ramTotalMiB ? t(`Der Server hat ${app.care.ramTotalMiB} MiB. 1024 MiB = 1 GiB.`, `The server has ${app.care.ramTotalMiB} MiB. 1024 MiB = 1 GiB.`) : '1024 MiB = 1 GiB'}
              error={ramMiB === null ? whole : undefined}
              onChange={(e) => setRam(e.target.value)}
            />
          </div>
        </Group>

        {advice.length > 0 && (
          <Group title={t('Empfehlungen für dieses Gerät', 'Recommendations for this device')}>
            <ul className="space-y-2">
              {advice.map((x) => (
                <li key={x.id}>
                  <Alert tone={x.tone}>
                    <p>{t(x.de, x.en)}</p>
                    {x.id !== 'pi' && x.id !== 'heavy' && (
                      <Button size="sm" className="mt-2" disabled={busy || app.busy} onClick={() => onLimits(x.memoryMiB)}>
                        {x.memoryMiB ? t(`Grenze auf ${x.memoryMiB} MiB setzen …`, `Set limit to ${x.memoryMiB} MiB …`) : t('Grenzen ändern …', 'Change limits …')}
                      </Button>
                    )}
                  </Alert>
                </li>
              ))}
            </ul>
          </Group>
        )}

        <Group title={t('Wenn die App nicht mehr antwortet', 'When the app stops responding')}>
          <Toggle
            checked={autoRestart}
            disabled={busy}
            onChange={setAutoRestart}
            label={t('Nicht erreichbare App automatisch neu starten', 'Restart an unreachable app automatically')}
            hint={t(
              'Ist die App mindestens 3 Minuten durchgehend nicht erreichbar oder meldet sie sich als gestört, startet oraOS sie neu. Das geschieht höchstens zweimal pro Stunde mit mindestens 10 Minuten Abstand. Gestoppte Apps bleiben aus.',
              'If the app is unreachable or reports itself unhealthy for at least 3 minutes without a break, oraOS restarts it at most twice an hour, at least 10 minutes apart. Stopped apps stay off.',
            )}
          />
          <p className="text-xs text-stone-600 dark:text-stone-400">
            {t('Sind beide Neustartoptionen aktiv, gilt für laufende Container diese Regel. „Bei Störung neu starten“ kümmert sich weiterhin um abgestürzte Container.', 'When both options are on, this rule applies to running containers. “Restart on failure” still handles crashed containers.')}
          </p>
        </Group>

        <Group title={t('Rückkehr nach einem Update', 'Going back after an update')} hint={t('Nach einem Update prüft oraOS die Container und, wenn möglich, den lokalen Anschluss. Bleibt die Prüfung fünf Minuten lang erfolglos, meldet oraOS das Problem.', 'After an update, oraOS checks the containers and the local port when available. It reports a problem if the check has not passed after five minutes.')}>
          {plan.loading && !plan.data ? (
            <Loading />
          ) : (
            <>
              <ErrorText error={plan.data ? '' : plan.error} />
              {plan.data && !guarded && (
                <Alert tone="warn" title={t('Der Update-Schutz ist nicht eingerichtet', 'Update protection is not set up')}>
                  <p>{t('Ohne Sicherung vor dem Update gibt es keine vorherige Version, zu der die App zurückkehren kann.', 'Without a backup before the update there is no previous version the app can return to.')}</p>
                  <SetupLink>{t('Unter „Sicherung“ einrichten', 'Set up under “Backup”')}</SetupLink>
                </Alert>
              )}
              <Toggle
                checked={rollback}
                disabled={busy || (!guarded && !rollback)}
                onChange={setRollback}
                label={t('Startet die App nach einem Update nicht, automatisch zurückkehren', 'If the app does not start after an update, go back automatically')}
                hint={t('oraOS spielt dann die Sicherung von direkt vor dem Update ein und meldet das.', 'oraOS then restores the backup made right before the update and notifies you.')}
              />
              {rollback && (
                <Alert tone="warn">
                  {t(
                    'Dabei werden auch die App-Daten auf den Stand vor dem Update zurückgesetzt. Was seitdem in der App geändert wurde, geht verloren.',
                    'This also resets the app data to the state before the update. Anything changed in the app since then is lost.',
                  )}
                </Alert>
              )}
            </>
          )}
          {plan.data && <Versions app={app} plan={plan.data} onChanged={onChanged} />}
        </Group>
        <ErrorText error={err} reveal />
      </div>
    </Modal>
  )
}

function Group({ title, hint, children }: { title: string; hint?: string; children: React.ReactNode }) {
  const id = useId()
  return (
    <section aria-labelledby={id} className="space-y-3">
      <div>
        <h3 id={id} className="font-semibold">
          {title}
        </h3>
        {hint && <p className="text-xs text-stone-600 dark:text-stone-400">{hint}</p>}
      </div>
      {children}
    </section>
  )
}

function SetupLink({ children }: { children: React.ReactNode }) {
  return (
    <Link to="/backup" className="mt-1 inline-flex min-h-9 items-center font-medium underline underline-offset-2 pointer-coarse:min-h-11">
      {children}
    </Link>
  )
}

/** Sichern von Hand und die letzten Stände dieser App. */
function Versions({ app, plan, onChanged }: { app: App; plan: S['BackupSettings']; onChanged: () => void }) {
  const { t, lang } = usePrefs()
  const { folder } = plan
  const list = useApi<{ folder: string; backups: Info[] }>(folder ? `/app-backups?folder=${enc(folder)}` : null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [made, setMade] = useState<S['AppBackupResult']>()
  const [restore, setRestore] = useState<Info | null>(null)
  if (!folder) return null

  const backup = async () => {
    setBusy(true)
    setErr('')
    setMade(undefined)
    try {
      setMade(await api.post<S['AppBackupResult']>(`/apps/${enc(app.id)}/backup`, { folder, stop: plan.stop }))
      void list.reload()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const own = (list.data?.backups ?? []).filter((b) => b.app === app.id).sort((a, b) => b.createdAt.localeCompare(a.createdAt))

  return (
    <div className="space-y-3 rounded-xl p-4 ring-1 ring-stone-200 dark:ring-white/10" data-versions="">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4 className="text-sm font-medium">{t('Vorherige Versionen', 'Previous versions')}</h4>
        <Button size="sm" icon="backup" busy={busy} disabled={app.busy || plan.running} onClick={() => void backup()}>
          {t('Jetzt sichern', 'Back up now')}
        </Button>
      </div>
      {busy && <p role="status" className="text-xs text-stone-600 dark:text-stone-400">{plan.stop ? t('Die App wird für die Sicherung kurz angehalten. Das kann einige Minuten dauern.', 'The app is paused briefly for the backup. This may take a few minutes.') : t('Die Sicherung läuft. Das kann einige Minuten dauern.', 'The backup is running. This may take a few minutes.')}</p>}
      {plan.running && <p className="text-xs text-stone-600 dark:text-stone-400">{t('Der Sicherungsplan läuft gerade.', 'The scheduled backup is running right now.')}</p>}
      {made && (
        <Alert tone={made.warnings?.length ? 'warn' : 'ok'} title={t('Sicherung gespeichert', 'Backup saved')}>
          <p className="break-all">
            {made.file} · {bytes(made.size, lang)}
          </p>
          {made.warnings?.map((w) => <p key={w}>{w}</p>)}
        </Alert>
      )}
      <ErrorText error={err || (list.data ? '' : list.error)} />
      {list.loading && !list.data ? (
        <Loading />
      ) : list.data && own.length === 0 ? (
        <p className="text-sm text-stone-600 dark:text-stone-400">{t('Für diese App gibt es am Sicherungsort noch keine Sicherung.', 'There is no backup of this app at the backup location yet.')}</p>
      ) : (
        <ul className="divide-y divide-stone-200 dark:divide-white/10">
          {own.slice(0, SHOWN_BACKUPS).map((b) => (
            <li key={b.file} className="flex flex-wrap items-center gap-x-3 gap-y-2 py-2.5 first:pt-0 last:pb-0">
              <div className="min-w-0 flex-1 basis-44">
                <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
                  <span className="wrap-anywhere">{b.version || dateTime(b.createdAt, lang)}</span>
                  {b.updateProtection && <Badge tone="ok">{t('Vor Update', 'Before update')}</Badge>}
                  <BackupBadges backup={b} />
                </p>
                <p className="text-xs text-stone-600 dark:text-stone-400">
                  {dateTime(b.createdAt, lang)} · {bytes(b.size, lang)}
                </p>
              </div>
              <Button size="sm" icon="undo" aria-label={t(`Stand vom ${dateTime(b.createdAt, lang)} wiederherstellen`, `Restore the state from ${dateTime(b.createdAt, lang)}`)} disabled={busy || app.busy || plan.running || !!b.problem} onClick={() => setRestore(b)}>
                {t('Wiederherstellen', 'Restore')}
              </Button>
            </li>
          ))}
        </ul>
      )}
      {own.length > SHOWN_BACKUPS && <SetupLink>{t(`Alle ${own.length} Sicherungen ansehen`, `View all ${own.length} backups`)}</SetupLink>}
      {restore && (
        <RestoreModal
          b={restore}
          folder={folder}
          autoUpdate={!!app.autoUpdate}
          onClose={() => setRestore(null)}
          onDone={() => {
            void list.reload()
            onChanged()
          }}
          t={t}
          lang={lang}
        />
      )}
    </div>
  )
}
