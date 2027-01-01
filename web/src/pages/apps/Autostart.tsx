// Startreihenfolge: Apps starten nach dem Hochfahren nacheinander statt alle auf einmal.
import { useEffect, useRef, useState } from 'react'
import { api, errorText } from '../../api/client'
import { useEvents } from '../../lib/events'
import { usePrefs } from '../../lib/prefs'
import { MAX_DELAY, MAX_DEPENDENCIES, moveBy, startOrder, waitingFor, type Autostart, type AutostartApp } from '../../lib/resources'
import { useApi } from '../../lib/useApi'
import { Alert, Badge, Button, ErrorText, IconButton, Loading, Modal, TextField, Toggle } from '../../components/ui'

const PATH = '/resources/autostart'
type Draft = { enabled: boolean; delay: string; apps: Autostart['apps'] }

export function AutostartModal({ onClose }: { onClose: () => void }) {
  const { t } = usePrefs()
  const { data, error, reload, set } = useApi<Autostart>(PATH)
  const [draft, setDraft] = useState<Draft>()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [said, setSaid] = useState('')
  const list = useRef<HTMLOListElement>(null)
  const focus = useRef<{ id: string; step: number } | undefined>(undefined)
  useEvents(['apps.changed', 'ws.reconnected'], () => void reload())

  // Beim Umsortieren verliert der Browser den Fokus; er gehört wieder auf dieselbe App.
  useEffect(() => {
    const at = focus.current
    focus.current = undefined
    if (!at) return
    const row = list.current?.querySelector(`[data-row="${CSS.escape(at.id)}"]`)
    const buttons = [...(row?.querySelectorAll('button') ?? [])]
    const same = buttons[at.step < 0 ? 0 : 1]
    ;(same?.disabled ? buttons.find((b) => !b.disabled) : same)?.focus()
  }, [draft])

  const form: Draft | undefined = draft ?? (data && { enabled: data.enabled, delay: String(data.delaySeconds), apps: data.apps })
  const delay = form && /^\d{1,3}$/.test(form.delay.trim()) ? Number(form.delay) : NaN
  const delayOk = delay <= MAX_DELAY
  const change = (next: Partial<Draft>) => form && setDraft({ ...form, ...next })

  const move = (index: number, step: -1 | 1) => {
    if (!form) return
    const app = form.apps[index]!
    focus.current = { id: app.id, step }
    change({ apps: [...moveBy(form.apps, index, step)] })
    setSaid(t(`${app.name}: Platz ${index + step + 1} von ${form.apps.length}`, `${app.name}: position ${index + step + 1} of ${form.apps.length}`))
  }

  const require = (id: string, dependencies: string[]) => form && change({ apps: form.apps.map((a) => (a.id === id ? { ...a, dependencies } : a)) })
  // Voraussetzungen gehen der Liste vor; nur dann lohnt sich der Hinweis.
  const actual = form ? startOrder(form.apps) : []
  const differs = actual.some((a, i) => a.id !== form?.apps[i]?.id)

  const save = async () => {
    if (!form || !delayOk || busy) return
    setBusy(true)
    setErr('')
    try {
      set(await api.put<Autostart>(PATH, { enabled: form.enabled, delaySeconds: delay, order: form.apps.map((a) => a.id), dependencies: Object.fromEntries(form.apps.filter((a) => a.dependencies.length > 0).map((a) => [a.id, a.dependencies])) }))
      onClose()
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
      title={t('Startreihenfolge', 'Start order')}
      footer={
        <>
          <Button className="grow sm:grow-0" disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" className="grow sm:grow-0" busy={busy} disabled={!draft || !delayOk} onClick={() => void save()}>{t('Speichern', 'Save')}</Button>
        </>
      }
    >
      {!form ? (
        error ? (
          <Alert tone="crit" title={error}>
            <Button size="sm" icon="refresh" onClick={() => void reload()}>{t('Erneut versuchen', 'Try again')}</Button>
          </Alert>
        ) : <Loading />
      ) : (
        <div className="space-y-4">
          <Toggle
            checked={form.enabled}
            disabled={busy}
            onChange={(enabled) => change({ enabled })}
            label={t('Apps nacheinander starten', 'Start apps one after another')}
            hint={t('Nach dem Neustart des Servers startet eine App nach der anderen. Das entlastet kleine Geräte.', 'After a server restart, apps start one at a time. This eases the load on small devices.')}
          />
          {form.enabled && (
            <>
              <TextField
                label={t('Pause zwischen zwei Apps (Sekunden)', 'Pause between two apps (seconds)')}
                inputMode="numeric"
                maxLength={3}
                value={form.delay}
                disabled={busy}
                onChange={(e) => change({ delay: e.target.value })}
                error={delayOk ? undefined : t(`Bitte eine ganze Zahl von 0 bis ${MAX_DELAY} eingeben.`, `Enter a whole number from 0 to ${MAX_DELAY}.`)}
              />
              {form.apps.length === 0 ? (
                <p className="text-sm text-stone-600 dark:text-stone-400">{t('Noch keine Apps installiert.', 'No apps installed yet.')}</p>
              ) : (
                <ol ref={list} className="divide-y divide-stone-200/80 rounded-xl ring-1 ring-stone-200/90 dark:divide-white/[0.07] dark:ring-white/[0.07]" aria-label={t('Reihenfolge', 'Order')}>
                  {form.apps.map((a, i) => (
                    <li key={a.id} data-row={a.id} className="flex flex-wrap items-center gap-x-2 py-1 pr-1 pl-3">
                      <span className="w-6 shrink-0 text-sm text-stone-600 tabular-nums dark:text-stone-400" aria-hidden="true">{i + 1}.</span>
                      <span className="min-w-0 flex-1 text-sm font-medium break-words">{a.name}</span>
                      {data?.starting.includes(a.id) && <Badge tone="info">{t('startet noch', 'waiting to start')}</Badge>}
                      <IconButton icon="up" label={t(`${a.name} früher starten`, `Start ${a.name} earlier`)} disabled={busy || i === 0} onClick={() => move(i, -1)} />
                      <IconButton icon="up" className="*:rotate-180" label={t(`${a.name} später starten`, `Start ${a.name} later`)} disabled={busy || i === form.apps.length - 1} onClick={() => move(i, 1)} />
                      {form.apps.length > 1 && <Requires app={a} apps={form.apps} disabled={busy} onChange={(ids) => require(a.id, ids)} />}
                    </li>
                  ))}
                </ol>
              )}
              {differs && (
                <Alert title={t('So wird wirklich gestartet', 'Actual start order')}>
                  <p>{t('Eine App startet immer nach den Apps, die sie braucht: ', 'An app always starts after the apps it needs: ')}{actual.map((a) => a.name).join(' → ')}</p>
                </Alert>
              )}
              <p className="text-xs text-stone-600 dark:text-stone-400">
                {t('Gestoppte Apps bleiben gestoppt. Die Reihenfolge gilt auch nach einem Stromausfall: Spätere Apps hält oraOS dann kurz an, bis sie an der Reihe sind.', 'Stopped apps stay stopped. The order also applies after a power failure: oraOS then briefly holds later apps until it is their turn.')}
              </p>
            </>
          )}
          <span className="sr-only" role="status">{said}</span>
          <ErrorText error={err} />
        </div>
      )}
    </Modal>
  )
}

/** Welche Apps zuerst laufen müssen. Was selbst auf diese App wartet, steht nicht zur Wahl. */
function Requires({ app, apps, disabled, onChange }: { app: AutostartApp; apps: AutostartApp[]; disabled: boolean; onChange: (ids: string[]) => void }) {
  const { t } = usePrefs()
  const blocked = waitingFor(apps, app.id)
  const names = apps.filter((a) => app.dependencies.includes(a.id)).map((a) => a.name)
  const full = app.dependencies.length >= MAX_DEPENDENCIES
  return (
    <details className="basis-full pb-1.5 pl-8 text-xs text-stone-600 dark:text-stone-400">
      <summary className="cursor-pointer py-1 break-words pointer-coarse:py-2.5" aria-label={names.length ? t(`${app.name} startet nach ${names.join(', ')}`, `${app.name} starts after ${names.join(', ')}`) : t(`Voraussetzungen für ${app.name} festlegen`, `Set what ${app.name} needs first`)}>
        {names.length ? t('startet nach ', 'starts after ') + names.join(', ') : t('braucht keine andere App', 'needs no other app')}
      </summary>
      <fieldset disabled={disabled} className="min-w-0">
        <legend className="pb-1">{t('Diese Apps zuerst starten:', 'Start these apps first:')}</legend>
        {apps.filter((a) => a.id !== app.id).map((a) => {
          const on = app.dependencies.includes(a.id)
          const loop = !on && blocked.has(a.id)
          return (
            <label key={a.id} className="flex items-center gap-2 py-1 text-sm pointer-coarse:py-2">
              <input
                type="checkbox"
                className="size-4 shrink-0 accent-brand-600"
                checked={on}
                disabled={loop || (!on && full)}
                onChange={(e) => onChange(e.target.checked ? [...app.dependencies, a.id] : app.dependencies.filter((d) => d !== a.id))}
              />
              <span className="min-w-0 break-words">{a.name}</span>
              {loop && <span className="text-xs">{t(`wartet selbst auf ${app.name}`, `itself waits for ${app.name}`)}</span>}
            </label>
          )
        })}
      </fieldset>
    </details>
  )
}
