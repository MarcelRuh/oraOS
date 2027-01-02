// Stromverbrauch im Detail: aktueller Wert, gefundene Sensoren und für Admins der Verlauf mit Kostenschätzung.
import { useId, useLayoutEffect, useRef, useState, type PointerEvent } from 'react'
import type { S } from '../api/client'
import { CurveMask, play, useGlide } from '../components/Pulse'
import { Alert, Badge, Loading, Tabs, TextField, cx } from '../components/ui'
import { useEvents } from '../lib/events'
import { dateTime, duration } from '../lib/format'
import { HISTORY, power, useLiveStats, type Live, type Sample } from '../lib/liveStats'
import { usePrefs } from '../lib/prefs'
import { useSession } from '../lib/session'
import { useApi, useInterval } from '../lib/useApi'

type Kind = S['PowerSensor']['kind']
type Scope = S['PowerHistory']['scope']
type Point = S['PowerHistory']['points'][number]

const KINDS: Kind[] = ['system', 'platform', 'cpu', 'ram', 'gpu', 'board', 'psu']
// Beim Netzteil hängt es vom Gerät ab, was der Wert umfasst. Das erklärt dort der Text.
const isPart = (kind: Kind) => kind !== 'system' && kind !== 'psu'
const soft = 'text-stone-600 dark:text-stone-400'
const teal = 'text-teal-700 dark:text-teal-300'

export function watts(value: number, lang: string) {
  return `${value.toLocaleString(lang, { maximumFractionDigits: value < 10 ? 1 : 0 })} W`
}

// ---- Bewegung --------------------------------------------------------------

/** Der neue Wert steht sofort da. Mit amount gleitet er kurz aus der Richtung der Änderung ein, sonst blendet er nur weich über. */
export function useValueMotion(text: string, amount?: number) {
  const ref = useRef<HTMLElement>(null)
  const last = useRef({ text, amount })
  useLayoutEffect(() => {
    const before = last.current
    if (before.text === text) return
    last.current = { text, amount }
    const known = before.amount !== undefined && amount !== undefined && before.amount !== amount
    const from = known && { opacity: 0.6, transform: `translateY(${amount > before.amount! ? '0.125em' : '-0.125em'})` }
    play(ref.current, from ? [from, { opacity: 1, transform: 'translateY(0)' }] : [{ opacity: 0.7 }, { opacity: 1 }], 420, 'ease-out')
  }, [text, amount])
  return ref
}

/** Messbereich der jüngsten Messung. Andere Bereiche gehören nicht in dieselbe Kurve. */
export function powerScope(hist: Sample[]): Scope | undefined {
  return hist.findLast((h) => h.power)?.power?.scope
}

const STEP = 100 / (HISTORY - 1)
const liveY = (value: number, top: number) => 30 - (Math.min(value, top) / top) * 24

/** Live-Kurve im Stil der CPU-Kurve. Fehlende Messwerte bleiben Lücken. */
export function PowerCurve({ hist, className }: { hist: Sample[]; className?: string }) {
  const id = useId().replace(/[^a-zA-Z0-9_-]/g, '')
  const scope = powerScope(hist)
  const wattsOf = (h: Sample) => (h.power && h.power.scope === scope ? h.power.watts : undefined)
  const topOf = (list: Sample[]) => Math.max(1, ...list.map((h) => wattsOf(h) ?? 0)) * 1.25
  const values = hist.map(wattsOf)
  const n = values.length
  const latest = values[n - 1]
  const { line, dot } = useGlide(hist, topOf, 30, ({ u, top }) => {
    const end = latest ?? 0
    return liveY(end + ((values[n - 2] ?? end) - end) * Math.min(u, 1), top)
  })
  const top = topOf(hist)
  const runs: { x: number; y: number }[][] = []
  values.forEach((value, i) => {
    if (value === undefined) return
    if (i === 0 || values[i - 1] === undefined) runs.push([])
    runs[runs.length - 1].push({ x: 100 - (n - 1 - i) * STEP, y: liveY(value, top) })
  })
  const head = latest === undefined ? 30 : liveY(latest, top)
  return (
    <svg viewBox="-2 0 104 32" preserveAspectRatio="none" aria-hidden="true" focusable="false" className={cx('ora-pulse', teal, className)}>
      <linearGradient id={`${id}a`} gradientUnits="userSpaceOnUse" x1="0" y1="0" x2="0" y2="32">
        <stop offset="0" stopColor="currentColor" stopOpacity=".28" />
        <stop offset="1" stopColor="currentColor" stopOpacity="0" />
      </linearGradient>
      <CurveMask id={`${id}m`} />
      <g mask={`url(#${id}m)`}>
        <g ref={line}>
          {runs.map((run) => {
            const path = run.map((p) => `${p.x} ${p.y}`).join('L')
            return (
              <g key={run[0].x}>
                <path d={`M${run[0].x} 30L${path}L${run[run.length - 1].x} 30Z`} fill={`url(#${id}a)`} />
                <path
                  d={`M${path}${run.length === 1 ? 'h0' : ''}`}
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  vectorEffect="non-scaling-stroke"
                />
              </g>
            )
          })}
        </g>
      </g>
      <g ref={dot} opacity={latest === undefined ? 0 : 1} fill="none" strokeLinecap="round">
        <path d={`M100 ${head}h0`} stroke="currentColor" strokeOpacity=".2" strokeWidth="14" vectorEffect="non-scaling-stroke" />
        <path d={`M100 ${head}h0`} stroke="currentColor" strokeWidth="7" vectorEffect="non-scaling-stroke" />
        <path d={`M100 ${head}h0`} stroke="white" strokeWidth="3" vectorEffect="non-scaling-stroke" />
      </g>
    </svg>
  )
}

// ---- Messbereiche ----------------------------------------------------------

function useKinds(): Record<Kind, { name: string; about: string }> {
  const { t } = usePrefs()
  return {
    system: {
      name: t('Gesamtes System', 'Whole system'),
      about: t('Verbrauch des ganzen Servers.', 'Power used by the whole server.'),
    },
    platform: {
      name: t('Plattform', 'Platform'),
      about: t(
        'Prozessor und Teile des Mainboards. Laufwerke, Lüfter und Verluste im Netzteil können fehlen.',
        'Processor and parts of the mainboard. Drives, fans and power supply losses may be missing.',
      ),
    },
    cpu: {
      name: t('Nur CPU', 'CPU only'),
      about: t(
        'Nur der Prozessor. Mainboard, Laufwerke, Lüfter und Verluste im Netzteil sind nicht enthalten.',
        'Only the processor. Mainboard, drives, fans and power supply losses are not included.',
      ),
    },
    ram: { name: t('Arbeitsspeicher', 'Memory'), about: t('Nur die Speichermodule.', 'Only the memory modules.') },
    gpu: {
      name: t('Grafikeinheit', 'Graphics unit'),
      about: t(
        'Je nach Chip zählt der ganze Prozessor mit (SoC). Der Wert kann sich mit der CPU überschneiden.',
        'Depending on the chip, this includes the whole processor (SoC). The value can overlap with the CPU.',
      ),
    },
    board: { name: t('Mainboard', 'Mainboard'), about: t('Vom Mainboard gemeldeter Teilwert.', 'Partial value reported by the mainboard.') },
    psu: {
      name: t('Netzteil', 'Power supply'),
      about: t(
        'Vom Netzteil gemeldet. Je nach Gerät Eingang oder Ausgang, bei mehreren Netzteilen nur eines davon.',
        'Reported by the power supply. Input or output depending on the device; with several power supplies, just one of them.',
      ),
    },
  }
}

function Partial() {
  const { t } = usePrefs()
  return <Badge>{t('Teilwert', 'Partial value')}</Badge>
}

/** Inhalt des Dialogs. Hier läuft die Anzeige im vollen Takt mit, auch wenn die Startseite sie drosselt. */
export function LivePower() {
  return <PowerDetails live={useLiveStats(undefined, true, 'live')} />
}

export function PowerDetails({ live }: { live: Live }) {
  const { t, lang } = usePrefs()
  const { isAdmin } = useSession()
  const kinds = useKinds()
  const { s, hist, offline, error } = live
  const now = s && power(s)
  const shown = now ? watts(now.watts, lang) : '–'
  const value = useValueMotion(shown, now?.watts)
  const sensors: S['PowerSensor'][] = s?.powerSensors?.length
    ? s.powerSensors
    : now
      ? [{ kind: now.scope, name: '', watts: now.watts }]
      : []
  const missing = KINDS.filter((k) => !sensors.some((p) => p.kind === k))

  let about = ''
  if (now) about = kinds[now.scope].about
  else if (!s) about = error || t('Warte auf den ersten Messwert …', 'Waiting for the first reading …')
  else if (sensors.length) about = t('Die gefundenen Sensoren liefern gerade keinen Gesamtwert.', 'The sensors found are not giving an overall value right now.')

  return (
    <div className="@container space-y-6">
      {offline && (
        <Alert tone="warn" title={t('Verbindung unterbrochen', 'Connection lost')}>
          {t('Du siehst den letzten bekannten Stand.', 'You are seeing the last known values.')}
        </Alert>
      )}

      <section className="grid items-center gap-x-6 gap-y-3 @lg:grid-cols-[minmax(9rem,auto)_1fr]">
        <dl>
          <dt className={cx('flex flex-wrap items-center gap-2 text-sm', soft)}>
            {now ? kinds[now.scope].name : t('Aktuell', 'Right now')}
            {now && isPart(now.scope) && <Partial />}
          </dt>
          <dd ref={value} className="mt-0.5 text-4xl font-semibold tracking-tight tabular-nums">{shown}</dd>
        </dl>
        <div className="ora-trace relative h-14 min-w-0">
          <PowerCurve hist={hist} className="absolute inset-0 size-full" />
        </div>
        {about && <p className={cx('text-sm text-pretty @lg:col-span-2', soft)}>{about}</p>}
      </section>

      {s && (
        <section>
          <h3 className="font-semibold">{t('Sensoren', 'Sensors')}</h3>
          {sensors.length > 0 ? (
            <>
              <ul className="mt-1 divide-y divide-stone-900/10 dark:divide-white/10">
                {sensors.map((p, i) => (
                  <li key={`${p.kind}:${p.name}:${i}`} className="flex items-start justify-between gap-4 py-2.5">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <p className="min-w-0 text-sm font-medium wrap-anywhere">
                          {kinds[p.kind].name}
                          {p.name && <span className={cx('font-normal', soft)}> ({p.name})</span>}
                        </p>
                        {isPart(p.kind) && <Partial />}
                      </div>
                      <p className={cx('text-xs leading-5 text-pretty', soft)}>{kinds[p.kind].about}</p>
                    </div>
                    <p className={cx('shrink-0 text-sm tabular-nums', p.watts === undefined ? soft : 'font-semibold')}>
                      {p.watts === undefined ? t('Kein Messwert', 'No reading') : watts(p.watts, lang)}
                    </p>
                  </li>
                ))}
              </ul>
              {sensors.length > 1 && (
                <p className={cx('mt-2 text-xs leading-5 text-pretty', soft)}>
                  {t(
                    'Die Messbereiche können sich überschneiden. Die Werte lassen sich deshalb nicht zusammenzählen.',
                    'The ranges can overlap, so the values cannot be added up.',
                  )}
                </p>
              )}
            </>
          ) : (
            <p className={cx('mt-1 text-sm text-pretty', soft)}>
              {t(
                'oraOS hat auf diesem Server keinen Stromsensor erkannt. Manche Prozessoren, Mainboards und Netzteile bringen einen mit, in virtuellen Maschinen fehlt er meist.',
                'oraOS has not detected a power sensor on this server. Some processors, mainboards and power supplies include one; virtual machines usually do not.',
              )}
            </p>
          )}
          {missing.length > 0 && (
            <p className={cx('mt-1 text-xs leading-5 text-pretty', soft)}>
              {t('Nicht erkannt: ', 'Not detected: ')}
              {missing.map((k) => kinds[k].name).join(', ')}.
            </p>
          )}
        </section>
      )}

      {isAdmin && (s || error) && <History scope={now?.scope} offline={!!offline} />}
    </div>
  )
}

// ---- Verlauf (nur Admins) --------------------------------------------------

function History({ scope, offline }: { scope?: Scope; offline: boolean }) {
  const { t } = usePrefs()
  const kinds = useKinds()
  const [days, setDays] = useState('1')
  // Ohne Live-Wert wählt der Server den zuletzt erfassten Messbereich.
  const { data: loaded, error, reload } = useApi<S['PowerHistory']>(`/system/power/history?days=${days}${scope ? `&scope=${scope}` : ''}`)
  useInterval(() => void reload(), 60_000, !offline)
  useEvents(['ws.reconnected'], () => void reload())
  // Beim Wechsel des Zeitraums bleibt „Heute“ stehen. Fehlt der Live-Wert nur kurz, bleibt auch der Verlauf.
  const [last, setLast] = useState<{ days: string; data: S['PowerHistory'] }>()
  if (loaded && loaded !== last?.data) setLast({ days, data: loaded })
  const kept = last && (!scope || last.data.scope === scope) ? last : undefined
  const data = loaded ?? (kept?.days === days ? kept.data : undefined)
  const day = data ?? kept?.data

  return (
    <section>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
        <h3 className="font-semibold">{t('Verlauf', 'History')}</h3>
        {day && (
          <p className={cx('flex flex-wrap items-center gap-2 text-sm', soft)}>
            {kinds[day.scope].name}
            {isPart(day.scope) && <Partial />}
          </p>
        )}
      </div>
      <Tabs
        tabs={[
          { id: '1', label: t('24 Stunden', '24 hours') },
          { id: '7', label: t('7 Tage', '7 days') },
          { id: '30', label: t('30 Tage', '30 days') },
        ]}
        value={days}
        onChange={setDays}
      />
      <div className="space-y-6">
        {error && !offline && (
          <Alert tone="warn" title={t('Der Verlauf lässt sich gerade nicht laden', 'The history cannot be loaded right now')}>
            {error}
          </Alert>
        )}
        {!data && offline && (
          <p className={cx('text-sm', soft)}>{t('Der Verlauf erscheint, sobald die Verbindung wieder steht.', 'The history appears once the connection is back.')}</p>
        )}
        {/* So hoch wie die Kurve, damit beim Umschalten nichts springt. */}
        {!data && !error && !offline && (
          <div className="grid min-h-54 place-items-center @lg:min-h-62">
            <Loading />
          </div>
        )}
        {data &&
          (data.points.length > 0 ? (
            <Chart key={`${days}:${data.scope}`} data={data} />
          ) : (
            <p className={cx('text-sm text-pretty', soft)}>
              {t(
                'Für diesen Zeitraum gibt es noch keine Messungen. Der Verlauf füllt sich von selbst.',
                'There are no readings for this period yet. The history fills up by itself.',
              )}
            </p>
          ))}
        {day && <Today today={day.today} scope={day.scope} />}
      </div>
    </section>
  )
}

/** Runde Obergrenze, damit 0, Mitte und Spitze der Skala lesbar bleiben. */
export function niceTop(max: number) {
  const value = Math.max(max, 1)
  const unit = 10 ** Math.floor(Math.log10(value))
  return ([1, 1.5, 2, 3, 4, 5, 6, 8].find((n) => n * unit >= value) ?? 10) * unit
}

/** Trennt dort, wo ganze Abschnitte fehlen. Eine Lücke wird nie überbrückt. Der erste Beginn kann auf den Anfang des Zeitraums gekürzt sein. */
export function splitGaps<P extends Pick<Point, 'at'>>(points: P[], interval: number): P[][] {
  const slot = (p: P) => Math.floor(p.at / interval)
  const runs: P[][] = []
  points.forEach((p, i) => {
    if (i === 0 || slot(p) - slot(points[i - 1]) > 1) runs.push([])
    runs[runs.length - 1].push(p)
  })
  return runs
}

function Chart({ data }: { data: S['PowerHistory'] }) {
  const { t, lang } = usePrefs()
  const { from, until, interval } = data
  // at ist der Beginn eines Abschnitts. Er reicht bis zum nächsten, höchstens bis jetzt.
  const slots = data.points.map((p) => {
    const end = Math.max(p.at, Math.min(until, (Math.floor(p.at / interval) + 1) * interval))
    return { ...p, end, mid: (p.at + end) / 2 }
  })
  // Der Zeitpunkt statt der Position: So bleibt die Auswahl beim Nachladen stehen.
  const [at, setAt] = useState<number>()
  const top = niceTop(Math.max(...slots.map((p) => p.watts)))
  const x = (time: number) => Math.min(1000, Math.max(0, ((time - from) / Math.max(1, until - from)) * 1000))
  const y = (value: number) => 100 - (value / top) * 100
  const nearest = (time: number) => slots.reduce((best, p, i) => (Math.abs(p.mid - time) < Math.abs(slots[best].mid - time) ? i : best), 0)
  const index = at === undefined ? slots.length - 1 : nearest(at)
  const picked = slots[index]
  const when = (time: number) => dateTime(new Date(time * 1000).toISOString(), lang)
  const span = new Intl.DateTimeFormat(lang === 'en' ? 'en-GB' : 'de-DE', { dateStyle: 'medium', timeStyle: 'short' }).formatRange(picked.at * 1000, picked.end * 1000)
  const runs = splitGaps(slots, interval)
  const step = interval < 3600 ? t(`${interval / 60} Minuten`, `${interval / 60} minutes`) : t(`${interval / 3600} Stunden`, `${interval / 3600} hours`)

  function pick(e: PointerEvent<SVGSVGElement>) {
    const box = e.currentTarget.getBoundingClientRect()
    if (box.width) setAt(slots[nearest(from + ((e.clientX - box.left) / box.width) * (until - from))].mid)
  }

  return (
    <div>
      <p className="flex flex-wrap items-baseline justify-between gap-x-3 text-sm">
        <span className={soft}>{span}</span>
        <span className="font-semibold tabular-nums">{watts(picked.watts, lang)}</span>
      </p>
      <div className="mt-4 grid grid-cols-[auto_1fr] gap-x-3">
        <div aria-hidden="true" className={cx('-my-1.5 flex flex-col justify-between text-right text-xs leading-none tabular-nums', soft)}>
          <span>{watts(top, lang)}</span>
          <span>{watts(top / 2, lang)}</span>
          <span>0 W</span>
        </div>
        {/* Maus und Finger wählen direkt in der Kurve, Tastatur und Vorlesehilfen über den unsichtbaren Regler. */}
        <div className="relative min-w-0 rounded-sm has-focus-visible:outline-2 has-focus-visible:outline-offset-4 has-focus-visible:outline-(--focus-ring)">
          <svg
            viewBox="0 0 1000 100"
            preserveAspectRatio="none"
            aria-hidden="true"
            focusable="false"
            onPointerDown={pick}
            onPointerMove={pick}
            className={cx('block h-32 w-full cursor-crosshair touch-pan-y overflow-visible @lg:h-40', teal)}
          >
            <path d="M0 0H1000V100H0Z" fill="transparent" />
            {[0, 50, 100].map((line) => (
              <path key={line} d={`M0 ${line}H1000`} stroke="currentColor" strokeOpacity=".18" vectorEffect="non-scaling-stroke" />
            ))}
            {runs.map((run) => {
              const [first, last] = [run[0], run[run.length - 1]]
              // Bis an die Ränder der Abschnitte gezeichnet, so bleibt auch ein einzelner sichtbar.
              const path = [`${x(first.at)} ${y(first.watts)}`, ...run.map((p) => `${x(p.mid)} ${y(p.watts)}`), `${x(last.end)} ${y(last.watts)}`].join('L')
              return (
                <g key={first.at}>
                  <path d={`M${x(first.at)} 100L${path}L${x(last.end)} 100Z`} fill="currentColor" fillOpacity=".12" />
                  <path d={`M${path}`} fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
                </g>
              )
            })}
            <path d={`M${x(picked.mid)} 0V100`} stroke="currentColor" strokeOpacity=".45" vectorEffect="non-scaling-stroke" />
            <path d={`M${x(picked.mid)} ${y(picked.watts)}h0`} stroke="currentColor" strokeWidth="9" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
          </svg>
          <input
            type="range"
            className="sr-only"
            min={0}
            max={slots.length - 1}
            step={1}
            value={index}
            aria-label={t('Messpunkt auswählen', 'Choose a reading')}
            aria-valuetext={`${span}: ${watts(picked.watts, lang)}`}
            onChange={(e) => setAt(slots[Number(e.target.value)].mid)}
          />
        </div>
        <div className={cx('col-start-2 mt-2 flex justify-between gap-3 text-xs', soft)}>
          <span>{when(from)}</span>
          <span className="text-right">{when(until)}</span>
        </div>
      </div>
      <p className={cx('mt-2 text-xs leading-5 text-pretty', soft)}>
        {t(`Jeder Wert ist der Durchschnitt aus ${step}.`, `Each value is the average over ${step}.`)}
        {runs.length > 1 && t(' In den Lücken wurde nichts gemessen.', ' Nothing was measured in the gaps.')}
      </p>
    </div>
  )
}

// ---- Heute und Kosten ------------------------------------------------------

const EXAMPLE_PRICE = 0.35
const PRICE_KEY = 'oraos.powerPrice'

/** €/kWh aus einer Eingabe mit Komma oder Punkt. Ungültig oder über 10 €: undefined. */
export function parsePrice(text: string): number | undefined {
  const clean = text.replace('€', '').trim().replace(',', '.')
  if (!/^(\d{1,2}(\.\d{0,4})?|\.\d{1,4})$/.test(clean)) return undefined
  const price = Number(clean)
  return price <= 10 ? price : undefined
}

/** Ø heute auf 30 Tage zu je 24 Stunden gerechnet. */
export function monthlyCost(averageWatts: number, price: number) {
  return (averageWatts * 720 * price) / 1000
}

function storedPrice() {
  try {
    return parsePrice(localStorage.getItem(PRICE_KEY) ?? '')
  } catch {
    return undefined
  }
}

function Today({ today, scope }: { today: S['PowerHistory']['today']; scope: Scope }) {
  const { t, lang } = usePrefs()
  const number = (value: number, digits: number) => value.toLocaleString(lang, { maximumFractionDigits: digits })
  const [own, setOwn] = useState(storedPrice)
  const [text, setText] = useState(() => number(own ?? EXAMPLE_PRICE, 4))
  const price = parsePrice(text)
  const average = today.averageWatts

  // Gespeichert wird nur ein gültiger Preis. Ein leeres Feld vergisst ihn wieder.
  function change(next: string) {
    setText(next)
    const value = parsePrice(next)
    if (value === undefined && next.trim() !== '') return
    setOwn(value)
    try {
      if (value === undefined) localStorage.removeItem(PRICE_KEY)
      else localStorage.setItem(PRICE_KEY, String(value))
    } catch {
      // Ohne Speicher gilt der Preis nur, solange der Dialog offen ist.
    }
  }

  const tiles = [
    { label: t('Durchschnitt', 'Average'), value: average === undefined ? '–' : watts(average, lang) },
    { label: t('Spitze', 'Peak'), value: today.peakWatts === undefined ? '–' : watts(today.peakWatts, lang) },
    { label: t('Gemessene Energie', 'Measured energy'), value: today.kWh === undefined ? '–' : `${number(today.kWh, today.kWh < 1 ? 3 : 2)} kWh` },
    { label: t('Erfasste Zeit', 'Time covered'), value: today.seconds <= 0 ? '–' : today.seconds < 60 ? t('unter 1 Min.', 'under 1 min') : duration(today.seconds, lang) },
  ]
  const title = {
    system: t('Geschätzte Stromkosten für 30 Tage', 'Estimated electricity cost for 30 days'),
    platform: t('Geschätzte Kosten für 30 Tage, nur Plattform', 'Estimated cost for 30 days, platform only'),
    cpu: t('Geschätzte Kosten für 30 Tage, nur CPU', 'Estimated cost for 30 days, CPU only'),
  }[scope]

  return (
    <>
      <div>
        <h3 className="font-semibold">{t('Heute', 'Today')}</h3>
        <dl className="mt-2 grid grid-cols-2 gap-2 @lg:grid-cols-4">
          {tiles.map((tile) => (
            <div key={tile.label} className="min-w-0 rounded-xl bg-stone-100/80 px-3 py-2.5 dark:bg-white/[0.05]">
              <dt className={cx('text-xs', soft)}>{tile.label}</dt>
              <dd className="text-lg font-semibold tabular-nums">{tile.value}</dd>
            </div>
          ))}
        </dl>
        <p className={cx('mt-2 text-xs leading-5 text-pretty', soft)}>
          {t(
            'Seit Mitternacht nach der Uhr des Servers. Zeiten ohne Messung sind nicht hochgerechnet.',
            'Since midnight by the server clock. Times without readings are not filled in.',
          )}
        </p>
      </div>

      <div>
        <h3 className="font-semibold">{title}</h3>
        <div className="mt-2 grid items-start gap-x-6 gap-y-4 @lg:grid-cols-2">
          <div>
            {average === undefined ? (
              <p className={cx('text-sm text-pretty', soft)}>
                {t('Die Schätzung erscheint, sobald heute Messwerte vorliegen.', 'The estimate appears once there are readings for today.')}
              </p>
            ) : price === undefined ? (
              <p className={cx('text-sm text-pretty', soft)}>
                {t('Trag einen gültigen Strompreis ein, dann erscheint hier die Schätzung.', 'Enter a valid electricity price and the estimate appears here.')}
              </p>
            ) : (
              <>
                <p className="text-2xl font-semibold tracking-tight tabular-nums">
                  {monthlyCost(average, price).toLocaleString(lang, { style: 'currency', currency: 'EUR' })}
                </p>
                <p className={cx('mt-1 text-xs leading-5 text-pretty tabular-nums', soft)}>
                  {t(
                    `${number(average, 1)} W im Schnitt heute × 720 Stunden ÷ 1000 × ${number(price, 4)} €/kWh`,
                    `${number(average, 1)} W average today × 720 hours ÷ 1000 × €${number(price, 4)}/kWh`,
                  )}
                </p>
              </>
            )}
            {scope !== 'system' && (
              <p className="mt-2 text-sm text-pretty">
                {t(
                  'Das ist nur ein Teil der Stromkosten. Der ganze Server verbraucht mehr.',
                  'This is only part of the electricity cost. The whole server uses more.',
                )}
              </p>
            )}
          </div>
          <TextField
            label={t('Strompreis in € pro kWh', 'Electricity price in € per kWh')}
            inputMode="decimal"
            autoComplete="off"
            value={text}
            onChange={(e) => change(e.target.value)}
            error={price === undefined && text.trim() !== '' ? t('Gib einen Preis zwischen 0 und 10 € ein, zum Beispiel 0,35.', 'Enter a price between €0 and €10, for example 0.35.') : undefined}
            hint={
              own === undefined
                ? t('0,35 €/kWh ist nur ein Beispiel. Trag deinen eigenen Preis ein.', '€0.35/kWh is only an example. Enter your own price.')
                : t('Gilt nur in diesem Browser.', 'Only applies in this browser.')
            }
          />
        </div>
      </div>
    </>
  )
}
