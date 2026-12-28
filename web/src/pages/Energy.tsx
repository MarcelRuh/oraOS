import { useRef, useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { Alert, Badge, Button, Card, IconButton, Loading, Modal, Select, TextField, Toggle, cx } from '../components/ui'
import { newPlan, planDays, planRule, planTime, weekdays, type SleepPlan } from '../lib/diskMap'
import { useApi } from '../lib/useApi'
import { percent } from '../lib/format'
import { usePrefs } from '../lib/prefs'

type Settings = Omit<S['EnergyView'], 'plans' | 'activePlans'> & { plans?: SleepPlan[]; activePlans?: string[] }
type Action = Omit<S['EnergyInput'], 'confirm' | 'action' | 'plan'> & { action: S['EnergyInput']['action'] | 'plan' | 'plan-delete'; plan?: SleepPlan }

const path = '/system/energy'
export function Energy() {
  const { t, lang } = usePrefs()
  const { data: v, error, loading, reload } = useApi<Settings>(path)
  const [confirm, setConfirm] = useState<{ body: Action; summary: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState('')
  const [plan, setPlan] = useState<SleepPlan | null>(null)
  const lock = useRef(false)
  function ask(body: Action, summary: string) {
    setFailure('')
    setConfirm({ body, summary })
  }
  async function save() {
    if (!confirm || lock.current) return
    lock.current = true
    setBusy(true)
    setFailure('')
    try {
      await api.post(path, { ...confirm.body, confirm: true })
      await reload()
      setConfirm(null)
      // Eine offene Bearbeitung bleibt, wenn nur ein anderer Zeitplan geändert wurde.
      if ((confirm.body.plan?.id ?? confirm.body.id) === plan?.id) setPlan(null)
    } catch (e) {
      setFailure(errorText(e))
    } finally {
      lock.current = false
      setBusy(false)
    }
  }
  if (loading) return <Loading />
  if (error || !v)
    return (
      <Alert tone="crit">
        {error} <Button onClick={reload}>{t('Erneut versuchen', 'Retry')}</Button>
      </Alert>
    )
  const off = t('Aus', 'Off')
  const hint = 'text-sm text-stone-600 dark:text-stone-300'
  const diskName = (id: string) => v.disks.find((d) => d.id === id)?.name ?? id.split('/').pop() + t(' (nicht angeschlossen)', ' (not connected)')
  return (
    <div className="space-y-4">
      {v.dev && (
        <Alert tone="warn">
          {t('Im Entwicklungsmodus werden Energieaktionen simuliert.', 'Power actions are simulated in development mode.')}
        </Alert>
      )}
      <div className="grid gap-5 lg:grid-cols-2">
        <Card title={t('Zeitgesteuert ausschalten', 'Scheduled shutdown')} icon="power">
          <form
            key={v.time}
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault()
              const time = String(new FormData(e.currentTarget).get('time'))
              ask(
                { action: 'schedule', time },
                time
                  ? t('Täglich ausschalten um ', 'Shut down daily at ') + time + ' · ' + v.zone
                  : t('Zeitplan deaktivieren', 'Disable schedule'),
              )
            }}
          >
            <TextField
              name="time"
              type="time"
              defaultValue={v.time}
              label={t('Täglich um', 'Daily at') + ' · ' + v.zone}
              hint={t('Leer lassen, um den Zeitplan auszuschalten.', 'Leave empty to turn off scheduling.')}
            />
            <p className={hint}>
              {t(
                'Laufen VMs, Sicherungen oder Aufträge, entfällt der Termin.',
                'The system skips this shutdown if guests, backups or jobs are running.',
              )}
            </p>
            <Button type="submit">{t('Zeitplan speichern', 'Save schedule')}</Button>
          </form>
        </Card>
        <Card
          title={t('USV · Stromversorgung', 'UPS · Power supply')}
          actions={
            <Button size="sm" onClick={reload}>
              {t('Aktualisieren', 'Refresh')}
            </Button>
          }
        >
          <form
            key={v.ups + String(v.shutdown)}
            className="space-y-3"
            onSubmit={(e) => {
              e.preventDefault()
              const f = new FormData(e.currentTarget)
              const id = String(f.get('ups')).trim()
              const enabled = id !== '' && f.has('shutdown')
              ask(
                { action: 'ups', id, enabled },
                !id
                  ? t('USV-Überwachung ausschalten', 'Disable UPS monitoring')
                  : id +
                      ' · ' +
                      (enabled
                        ? t('Bei kritischem Akkustand herunterfahren', 'Shut down on low battery')
                        : t('Nur überwachen', 'Monitor only')),
              )
            }}
          >
            {v.ups && (
              <Alert tone={v.status.split(' ').includes('OL') ? 'ok' : 'warn'}>
                {v.status || t('USV nicht erreichbar', 'UPS unavailable')} {v.charge != null && ' · ' + percent(v.charge, lang)}
              </Alert>
            )}
            <TextField
              label={t('USV-Name im lokalen NUT-Dienst', 'UPS name in local NUT service')}
              hint={t(
                'Voraussetzung ist ein eingerichteter NUT-Server auf diesem Gerät. Leeren zum Abschalten.',
                'Requires a configured local NUT server. Clear to disable.',
              )}
              name="ups"
              defaultValue={v.ups}
              placeholder="ups"
              maxLength={63}
            />
            <label className="flex items-start gap-2 text-sm">
              <input type="checkbox" className="mt-1" name="shutdown" defaultChecked={v.shutdown} />
              {t(
                'Bei zweimaligem kritischem Signal ausschalten. Laufende VMs und Aufträge verhindern das Ausschalten.',
                'Shut down on two consecutive critical signals. Running VMs and jobs prevent shutdown.',
              )}
            </label>
            <Button type="submit">{t('USV speichern', 'Save UPS')}</Button>
          </form>
        </Card>
        <Card title="Wake-on-LAN">
          <p className={hint}>
            {t(
              'Mit einem Magic Packet aus dem Heimnetz wecken. Netzwerkkarte und Firmware müssen das unterstützen.',
              'Wake with a magic packet from the LAN. Requires adapter and firmware support.',
            )}
          </p>
          {!v.cards.length && (
            <p className="mt-4">{t('Keine physische Netzwerkkarte erkannt.', 'No physical network adapter found.')}</p>
          )}
          {v.cards.map((d) => (
            <div key={d.id} className="mt-4 space-y-2">
              <p className="break-all text-sm font-semibold">{d.name}</p>
              <div className="flex flex-wrap items-center gap-2 text-sm">
                {d.failed
                  ? t('Übernahme fehlgeschlagen', 'Apply failed')
                  : v.wake[d.id] === undefined
                    ? t('Gerätestandard', 'Device default')
                    : v.wake[d.id]
                      ? t('Aktiv', 'On')
                      : off}
                {[true, false].map((enabled) => (
                  <Button
                    key={String(enabled)}
                    size="sm"
                    disabled={v.wake[d.id] === enabled && !d.failed}
                    onClick={() =>
                      ask(
                        { action: 'wake', id: d.id, enabled },
                        d.name + ' · Wake-on-LAN ' + (enabled ? t('aktivieren', 'on') : off),
                      )
                    }
                  >
                    {enabled ? t('Aktivieren', 'Enable') : t('Deaktivieren', 'Disable')}
                  </Button>
                ))}
              </div>
            </div>
          ))}
        </Card>
        <Card title={t('Festplatten-Ruhezustand', 'Disk standby')}>
          <p className={hint}>
            {t(
              'Für SATA-Datenfestplatten nach Inaktivität. Regelmäßige Zugriffe wecken die Platte wieder.',
              'For idle SATA data disks. Regular access will wake them up.',
            )}
          </p>
          {v.scanError ? (
            <Alert tone="warn">{t('Platten lassen sich nicht sicher zuordnen.', 'Disk identification unavailable.')}</Alert>
          ) : (
            !v.disks.length && <p className="mt-4">{t('Keine geeignete Festplatte erkannt.', 'No eligible disk detected.')}</p>
          )}
          {v.disks.map((d) => (
            <form
              key={d.id + String(v.sleep[d.id])}
              className="mt-4 space-y-2"
              onSubmit={(e) => {
                e.preventDefault()
                const minutes = Number(new FormData(e.currentTarget).get('minutes'))
                ask({ action: 'standby', id: d.id, minutes }, d.name + ' · ' + (minutes ? minutes + ' min' : off))
              }}
            >
              <label className="block text-sm break-words">
                {d.name}
                <Select required name="minutes" defaultValue={v.sleep[d.id] ?? ''}>
                  <option value="" disabled>
                    {t('Gerätestandard', 'Device default')}
                  </option>
                  {[0, 10, 20, 30, 60].map((m) => (
                    <option key={m} value={m}>
                      {m ? m + ' min' : off}
                    </option>
                  ))}
                </Select>
              </label>
              {d.failed && <Alert tone="warn">{t('Übernahme fehlgeschlagen', 'Apply failed')}</Alert>}
              <Button type="submit">{t('Übernehmen', 'Apply')}</Button>
            </form>
          ))}
        </Card>
        {v.plans && (
          <Card title={t('Ruhezeiten', 'Standby schedules')} icon="clock" className="lg:col-span-2">
            <p className={hint}>
              {t(
                'Eigene Wartezeiten für bestimmte Tage und Stunden. Danach gilt wieder die normale Einstellung. Ein Zeitplan schaltet nie den Server aus und weckt keine schlafende Platte.',
                'Different standby times for certain days and hours. Afterwards the normal setting applies again. A schedule never shuts down the server or wakes a sleeping disk.',
              )}
            </p>
            {v.plans.length > 0 && (
              <ul className="mt-4 divide-y divide-stone-200 dark:divide-white/10">
                {v.plans.map((p) => (
                  <li key={p.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3">
                    <div className="min-w-0 flex-1 basis-60">
                      <p className="flex flex-wrap items-center gap-2 font-medium wrap-anywhere">
                        {p.name}
                        {v.activePlans?.includes(p.id) && <Badge tone="ok">{t('Gilt gerade', 'Active now')}</Badge>}
                      </p>
                      <p className={hint}>{planDays(p.days, t)} · {planTime(p, t)} · {planRule(p.minutes, t)}</p>
                      <p className={cx(hint, 'wrap-anywhere')}>{p.disks.map(diskName).join(', ')}</p>
                    </div>
                    <div role="group" aria-label={p.name} className="flex items-center gap-1">
                      <Toggle
                        checked={p.enabled}
                        label={p.enabled ? t('Ein', 'On') : off}
                        onChange={(enabled) => ask({ action: 'plan', plan: { ...p, enabled } }, p.name + ' · ' + (enabled ? t('einschalten', 'turn on') : t('ausschalten', 'turn off')))}
                      />
                      <IconButton icon="edit" label={t(`${p.name} bearbeiten`, `Edit ${p.name}`)} onClick={() => setPlan(p)} />
                      <IconButton icon="trash" label={t(`${p.name} löschen`, `Delete ${p.name}`)} onClick={() => ask({ action: 'plan-delete', id: p.id }, t(`Zeitplan „${p.name}“ löschen`, `Delete schedule “${p.name}”`))} />
                    </div>
                  </li>
                ))}
              </ul>
            )}
            {plan ? (
              <PlanForm
                key={plan.id}
                plan={plan}
                disks={[...v.disks, ...plan.disks.filter((id) => !v.disks.some((d) => d.id === id)).map((id) => ({ id, name: diskName(id) }))]}
                zone={v.zone}
                onCancel={() => setPlan(null)}
                onSubmit={(next) => ask({ action: 'plan', plan: next }, [next.name, planDays(next.days, t), planTime(next, t), planRule(next.minutes, t)].join(' · '))}
              />
            ) : v.disks.length ? (
              <Button className="mt-4" icon="plus" onClick={() => setPlan(newPlan(v.disks.map((d) => d.id)))}>{t('Zeitplan anlegen', 'Add schedule')}</Button>
            ) : (
              <p className="mt-4 text-sm">{t('Dafür ist eine SATA-Datenfestplatte nötig.', 'This needs a SATA data disk.')}</p>
            )}
          </Card>
        )}
      </div>
      <Modal
        open={!!confirm}
        onClose={() => setConfirm(null)}
        closeDisabled={busy}
        title={t('Energieeinstellung bestätigen', 'Confirm power setting')}
        footer={
          <>
            <Button disabled={busy} onClick={() => setConfirm(null)}>
              {t('Abbrechen', 'Cancel')}
            </Button>
            <Button variant="primary" busy={busy} onClick={save}>
              {t('Bestätigen', 'Confirm')}
            </Button>
          </>
        }
      >
        <p className="break-words">{confirm?.summary}</p>
        {failure && <Alert tone="crit">{failure}</Alert>}
      </Modal>
    </div>
  )
}

function PlanForm({ plan, disks, zone, onCancel, onSubmit }: {
  plan: SleepPlan
  disks: { id: string; name: string }[]
  zone: string
  onCancel: () => void
  onSubmit: (plan: SleepPlan) => void
}) {
  const { t } = usePrefs()
  const [p, setP] = useState(plan)
  const [problem, setProblem] = useState('')
  const flip = <V,>(list: V[], value: V) => (list.includes(value) ? list.filter((x) => x !== value) : [...list, value])
  const change = (part: Partial<SleepPlan>) => {
    setProblem('')
    setP((old) => ({ ...old, ...part }))
  }
  return (
    <form
      className="mt-4 space-y-5 border-t border-stone-200 pt-4 dark:border-white/10"
      onSubmit={(e) => {
        e.preventDefault()
        if (!p.name.trim()) setProblem(t('Gib dem Zeitplan einen Namen.', 'Give the schedule a name.'))
        else if (!p.days.length) setProblem(t('Wähle mindestens einen Wochentag.', 'Choose at least one day.'))
        else if (!p.disks.length) setProblem(t('Wähle mindestens eine Festplatte.', 'Choose at least one disk.'))
        else onSubmit({ ...p, name: p.name.trim() })
      }}
    >
      <TextField label={t('Name', 'Name')} value={p.name} maxLength={40} placeholder={t('z. B. Nachtruhe', 'e.g. Night')} onChange={(e) => change({ name: e.target.value })} />
      <fieldset>
        <legend className="mb-2 text-sm font-medium">{t('Beginnt am', 'Starts on')}</legend>
        <div className="flex flex-wrap gap-2">
          {weekdays(t).map((d) => (
            <label
              key={d.id}
              className="relative grid min-h-11 min-w-11 cursor-pointer place-items-center rounded-lg px-2 text-sm ring-1 ring-stone-300 has-checked:bg-ora-purple/12 has-checked:font-medium has-checked:ring-2 has-checked:ring-ora-purple has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-ora-purple dark:ring-white/15 dark:has-checked:bg-ora-purple/25 dark:has-checked:ring-[#a98bff]"
            >
              <input type="checkbox" className="sr-only" aria-label={d.long} checked={p.days.includes(d.id)} onChange={() => change({ days: flip(p.days, d.id) })} />
              <span aria-hidden="true">{d.short}</span>
            </label>
          ))}
        </div>
      </fieldset>
      <div className="grid gap-4 sm:grid-cols-3">
        <TextField label={t('Von', 'From')} type="time" required value={p.from} onChange={(e) => change({ from: e.target.value })} />
        <TextField label={t('Bis', 'Until')} type="time" required value={p.to} onChange={(e) => change({ to: e.target.value })} />
        <label className="block text-sm font-medium">
          <span className="mb-1 block">{t('In dieser Zeit', 'During this time')}</span>
          <Select value={p.minutes} onChange={(e) => change({ minutes: Number(e.target.value) as SleepPlan['minutes'] })}>
            {[10, 20, 30, 60, 0].map((m) => <option key={m} value={m}>{planRule(m, t)}</option>)}
          </Select>
        </label>
      </div>
      <p className="text-sm text-stone-600 dark:text-stone-300">
        {p.from && p.to && planTime(p, t) + ' · '}{t('Zeitzone', 'Time zone')} {zone}
      </p>
      <fieldset>
        <legend className="mb-1 text-sm font-medium">{t('Festplatten', 'Disks')}</legend>
        {disks.map((d) => (
          <label key={d.id} className="flex min-h-11 cursor-pointer items-center gap-3 text-sm wrap-anywhere">
            <input type="checkbox" className="size-5 shrink-0 accent-ora-purple" checked={p.disks.includes(d.id)} onChange={() => change({ disks: flip(p.disks, d.id) })} />
            {d.name}
          </label>
        ))}
      </fieldset>
      {problem && <Alert tone="crit">{problem}</Alert>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary">{t('Weiter', 'Continue')}</Button>
        <Button onClick={onCancel}>{t('Abbrechen', 'Cancel')}</Button>
      </div>
    </form>
  )
}
