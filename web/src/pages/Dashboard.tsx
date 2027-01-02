import { Horizon } from '../components/Horizon'
import { memo, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import type { S } from '../api/client'
import { useApi, useInterval, type Loaded } from '../lib/useApi'
import { WidgetLayout } from './WidgetLayout'
import { LivePower, PowerCurve, powerScope, useValueMotion, watts } from './PowerDetails'
import { FileSyncNotice } from './FileSyncProgress'
import { TemplateIcon } from './vms/TemplateIcon'
import { LxcIcon } from './lxc/LxcIcon'
import { stateView as lxcState } from './lxc/types'
import { stateView, type Vm } from './vms/types'
import { byUrgency, isProblem, issueHref, needsAttention } from './apps/attention'
import { nextSort, type AppSort } from '../lib/appSort'
import { overLimit, usageOrder } from '../lib/appUsageView'
import { thresholdText } from '../lib/appCare'
import { useAppUsage, useUsage } from '../lib/useAppUsage'
import { PREVIEW_COUNTS, parseSort, sortValue, toggleFavorite, useHomePrefs, type HomePrefs } from '../lib/homePrefs'
import { useSteadyOrder } from '../lib/useSteadyOrder'
import { useAutoEco } from '../lib/eco'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { useSession } from '../lib/session'
import { Link } from '../lib/router'
import { bytes, cpuUsage, duration, percent, ramUsage, rate } from '../lib/format'
import { appState, poolHealth, poolSpace } from '../lib/labels'
import { clock, longDate, useNow } from '../lib/useNow'
import { Alert, Badge, Bar, Button, Field, IconButton, Loading, Modal, Select, Toggle, cx } from '../components/ui'
import { Launchpad } from '../components/Launchpad'
import { PiNotice } from '../components/PiHealth'
import { BackupBody, TransfersBody } from '../components/HomeCards'
import './desktop-grid.css'
import { CapacityBody } from '../components/Saver'
import { AppLogo } from '../components/AppLogo'
import { AppUsageModal } from '../components/AppUsage'
import { appIconUrl } from '../lib/appIcon'
import { useHomeIcons } from '../lib/homeIcons'
import { Icon, type IconName } from '../components/icons'
import { CurveMask, HealthPill, Pulse, PulseDot, healthLabel, healthText, lessMotion, play, useGlide } from '../components/Pulse'
import { HISTORY, health as sysHealth, hottest, memPercent, memory, nics, power, useEnergy, useLiveStats, type Arc, type HomePools, type Live, type PoolState, type Sample, type Stats } from '../lib/liveStats'
import { homeDrives, homeTotal, type SingleView } from '../lib/singleStorage'
import { raidState, raidSync } from '../lib/raidStorage'
import { useRaid } from '../lib/useRaid'
import { PACKAGES_HREF, packageNotice, type PackageStatus } from '../lib/packageUpdates'
import './dashboard-motion.css'

type T = (de: string, en: string) => string
/* ---------------------------------------------------------------- Bausteine */

function Widget({ title, icon, action, children, className }: { title: string; icon: IconName; action?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <section className={cx('glass ora-card rounded-2xl p-4 sm:p-5', className)}>
      <header className="mb-4 flex items-center justify-between gap-2">
        <h2 className="flex items-center gap-2 text-sm font-semibold tracking-tight">
          <Icon name={icon} className="size-[1.125rem] text-brand-600 dark:text-brand-400" />
          {title}
        </h2>
        {action}
      </header>
      {children}
    </section>
  )
}

function WidgetLink({ to, children }: { to: string; children: ReactNode }) {
  return (
    // Auf dem Handy 44 px Trefferfläche; der negative Rand hält die Kopfzeile gleich hoch.
    <Link to={to} className="inline-flex items-center justify-end rounded text-xs font-semibold text-brand-700 hover:underline pointer-coarse:-my-3.5 pointer-coarse:min-h-11 pointer-coarse:min-w-11 dark:text-brand-400">
      {children}
    </Link>
  )
}

// Linie über die letzten Messpunkte, neuester rechts.
function points(vals: number[], max: number): string {
  const step = 100 / (HISTORY - 1)
  const off = 100 - (vals.length - 1) * step
  return vals.map((v, i) => `${(off + i * step).toFixed(2)},${(31 - (v / max) * 27).toFixed(2)}`).join(' ')
}

const netTop = (hist: Sample[]) => Math.max(64 * 1024, ...hist.map((h) => Math.max(h.rx, h.tx)))

function NetChart({ hist }: { hist: Sample[] }) {
  const id = 'n' + useId().replace(/[^a-zA-Z0-9_-]/g, '')
  const { line } = useGlide(hist, netTop, 31)
  const max = netTop(hist)
  const rx = hist.map((h) => h.rx)
  const tx = hist.map((h) => h.tx)
  const start = (100 - (hist.length - 1) * (100 / (HISTORY - 1))).toFixed(2)
  return (
    <svg viewBox="0 0 100 32" preserveAspectRatio="none" className="h-16 w-full" aria-hidden="true">
      <defs>
        <CurveMask id={id} />
      </defs>
      {[8, 16, 24].map((y) => (
        <line key={y} x1="0" x2="100" y1={y} y2={y} strokeWidth="1" strokeDasharray="2 3" vectorEffect="non-scaling-stroke" className="stroke-stone-900/10 dark:stroke-white/[0.07]" />
      ))}
      {hist.length > 1 && (
        <g mask={`url(#${id})`}>
          <g ref={line}>
            <polygon points={`${start},32 ${points(rx, max)} 100,32`} className="fill-ora-cyan/15" />
            <polyline points={points(rx, max)} fill="none" strokeWidth="1.75" strokeLinejoin="round" vectorEffect="non-scaling-stroke" className="stroke-ora-cyan" />
            <polyline points={points(tx, max)} fill="none" strokeWidth="1.75" strokeLinejoin="round" vectorEffect="non-scaling-stroke" className="stroke-brand-500" />
          </g>
        </g>
      )}
    </svg>
  )
}

/* ---------------------------------------------------------------- Widgets */

function greeting(h: number, t: T): string {
  if (h >= 5 && h < 11) return t('Guten Morgen', 'Good morning')
  if (h >= 11 && h < 18) return t('Hallo', 'Hello')
  return t('Guten Abend', 'Good evening')
}

// Hält die zweite Zeile frei, damit beim ersten Messwert nichts nach unten springt.
const blank = '\u00a0'

// Mit onOpen ist die ganze Kachel ein Knopf: Er steht in der Beschriftung, seine Fläche deckt auch die Werte ab.
type StatProps = { icon: IconName; label: string; value: string; amount?: number; sub?: string; tone: string; className?: string; onOpen?: () => void }

function Stat({ icon, label, value, amount, sub, tone, className, onOpen }: StatProps) {
  const { t } = usePrefs()
  // Die Zahl wechselt sofort auf den echten Wert und setzt sich nur weich ab, ohne Hochzählen.
  const ref = useValueMotion(value, amount)
  const head = (
    <>
      <Icon name={icon} className={cx('size-4 shrink-0 @xl:size-5', tone)} />
      {label}
    </>
  )
  return (
    <div className={cx('min-w-0', onOpen && 'relative', className)}>
      <dt className="flex items-center gap-1.5 text-xs font-medium text-stone-600 @xl:gap-2 @xl:text-sm dark:text-stone-300">
        {onOpen ? (
          <button
            type="button"
            aria-haspopup="dialog"
            aria-label={t(`${label}, Details anzeigen`, `${label}, show details`)}
            onClick={onOpen}
            className="group/stat flex min-w-0 items-center gap-1.5 text-left outline-none after:absolute after:-inset-2 after:rounded-xl after:transition-colors hover:after:bg-stone-900/[0.05] focus-visible:after:outline-2 focus-visible:after:outline-(--focus-ring) @xl:gap-2 @2xl:after:left-1 dark:hover:after:bg-white/[0.06]"
          >
            {head}
            <Icon name="chevron" className="size-3.5 shrink-0 transition-transform group-hover/stat:translate-x-0.5 motion-reduce:transition-none" />
          </button>
        ) : (
          head
        )}
      </dt>
      <dd ref={ref} className="mt-1 text-[1.0625rem] font-semibold tracking-tight tabular-nums @md:text-xl @3xl:text-2xl">{value}</dd>
      {sub && <dd className="text-xs leading-5 text-pretty text-stone-600 tabular-nums dark:text-stone-400">{sub}</dd>}
    </div>
  )
}

const accent = {
  ok: 'text-brand-600 dark:text-brand-400',
  warn: 'text-amber-700 dark:text-amber-300',
  crit: 'text-red-700 dark:text-red-400',
}

const pill = 'inline-flex max-w-full items-center gap-2 rounded-full bg-white/70 px-3 py-1 text-xs font-semibold ring-1 ring-stone-900/10 dark:bg-white/[0.06] dark:ring-white/10'

type LiveProps = { pools: PoolState[]; active: boolean }

// Begrüßung mit dem Ora-Puls. Jede Messung zeichnet nur Zustand, Kennzahlen und Verläufe neu, nicht den Kopf.
function Hero({ pools, info, active }: LiveProps & { info: Loaded<S['SystemInfo']> }) {
  const { t, lang } = usePrefs()
  const { user } = useSession()
  const now = useNow()
  return (
    <section aria-labelledby="home-hello" className="glass ora-overview relative isolate overflow-hidden rounded-3xl">
      <Horizon className="ora-horizon" />
      <div className="ora-stagger flex flex-col gap-5 p-4 pb-0 @sm:p-5 @sm:pb-0 @xl:gap-6 @xl:p-7 @xl:pb-0">
        <div className="flex items-center justify-between gap-3 @xl:gap-6">
          <div className="min-w-0">
            <HeroState pools={pools} active={active} />
            <h1 id="home-hello" className="mt-3 text-2xl font-semibold tracking-[-0.035em] text-balance wrap-anywhere @xl:text-[2.125rem] @xl:leading-tight">
              {greeting(now.getHours(), t)}, {user.name}
            </h1>
            <p className="mt-1.5 text-[0.8125rem] text-pretty @max-xs:min-h-[2lh] wrap-anywhere text-stone-600 @xl:text-sm dark:text-stone-300">
              {longDate(now, lang)}
              {info.data && (
                <>
                  <span aria-hidden="true"> · </span>
                  <bdi>{info.data.hostname}</bdi>
                  <span aria-hidden="true"> · </span>
                  <span className="whitespace-nowrap">oraOS {info.data.version}</span>
                </>
              )}
            </p>
          </div>
          <p className="ora-clock hidden shrink-0 font-display text-4xl leading-none font-semibold tracking-tight tabular-nums @2xl:block @4xl:text-5xl @5xl:text-6xl" aria-hidden="true">
            {clock(now, lang)}
          </p>
        </div>
        <HeroMetrics pools={pools} active={active} />
      </div>
      <HeroTrends pools={pools} active={active} />
    </section>
  )
}

function HeroState({ pools, active }: LiveProps) {
  const { t } = usePrefs()
  const { s, health: last, error, offline } = useLiveStats(pools, active, 'home')
  // Ohne Verbindung sagt die letzte Messung nichts mehr über das System, ein bekanntes Speicherproblem aber schon.
  const health = offline ? sysHealth(undefined, [], pools) : last
  if ((!s || offline) && health.reason !== 'pool')
    return (
      <p className={cx(pill, 'text-stone-600 dark:text-stone-300')}>
        <span aria-hidden="true" className="size-2 rounded-full bg-stone-400" />
        <span className="truncate">{offline ? t('Verbindung unterbrochen', 'Connection lost') : error || t('Verbinde …', 'Connecting …')}</span>
      </p>
    )
  return (
    <HealthPill health={health} className={cx(pill, healthText[health.level], health.level !== 'ok' && 'hover:bg-white dark:hover:bg-white/10 pointer-coarse:min-h-11')}>
      <PulseDot level={health.level} />
      <span className="truncate">{healthLabel(health, t)}</span>
    </HealthPill>
  )
}

// CPU-Kachel und Verlauf färben nur nach Systemlast – ein Pool-Problem steht in der Pille.
const loadLevel = ({ s, hist, health }: Live) => (health.reason === 'pool' ? sysHealth(s, hist).level : health.level)

// Schmal stehen Temperatur und Stromverbrauch unter dem Netzwerk nebeneinander, mittel als zweite Reihe,
// breit alle fünf in einer, mit etwas mehr Platz für die Netzwerkrate. Die Verläufe darunter nutzen dieselben Spalten.
const wideColumns = '@4xl:grid-cols-[7fr_10fr_11fr_10fr_10fr]'
const third = '@2xl:col-span-2 @4xl:col-span-1'
const half = '@2xl:col-span-3 @4xl:col-span-1'
// Am Anfang der zweiten Reihe ohne Trennlinie.
const rowStart = cx(half, '@2xl:@max-4xl:border-l-0! @2xl:@max-4xl:pl-0!')

function HeroMetrics({ pools, active }: LiveProps) {
  return <Metrics live={useLiveStats(pools, active, 'home')} />
}

export function Metrics({ live }: { live: Live }) {
  const { t, lang } = usePrefs()
  const { s, hist } = live
  const [open, setOpen] = useState(false)
  const net = hist.at(-1)
  const temp = s ? hottest(s) : undefined
  return (
    <>
      <dl className={cx('ora-metrics grid grid-cols-2 gap-x-3 gap-y-4 @2xl:grid-cols-6', wideColumns)}>
        <Stat
          className={third}
          icon="cpu"
          label={t('Prozessor', 'CPU')}
          value={s ? percent(s.cpuPercent, lang) : '–'}
          sub={s ? `${t('Last', 'Load')} ${(s.load[0] ?? 0).toFixed(2)}` : blank}
          tone={accent[loadLevel(live)]}
        />
        <Stat
          className={third}
          icon="memory"
          tone="text-violet-700 dark:text-violet-300"
          label={t('Arbeitsspeicher', 'Memory')}
          value={s ? percent(memPercent(s), lang) : '–'}
          sub={s ? `${bytes(s.memUsedBytes, lang)} / ${bytes(s.memTotalBytes, lang)}` : blank}
        />
        <Stat
          className={cx('col-span-2', third)}
          icon="network"
          tone="text-sky-700 dark:text-sky-300"
          label={t('Netzwerk', 'Network')}
          value={net ? `↓ ${rate(net.rx, lang)}` : '–'}
          sub={net ? `↑ ${rate(net.tx, lang)}` : blank}
        />
        {temp !== undefined ? (
          <Stat className={rowStart} icon="temperature" tone="text-red-700 dark:text-red-300" label={t('Temperatur', 'Temperature')} value={`${Math.round(temp)} °C`} sub={s ? `${t('läuft seit', 'up')} ${duration(s.uptimeSeconds, lang)}` : undefined} />
        ) : (
          <Stat className={rowStart} icon="clock" tone="text-emerald-700 dark:text-emerald-300" label={t('Läuft seit', 'Uptime')} value={s ? duration(s.uptimeSeconds, lang) : '–'} />
        )}
        <PowerStat s={s} onOpen={() => setOpen(true)} />
      </dl>
      {/* Die Hülle hält den Dialog aus der gestaffelten Einblendung der Übersicht heraus. */}
      <div className="contents">
        <Modal wide open={open} onClose={() => setOpen(false)} title={t('Stromverbrauch', 'Power use')}>
          <LivePower />
        </Modal>
      </div>
    </>
  )
}

// Was gemessen wird, hängt von der Hardware ab und steht deshalb immer dabei. Ohne Messwert bleibt der Platz stehen,
// damit nichts springt: Energiezähler liefern erst ab der zweiten Messung eine Leistung.
function PowerStat({ s, onOpen }: { s?: Stats; onOpen: () => void }) {
  const { t, lang } = usePrefs()
  const now = s && power(s)
  const scope = { system: t('Gesamtes System', 'Whole system'), platform: t('Plattform', 'Platform'), cpu: t('Nur CPU', 'CPU only') }
  return (
    <Stat
      className={half}
      icon="bolt"
      tone="text-teal-700 dark:text-teal-300"
      label={t('Stromverbrauch', 'Power use')}
      value={now ? watts(now.watts, lang) : '–'}
      amount={now?.watts}
      onOpen={onOpen}
      sub={now ? scope[now.scope] : s ? t('Kein Messwert', 'No reading') : blank}
    />
  )
}

function HeroTrends({ pools, active }: LiveProps) {
  const { t, lang } = usePrefs()
  const live = useLiveStats(pools, active, 'home')
  const { s, hist } = live
  // Die Stromkurve gibt es nur mit Messwert. Anfangs bleibt ihr Platz frei: Energiezähler liefern erst ab der zweiten Messung einen.
  const scope = powerScope(hist)
  const withPower = !s || !!scope || (hist.length < 2 && !!s.powerSensors?.length)
  const peak = Math.max(0, ...hist.map((h) => (h.power?.scope === scope && h.power?.watts) || 0))
  const column = withPower ? '@2xl:col-span-2' : '@2xl:col-span-3'
  return (
    <div className={cx('ora-trends mx-4 my-3 grid gap-x-3 gap-y-2 @sm:mx-5 @xl:mx-7 @xl:my-5 @2xl:grid-cols-6', wideColumns)}>
      <MemoryTrend s={s} className={cx(column, '@4xl:col-span-2')} />
      <div className={cx('min-w-0', column, withPower ? '@4xl:col-span-2' : '@4xl:col-span-3')}>
        <TrendHead label={t('CPU-Verlauf', 'CPU history')} value={hist.length > 0 && `${t('Spitze', 'Peak')} ${percent(Math.max(...hist.map((h) => h.cpu)), lang)}`} />
        <div className="ora-trace relative h-9 @xl:h-11">
          <Pulse hist={hist} level={loadLevel(live)} className="absolute inset-0 size-full" />
        </div>
      </div>
      {withPower && (
        <div className={cx('min-w-0', column, '@4xl:col-span-1')}>
          <TrendHead label={t('Stromverlauf', 'Power history')} value={peak > 0 && `${t('Spitze', 'Peak')} ${watts(peak, lang)}`} />
          <div className="ora-trace relative h-9 @xl:h-11">
            <PowerCurve hist={hist} className="absolute inset-0 size-full" />
          </div>
        </div>
      )}
    </div>
  )
}

function TrendHead({ label, value }: { label: string; value: ReactNode }) {
  return (
    <p className="flex flex-wrap items-baseline justify-between gap-x-3 text-xs text-stone-600 dark:text-stone-300">
      <span className="font-medium">{label}</span>
      <span className="tabular-nums">{value || blank}</span>
    </p>
  )
}

const memTone = {
  ok: 'text-violet-600 dark:text-violet-400',
  warn: 'text-amber-700 dark:text-amber-300',
  crit: 'text-red-700 dark:text-red-400',
}

// Auf 0,1 % genau, das ist höchstens ein Bildpunkt: Kleinere Schwankungen lösen kein Neuzeichnen aus.
const fillAt = (share: number) => `translateX(${(share - 100).toFixed(1)}%)`

// Füllt die Leiste bis share Prozent. Bewegt wird nur die Lage, kleine Schwankungen setzen sich ohne Bewegung.
function Fill({ share, className }: { share: number; className?: string }) {
  const ref = useRef<HTMLSpanElement>(null)
  const shown = useRef(0)
  useLayoutEffect(() => {
    const from = shown.current
    if (Math.abs(share - from) < 0.5) return
    shown.current = share
    play(ref.current, [{ transform: fillAt(from) }, { transform: fillAt(share) }], 700, 'cubic-bezier(0.35, 0, 0.2, 1)')
  }, [share])
  return <span ref={ref} className={className} style={{ transform: fillAt(share) }} />
}

// Belegter Arbeitsspeicher als Leiste. Mit ZFS ist der Cache schraffiert – als Teil des Belegten, nicht zusätzlich.
export function MemoryTrend({ s, className = '@4xl:col-span-2' }: { s?: Stats; className?: string }) {
  const { t, lang } = usePrefs()
  const m = s && s.memTotalBytes > 0 ? memory(s) : undefined
  const arc = m?.arc && bytes(m.arc.size, lang)
  const share = (n: number) => (m ? (n / m.total) * 100 : 0)
  const [used, total] = [bytes(m?.used, lang), bytes(m?.total, lang)]
  const text = t(`${used} von ${total} belegt`, `${used} of ${total} used`) + (arc ? t(`, davon ${arc} ZFS-Cache`, `, including ${arc} of ZFS cache`) : '')
  return (
    <div className={cx('min-w-0', className)}>
      <TrendHead label={t('RAM-Belegung', 'Memory use')} value={m && t(`${bytes(m.available, lang)} verfügbar`, `${bytes(m.available, lang)} available`)} />
      <div
        className={cx('ora-mem', memTone[m?.level ?? 'ok'])}
        {...(m ? { role: 'meter', 'aria-label': t('Belegter Arbeitsspeicher', 'Memory in use'), 'aria-valuemin': 0, 'aria-valuemax': 100, 'aria-valuenow': Math.round(share(m.used)), 'aria-valuetext': text } : { 'aria-hidden': true })}
      >
        {m && <Fill share={share(m.used)} className={arc && 'ora-hatch'} />}
        {m?.arc && <Fill share={share(m.used - m.arc.size)} className="ora-mem-top" />}
      </div>
      {m?.arc && <ZfsCache arc={m.arc} rest={m.used - m.arc.size} tone={memTone[m.level]} />}
    </div>
  )
}

// Zugeklappt eine Zeile, die zugleich die Schraffur erklärt. Aufgeklappt die Aufteilung und, was die Werte bedeuten.
function ZfsCache({ arc, rest, tone }: { arc: Arc; rest: number; tone: string }) {
  const { t, lang } = usePrefs()
  const size = bytes(arc.size, lang)
  // Im Leerlauf fehlt nur der Anteil. Die Zeile bleibt dann stehen, damit darunter nichts springt.
  const reads = arc.max !== undefined || arc.hit !== undefined
  return (
    <details className="ora-arc group text-xs text-stone-600 dark:text-stone-300">
      {/* Der Fokusrahmen liegt am Inhalt: Die größere Tippfläche ragt in die Nachbarzeilen, der Rahmen soll keinen Text schneiden. */}
      <summary className="group/arc flex w-fit cursor-pointer list-none items-center py-1 outline-none pointer-coarse:-my-2 pointer-coarse:min-h-11 [&::-webkit-details-marker]:hidden">
        <span className="flex items-center gap-1.5 rounded-sm outline-offset-1 outline-(color:--focus-ring) group-hover/arc:text-stone-900 group-focus-visible/arc:outline-2 dark:group-hover/arc:text-white">
          <span aria-hidden="true" className={cx('ora-hatch size-3 shrink-0 rounded-[0.1875rem]', tone)} />
          <span className="tabular-nums">{t(`davon ${size} ZFS-Cache`, `includes ${size} of ZFS cache`)}</span>
          <Icon name="chevron" className="size-3.5 shrink-0 rotate-90 transition-transform duration-200 group-open:-rotate-90" />
        </span>
      </summary>
      <div className="max-w-prose space-y-1.5 pb-1 leading-5 text-pretty">
        <dl>
          <CacheRow label={t('Apps und System', 'Apps and system')} value={bytes(rest, lang)} tone={tone} />
          {arc.max !== undefined && <CacheRow label={t('Höchstgröße des Caches', 'Cache size limit')} value={bytes(arc.max, lang)} />}
          {reads && <CacheRow label={t('Zuletzt aus dem Cache gelesen', 'Recent reads from cache')} value={arc.hit === undefined ? t('keine Daten', 'no data') : percent(arc.hit, lang)} />}
        </dl>
        {arc.note && (
          <p>
            {arc.note === 'over'
              ? t('Der Cache ist gerade größer als vorgesehen. Das ist meist vorübergehend. ZFS kann den Speicher behalten, bis andere Dienste ihn benötigen.', 'The cache is currently above its limit. It can stay above the limit until other services need the memory.')
              : t('Der Cache ist noch klein. Er wächst, sobald mehr Daten von ZFS gelesen werden.', 'The cache is still small. It grows as more data is read from ZFS.')}
          </p>
        )}
        <p>
          {t(
            'ZFS hält häufig gelesene Daten im Arbeitsspeicher, damit sie schneller wieder da sind. Brauchen Apps mehr Platz, gibt ZFS meist einen Teil davon ab, aber nicht immer sofort. Deshalb zählt der Cache hier als belegt und nicht als verfügbar.',
            'ZFS keeps frequently read data in memory so it loads faster next time. When apps need more room, ZFS usually gives some of it back, but not always right away. That is why the cache counts as used here, not as available.',
          )}
        </p>
        {reads && (
          <p>
            {t(
              'Bei vielen neuen Daten ist eine niedrige Trefferquote normal. Wiederholte Zugriffe profitieren besonders vom Cache.',
              'A low hit rate is normal when reading lots of new data. Repeated reads benefit most from the cache.',
            )}
          </p>
        )}
      </div>
    </details>
  )
}

// tone: Farbfeld wie der volle Teil der Leiste. Ohne Farbfeld beginnt der Text trotzdem bündig.
function CacheRow({ label, value, tone }: { label: string; value: string; tone?: string }) {
  return (
    <div className="flex items-center gap-1.5">
      <span aria-hidden="true" className={cx('size-3 shrink-0 rounded-[0.1875rem] forced-color-adjust-none', tone && 'bg-current', tone)} />
      <dt className="min-w-0 flex-1">{label}</dt>
      <dd className="shrink-0 font-medium tabular-nums">{value}</dd>
    </div>
  )
}

function StorageRow({ icon, name, used, size, free, badge, note }: { icon: IconName; name: string; used: number; size: number; free: number; badge?: ReactNode; note?: string }) {
  const { t, lang } = usePrefs()
  return (
    <li className="space-y-1.5">
      <div className="flex items-center justify-between gap-2">
        <span className="flex min-w-0 items-center gap-2 font-medium">
          <Icon name={icon} className="size-4 shrink-0 text-stone-500 dark:text-stone-400" />
          <span className="truncate">{name}</span>
        </span>
        {badge}
      </div>
      <Bar value={used} max={size} label={t(`Belegung ${name}`, `Usage ${name}`)} />
      <p className="text-xs text-stone-600 tabular-nums dark:text-stone-400">
        {t(`${bytes(free, lang)} frei von ${bytes(size, lang)}`, `${bytes(free, lang)} free of ${bytes(size, lang)}`)}
        {note && ` · ${note}`}
      </p>
    </li>
  )
}

function StorageOffline({ icon, name }: { icon: IconName; name: string }) {
  const { t } = usePrefs()
  return (
    <li className="flex items-center justify-between gap-2">
      <span className="flex min-w-0 items-center gap-2 font-medium"><Icon name={icon} className="size-4 shrink-0 text-stone-500 dark:text-stone-400" /><span className="truncate">{name}</span></span>
      <Badge tone="crit">{t('Nicht verbunden', 'Not connected')}</Badge>
    </li>
  )
}

export function StorageWidget({ pools }: { pools: HomePools }) {
  const { t, lang } = usePrefs()
  const single = useApi<SingleView>('/storage/single')
  const raid = useRaid()
  // Ersatz nur, wenn die Laufwerke nicht zu laden sind: Beide zusammen zählten doppelt.
  const roots = useApi<{ roots: S['FileRoot'][] }>(single.error && !single.data ? '/files/roots' : null)
  useEvents(['pool.changed', 'disks.changed', 'job', 'ws.reconnected'], (m) => {
    const job = m.type === 'job' ? (m.data as { kind?: string; state?: string } | undefined) : undefined
    if (m.type === 'job' && (!/^(disk|raid)\./.test(job?.kind ?? '') || job?.state === 'running' || job?.state === 'queued')) return
    void single.reload()
    void raid.reload()
    void roots.reload()
  })
  const list = pools.data?.pools ?? []
  const drives = homeDrives(single.data, roots.data?.roots, t)
  const arrays = raid.data?.arrays ?? []
  const { size, free } = homeTotal([...drives, ...arrays.filter((a) => a.state !== 'offline')], list)
  return (
    <Widget title={t('Speicher', 'Storage')} icon="storage" action={<WidgetLink to="/storage">{t('Verwalten', 'Manage')}</WidgetLink>}>
      {pools.error && <Alert tone="crit">{pools.error}</Alert>}
      {(single.error || raid.error) && <Alert tone="warn" title={t('Laufwerke möglicherweise unvollständig', 'Drives may be incomplete')}>{single.error || raid.error}</Alert>}
      {size > 0 && (
        <p className="mb-4 flex flex-wrap items-baseline gap-x-1.5">
          <span className="font-display text-2xl font-bold tabular-nums">{bytes(size - free, lang)}</span>
          <span className="text-sm text-stone-600 dark:text-stone-400">
            {t(`von ${bytes(size, lang)} belegt`, `of ${bytes(size, lang)} used`)}
          </span>
        </p>
      )}
      <ul className="space-y-4">
        {drives.map((d) => d.offline ? <StorageOffline key={d.key} icon="disk" name={d.name} /> : <StorageRow key={d.key} icon="disk" name={d.name} used={d.totalBytes - d.availableBytes} size={d.totalBytes} free={d.availableBytes} />)}
        {list.map((p) => {
          const h = poolHealth(p.health, t)
          const scan =
            p.scan?.state === 'scanning'
              ? `${p.scan.function === 'scrub' ? t('Prüfung', 'Scrub') : t('Wiederherstellung', 'Resilver')} ${percent(p.scan.progress * 100, lang)}`
              : undefined
          return (
            <StorageRow
              key={p.name}
              icon="storage"
              name={p.name}
              used={poolSpace(p).used}
              size={poolSpace(p).size}
              free={poolSpace(p).free}
              note={scan}
              badge={h.tone === 'ok' ? undefined : <Badge tone={h.tone}>{h.text}</Badge>}
            />
          )
        })}
        {arrays.map((a) => {
          const state = raidState(a, t)
          const action = raidSync(a.syncAction, t)
          const sync = a.syncPercent === undefined ? action.running : `${action.short} ${percent(a.syncPercent, lang)}`
          return a.state === 'offline' ? <StorageOffline key={'raid/' + a.name} icon="storage" name={a.name} /> : (
            <StorageRow
              key={'raid/' + a.name}
              icon="storage"
              name={a.name}
              used={a.totalBytes - a.availableBytes}
              size={a.totalBytes}
              free={a.availableBytes}
              note={a.state === 'syncing' || a.syncAction || a.syncPercent !== undefined ? sync : undefined}
              badge={a.state === 'degraded' ? <Badge tone={state.tone}>{state.text}</Badge> : undefined}
            />
          )
        })}
      </ul>
      {pools.data && list.length === 0 && !single.data?.disks.length && !raid.error && arrays.length === 0 && (
        <Link
          to="/storage"
          className="mt-4 flex items-center gap-2 rounded-lg border border-dashed border-ora-purple/40 px-3 py-2.5 text-sm font-medium text-brand-700 hover:bg-ora-purple/10 dark:text-brand-400"
        >
          <Icon name="plus" className="size-4" />
          {t('Speicherbereich für Daten einrichten', 'Set up a storage pool for data')}
        </Link>
      )}
    </Widget>
  )
}

function PeerRates({ active }: { active: boolean }) {
  const { t, lang } = usePrefs()
  const [open, setOpen] = useState(false)
  const enabled = active && open
  const { data, error, reload } = useApi<S['PeerRates']>(enabled ? '/resources/peers' : null)
  useInterval(() => reload(), 5000, enabled)
  return (
    <details className="mt-3 border-t border-stone-900/10 pt-3 text-xs dark:border-white/10" onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary className="cursor-pointer py-1 font-semibold pointer-coarse:py-3.5">{t('Geräte im Heimnetz', 'Devices on this network')}</summary>
      <p className="my-2 text-stone-600 dark:text-stone-400">
        {t('Aktive TCP-Verbindungen zu diesem Server, je lokaler IP-Adresse. ↓ Empfangen · ↑ Gesendet', 'Active TCP connections to this server by local IP address. ↓ Received · ↑ Sent')}
      </p>
      {error ? <p role="alert">{t('Messung nicht verfügbar.', 'Measurement unavailable.')}</p> : !data?.ready ? (
        <p>{t('Erste Messung dauert etwa fünf Sekunden …', 'First reading takes about five seconds …')}</p>
      ) : data.peers.length === 0 ? (
        <p>{t('Keine Übertragung gemessen.', 'No transfers measured.')}</p>
      ) : (
        <ul className="max-h-56 space-y-2 overflow-auto">
          {data.peers.map((peer) => (
            <li key={peer.address} className="flex flex-wrap justify-between gap-x-3">
              <span className="font-mono break-all">{peer.address}</span>
              <span className="tabular-nums">↓ {rate(peer.rxBytesPerSec, lang)} · ↑ {rate(peer.txBytesPerSec, lang)}</span>
            </li>
          ))}
        </ul>
      )}
    </details>
  )
}

function NetworkWidget({ active }: { active: boolean }) {
  const { isAdmin } = useSession()
  const { t, lang } = usePrefs()
  const { s, hist } = useLiveStats(undefined, active, 'home')
  if (!s) return null
  const list = nics(s)
  const now = hist[hist.length - 1] ?? { rx: 0, tx: 0 }
  return (
    <Widget title={t('Netzwerk', 'Network')} icon="network">
      <div className="grid grid-cols-2 gap-2">
        <div>
          <p className="flex items-center gap-1.5 text-xs text-stone-600 dark:text-stone-400">
            <span className="size-2 rounded-full bg-ora-cyan shadow-[0_0_6px_rgb(58_134_255/0.8)]" />
            {t('Empfangen', 'Received')}
          </p>
          <p className="font-semibold tabular-nums">↓ {rate(now.rx, lang)}</p>
        </div>
        <div>
          <p className="flex items-center gap-1.5 text-xs text-stone-600 dark:text-stone-400">
            <span className="size-2 rounded-full bg-brand-500 shadow-[0_0_6px_rgb(255_0_110/0.8)]" />
            {t('Gesendet', 'Sent')}
          </p>
          <p className="font-semibold tabular-nums">↑ {rate(now.tx, lang)}</p>
        </div>
      </div>
      <p className="mt-3 text-xs text-stone-600 tabular-nums dark:text-stone-400">
        {t('Spitze im Verlauf', 'Peak in this chart')} {rate(Math.max(0, ...hist.map((h) => Math.max(h.rx, h.tx))), lang)}
      </p>
      <NetChart hist={hist} />
      {list.length > 0 && (
        <ul className="mt-3 space-y-1 border-t border-stone-900/10 pt-3 text-xs dark:border-white/10">
          {list.map((n) => (
            <li key={n.name} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-0.5">
              <span className="font-semibold">{n.name}</span>
              <span className="truncate font-mono text-stone-600 dark:text-stone-400">{n.addresses?.find((a) => a.includes('.')) ?? n.addresses?.[0] ?? '–'}</span>
              <span className="w-full text-right text-stone-600 tabular-nums dark:text-stone-400">
                <span className="sr-only">{t('Empfangen', 'Received')} </span><span aria-hidden="true">↓ </span>{rate(n.rxBytesPerSec, lang)}
                <span className="sr-only">, {t('gesendet', 'sent')} </span><span aria-hidden="true"> · ↑ </span>{rate(n.txBytesPerSec, lang)}
              </span>
            </li>
          ))}
        </ul>
      )}
      {isAdmin && <PeerRates active={active} />}
    </Widget>
  )
}

/* ---------------------------------------------------------------- App-Verbrauch */

// Auch eingeklappte und in Ordnern abgelegte Apps zählen. Fehlende Werte
// laufender Apps dürfen die Summe nicht unbemerkt zu klein machen.
function appTotal(items: S['AppUsage'][], key: keyof S['ResourceUsage']) {
  let total = 0
  for (const app of items) {
    const value = app[key]
    if (value !== undefined) total += value
    else if (app.state !== 'stopped') return undefined
  }
  return total
}

// Erreichter Warnwert: Farbe, Symbol und Text, damit er nicht nur an der Farbe hängt.
function UsageValue({ text, over, hint }: { text: string; over: boolean; hint: string }) {
  if (!over) return text
  return (
    <span className="inline-flex items-center gap-1 font-semibold text-amber-700 dark:text-amber-300" title={hint}>
      <Icon name="alert" className="size-3 shrink-0" />
      {text}
      <span className="sr-only">, {hint}</span>
    </span>
  )
}

function UsageOptions({ id, prefs, onChange }: { id: string; prefs: HomePrefs; onChange: (change: Partial<HomePrefs>) => void }) {
  const { t } = usePrefs()
  return (
    <div id={id} role="group" aria-label={t('Anzeige anpassen', 'Adjust view')} className="mb-3 grid items-end gap-3 rounded-lg bg-stone-100/80 p-3 text-left @md:grid-cols-2 dark:bg-white/[0.04]">
      <Field label={t('Apps in der Vorschau', 'Apps in the preview')} htmlFor={id + '-count'}>
        <Select id={id + '-count'} value={prefs.count} onChange={(e) => onChange({ count: PREVIEW_COUNTS.find((n) => String(n) === e.target.value) ?? 3 })}>
          {PREVIEW_COUNTS.map((n) => (
            <option key={n} value={n}>
              {n || t('Alle', 'All')}
            </option>
          ))}
        </Select>
      </Field>
      <Toggle checked={prefs.hideStopped} onChange={(hideStopped) => onChange({ hideStopped })} label={t('Gestoppte Apps ausblenden', 'Hide stopped apps')} />
    </div>
  )
}

const AppUsageWidget = memo(function AppUsageWidget({ apps, active, reload }: { apps: S['App'][] | undefined; active: boolean; reload: () => void }) {
  const customIcons = useHomeIcons()
  const icons = useMemo(() => new Map(apps?.map((app) => [app.id, appIconUrl(app)] as const)), [apps])
  const { t, lang } = usePrefs()
  // Der Schreibtisch bleibt hinter geöffneten Fenstern gemountet.
  const usage = useAppUsage(active, useEnergy() === 'eco' ? 20000 : 8000)
  const [expanded, setExpanded] = useState(false)
  const [options, setOptions] = useState(false)
  const optionsId = useId()
  // Auswahl, Sortierung und Favoriten gelten je Benutzer in allen Browsern.
  const [prefs, setPrefs] = useHomePrefs(useSession().user.id)
  const sort = parseSort(prefs.sort)
  const [open, setOpen] = useState('')
  const [said, setSaid] = useState('')
  const table = useRef<HTMLTableElement>(null)
  // Namen und Symbole stehen vor der ersten Docker-Messung zur Verfügung.
  const items: S['AppUsage'][] = usage.items ?? apps ?? []
  const { ids, handlers } = useSteadyOrder(usageOrder(items, { ...prefs, sort }, lang), items, [prefs.sort, prefs.hideStopped, ...prefs.favorites].join('|'))
  if (!active) return null
  const opened = open ? apps?.find((app) => app.id === open) : undefined
  if (!usage.error && !items.length && (usage.items || apps)) return null
  const preview = prefs.count || ids.length
  const rows = (expanded ? ids : ids.slice(0, preview)).flatMap((id) => items.find((app) => app.id === id) ?? [])
  const hidden = items.length - ids.length
  const togglePin = (app: S['AppUsage']) => {
    const pinned = prefs.favorites.includes(app.id)
    setPrefs({ favorites: toggleFavorite(prefs.favorites, app.id) })
    setSaid(pinned ? t(`${app.name} ist nicht mehr angeheftet.`, `${app.name} is no longer pinned.`) : t(`${app.name} ist oben angeheftet.`, `${app.name} is pinned to the top.`))
    // Eine gelöste App kann aus der Vorschau fallen; der Fokus bleibt dann in der Liste.
    requestAnimationFrame(() => {
      if (document.activeElement === document.body) table.current?.querySelector<HTMLElement>('tbody button')?.focus()
    })
  }
  const sortHead = (key: AppSort['key'], label: string, hint: string, className: string) => {
    const on = sort.key === key
    return (
      <th scope="col" aria-sort={on ? (sort.desc ? 'descending' : 'ascending') : undefined} className={cx('pb-1 font-medium', className)}>
        <button
          type="button"
          title={hint}
          className={cx(
            'group inline-flex min-h-7 items-center gap-0.5 rounded hover:text-ink pointer-coarse:min-h-11 pointer-coarse:min-w-11 dark:hover:text-white',
            key !== 'name' && 'flex-row-reverse',
            on && 'font-semibold text-ink dark:text-white',
          )}
          onClick={() => setPrefs({ sort: sortValue(nextSort(sort, key)) })}
        >
          {label}
          <Icon
            name={on ? 'chevron' : 'sort'}
            className={cx('size-3 shrink-0', on ? (sort.desc ? 'rotate-90' : '-rotate-90') : 'opacity-50 group-hover:opacity-100 group-focus-visible:opacity-100')}
          />
        </button>
      </th>
    )
  }
  const cpu = usage.items && appTotal(usage.items, 'cpuPercent')
  const ram = usage.items && appTotal(usage.items, 'memoryBytes')
  const estimated = usage.items?.some((app) => app.memoryEstimated)
  const title = t('App-Verbrauch', 'App usage')
  const known = new Map(apps?.map((app) => [app.id, app]))
  return (
    <Widget
      title={title}
      icon="cpu"
      action={
        <div className="flex items-center gap-1">
          <IconButton
            icon="settings"
            label={t('Anzeige anpassen', 'Adjust view')}
            aria-expanded={options}
            aria-controls={options ? optionsId : undefined}
            className="-my-2.5 size-9 pointer-coarse:-my-3.5"
            onClick={() => setOptions(!options)}
          />
          <WidgetLink to="/apps?view=installed">{t('Verwalten', 'Manage')}</WidgetLink>
        </div>
      }
    >
      {options && <UsageOptions id={optionsId} prefs={prefs} onChange={setPrefs} />}
      <p className="sr-only" role="status">
        {said}
      </p>
      {usage.error ? (
        <Alert tone="warn" title={t('Verbrauch nicht abrufbar', 'Usage unavailable')}>
          <p>{usage.error}</p>
          <Button className="mt-2" size="sm" icon="refresh" onClick={() => void usage.reload()}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        </Alert>
      ) : !items.length ? <Loading /> : (
        <>
          <table ref={table} aria-label={title} className="w-full text-right text-xs tabular-nums @md:text-sm">
            <thead className="text-stone-600 dark:text-stone-400">
              <tr>
                {sortHead('name', 'App', t('Nach Name sortieren', 'Sort by name'), 'pl-2 text-left')}
                {sortHead('cpuPercent', 'CPU', t('Nach CPU sortieren', 'Sort by CPU'), 'pl-2')}
                {sortHead('memoryBytes', 'RAM', t('Nach RAM sortieren', 'Sort by RAM'), 'pr-2 pl-2')}
              </tr>
            </thead>
            <tbody className="divide-y divide-stone-900/10 dark:divide-white/10" {...handlers}>
              <tr className="bg-ora-purple/[0.08] font-semibold dark:bg-ora-purple/15">
                <th scope="row" className="rounded-l-md py-2 pl-2 text-left">{t('Gesamt', 'Total')}</th>
                <td className="pl-2 whitespace-nowrap">{cpuUsage(cpu, lang)}</td>
                <td className="rounded-r-md pr-2 pl-2 whitespace-nowrap">{ramUsage(ram, lang, estimated)}</td>
              </tr>
              {rows.map((app) => {
                const care = known.get(app.id)?.care
                const over = overLimit(app, care)
                const warn = t('Warnwert erreicht', 'Warning level reached') + ` (${thresholdText(care, t)})`
                const pinned = prefs.favorites.includes(app.id)
                return (
                <tr key={app.id}>
                  <th scope="row" className="py-1.5 pl-2 text-left font-medium">
                    <div className="flex items-center gap-2 @md:gap-3">
                      <AppLogo src={customIcons['app:' + app.id] ?? icons.get(app.id)} name={app.name} size="xs" />
                      <span className="min-w-0 [overflow-wrap:anywhere]">
                        {known.has(app.id) ? (
                          <button
                            type="button"
                            aria-haspopup="dialog"
                            title={t(`Verlauf und Grenzen von ${app.name}`, `History and limits of ${app.name}`)}
                            className="rounded text-left hover:text-brand-700 hover:underline pointer-coarse:min-h-11 dark:hover:text-brand-400"
                            onClick={() => setOpen(app.id)}
                          >
                            {app.name}
                          </button>
                        ) : (
                          app.name
                        )}
                        {app.state !== 'running' && app.state !== 'stopped' && (
                          <span className="block text-xs text-stone-600 dark:text-stone-400">{appState(app.state, t).text}</span>
                        )}
                      </span>
                      <button
                        type="button"
                        aria-pressed={pinned}
                        aria-label={t(`${app.name} oben anheften`, `Pin ${app.name} to the top`)}
                        title={pinned ? t('Nicht mehr anheften', 'Unpin') : t('Oben anheften', 'Pin to the top')}
                        className={cx(
                          'relative -ml-1 inline-flex size-6 shrink-0 items-center justify-center rounded after:absolute after:-inset-1 pointer-coarse:after:-inset-2.5 @md:-ml-2',
                          pinned ? 'text-brand-700 dark:text-brand-400' : 'text-stone-500 hover:text-brand-700 dark:text-stone-400 dark:hover:text-brand-400',
                        )}
                        onClick={() => togglePin(app)}
                      >
                        <Icon name="star" className={cx('size-3.5', pinned && 'fill-current')} />
                      </button>
                    </div>
                  </th>
                  {app.state === 'stopped' && app.cpuPercent === undefined && app.memoryBytes === undefined ? (
                    <td colSpan={2} className="pr-2 text-stone-600 dark:text-stone-400">{appState(app.state, t).text}</td>
                  ) : (
                    <>
                      <td className="pl-2 whitespace-nowrap">
                        <UsageValue text={cpuUsage(app.cpuPercent, lang)} over={over.cpu} hint={warn} />
                      </td>
                      <td className="pr-2 pl-2 whitespace-nowrap">
                        <UsageValue text={ramUsage(app.memoryBytes, lang, app.memoryEstimated)} over={over.ram} hint={warn} />
                      </td>
                    </>
                  )}
                </tr>
                              )
              })}
            </tbody>
          </table>
          {!rows.length && <p className="py-2 text-sm text-stone-600 dark:text-stone-400">{t('Alle Apps sind gestoppt und ausgeblendet.', 'All apps are stopped and hidden.')}</p>}
          {ids.length > preview && (
            <button
              type="button"
              className="mt-1 inline-flex min-h-9 items-center gap-1 rounded px-2 text-xs font-semibold text-brand-700 hover:underline pointer-coarse:min-h-11 dark:text-brand-400"
              aria-expanded={expanded}
              aria-label={expanded ? t('Weniger Apps anzeigen', 'Show fewer apps') : t(`Alle ${ids.length} Apps anzeigen`, `Show all ${ids.length} apps`)}
              onClick={() => setExpanded(!expanded)}
            >
              {expanded ? t('Weniger', 'Show fewer') : t(`Alle ${ids.length}`, `Show all ${ids.length}`)}
              <Icon name="chevron" className={cx('size-3.5', expanded ? '-rotate-90' : 'rotate-90')} />
            </button>
          )}
          <p className="mt-2 text-xs text-stone-600 dark:text-stone-400">
            {!usage.items ? t('CPU und RAM werden gemessen …', 'Measuring CPU and RAM…') : (
              <>
                {t('100 % CPU = 1 ausgelasteter Kern.', '100% CPU = one fully used core.')}
                {estimated && ' ' + t('≈ kennzeichnet geschätzte RAM-Werte.', '≈ marks estimated RAM usage.')}
                {hidden > 0 && ' ' + (hidden === 1 ? t('1 gestoppte App ist ausgeblendet.', '1 stopped app is hidden.') : t(`${hidden} gestoppte Apps sind ausgeblendet.`, `${hidden} stopped apps are hidden.`))}
                {(cpu === undefined || ram === undefined) && ' ' + t('Ein Strich bedeutet, dass Messwerte fehlen.', 'A dash means some readings are missing.')}
              </>
            )}
          </p>
        </>
      )}
      {opened && <AppUsageModal app={opened} onClose={() => setOpen('')} onChanged={reload} />}
    </Widget>
  )
})

function MyShares() {
  const { t } = usePrefs()
  const shares = useApi<{ shares: S['Share'][] }>('/shares')
  useEvents(['shares.changed', 'ws.reconnected'], () => void shares.reload())
  const list = shares.data?.shares ?? []
  return (
    <Widget title={t('Meine Freigaben', 'My shares')} icon="share">
      {shares.error && <Alert tone="crit">{shares.error}</Alert>}
      {shares.data && list.length === 0 && <p className="text-sm text-stone-600 dark:text-stone-400">{t('Dir wurden noch keine Ordner freigegeben.', 'No folders have been shared with you yet.')}</p>}
      <ul className="grid gap-2 @2xl:grid-cols-2">
        {list.map((s) => (
          <li key={s.id} className="rounded-lg bg-stone-900/[0.04] px-4 py-3 dark:bg-white/[0.04]">
            <p className="font-semibold">{s.name}</p>
            <p className="truncate font-mono text-sm text-stone-600 dark:text-stone-400">{s.windowsPath || s.url}</p>
          </li>
        ))}
      </ul>
    </Widget>
  )
}

function NoticeLink({ to, children }: { to: string; children: ReactNode }) {
  return <Link to={to} className="inline-flex items-center font-medium underline pointer-coarse:min-h-11">{children}</Link>
}

// Gestörte Apps fallen sonst erst auf, wenn man sie öffnen will.
export function AppNotice({ apps }: { apps?: S['App'][] }) {
  const { t } = usePrefs()
  const bad = byUrgency((apps ?? []).filter(needsAttention))
  if (!bad.length) return null
  const line = (a: S['App']) => `${a.name}: ${isProblem(a.issue) ? t(a.issue.title, a.issue.titleEn) : appState(a.state, t).text}`
  const more = bad.length - 3
  return (
    <Alert tone={bad[0].state === 'error' ? 'crit' : 'warn'} title={bad.length === 1 ? line(bad[0]) : t(`${bad.length} Apps brauchen Aufmerksamkeit`, `${bad.length} apps need attention`)}>
      {bad.length > 1 && <p className="wrap-anywhere">{bad.slice(0, 3).map(line).join(' · ')}{more > 0 && t(` und ${more} weitere`, ` and ${more} more`)}</p>}
      {bad.length === 1 ? (
        <NoticeLink to={issueHref(bad[0].id)}>{t('Fehler anzeigen', 'Show error')}</NoticeLink>
      ) : (
        <NoticeLink to="/apps?view=installed">{t('Apps ansehen', 'View apps')}</NoticeLink>
      )}
    </Alert>
  )
}

function AppUpdateNotice({ apps }: { apps?: S['App'][] }) {
  const { t } = usePrefs()
  const updates = apps?.filter((app) => app.updateAvailable)
  if (!updates?.length) return null
  const title = updates.length === 1
    ? t(`Update für ${updates[0].name} verfügbar`, `Update available for ${updates[0].name}`)
    : t(`${updates.length} App-Updates verfügbar`, `${updates.length} app updates available`)
  return (
    <Alert tone="info">
      <div className="flex flex-wrap items-baseline gap-x-4">
        <span className="font-semibold wrap-anywhere">{title}</span>
        <NoticeLink to="/apps?view=updates">{t('Zu den App-Updates', 'View app updates')}</NoticeLink>
      </div>
    </Alert>
  )
}

function UpdateBanner() {
  const { t } = usePrefs()
  const up = useApi<S['UpdateStatus']>('/system/update')
  useEvents(['update', 'ws.reconnected'], () => void up.reload())
  if (!up.data?.available) return null
  return (
    <Alert tone="info" title={t(`Neue Version ${up.data.latest ?? ''} verfügbar`, `New version ${up.data.latest ?? ''} available`)}>
      <NoticeLink to="/system?tab=update">{t('Zum Update', 'Go to update')}</NoticeLink>
    </Alert>
  )
}

export function PackageBanner() {
  const { t } = usePrefs()
  const packages = useApi<PackageStatus>('/system/packages')
  useEvents(['packages', 'ws.reconnected'], () => void packages.reload())
  const notice = packages.data && packageNotice(packages.data, t)
  if (!notice) return null
  return (
    <Alert tone={notice.tone} title={notice.title}>
      {notice.text && <p>{notice.text}</p>}
      <NoticeLink to={PACKAGES_HREF}>{notice.link}</NoticeLink>
    </Alert>
  )
}

/* ---------------------------------------------------------------- Seite */

const VmUsageWidget = memo(function VmUsageWidget({ active }: { active: boolean }) {
  const { t, lang } = usePrefs()
  const { items, reload, error } = useUsage<Vm>('/vms', active, useEnergy() === 'eco' ? 20000 : 5000)
  if (!active) return null
  return (
    <Widget title={t('VM-Verbrauch', 'VM usage')} icon="vm" action={<WidgetLink to="/vms?tab=vms">{t('Verwalten', 'Manage')}</WidgetLink>}>
      {error ? (
        <Alert tone="warn" title={t('Verbrauch nicht abrufbar', 'Usage unavailable')}>
          <Button size="sm" icon="refresh" onClick={reload}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>
      ) : !items ? <Loading /> : !items.length ? (
        <p className="text-sm text-stone-600 dark:text-stone-400">{t('Noch keine virtuellen Maschinen.', 'No virtual machines yet.')}</p>
      ) : (
        <ul className="max-h-72 divide-y divide-stone-200 overflow-auto dark:divide-white/10">
          {items.map(vm => (
            <li key={vm.id} className="flex items-center gap-2 py-2">
              <TemplateIcon template={vm.template ?? 'custom'} />
              <div className="min-w-0">
                <p className="truncate text-sm font-medium" title={vm.name}>{vm.name}</p>
                <p className="text-xs text-stone-600 tabular-nums dark:text-stone-400">
                  {vm.state === 'running'
                    ? `CPU ${vm.usage?.cpuPending ? '…' : cpuUsage(vm.usage?.cpuPercent, lang)} · RAM ${ramUsage(vm.usage?.memoryBytes, lang)}`
                    : stateView(vm.state, t).label}
                </p>
              </div>
            </li>
          ))}
        </ul>
      )}
    </Widget>
  )
})

const LxcUsageWidget = memo(function LxcUsageWidget({ active }: { active: boolean }) {
  const { t, lang } = usePrefs()
  const { items, reload, error } = useUsage<S['LXCUsage']>('/lxc/usage', active, useEnergy() === 'eco' ? 20000 : 5000)
  if (!active) return null
  return (
    <Widget title={t('LXC-Verbrauch', 'LXC usage')} icon="vm" action={<WidgetLink to="/vms?tab=lxc">{t('Verwalten', 'Manage')}</WidgetLink>}>
      {error ? (
        <Alert tone="warn" title={t('Verbrauch nicht abrufbar', 'Usage unavailable')}>
          <Button size="sm" icon="refresh" onClick={reload}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>
      ) : !items ? <Loading /> : !items.length ? (
        <p className="text-sm text-stone-600 dark:text-stone-400">{t('Keine LXC-Container vorhanden.', 'There are no LXC containers.')}</p>
      ) : (
        <ul className="max-h-72 divide-y divide-stone-200 overflow-auto dark:divide-white/10">
          {items.map((ct) => (
            <li key={ct.name} className="flex items-center gap-2 py-2">
              <LxcIcon template={ct.template} />
              <div className="min-w-0">
                <p className="truncate text-sm font-medium" title={ct.name}>{ct.name}</p>
                <p className="text-xs text-stone-600 tabular-nums dark:text-stone-400">
                  {ct.running
                    ? `CPU ${ct.cpuPending ? '…' : cpuUsage(ct.cpuPercent, lang)} · RAM ${ramUsage(ct.memoryBytes, lang)}`
                    : lxcState(ct, t).label}
                </p>
              </div>
            </li>
          ))}
        </ul>
      )}
    </Widget>
  )
})

/* ------------------------------------- Übertragungen, Sicherungen, Kapazität */

const TransfersWidget = memo(function TransfersWidget({ active }: { active: boolean }) {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  return (
    <Widget title={t('Übertragungen', 'Transfers')} icon="upload" action={isAdmin && <WidgetLink to="/backup?tab=sync">{t('Dateiabgleich', 'File sync')}</WidgetLink>}>
      <TransfersBody active={active} />
    </Widget>
  )
})

const BackupWidget = memo(function BackupWidget({ active }: { active: boolean }) {
  const { t } = usePrefs()
  return (
    <Widget title={t('Sicherungen', 'Backups')} icon="backup" action={<WidgetLink to="/backup?tab=protection">{t('Prüfstand', 'Checks')}</WidgetLink>}>
      <BackupBody active={active} />
    </Widget>
  )
})

const CapacityWidget = memo(function CapacityWidget({ active }: { active: boolean }) {
  const { t } = usePrefs()
  return (
    <Widget title={t('Platz für weitere Apps', 'Room for more apps')} icon="memory" action={<WidgetLink to="/system">{t('Details', 'Details')}</WidgetLink>}>
      <CapacityBody active={active} />
    </Widget>
  )
})

// Endliche CSS-Animationen, die noch laufen oder auf ihren Einsatz warten.
const arriving = (el: Element) => el.getAnimations?.({ subtree: true }).some((a) => typeof CSSAnimation !== 'undefined' && a instanceof CSSAnimation && Number.isFinite(a.effect?.getComputedTiming().endTime))

export function DashboardPage({ apps, pools, active }: { apps: Loaded<{ apps: S['App'][] }>; pools: HomePools; active: boolean }) {
  const { isAdmin } = useSession()
  // Hier statt in der Kachel: Der Sparmodus gilt auch, wenn „System“ ausgeblendet ist.
  const info = useApi<S['SystemInfo']>('/system/info')
  useAutoEco(info.data)
  // Der Auftritt läuft einmal. Danach käme er sonst nach jedem geschlossenen Fenster wieder,
  // weil der Schreibtisch solange ausgeblendet ist.
  const [opening, setOpening] = useState(() => !lessMotion())
  // Auch unterbrochen beginnt der Auftritt später nicht von vorn: weder nach einem Fenster noch nach „weniger Bewegung“.
  const [seen, setSeen] = useState(active)
  if (seen !== active) {
    setSeen(active)
    if (seen) setOpening(false)
  }
  useEffect(() => {
    if (!opening) return
    const motion = matchMedia('(prefers-reduced-motion: reduce)')
    const stop = () => setOpening(false)
    motion.addEventListener?.('change', stop)
    return () => motion.removeEventListener?.('change', stop)
  }, [opening])
  return (
    <div className={cx('ora-home', opening && 'ora-opening')} onAnimationEnd={opening ? (e) => !arriving(e.currentTarget) && setOpening(false) : undefined}>
      <WidgetLayout
        banner={isAdmin && (
          <div className="space-y-3">
            <AppNotice apps={apps.data?.apps} />
            <AppUpdateNotice apps={apps.data?.apps} />
            <PiNotice active={active} />
            <FileSyncNotice active={active} />
            <UpdateBanner />
            <PackageBanner />
          </div>
        )}
        cards={{
          system: <Hero pools={pools.states} info={info} active={active} />,
          launchpad: <Launchpad apps={apps} active={active} />,
          shares: !isAdmin && <MyShares />,
          apps: isAdmin && <AppUsageWidget apps={apps.data?.apps} active={active} reload={apps.reload} />,
          vms: isAdmin && <VmUsageWidget active={active} />,
          lxc: isAdmin && <LxcUsageWidget active={active} />,
          storage: isAdmin && <StorageWidget pools={pools} />,
          network: <NetworkWidget active={active} />,
          transfers: <TransfersWidget active={active} />,
          backup: isAdmin && <BackupWidget active={active} />,
          capacity: isAdmin && <CapacityWidget active={active} />,
        }}
      />
    </div>
  )
}
