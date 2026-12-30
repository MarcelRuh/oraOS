import { useEffect, useState } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { bytes } from '../lib/format'
import { smartHealth } from '../lib/labels'
import { poolCapacity } from '../lib/poolLayouts'
import { usePrefs } from '../lib/prefs'
import { diskLabel, diskName } from '../pages/Disks'
import { Icon } from './icons'
import { Alert, Badge, Button, cx, ErrorText, Modal } from './ui'

export function PoolDiagram({ layout, disks }: { layout: S['Layout']; disks: S['Disk'][] }) {
  const { t, lang } = usePrefs()
  const capacity = poolCapacity(layout, disks)
  if (!capacity) return <Alert tone="warn">{t('Die Kapazität ist momentan unbekannt.', 'The capacity is currently unknown.')}</Alert>
  const parts = [
    { label: t('Nutzbar', 'Usable'), value: capacity.usable, text: layout.usableText, color: 'text-cyan-600 dark:text-cyan-400' },
    { label: t('Ausfallschutz', 'Redundancy'), value: capacity.redundancy, color: 'text-violet-600 dark:text-violet-400' },
    { label: t('ZFS-Reserve', 'ZFS reserve'), value: capacity.reserve, color: 'text-stone-500 dark:text-stone-400' },
    { label: t('Ungenutzt', 'Unused'), value: capacity.unused, color: 'text-amber-600 dark:text-amber-400' },
  ]
  const byId = new Map(disks.map((disk) => [disk.byId, disk]))
  const groups = layout.vdevs.map((v, i) => ({
    ids: v.disks,
    title: layout.kind === 'pairs' ? t(`Spiegelpaar ${i + 1}`, `Mirror pair ${i + 1}`) : layout.title,
  }))
  if (layout.unused?.length) groups.push({ ids: layout.unused, title: t('Bleibt frei', 'Left free') })

  return (
    <section className="space-y-3 rounded-xl bg-stone-50 p-3 text-sm dark:bg-ink/60" aria-label={t('Aufteilung', 'Layout preview')}>
      <div className="flex flex-wrap justify-between gap-x-3 gap-y-1 font-semibold">
        <h3>{t('Geschätzte Kapazität', 'Estimated capacity')}</h3>
        <span>{bytes(capacity.total, lang)} {t('brutto', 'raw')}</span>
      </div>
      <svg className="h-3 w-full rounded-full" aria-hidden="true">
        {parts.map((part, i) => (
          <rect
            key={part.label}
            x={parts.slice(0, i).reduce((sum, p) => sum + p.value, 0) * 100 / capacity.total + '%'}
            width={part.value * 100 / capacity.total + '%'}
            height="100%"
            className={part.color}
            fill="currentColor"
          />
        ))}
      </svg>
      <dl className="grid gap-x-4 gap-y-1 tabular-nums sm:grid-cols-2">
        {parts.map((part) => (
          <div className="flex flex-wrap items-baseline justify-between gap-x-1" key={part.label}>
            <dt><span className={cx('mr-2 inline-block size-2 rounded-full bg-current', part.color)} />{part.label}</dt>
            <dd className="font-medium">{part.text ?? bytes(part.value, lang)}</dd>
          </div>
        ))}
      </dl>
      {groups.map(({ title, ids }, i) => (
        <div key={ids[0]} className={cx('border-l-2 pl-3', i < layout.vdevs.length ? 'border-brand-500' : 'border-stone-400')}>
          <h4 className="mb-1 font-semibold">{title}</h4>
          <ul className="grid gap-2 sm:grid-cols-2">
            {ids.map((id) => {
              const d = byId.get(id)
              return (
                <li key={id} className="flex items-start gap-2 rounded-md bg-white px-2 py-1.5 dark:bg-card">
                  <Icon name="disk" className="mt-0.5 size-4 shrink-0" />
                  <div className="min-w-0 [overflow-wrap:anywhere]">
                    {d && diskLabel(d, lang)}
                    <div className="font-mono text-xs text-stone-600 dark:text-stone-400">{d?.serial || diskName(id)}</div>
                  </div>
                </li>
              )
            })}
          </ul>
        </div>
      ))}
    </section>
  )
}

type Result = { report?: S['SmartReport']; error?: string }

// Die Eltern starten den Assistenten bei geändertem Inventar neu.
// Eine normale Aktualisierung der Seite darf die Abfragen nicht wiederholen.
export function DiskReview({
  title, step, summary, disks, onBack, onClose, onPreview, busy, error,
}: {
  title: string
  step?: string
  summary: string
  disks: S['Disk'][]
  onBack: () => void
  onClose: () => void
  onPreview: () => void
  busy: boolean
  error: string
}) {
  const { t, lang } = usePrefs()
  const [targets] = useState(() => disks.map((disk) => disk.byId))
  const [attempt, setAttempt] = useState(0)
  const [results, setResults] = useState<Record<string, Result>>({})
  const [accepted, setAccepted] = useState(false)
  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    // Auch bei vielen Platten höchstens drei gleichzeitige SMART-Abfragen.
    const queue = targets.slice()
    async function readNext() {
      while (!signal.aborted) {
        const id = queue.shift()
        if (!id) return
        let result: Result
        try {
          const report = await api.get<S['SmartReport']>(`/disks/${enc(diskName(id))}/smart?refresh=1`, signal)
          result = { report }
        } catch (e) {
          result = { error: errorText(e) }
        }
        if (!signal.aborted) setResults((previous) => ({ ...previous, [id]: result }))
      }
    }
    for (let i = 0; i < Math.min(3, targets.length); i++) void readNext()
    return () => controller.abort()
  }, [targets, attempt])

  const done = targets.length > 0 && targets.every((id) => results[id])
  const warning = targets.some((id) => results[id]?.report?.health !== 'ok')
  const retry = () => {
    setResults({})
    setAccepted(false)
    setAttempt((n) => n + 1)
  }

  return (
    <Modal
      open wide title={title} closeDisabled={busy} onClose={onClose}
      footer={
        <>
          <Button disabled={busy} onClick={onBack}>{t('Zurück', 'Back')}</Button>
          <Button variant="primary" busy={busy} disabled={!done || (warning && !accepted)} onClick={onPreview}>
            {t('Vorschau anzeigen', 'Show preview')}
          </Button>
        </>
      }
    >
      <div>
        <h3 tabIndex={-1} data-autofocus className="font-semibold">{step ?? t('Schritt 3 von 3 · SMART-Zustand', 'Step 3 of 3 · SMART health')}</h3>
        <p className="text-sm [overflow-wrap:anywhere]">{summary}</p>
      </div>
      <ul className="divide-y divide-stone-200 dark:divide-stone-800">
        {disks.map((disk) => {
          const result = results[disk.byId]
          const report = result?.report
          const health = smartHealth(report?.health ?? 'unknown', t)
          return (
            <li className="space-y-1 py-3 text-sm [overflow-wrap:anywhere]" key={disk.byId}>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <strong>{diskLabel(disk, lang)}</strong>
                {result && <Badge tone={health.tone}>{health.text}</Badge>}
              </div>
              <p className="font-mono text-xs">{disk.serial || diskName(disk.byId)}</p>
              {result?.error && <ErrorText error={result.error} />}
              {report && (
                <>
                  <p>{report.summary}{report.temperatureC != null && ` · ${report.temperatureC} °C`}</p>
                  {report.reasons?.map((reason) => <p key={reason}>{reason}</p>)}
                </>
              )}
              {disk.hasData && <p className="font-medium text-amber-700 dark:text-amber-400">{t('Vorhandene Daten werden beim Ausführen gelöscht.', 'Existing data will be erased on execution.')}</p>}
            </li>
          )
        })}
      </ul>
      <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
        <p role="status">{t('SMART-Abfragen abgeschlossen', 'SMART checks complete')} · {Object.keys(results).length} / {targets.length}</p>
        <Button size="sm" icon="refresh" disabled={!done || busy} onClick={retry}>{t('Neu prüfen', 'Check again')}</Button>
      </div>
      {done && warning && (
        <Alert tone="warn" title={t('Zustand auffällig oder unbekannt', 'Health warning or unknown status')}>
          <p>{t('Verwende möglichst nur gesunde Platten. Eine defekte Platte kann zu Datenverlust führen.', 'Use healthy disks whenever possible. A failing disk can cause data loss.')}</p>
          <label className="mt-1 flex min-h-11 cursor-pointer items-center gap-2 font-medium">
            <input type="checkbox" className="size-4 shrink-0 accent-brand-600" disabled={busy} checked={accepted} onChange={(e) => setAccepted(e.target.checked)} />
            {t('Ich kenne das Risiko und möchte fortfahren.', 'I understand the risk and want to continue.')}
          </label>
        </Alert>
      )}
      <ErrorText error={error} />
    </Modal>
  )
}
