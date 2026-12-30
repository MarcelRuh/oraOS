import { useState, useRef } from 'react'
import { api, errorText, type S } from '../api/client'
import { Alert, Badge, Button, Card, Modal, Loading } from '../components/ui'
import { Link } from '../lib/router'
import { useApi, useInterval } from '../lib/useApi'
import { percent } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { checkFailed, updateFailure } from '../lib/updateStatus'

type Service = NonNullable<S['SystemInfo']['services']>[number]
export function Diagnostics() {
  const { t, lang } = usePrefs()
  const info = useApi<S['SystemInfo']>('/system/info')
  const pools = useApi<{ pools: S['Pool'][] }>('/pools')
  const stats = useApi<S['SystemStats']>('/system/stats')
  const update = useApi<S['UpdateStatus']>('/system/update')
  const checks = [info, pools, stats, update]
  const [busy, setBusy] = useState(false)
  const [selected, setSelected] = useState<Service>()
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const lock = useRef(false)
  const loading = checks.some((c) => c.loading)
  const incomplete = checks.some((c) => !!c.error) || !info.data?.services?.length
  async function refresh(start?: Service) {
    if (lock.current || loading) return
    lock.current = true
    setBusy(true)
    try {
      if (start) {
        setError('')
        setNotice('')
        await api.post('/system/repair', { service: start.name, confirm: start.name })
        setNotice(start.name + t(' läuft wieder.', ' is running again.'))
        setSelected(undefined)
      }
    } catch (e) {
      setError(errorText(e))
    } finally {
      await Promise.all(checks.map((c) => c.reload()))
      setBusy(false)
      lock.current = false
    }
  }
  useInterval(() => {
    if (!selected) void refresh()
  }, 60000)
  if (loading) return <Loading />
  const services = info.error ? [] : (info.data?.services ?? [])
  const disks = pools.error ? [] : (pools.data?.pools ?? [])
  const status = update.error ? undefined : update.data
  const failure = status && (updateFailure(status) ?? (checkFailed(status) ? 'check' : undefined))
  const temperatures = stats.error ? [] : (stats.data?.temps.map((v) => v.celsius) ?? [])
  const max = temperatures.length ? Math.max(...temperatures) : null
  const high = max !== null && max >= 85
  const critical = (p: S['Pool']) => p.health !== 'ONLINE' || !!p.errorCount
  const full = (p: S['Pool']) => p.capacityPercent >= 90
  const problems =
    services.filter((s) => !s.active).length + disks.filter((p) => critical(p) || full(p)).length + Number(!!failure) + Number(high)
  function download() {
    // Nur freigegebene Felder übernehmen. Keine Adressen, Gerätenamen, Logs oder Fehlertexte.
    const data = {
      at: new Date().toISOString(),
      incomplete,
      version: info.error ? null : info.data?.version,
      services: services.map(({ name, active }) => ({ name, active })),
      storage: pools.error
        ? null
        : disks.map(({ health, capacityPercent, errorCount }) => ({ health, capacityPercent, errorCount })),
      temperatureC: max,
      update: update.error ? null : update.data?.state,
      updateFailure: failure ?? null,
      cpuPercent: stats.error ? null : stats.data?.cpuPercent,
      memory: stats.error ? null : { used: stats.data?.memUsedBytes, total: stats.data?.memTotalBytes },
    }
    const link = document.createElement('a')
    link.download = 'oraOS-diagnose.json'
    link.href = URL.createObjectURL(new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' }))
    link.click()
    window.setTimeout(() => URL.revokeObjectURL(link.href), 30000)
  }
  return (
    <div className="space-y-4">
      <Card title={t('Systemdiagnose', 'Diagnostics')}>
        <div role="status" className="space-y-2">
          {incomplete && (
            <Alert tone="warn">{t('Prüfung unvollständig. Bitte erneut prüfen.', 'Some checks are missing. Try again.')}</Alert>
          )}
          <p>
            {problems
              ? t('Auffälligkeiten', 'Findings') + ' · ' + problems
              : incomplete
                ? t('Keine weiteren Hinweise.', 'No other findings.')
                : t('In den geprüften Bereichen ist alles in Ordnung.', 'All checks passed.')}
          </p>
          {notice && <p>{notice}</p>}
          <Link className="inline-flex items-center text-brand-700 underline pointer-coarse:min-h-11 dark:text-brand-300" to="/system?tab=reports">
            {t('Diagnoseassistent für Speicher, Last und Sicherungen', 'Troubleshoot storage, load and backups')}
          </Link>
        </div>
        <div className="my-3 flex flex-wrap gap-2">
          <Button
            size="sm"
            busy={busy}
            onClick={() => {
              setNotice('')
              void refresh()
            }}
          >
            {t('Erneut prüfen', 'Check again')}
          </Button>
          <Button size="sm" disabled={busy} onClick={download}>
            {t('Bericht herunterladen', 'Download report')}
          </Button>
        </div>
        <p className="text-xs text-stone-600 dark:text-stone-300">
          {t(
            'Diese Ansicht prüft jede Minute. Im Bericht stehen Version, Messwerte und Zustände. Namen deiner Speicher, Adressen und Protokolle bleiben auf dem Gerät.',
            'Checks run every minute in this view. The report includes the version, metrics and status. Pool names, addresses and logs stay on this device.',
          )}
        </p>
      </Card>
      <Card title={t('Systemdienste', 'System services')}>
        {services.map((s) => (
          <div
            key={s.name}
            className="flex flex-wrap items-center justify-between gap-2 border-b border-stone-500/20 py-2 last:border-0"
          >
            <div>
              <p>{s.title}</p>
              <small>{s.name}</small>
            </div>
            {s.active ? (
              <Badge tone="ok">{t('Läuft', 'Running')}</Badge>
            ) : (
              <Button
                size="sm"
                disabled={busy}
                onClick={() => {
                  setError('')
                  setSelected(s)
                }}
              >
                {t('Start prüfen', 'Review start')}
              </Button>
            )}
          </div>
        ))}
        {!services.length && <p>{t('Dienststatus fehlt.', 'Service status unavailable.')}</p>}
      </Card>
      <Card title={t('Speicher und Gerät', 'Storage and device')}>
        <div className="space-y-3">
          {disks.map((p) => (
            <div key={p.name} className="break-words">
              <p className="font-medium">
                {p.name} · {p.health} · {percent(p.capacityPercent, lang)}
              </p>
              {critical(p) && (
                <Alert tone="crit">
                  {t(
                    'Prüfe den Zustand der Laufwerke und deine Sicherung, bevor du den Speicher reparierst.',
                    'Check drive health and backups before repairing the pool.',
                  )}
                </Alert>
              )}
              {full(p) && (
                <Alert tone="warn">
                  {t(
                    'Wenig Platz. Prüfe Papierkorb, Schnappschüsse und Sicherungen.',
                    'Low space. Check trash, snapshots and backups.',
                  )}
                </Alert>
              )}
            </div>
          ))}
          {!disks.length && (
            <p>
              {pools.error
                ? t('Speicherstatus fehlt.', 'Storage status unavailable.')
                : t('Kein Speicher eingerichtet.', 'No pools configured.')}
            </p>
          )}
          <Link to="/storage" className="inline-flex items-center text-brand-700 underline pointer-coarse:min-h-11 dark:text-brand-300">
            {t('Speicher prüfen', 'Inspect storage')}
          </Link>
          <p>
            {t('Höchste Temperatur', 'Highest temperature')} · {max === null ? '—' : Math.round(max) + ' °C'}
          </p>
          {high && (
            <Alert tone="warn">
              {t('Hoher Messwert. Prüfe Lüftung und Systemlast.', 'High reading. Check cooling and system load.')}
            </Alert>
          )}
          {failure && (
            <Alert tone="warn">
              {failure === 'check'
                ? t('Die Suche nach Updates hat nicht geklappt. Unter „Updates“ stehen Grund und nächster Schritt.', 'Could not check for updates. Open Updates for the reason and next step.')
                : t('Update fehlgeschlagen. Öffne „Updates“ und prüfe die Fehlermeldung.', 'Update failed. Open Updates to see what happened.')}
            </Alert>
          )}
        </div>
      </Card>
      <Modal
        open={!!selected}
        title={t('Reparaturassistent', 'Repair assistant')}
        onClose={() => setSelected(undefined)}
        closeDisabled={busy}
        footer={
          <>
            <Button disabled={busy} onClick={() => setSelected(undefined)}>
              {t('Abbrechen', 'Cancel')}
            </Button>
            <Button busy={busy} variant="primary" onClick={() => void refresh(selected)}>
              {t('Dienst starten', 'Start service')}
            </Button>
          </>
        }
      >
        <p>
          {selected?.title} ({selected?.name})
        </p>
        <p className="mt-2">
          {t(
            'Der Dienst ist inaktiv. Beim Start können Apps und Netzwerkdienste wieder erreichbar werden. Wenn du ihn absichtlich gestoppt hast, brich hier ab. Anschließend prüft oraOS den Zustand erneut.',
            'The service is inactive. Starting it may expose apps and network services again. Cancel if you stopped it intentionally. oraOS will check its status after starting it.',
          )}
        </p>
        {error && <Alert tone="crit">{error}</Alert>}
      </Modal>
    </div>
  )
}
