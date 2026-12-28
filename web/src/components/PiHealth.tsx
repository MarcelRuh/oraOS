// Raspberry Pi: kurzer Hinweis auf der Startseite, alle Werte unter System → Gerät.
import { useApi, useInterval } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { useSession } from '../lib/session'
import { Link } from '../lib/router'
import { piHints } from '../lib/deviceGuide'
import { piProblems, piRows, piTips, type PiStatus } from '../lib/piHealth'
import { Icon } from './icons'
import { Alert, Badge, Button, Card, cx } from './ui'

const EVERY = 45_000
const linkClass = 'inline-flex min-h-9 items-center font-semibold underline underline-offset-2 pointer-coarse:min-h-11'

function usePi(active: boolean) {
  const { isAdmin } = useSession()
  const pi = useApi<PiStatus>(isAdmin ? '/system/pi' : null)
  // Auf anderer Hardware genügt die eine Antwort „kein Pi“.
  useInterval(() => void pi.reload(), EVERY, isAdmin && active && pi.data?.pi !== false)
  return pi
}

export function PiNotice({ active }: { active: boolean }) {
  const { t } = usePrefs()
  const { data } = usePi(active)
  const bad = [...piProblems(data, t), ...piHints(data, t).filter((x) => x.recent)]
  if (!bad.length) return null
  return (
    <Alert tone="warn" title={bad.length === 1 ? `Raspberry Pi: ${bad[0].title}` : t(`Raspberry Pi: ${bad.length} Hinweise`, `Raspberry Pi: ${bad.length} notices`)}>
      {bad.length > 1 && <p className="wrap-anywhere">{bad.map((x) => x.title).join(' · ')}</p>}
      <Link to="/system?tab=device" className={linkClass}>
        {t('Werte und Tipps ansehen', 'View readings and tips')}
      </Link>
    </Alert>
  )
}

export function PiCard() {
  const { t, lang } = usePrefs()
  const pi = usePi(true)
  if (pi.error && !pi.data)
    return (
      <Card title="Raspberry Pi" icon="temperature">
        <Alert tone="warn" title={t('Werte nicht abrufbar', 'Readings unavailable')}>
          <Button size="sm" icon="refresh" onClick={() => void pi.reload()}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        </Alert>
      </Card>
    )
  if (!pi.data?.pi) return null
  const rows = piRows(pi.data, t, lang)
  const tips = [...piTips(pi.data, t), ...piHints(pi.data, t)]
  return (
    <Card title={t('Zustand des Raspberry Pi', 'Raspberry Pi condition')} icon="temperature">
      {pi.data.model && <p className="mb-3 text-sm wrap-anywhere" data-pi-model="">{pi.data.model}</p>}
      <dl className="grid grid-cols-1 gap-2 text-sm sm:grid-cols-2" data-pi="">
        {rows.map((r) => (
          <div key={r.id} data-pi-row={r.id} className="min-w-0 rounded-lg bg-stone-100/80 px-2.5 py-2 dark:bg-white/[0.04]">
            <dt className="flex items-center gap-1.5 text-xs text-stone-600 dark:text-stone-400">
              <Icon name={r.icon} className={cx('size-4 shrink-0', r.bad ? 'text-amber-700 dark:text-amber-300' : 'text-stone-500 dark:text-stone-400')} />
              {r.label}
            </dt>
            <dd className={cx('mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-1 wrap-anywhere', r.known ? 'font-medium' : 'text-stone-600 dark:text-stone-400')}>
              {r.text}
              {r.bad && <Badge tone="warn">{t('Auffällig', 'Attention')}</Badge>}
            </dd>
          </div>
        ))}
      </dl>
      {pi.data.powerHistory && <p className="mt-3 text-sm text-amber-800 dark:text-amber-300">{t('Die Firmware hat seit dem letzten Start Unterspannung registriert.', 'Firmware recorded undervoltage since boot.')}</p>}
      {pi.data.throttleHistory && <p className="mt-3 text-sm text-amber-800 dark:text-amber-300">{t('Die Firmware hat den Prozessor seit dem letzten Start mindestens einmal gebremst. Häufige Gründe sind Wärme oder ein schwaches Netzteil.', 'Firmware has slowed the processor down at least once since boot. Common causes are heat or a weak power supply.')}</p>}
      {pi.data.observedSince && <div className="mt-3 space-y-1 text-sm">
        <p className="font-medium">{t('Beobachtet seit ', 'Observed since ')}{new Date(pi.data.observedSince * 1000).toLocaleString(lang)}</p>
        {pi.data.peakC !== undefined && <p>{t('Höchste Temperatur', 'Peak temperature')} · {pi.data.peakC.toLocaleString(lang, {maximumFractionDigits: 1})} °C</p>}
        {pi.data.usbDisconnects !== undefined && <>
          <p>{t('USB-Trennungen', 'USB disconnects')} · {pi.data.usbDisconnects}{!!pi.data.usbLast && ' · ' + t('zuletzt ', 'last ') + new Date(pi.data.usbLast * 1000).toLocaleString(lang)}</p>
          <p className="text-xs text-stone-600 dark:text-stone-400">{t('Auch absichtliches Abziehen zählt. Kurze Unterbrechungen zwischen Messungen können fehlen.', 'Includes intentional removals. Brief interruptions between readings may be missed.')}</p>
        </>}
      </div>}
      {tips.length > 0 && (
        <ul className="mt-4 space-y-3 text-sm" aria-label={t('Tipps', 'Tips')}>
          {tips.map((x) => (
            <li key={x.id} data-pi-tip={x.id}>
              <p className="font-medium">{x.title}</p>
              <p className="text-stone-600 dark:text-stone-400">{x.text}</p>
            </li>
          ))}
        </ul>
      )}
      <p className="mt-4 text-xs text-stone-600 dark:text-stone-400">
        {t(
          'Neue Werte kommen etwa alle 45 Sekunden. „Nicht verfügbar“ heißt, dass dieses Gerät den Wert nicht meldet – kein Fehler.',
          'Readings refresh about every 45 seconds. “Not available” means this device does not report the value – it is not an error.',
        )}
      </p>
      <div className="mt-2 flex flex-wrap gap-x-4 text-sm">
        <Link to="/notifications?tab=channels" className={linkClass}>
          {t('Meldungen aufs Handy oder per E-Mail', 'Alerts by phone or email')}
        </Link>
        <Link to="/backup?tab=protection" className={linkClass}>
          {t('Wiederherstellung prüfen lassen', 'Have restores checked')}
        </Link>
      </div>
    </Card>
  )
}
