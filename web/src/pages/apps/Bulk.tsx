// Mehrfachauswahl unter „Installiert“: Leiste, Rückfrage und Ergebnis je App.
import { useEffect, useRef, useState } from 'react'
import { Alert, Badge, Button, Modal, Spinner } from '../../components/ui'
import { BULK_PARALLEL, bulkCounts, canBulk, clearBulk, startBulk, stopBulk, useBulkRun, type BulkAction, type BulkRun, type BulkStep } from '../../lib/bulkApps'
import type { IconName } from '../../components/icons'
import { usePrefs } from '../../lib/prefs'
import type { S } from '../../api/client'

type T = (de: string, en: string) => string

const look: Record<BulkAction, { icon: IconName; de: string; en: string; doing: [string, string]; ask: (n: number, t: T) => string }> = {
  start: { icon: 'play', de: 'Starten', en: 'Start', doing: ['Apps starten', 'Starting apps'], ask: (n, t) => (n === 1 ? t('1 App starten?', 'Start 1 app?') : t(`${n} Apps starten?`, `Start ${n} apps?`)) },
  stop: { icon: 'stop', de: 'Stoppen', en: 'Stop', doing: ['Apps stoppen', 'Stopping apps'], ask: (n, t) => (n === 1 ? t('1 App stoppen?', 'Stop 1 app?') : t(`${n} Apps stoppen?`, `Stop ${n} apps?`)) },
  update: { icon: 'download', de: 'Aktualisieren', en: 'Update', doing: ['Apps aktualisieren', 'Updating apps'], ask: (n, t) => (n === 1 ? t('1 App aktualisieren?', 'Update 1 app?') : t(`${n} Apps aktualisieren?`, `Update ${n} apps?`)) },
}
const ACTIONS: BulkAction[] = ['start', 'stop', 'update']

const note = (action: BulkAction, t: T) =>
  action === 'stop'
    ? t('Gestoppte Apps sind nicht mehr erreichbar, bis du sie wieder startest. Ihre Daten bleiben erhalten.', 'Stopped apps cannot be reached until you start them again. Their data is kept.')
    : action === 'update'
      ? t('Jede App ist während ihres Updates kurz nicht erreichbar.', 'Each app is briefly unavailable during its update.')
      : ''

export function BulkBar({ apps, selected, onSelect, onClose }: { apps: S['App'][]; selected: S['App'][]; onSelect: (ids: string[]) => void; onClose: () => void }) {
  const { t } = usePrefs()
  const run = useBulkRun()
  const [ask, setAsk] = useState<BulkAction | null>(null)
  const all = selected.length === apps.length
  const fit = ask ? selected.filter((a) => canBulk(a, ask)) : []
  const rest = selected.length - fit.length
  return (
    <div role="group" aria-label={t('Mehrfachauswahl', 'Multiple selection')} className="sticky top-0 z-10 flex flex-wrap items-center gap-2 rounded-xl bg-white/95 p-3 shadow-sm ring-1 ring-stone-900/10 backdrop-blur dark:bg-ink/95 dark:ring-white/10">
      <p role="status" className="mr-auto text-sm font-medium">
        {t(`${selected.length} von ${apps.length} ausgewählt`, `${selected.length} of ${apps.length} selected`)}
      </p>
      <Button size="sm" variant="ghost" onClick={() => onSelect(all ? [] : apps.map((a) => a.id))}>
        {all ? t('Auswahl aufheben', 'Clear selection') : t('Alle auswählen', 'Select all')}
      </Button>
      {ACTIONS.map((action) => {
        const n = selected.filter((a) => canBulk(a, action)).length
        return (
          <Button key={action} size="sm" icon={look[action].icon} disabled={!n || !!run?.active} onClick={() => setAsk(action)}>
            {t(look[action].de, look[action].en)}
            {n > 0 && ` (${n})`}
          </Button>
        )
      })}
      <Button size="sm" variant="ghost" icon="x" onClick={onClose}>
        {t('Fertig', 'Done')}
      </Button>
      <Modal
        open={!!ask}
        onClose={() => setAsk(null)}
        title={ask ? look[ask].ask(fit.length, t) : ''}
        footer={
          <>
            <Button onClick={() => setAsk(null)}>{t('Abbrechen', 'Cancel')}</Button>
            <Button
              variant={ask === 'stop' ? 'danger' : 'primary'}
              disabled={!fit.length || !!run?.active}
              onClick={() => {
                if (ask) void startBulk(ask, fit)
                setAsk(null)
                onClose()
              }}
            >
              {ask && t(look[ask].de, look[ask].en)}
            </Button>
          </>
        }
      >
        <div className="space-y-3 text-sm">
          <ul className="scroll-thin max-h-60 list-disc space-y-1 overflow-y-auto pl-5" tabIndex={0} aria-label={t('Betroffene Apps', 'Affected apps')}>
            {fit.map((a) => (
              <li key={a.id} className="wrap-anywhere">{a.name}</li>
            ))}
          </ul>
          {ask && note(ask, t) && <p>{note(ask, t)}</p>}
          <p className="text-stone-600 dark:text-stone-400">
            {t(`Höchstens ${BULK_PARALLEL} Apps sind gleichzeitig an der Reihe. Scheitert eine, geht es mit den übrigen weiter.`, `At most ${BULK_PARALLEL} apps are processed at the same time. If one fails, the others continue.`)}
          </p>
          {rest > 0 && (
            <p className="text-stone-600 dark:text-stone-400">
              {rest === 1 ? t('1 ausgewählte App bleibt unverändert, weil die Aktion dort gerade nicht passt.', '1 selected app stays unchanged because the action does not apply to it right now.') : t(`${rest} ausgewählte Apps bleiben unverändert, weil die Aktion dort gerade nicht passt.`, `${rest} selected apps stay unchanged because the action does not apply to them right now.`)}
            </p>
          )}
        </div>
      </Modal>
    </div>
  )
}

const stepView = (step: BulkStep, t: T): { tone: 'ok' | 'warn' | 'crit' | 'info' | 'neutral'; text: string } =>
  ({
    waiting: { tone: 'neutral' as const, text: t('Wartet', 'Waiting') },
    running: { tone: 'info' as const, text: t('Läuft …', 'In progress …') },
    done: { tone: 'ok' as const, text: t('Erledigt', 'Done') },
    failed: { tone: 'crit' as const, text: t('Fehlgeschlagen', 'Failed') },
    unknown: { tone: 'warn' as const, text: t('Ergebnis unbekannt', 'Result unknown') },
    skipped: { tone: 'neutral' as const, text: t('Nicht begonnen', 'Not started') },
  })[step]

function summary(run: BulkRun, t: T): string {
  const n = bulkCounts(run.items)
  if (run.active) return t(`${n.finished} von ${n.total} fertig`, `${n.finished} of ${n.total} finished`)
  return [
    t(`${n.done} von ${n.total} erledigt`, `${n.done} of ${n.total} done`),
    n.failed && t(`${n.failed} fehlgeschlagen`, `${n.failed} failed`),
    n.unknown && t(`${n.unknown} mit unbekanntem Ergebnis`, `${n.unknown} with unknown result`),
    n.skipped && t(`${n.skipped} nicht begonnen`, `${n.skipped} not started`),
  ]
    .filter(Boolean)
    .join(', ')
}

/** Fortschritt und Ergebnis des laufenden oder letzten Durchlaufs. */
export function BulkProgress() {
  const { t } = usePrefs()
  const run = useBulkRun()
  const box = useRef<HTMLDivElement>(null)
  const shown = !!run
  // Mit der Auswahlleiste verschwindet auch der Knopf, der den Durchlauf begann.
  useEffect(() => {
    if (shown && document.activeElement === document.body) box.current?.focus()
  }, [shown])
  if (!run) return null
  const n = bulkCounts(run.items)
  const clean = n.done === n.total
  return (
    <div ref={box} tabIndex={-1} className="rounded-md outline-offset-2 focus-visible:outline-2 focus-visible:outline-brand-500">
      <Alert tone={run.active ? 'info' : clean ? 'ok' : 'warn'} title={`${t(...look[run.action].doing)}: ${summary(run, t)}`}>
        <ul className="mt-2 space-y-1.5" aria-label={t('Ergebnis je App', 'Result per app')}>
          {run.items.map((i) => {
            const view = stepView(i.step, t)
            return (
              <li key={i.id} data-bulk={i.id} className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                {i.step === 'running' && <Spinner className="size-3.5" />}
                <span className="min-w-0 font-medium wrap-anywhere">{i.name}</span>
                <Badge tone={view.tone}>{view.text}</Badge>
                {i.error && <span className="basis-full text-xs wrap-anywhere">{i.error}</span>}
                {i.step === 'unknown' && <span className="basis-full text-xs">{t('Der Stand steht unter Aktivitäten.', 'See Activity for the current state.')}</span>}
              </li>
            )
          })}
        </ul>
        <div className="mt-3 flex flex-wrap items-center gap-2">
          {run.active ? (
            <>
              {run.items.some((i) => i.step === 'waiting') && (
                <Button size="sm" disabled={run.stopping} onClick={stopBulk}>
                  {run.stopping ? t('Wird angehalten …', 'Stopping …') : t('Wartende nicht beginnen', 'Skip waiting apps')}
                </Button>
              )}
              <span className="text-xs">{t('Lass oraOS geöffnet, bis alle Apps an der Reihe waren.', 'Keep oraOS open until every app has had its turn.')}</span>
            </>
          ) : (
            <Button size="sm" onClick={clearBulk}>
              {t('Ausblenden', 'Dismiss')}
            </Button>
          )}
        </div>
      </Alert>
    </div>
  )
}
