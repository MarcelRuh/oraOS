// Festplatten: Rolle, Gründe, Gesundheit (SMART) und Selbsttest.
import { useState } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { bytes, dateTime } from '../lib/format'
import { diskRole, smartHealth } from '../lib/labels'
import { Alert, Badge, Button, Card, Details, Empty, KV, Loading, Modal, PageHeader } from '../components/ui'
import { Icon } from '../components/icons'

export function diskName(byId: string): string {
  return byId.split('/').pop() ?? byId
}

export function diskLabel(d: Pick<S['Disk'], 'model' | 'sizeBytes' | 'rotational'>, lang: 'de' | 'en'): string {
  const kind = d.rotational ? 'HDD' : 'SSD'
  return `${d.model || kind} · ${bytes(d.sizeBytes, lang)}`
}

function SmartDialog({ disk, onClose }: { disk: S['Disk'] | null; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const id = disk ? diskName(disk.byId) : ''
  const [refresh, setRefresh] = useState(0)
  const smart = useApi<S['SmartReport']>(disk ? `/disks/${enc(id)}/smart${refresh ? '?refresh=1&n=' + refresh : ''}` : null)
  const [msg, setMsg] = useState('')
  const [busy, setBusy] = useState(false)

  const test = async (kind: 'short' | 'long') => {
    setBusy(true)
    setMsg('')
    try {
      await api.post(`/disks/${enc(id)}/smart/test`, { kind })
      setMsg(
        kind === 'short'
          ? t('Kurztest gestartet. Er dauert etwa 2 Minuten – danach auf „Neu prüfen“ klicken.', 'Short test started. It takes about 2 minutes – then click “Check again”.')
          : t('Langer Test gestartet. Er kann viele Stunden dauern; die Platte bleibt nutzbar.', 'Long test started. It may take many hours; the disk stays usable.'),
      )
    } catch (e) {
      setMsg(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  const r = smart.data
  const h = r ? smartHealth(r.health, t) : null
  const bad = (r?.attributes ?? []).filter((a) => a.whenFailed || (a.prefailure && a.threshold > 0 && a.value <= a.threshold))

  return (
    <Modal
      open={disk !== null}
      onClose={() => {
        setMsg('')
        setRefresh(0)
        onClose()
      }}
      title={t('Gesundheit der Festplatte', 'Disk health')}
      wide
      footer={
        <>
          <Button icon="refresh" onClick={() => setRefresh((n) => n + 1)} disabled={smart.loading}>
            {t('Neu prüfen', 'Check again')}
          </Button>
          <Button icon="play" busy={busy} onClick={() => void test('short')}>
            {t('Kurztest', 'Short test')}
          </Button>
          <Button icon="play" busy={busy} onClick={() => void test('long')}>
            {t('Langer Test', 'Long test')}
          </Button>
        </>
      }
    >
      {disk && <p className="text-sm text-stone-600 dark:text-stone-400">{diskLabel(disk, lang)} · {t('Seriennr.', 'Serial')} <span className="font-mono">{disk.serial}</span></p>}
      {smart.loading && !r && <Loading label={t('Festplatte wird abgefragt …', 'Querying disk …')} />}
      {smart.error && <Alert tone="crit">{smart.error}</Alert>}
      {r && h && (
        <>
          <Alert tone={h.tone === 'neutral' ? 'info' : h.tone} title={h.text}>
            {r.summary}
          </Alert>
          {r.reasons.length > 0 && (
            <ul className="list-inside list-disc space-y-1 text-sm">
              {r.reasons.map((x) => (
                <li key={x}>{x}</li>
              ))}
            </ul>
          )}
          {r.notes.map((n) => (
            <Alert key={n} tone="info">
              {n}
            </Alert>
          ))}
          <KV
            items={[
              ...(r.temperatureC !== undefined ? ([[t('Temperatur', 'Temperature'), `${r.temperatureC} °C`]] as [string, string][]) : []),
              ...(r.powerOnHours !== undefined
                ? ([[t('Betriebsstunden', 'Power-on hours'), `${r.powerOnHours.toLocaleString(lang === 'en' ? 'en-US' : 'de-DE')} h (${Math.round(r.powerOnHours / 876) / 10} ${t('Jahre', 'years')})`]] as [string, string][])
                : []),
              ...(r.percentageUsed !== undefined ? ([[t('Abnutzung', 'Wear'), `${r.percentageUsed} %`]] as [string, string][]) : []),
              ...(r.firmware ? ([[t('Firmware', 'Firmware'), r.firmware]] as [string, string][]) : []),
              [t('Zuletzt geprüft', 'Last checked'), dateTime(r.checkedAt, lang)],
            ]}
          />
          {(r.attributes?.length ?? 0) > 0 && (
            <Details summary={t(`Technische Werte (${r.attributes?.length})${bad.length ? ' – ' + bad.length + ' auffällig' : ''}`, `Technical values (${r.attributes?.length})${bad.length ? ' – ' + bad.length + ' flagged' : ''}`)}>
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead className="font-display text-[0.65rem] tracking-[0.12em] text-ora-cyan uppercase">
                    <tr>
                      <th className="py-1 pr-3">ID</th>
                      <th className="py-1 pr-3">{t('Name', 'Name')}</th>
                      <th className="py-1 pr-3">{t('Wert', 'Value')}</th>
                      <th className="py-1 pr-3">{t('Grenze', 'Threshold')}</th>
                      <th className="py-1">{t('Rohwert', 'Raw')}</th>
                    </tr>
                  </thead>
                  <tbody className="font-mono">
                    {r.attributes?.map((a) => (
                      <tr key={a.id} className={bad.includes(a) ? 'text-red-600 dark:text-red-400' : ''}>
                        <td className="py-0.5 pr-3">{a.id}</td>
                        <td className="py-0.5 pr-3">{a.name}</td>
                        <td className="py-0.5 pr-3">{a.value}</td>
                        <td className="py-0.5 pr-3">{a.threshold}</td>
                        <td className="py-0.5">{a.rawText}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Details>
          )}
        </>
      )}
      {msg && <Alert tone="info">{msg}</Alert>}
    </Modal>
  )
}

export function DisksPage() {
  const { t, lang } = usePrefs()
  const inv = useApi<S['Inventory']>('/disks')
  useEvents(['disks.changed', 'pool.changed'], () => void inv.reload())
  const [smartDisk, setSmartDisk] = useState<S['Disk'] | null>(null)
  const list = inv.data?.disks ?? []

  return (
    <>
      <PageHeader
        title={t('Festplatten', 'Disks')}
        subtitle={t('Alle eingebauten Platten. Die Systemplatte ist geschützt und kann nie gelöscht werden.', 'All installed disks. The system disk is protected and can never be erased.')}
        actions={
          <Button icon="refresh" onClick={() => void inv.reload()}>
            {t('Neu einlesen', 'Rescan')}
          </Button>
        }
      />
      {inv.loading && <Loading />}
      {inv.error && <Alert tone="crit">{inv.error}</Alert>}
      {inv.data?.container && (
        <Alert tone="info" title={t('oraOS läuft in einem Container', 'oraOS is running in a container')} className="mb-4">
          {t(
            `Dieses System läuft als Container (${inv.data.container}). Die Festplatten gehören dem Host und werden dort verwaltet – oraOS zeigt sie nur an und fasst sie nie an.`,
            `This system runs as a container (${inv.data.container}). The disks belong to the host and are managed there – oraOS only shows them and never touches them.`,
          )}
        </Alert>
      )}
      {inv.data?.failClosed && !inv.data.container && (
        <Alert tone="warn" title={t('Zur Sicherheit sind alle Platten gesperrt', 'All disks are locked for safety')} className="mb-4">
          {t('Die Systemplatte konnte nicht sicher erkannt werden. Details stehen im Protokoll.', 'The system disk could not be identified safely. Details are in the log.')}
        </Alert>
      )}
      {(inv.data?.warnings ?? []).map((w) => (
        <Alert key={w} tone="warn" className="mb-4">
          {w}
        </Alert>
      ))}
      {inv.data && list.length === 0 && <Empty icon="disk" title={t('Keine Festplatten gefunden', 'No disks found')} />}
      <div className="grid gap-4 md:grid-cols-2">
        {list.map((d) => {
          const role = diskRole(d.role, t)
          return (
            <Card key={d.byId || d.devPath}>
              <div className="flex items-start gap-4">
                <span className="rounded-lg bg-stone-100 p-3 ring-1 ring-stone-900/5 dark:bg-ora-purple/10 dark:ring-ora-purple/25">
                  <Icon name={d.role === 'system' ? 'shield' : 'disk'} className="size-6" />
                </span>
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <p className="text-lg font-semibold">{bytes(d.sizeBytes, lang)}</p>
                    <Badge tone={role.tone}>{role.text}</Badge>
                    <Badge>{d.rotational ? 'HDD' : 'SSD'}</Badge>
                    {d.pool && <Badge tone="info">{t('Speicher', 'Storage')}: {d.pool}</Badge>}
                  </div>
                  <p className="truncate text-sm">{d.model || t('Unbekanntes Modell', 'Unknown model')}</p>
                  <p className="truncate text-xs text-stone-500">
                    {t('Seriennr.', 'Serial')} <span className="font-mono">{d.serial || '–'}</span>
                    {d.transport && ` · ${d.transport.toUpperCase()}`}
                  </p>
                  {(d.reasons ?? []).length > 0 && <p className="text-sm text-stone-600 dark:text-stone-400">{d.reasons?.join(' · ')}</p>}
                  {d.hasData && d.role === 'available' && (
                    <p className="text-sm font-medium text-amber-700 dark:text-amber-400">
                      {t('Enthält alte Daten', 'Contains old data')}
                      {d.dataHints?.length ? `: ${d.dataHints.join(', ')}` : ''}
                    </p>
                  )}
                </div>
              </div>
              {d.byId && (
                <div className="mt-4 flex justify-end">
                  <Button size="sm" icon="shield" onClick={() => setSmartDisk(d)}>
                    {t('Gesundheit', 'Health')}
                  </Button>
                </div>
              )}
            </Card>
          )
        })}
      </div>
      <SmartDialog key={smartDisk?.byId ?? "none"} disk={smartDisk} onClose={() => setSmartDisk(null)} />
    </>
  )
}
