import { useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { Badge, Button, Card, ErrorText, Loading, Modal } from '../components/ui'
import { dateTime } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { Link } from '../lib/router'
import { useSession } from '../lib/session'
import { checkFailed, updateFailure } from '../lib/updateStatus'
import { useApi, useInterval, type Loaded } from '../lib/useApi'

type Device = S['ActiveSession']

export function SecurityOverview({ passkeys, sessions }: {
  passkeys: Loaded<S['PasskeyList']>
  sessions: Loaded<{ sessions: Device[] }>
}) {
  const { t, lang } = usePrefs()
  const { isAdmin } = useSession()
  const [target, setTarget] = useState<Device>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const update = useApi<S['UpdateStatus']>(isAdmin ? '/system/update' : null)
  const protection = useApi<S['BackupProtection']>(isAdmin ? '/backup-protection' : null)
  const checks = useApi<S['BackupChecks']>(isAdmin ? '/backup-checks' : null)
  const last = checks.data?.last
  const p = protection.data
  const u = update.data
  const list = sessions.data?.sessions ?? []
  const refresh = () => {
    void sessions.reload()
    void update.reload()
    void protection.reload()
    void checks.reload()
    void passkeys.reload()
  }
  useInterval(sessions.reload, 60000, !target)
  async function revoke(device: Device) {
    setBusy(true)
    setError('')
    try {
      await api.del('/auth/sessions/' + encodeURIComponent(device.id))
      setTarget(undefined)
    } catch (e) {
      setError(errorText(e))
    } finally {
      setBusy(false)
      void sessions.reload()
    }
  }

  return <section className="mb-6">
    <Card title={t('Sicherheit', 'Security')} icon="shield">
      <div className="grid items-start gap-5 text-sm lg:grid-cols-[2fr_3fr]">
        <div className="space-y-3">
          <h3 className="font-bold">{t('Schutz prüfen', 'Review protection')}</h3>
          <div className="space-y-2 [overflow-wrap:anywhere]">
            {location.protocol !== 'https:' && <p>{t('Öffne oraOS über HTTPS.', 'Open oraOS over HTTPS.')}</p>}
            {passkeys.data && !passkeys.error && <p>{passkeys.data.passkeys.length
              ? t(`Eingerichtete Passkeys · ${passkeys.data.passkeys.length}`, `Registered passkeys · ${passkeys.data.passkeys.length}`)
              : t('Richte unten einen Passkey ein.', 'Set up a passkey below.')}</p>}
            {u && !update.error && <Link className="block py-1 underline underline-offset-4 pointer-coarse:py-3" to="/system?tab=update">
              {updateFailure(u) ? t('Updatefehler prüfen', 'Review update failure') :
                u.available ? t('Update ansehen', 'Review update') :
                checkFailed(u) ? t('Updatesuche prüfen', 'Review update check') :
                t('Nach Updates suchen', 'Check for updates')} · {u.current}
            </Link>}
            {p && !protection.error && !checks.error && <Link className="block py-1 underline underline-offset-4 pointer-coarse:py-3" to="/backup?tab=protection">
              {p.keyError ? t('Sicherungsschlüssel prüfen', 'Check backup key') :
                last && (last.failed || last.error || last.skipped) ? t('Prüfbericht durchsehen', 'Review check report') :
                !p.checkDays || !p.checkRestore ? t('Testwiederherstellungen planen', 'Schedule trial restores') :
                !last?.restored ? t('Erste Wiederherstellung prüfen', 'Review first trial restore') :
                t('Testwiederherstellungen ansehen', 'View trial restores')}
            </Link>}
            {p && !protection.error && !p.encrypt && <p>{t('Die Verschlüsselung neuer Sicherungen ist aus.', 'Encryption for new backups is off.')}</p>}
          </div>
          <ErrorText error={update.error || protection.error || checks.error || passkeys.error} />
          <Button onClick={refresh}>{t('Aktualisieren', 'Refresh')}</Button>
        </div>
        <div className="min-w-0">
          <h3 className="font-bold">{t('Aktive Sitzungen', 'Active sessions')} {sessions.data && '· ' + list.length}</h3>
          {sessions.loading && <Loading />}
          <ErrorText error={sessions.error} />
          <ul className="divide-y divide-current/15">
            {list.map(device => <li key={device.id} className="flex flex-wrap items-center justify-between gap-2 py-3">
              <div className="min-w-0 flex-[1_1_13rem] [overflow-wrap:anywhere]">
                <p className="font-semibold">{device.ip || '–'}</p>
                <p>{t('Letzte Aktivität', 'Last active')} · {dateTime(device.lastSeen, lang)}</p>
                <details className="mt-1 text-xs">
                  <summary className="cursor-pointer py-2 pointer-coarse:py-3.5">{t('Browser und Anmeldung', 'Browser and sign-in')}</summary>
                  {device.agent || '–'} · {dateTime(device.createdAt, lang)}
                </details>
              </div>
              {device.current ? <Badge tone="info">{t('Diese Sitzung', 'This session')}</Badge> :
                <Button disabled={busy || !!sessions.error} onClick={() => { setError(''); setTarget(device) }}>{t('Beenden', 'End session')}</Button>}
            </li>)}
          </ul>
        </div>
      </div>
    </Card>
    {target && <Modal open onClose={() => setTarget(undefined)} closeDisabled={busy}
      title={t('Sitzung beenden?', 'End session?')}
      footer={<>
        <Button disabled={busy} onClick={() => setTarget(undefined)}>{t('Abbrechen', 'Cancel')}</Button>
        <Button variant="danger" busy={busy} onClick={() => void revoke(target)}>{t('Sitzung beenden', 'End session')}</Button>
      </>}>
      <p className="[overflow-wrap:anywhere]">{target.ip} · {dateTime(target.createdAt, lang)}<br />{target.agent}</p>
      <ErrorText error={error} />
    </Modal>}
  </section>
}
