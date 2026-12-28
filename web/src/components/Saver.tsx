// Sparmodus und freie Kapazität: schont kleine Geräte wie den Raspberry Pi,
// indem Hintergrundarbeit bei hoher Last, Hitze oder knappem Speicher wartet.
import { useState } from 'react'
import { api, errorText } from '../api/client'
import { useEvents } from '../lib/events'
import { bytes, percent } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { SAVER_RANGE, capacityView, saverReason, type Capacity, type SaverSettings, type SaverStatus } from '../lib/resources'
import { useApi, useInterval } from '../lib/useApi'
import { Alert, Badge, Bar, Button, Card, Details, ErrorText, KV, Loading, TextField, Toggle } from './ui'

const SAVER = '/resources/saver'
const muted = 'text-xs text-stone-600 dark:text-stone-400'

/** Kurzfassung für Home und die Geräteseite. */
export function CapacityBody({ active = true, details = false }: { active?: boolean; details?: boolean }) {
  const { t, lang } = usePrefs()
  const { data, error, reload } = useApi<Capacity>('/resources/capacity')
  useInterval(() => void reload(), 60_000, active)
  if (!data) {
    return error ? (
      <Alert tone="warn" title={t('Kapazität nicht abrufbar', 'Capacity unavailable')}>
        <Button size="sm" icon="refresh" onClick={() => void reload()}>{t('Erneut versuchen', 'Try again')}</Button>
      </Alert>
    ) : <Loading />
  }
  const view = capacityView(data, t)
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={view.tone}>{view.badge}</Badge>
        <p className="text-sm font-medium">{view.text}</p>
      </div>
      {data.totalBytes > 0 && (
        <div className="space-y-1">
          <Bar value={data.totalBytes - data.freeBytes} max={data.totalBytes} label={t('Belegter Arbeitsspeicher', 'Memory in use')} />
          <p className={muted}>{t(`${bytes(data.usableBytes, lang)} für Apps nutzbar`, `${bytes(data.usableBytes, lang)} usable for apps`)}</p>
        </div>
      )}
      {data.limits.length > 0 && <p className={muted}>{t('Zu beachten: ', 'Note: ')}{data.limits.map((r) => saverReason(r, t)).join(', ')}.</p>}
      {details && (
        <Details summary={t('So wird gerechnet', 'How this is calculated')}>
          <KV
            items={[
              [t('Frei', 'Free'), bytes(data.freeBytes, lang)],
              [t('Reserve für das System', 'Reserve for the system'), bytes(data.reserveBytes, lang)],
              [t('Prozessorlast', 'Processor load'), `${percent(data.loadPercent, lang)} (${data.cores} ${t('Kerne', 'cores')})`],
              [t('Kleine Apps (256 MB)', 'Small apps (256 MB)'), data.small],
              [t('Mittlere Apps (768 MB)', 'Medium apps (768 MB)'), data.medium],
              [t('Große Apps (2 GB)', 'Large apps (2 GB)'), data.large],
            ]}
          />
          <p className={`mt-2 ${muted}`}>{t('Das ist eine Schätzung. Der wirkliche Bedarf hängt von der App und ihrer Nutzung ab.', 'This is an estimate. Actual needs depend on the app and how it is used.')}</p>
        </Details>
      )}
    </div>
  )
}

const fields = (s: SaverSettings) => ({ loadPercent: String(s.loadPercent), temperature: String(s.temperature), memoryMiB: String(s.memoryMiB) })
type Draft = ReturnType<typeof fields>
const KEYS = ['loadPercent', 'temperature', 'memoryMiB'] as const

/** Ganze Zahl im erlaubten Bereich, sonst null. */
function parsed(key: keyof Draft, v: string): number | null {
  const [min, max] = SAVER_RANGE[key]
  const n = /^\d{1,4}$/.test(v.trim()) ? Number(v) : NaN
  return n >= min && n <= max ? n : null
}

export function SaverCard() {
  const { t, lang } = usePrefs()
  const saver = useApi<SaverStatus>(SAVER)
  const [draft, setDraft] = useState<Draft>()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useEvents(['system.saver', 'ws.reconnected'], () => void saver.reload())
  useInterval(() => void saver.reload(), 60_000)
  const s = saver.data

  const save = async (next: SaverSettings) => {
    setBusy(true)
    setErr('')
    try {
      saver.set(await api.put<SaverStatus>(SAVER, next))
      setDraft(undefined)
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  const form = draft ?? (s && fields(s))
  const values = form && { loadPercent: parsed('loadPercent', form.loadPercent), temperature: parsed('temperature', form.temperature), memoryMiB: parsed('memoryMiB', form.memoryMiB) }
  const valid = !!values && KEYS.every((k) => values[k] !== null)
  const changed = !!s && !!values && KEYS.some((k) => values[k] !== s[k])
  const field = (key: keyof Draft, label: string, hint: string) => {
    const [min, max] = SAVER_RANGE[key]
    return (
      <TextField
        label={label}
        hint={hint}
        inputMode="numeric"
        value={form?.[key] ?? ''}
        disabled={busy}
        error={values?.[key] === null ? t(`Bitte eine ganze Zahl von ${min} bis ${max} eingeben.`, `Please enter a whole number from ${min} to ${max}.`) : undefined}
        onChange={(e) => form && setDraft({ ...form, [key]: e.target.value })}
      />
    )
  }

  return (
    <Card title={t('Sparmodus und Kapazität', 'Saver mode and capacity')} icon="memory">
      <div className="space-y-5">
        <CapacityBody details />
        {!s ? (
          saver.error ? (
            <div className="flex flex-wrap items-center gap-2">
              <ErrorText error={saver.error} />
              <Button size="sm" icon="refresh" onClick={() => void saver.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
            </div>
          ) : <Loading />
        ) : (
          <div className="space-y-4 border-t border-stone-900/10 pt-4 dark:border-white/10">
            <Toggle
              checked={s.enabled}
              disabled={busy}
              onChange={(enabled) => void save({ enabled, loadPercent: s.loadPercent, temperature: s.temperature, memoryMiB: s.memoryMiB })}
              label={t('Sparmodus für kleine Geräte', 'Saver mode for small devices')}
              hint={t(
                'Bei hoher Last, Hitze oder wenig Arbeitsspeicher wartet Hintergrundarbeit. Verlaufswerte werden seltener gespeichert, das schont die SD-Karte. Nach einem Stromausfall können bis zu 30 Minuten Verlauf fehlen.',
                'Background work waits during high load, heat or low memory. History values are saved less often, which spares the SD card. After a power cut, up to 30 minutes of history may be missing.',
              )}
            />
            {!s.enabled && s.recommended && <p className={muted}>{t('Für dieses Gerät empfohlen.', 'Recommended for this device.')}</p>}
            {s.enabled && (
              <>
                <div role="status" className="flex flex-wrap items-center gap-2 text-sm">
                  <Badge tone={s.active ? 'warn' : 'ok'}>{s.active ? t('Bremst gerade', 'Holding back') : t('Bereit', 'Ready')}</Badge>
                  <span>
                    {s.active
                      ? t(`Hintergrundarbeit wartet: ${s.reasons.map((r) => saverReason(r, t)).join(', ')}.`, `Background work is waiting: ${s.reasons.map((r) => saverReason(r, t)).join(', ')}.`)
                      : t('Hintergrundarbeit läuft normal.', 'Background work runs normally.')}
                  </span>
                </div>
                <p className={`${muted} tabular-nums`}>
                  {t('Last', 'Load')} {percent(s.load, lang)}
                  {s.celsius !== null && ` · ${Math.round(s.celsius)} °C`}
                  {s.freeMiB !== null && ` · ${bytes(s.freeMiB * 1024 ** 2, lang)} ${t('frei', 'free')}`}
                </p>
                <Details summary={t('Schwellen anpassen', 'Adjust thresholds')}>
                  <form
                    className="space-y-4"
                    onSubmit={(e) => {
                      e.preventDefault()
                      if (values && valid && changed && !busy) void save({ enabled: true, loadPercent: values.loadPercent!, temperature: values.temperature!, memoryMiB: values.memoryMiB! })
                    }}
                  >
                    <div className="grid gap-4 sm:grid-cols-3">
                      {field('loadPercent', t('Last ab (%)', 'Load from (%)'), t('100 = alle Kerne beschäftigt', '100 = all cores busy'))}
                      {field('temperature', t('Temperatur ab (°C)', 'Temperature from (°C)'), t('Der Raspberry Pi drosselt selbst ab 80 °C', 'The Raspberry Pi throttles itself from 80 °C'))}
                      {field('memoryMiB', t('Mindestens frei (MiB)', 'Keep free (MiB)'), t(`0 = automatisch${s.memoryMiB === 0 ? `, zurzeit ${s.limitMiB}` : ''}`, `0 = automatic${s.memoryMiB === 0 ? `, currently ${s.limitMiB}` : ''}`))}
                    </div>
                    <Button type="submit" variant="primary" size="sm" busy={busy} disabled={!valid || !changed}>{t('Speichern', 'Save')}</Button>
                  </form>
                </Details>
              </>
            )}
            <ErrorText error={err} />
          </div>
        )}
      </div>
    </Card>
  )
}
