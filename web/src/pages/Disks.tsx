// Festplatten: Rolle, Gründe, Gesundheit (SMART) und Selbsttest.
import { useEffect, useRef, useState } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { cardState, type DriveMapData } from '../lib/diskMap'
import { bytes, dateTime, percent } from '../lib/format'
import { smartHealth } from '../lib/labels'
import { Link, navigate, useQuery } from '../lib/router'
import { DriveArt, driveGroups, driveLevel, needsAttention } from '../components/DriveMap'
import { Alert, Badge, Button, Card, Details, Empty, KV, Loading, Modal, PageHeader } from '../components/ui'
import { Icon } from '../components/icons'
import { DiskMap } from './DiskMap'

export function diskName(byId: string): string {
  return byId.split('/').pop() ?? byId
}

export function diskLabel(d: Pick<S['Disk'], 'model' | 'sizeBytes' | 'rotational'>, lang: 'de' | 'en'): string {
  const kind = d.rotational ? 'HDD' : 'SSD'
  return `${d.model || kind} · ${bytes(d.sizeBytes, lang)}`
}

export function SmartDialog({ disk, onClose }: { disk: S['Disk'] | null; onClose: () => void }) {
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
              ...(r.percentageUsed !== undefined ? ([[t('Abnutzung', 'Wear'), percent(r.percentageUsed, lang)]] as [string, string][]) : []),
              ...(r.firmware ? ([[t('Firmware', 'Firmware'), r.firmware]] as [string, string][]) : []),
              [t('Zuletzt geprüft', 'Last checked'), dateTime(r.checkedAt, lang)],
            ]}
          />
          {(r.attributes?.length ?? 0) > 0 && (
            <Details summary={t(`Technische Werte (${r.attributes?.length})${bad.length ? ' – ' + bad.length + ' auffällig' : ''}`, `Technical values (${r.attributes?.length})${bad.length ? ' – ' + bad.length + ' flagged' : ''}`)}>
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead className="text-stone-600 dark:text-stone-400">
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
                      <tr key={a.id} className={bad.includes(a) ? 'text-red-700 dark:text-red-400' : ''}>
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
  // Erst der Speicher weiß, ob eine Platte Fehler meldet oder fehlt. Ohne ihn bleibt die Liste nutzbar.
  const pools = useApi<{ pools: S['Pool'][] }>('/pools')
  // Kein regelmäßiges Abfragen: Messwerte zu lesen könnte Platten wach halten.
  const map = useApi<DriveMapData>('/storage/drive-map')
  const single = useApi<S['SingleStorageView']>('/storage/single')
  const raid = useApi<S['RaidView']>('/storage/raid')
  const reload = () => {
    void inv.reload()
    void pools.reload()
    void map.reload()
    void single.reload()
    void raid.reload()
  }
  useEvents(['disks.changed', 'pool.changed', 'ws.reconnected'], reload)
  // Ohne diese Angaben sähe ein fehlerhaftes oder fehlendes Laufwerk unauffällig aus.
  const gaps = [pools, single, raid].filter((x) => x.error)
  const [smartDisk, setSmartDisk] = useState<S['Disk'] | null>(null)
  const list = inv.data?.disks ?? []
  const requested = useQuery('drive')
  const heading = useRef<HTMLHeadingElement>(null)
  // Nur eine eindeutige, dauerhafte Kennung verwenden. Keine automatische SMART-Abfrage.
  const matches = requested ? list.filter((d) => d.byId === requested) : []
  const selected = matches.length === 1 ? matches[0].byId : ''
  useEffect(() => {
    if (selected && heading.current) {
      heading.current.focus({ preventScroll: true })
      heading.current.scrollIntoView({ block: 'center' })
    }
  }, [selected])
  const drives = driveGroups(list, inv.data ? pools.data?.pools ?? [] : [], single.data?.disks[0], inv.data ? raid.data?.arrays : []).flatMap((g) => g.drives)
  drives.sort((a, b) => Number(needsAttention(b)) - Number(needsAttention(a)))

  return (
    <>
      <PageHeader
        title={t('Festplatten', 'Disks')}
        subtitle={t('Alle eingebauten Platten. Die Systemplatte ist geschützt und kann nie gelöscht werden.', 'All installed disks. The system disk is protected and can never be erased.')}
        actions={
          <>
          <Button onClick={() => navigate('/system?tab=reports&section=drives')}>{t('Einbaupositionen und Zustand', 'Drive bays and health')}</Button>
          <Button icon="refresh" onClick={reload}>
            {t('Neu einlesen', 'Rescan')}
          </Button>
          </>
        }
      />
      {inv.loading && <Loading />}
      {inv.error && <Alert tone="crit">{inv.error}</Alert>}
      {inv.data && gaps.length > 0 && (
        <Alert tone="warn" title={t('Der Zustand mancher Laufwerke ist möglicherweise unvollständig oder veraltet.', 'The state of some drives may be incomplete or out of date.')} className="mb-4">
          {[...new Set(gaps.map((x) => x.error))].map((error) => <p key={error}>{error}</p>)}
          <Button size="sm" icon="refresh" onClick={() => gaps.forEach((x) => void x.reload())}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>
      )}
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
      {requested && inv.data && !selected && (
        <Alert tone="warn" className="mb-4">{t('Die gemeldete Festplatte ist nicht eindeutig auffindbar. Prüfe Anschluss und Seriennummer.', 'Cannot identify the reported disk. Check the connection and serial number.')}</Alert>
      )}
      {inv.data && list.length === 0 && <Empty icon="disk" title={t('Keine Festplatten gefunden', 'No disks found')} />}
      <DiskMap disks={list} pools={inv.data ? pools.data?.pools ?? [] : []} data={map.data} error={map.error} onHealth={setSmartDisk} onSaved={map.reload} />
      <div className="grid gap-4 md:grid-cols-2">
        {drives.map((drive) => {
          const { disk, pool } = drive
          const status = disk?.byId ? map.data?.disks.find((d) => d.byId === disk.byId) : undefined
          const ownName = status?.look?.name
          const focused = !!selected && disk?.byId === selected
          const state = cardState({ drive, status }, t, lang)
          const level = driveLevel(drive)
          return (
            <Card key={drive.key}>
              <div className="flex items-start gap-4">
                <DriveArt disk={disk} level={level} tone={state.tone} missing={drive.condition === 'missing'} className="h-20 w-auto" />
                <div className="min-w-0 flex-1 space-y-1 wrap-anywhere">
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 ref={focused ? heading : undefined} tabIndex={focused ? -1 : undefined} className="text-lg font-semibold">
                      {focused && <span className="sr-only">{disk?.model} {disk?.serial} </span>}
                      {disk ? bytes(disk.sizeBytes, lang) : t('Fehlendes Laufwerk', 'Missing drive')}
                    </h2>
                    {focused && <Badge tone="warn">{t('Aus dem Bericht', 'From report')}</Badge>}
                    <Badge tone={state.tone}>{state.short}</Badge>
                    {disk && <Badge>{disk.rotational ? 'HDD' : 'SSD'}</Badge>}
                  </div>
                  {ownName && <p className="font-medium">{ownName}</p>}
                  <p className="text-sm">{disk ? disk.model || t('Unbekanntes Modell', 'Unknown model') : <span className="font-mono text-xs">{drive.name}</span>}</p>
                  {disk && <p className="text-xs text-stone-600 dark:text-stone-400">
                    {t('Seriennr.', 'Serial')} <span className="font-mono">{disk.serial || '–'}</span>
                    {disk.transport && ` · ${disk.transport.toUpperCase()}`} · <span className="font-mono">{disk.devPath.replace('/dev/', '')}</span>
                  </p>}
                  <p className="pt-1 text-sm text-stone-700 dark:text-stone-300">{state.text}</p>
                  {disk?.reasons && disk.reasons.length > 0 && !drive.pool && !['busy', 'blocked'].includes(drive.condition) && (
                    <p className="text-sm text-stone-600 dark:text-stone-400">{disk.reasons.join(' · ')}</p>
                  )}
                </div>
              </div>
              {(pool || disk?.byId) && (
                <div className="mt-4 flex flex-wrap items-center justify-end gap-x-4 gap-y-2">
                  {pool && (
                    <Link to="/storage" className="mr-auto inline-flex min-h-11 items-center gap-1 text-sm font-medium text-brand-700 hover:underline dark:text-brand-400">
                      {t(`Speicher „${pool.name}“`, `Storage “${pool.name}”`)}{level !== undefined && ` · ${percent(level * 100, lang)} ${t('belegt', 'used')}`}
                      <Icon name="arrow" className="size-4" />
                    </Link>
                  )}
                  {disk?.byId && (
                    <Button size="sm" icon="shield" className="pointer-coarse:min-h-11" onClick={() => setSmartDisk(disk)}>
                      {t('Gesundheit', 'Health')}
                    </Button>
                  )}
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
