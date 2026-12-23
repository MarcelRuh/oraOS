import { useRef, useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { Alert, Button, Card, Loading, Modal, Select, TextField } from '../components/ui'
import { useApi } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'

type Settings = S['EnergyView']
type Action = Omit<S['EnergyInput'], 'confirm'>

const path = '/system/energy'
export function Energy() {
  const { t } = usePrefs()
  const { data: v, error, loading, reload } = useApi<Settings>(path)
  const [confirm, setConfirm] = useState<{ body: Action; summary: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState('')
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
                {v.status || t('USV nicht erreichbar', 'UPS unavailable')} {v.charge != null && ' · ' + v.charge + ' %'}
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
