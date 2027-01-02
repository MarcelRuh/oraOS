// Fortschritt der Installation: Prozent, Schritte, Live-Protokoll, Neustart.
import { useEffect, useRef, useState } from 'react'
import { usePrefs, type Lang } from '../lib/prefs'
import { useNow } from '../lib/useNow'
import { Alert, Button, cx, Spinner } from '../components/ui'
import { Icon } from '../components/icons'
import { install, installErrorText, type Info, type LogEntry, type Status } from './api'
import { Window } from './parts'

const stepEN: Record<string, string> = {
  'Platte vorbereiten': 'Prepare disk',
  Formatieren: 'Format',
  'System kopieren': 'Copy system',
  'System einrichten': 'Configure system',
  'Startfähig machen': 'Make bootable',
  Abschließen: 'Finish',
}

const maxLog = 2000

type Power = 'reboot' | 'poweroff'

export function Progress({ info, initial }: { info: Info; initial: Status }) {
  const { t, lang } = usePrefs()
  const [status, setStatus] = useState<Status>(initial)
  const [log, setLog] = useState<LogEntry[]>([])
  const [pollErr, setPollErr] = useState<unknown>(null)
  const [logFailed, setLogFailed] = useState(false)
  const [power, setPower] = useState<Power | null>(null)
  const [powerBusy, setPowerBusy] = useState<Power | null>(null)
  const [powerErr, setPowerErr] = useState<unknown>(null)

  // Ein langsames oder ausgefallenes Protokoll darf den Abschluss der
  // Installation und die Neustart-Schaltfläche nicht verdecken.
  useEffect(() => {
    if (power) return
    const controller = new AbortController()
    const { signal } = controller
    let statusTimer = 0
    let logTimer = 0
    let seq = 0
    let finished = false
    const pollStatus = async () => {
      try {
        const s = await install.status(signal)
        if (signal.aborted) return
        finished = s.phase === 'done' || s.phase === 'failed'
        setStatus(s)
        setPollErr(null)
      } catch (e) {
        if (!signal.aborted) setPollErr(e)
      }
      if (!signal.aborted) statusTimer = window.setTimeout(pollStatus, finished ? 5000 : 1000)
    }
    const pollLog = async () => {
      try {
        const page = await install.log(seq, signal)
        if (signal.aborted) return
        if (page.entries.length) setLog((l) => [...l, ...page.entries].slice(-maxLog))
        seq = page.seq
        setLogFailed(false)
      } catch {
        if (!signal.aborted) setLogFailed(true)
      }
      if (!signal.aborted) logTimer = window.setTimeout(pollLog, finished ? 5000 : 1000)
    }
    void pollStatus()
    void pollLog()
    return () => {
      controller.abort()
      window.clearTimeout(statusTimer)
      window.clearTimeout(logTimer)
    }
  }, [power])

  async function doPower(action: Power) {
    if (powerBusy) return
    setPowerBusy(action)
    setPowerErr(null)
    try {
      await install.power(action)
      setPower(action)
    } catch (e) {
      setPowerErr(e)
    } finally {
      setPowerBusy(null)
    }
  }

  if (power) {
    return (
      <Window icon="power" tile="slate" kicker={info.product} title={power === 'reboot' ? t('Gerät startet neu', 'Device is restarting') : t('Gerät wird ausgeschaltet', 'Device is shutting down')}>
        <div className="flex items-start gap-4">
          <Spinner className="mt-0.5 size-6 shrink-0" />
          <p className="leading-relaxed text-stone-700 dark:text-stone-300">
            {power === 'reboot'
              ? t(
                  'Nach dem Start zeigt das Gerät seine Adresse am Bildschirm an. Öffne sie im Browser und melde dich mit deinem neuen Konto an.',
                  'After booting, the device shows its address on screen. Open it in a browser and sign in with your new account.',
                )
              : t('Du kannst dieses Fenster schließen.', 'You can close this window.')}
          </p>
        </div>
      </Window>
    )
  }

  const done = status.phase === 'done'
  const failed = status.phase === 'failed'
  const running = !done && !failed
  const pct = Math.max(0, Math.min(100, Math.round(status.percent)))
  const name = (s: string) => (lang === 'en' ? (stepEN[s] ?? s) : s)

  const powerButtons = (
    <div className="flex flex-wrap gap-2">
      <Button icon="power" onClick={() => void doPower('poweroff')} busy={powerBusy === 'poweroff'} disabled={!!powerBusy}>
        {t('Ausschalten', 'Shut down')}
      </Button>
      <Button variant="primary" icon="refresh" busy={powerBusy === 'reboot'} disabled={!!powerBusy} onClick={() => void doPower('reboot')}>
        {t('Neu starten', 'Restart')}
      </Button>
    </div>
  )

  return (
    <Window
      wide
      icon={done ? 'check' : failed ? 'alert' : 'download'}
      tile={done ? 'teal' : failed ? 'rose' : 'brand'}
      kicker={status.hostname ? `${t('Installation', 'Setup')} · ${status.hostname}` : info.product}
      title={done ? t('Installation abgeschlossen', 'Installation complete') : failed ? t('Installation fehlgeschlagen', 'Installation failed') : t('oraOS wird installiert', 'Installing oraOS')}
      subtitle={running ? t('Bitte das Gerät nicht ausschalten. Das dauert ein paar Minuten.', 'Please don’t turn off the device. This takes a few minutes.') : undefined}
      footer={
        running ? (
          <span className="flex items-center gap-2 text-sm text-stone-600 dark:text-stone-400" role="status">
            <Spinner className="size-4" />
            {status.step ? name(status.step) : t('Startet …', 'Starting …')}
          </span>
        ) : (
          <>
            <span className="text-sm text-stone-600 dark:text-stone-400">{status.startedAt && <Elapsed from={status.startedAt} to={status.finishedAt} />}</span>
            {powerButtons}
          </>
        )
      }
    >
      <div className="grid gap-6 md:grid-cols-[minmax(0,15rem)_minmax(0,1fr)]">
        <div>
          <div className="flex items-baseline gap-2">
            <span className={cx('font-display text-5xl font-bold tabular-nums', failed ? 'text-red-700 dark:text-red-400' : 'text-brand-700 dark:text-brand-300')}>{pct}</span>
            <span className="font-display text-xl font-bold text-stone-500 dark:text-stone-400">%</span>
          </div>
          <progress className="bar mt-3 h-2 w-full" value={pct} max={100} aria-label={t('Fortschritt', 'Progress')} />
          {running && status.startedAt && (
            <p className="mt-2 text-xs text-stone-500 dark:text-stone-400">
              <Elapsed from={status.startedAt} />
            </p>
          )}
          <ol className="mt-5 space-y-2.5">
            {status.steps.map((s, i) => {
              const isDone = done || i < status.stepIndex
              const isNow = !done && i === status.stepIndex
              const isFail = failed && isNow
              return (
                <li key={s} className="flex items-center gap-2.5 text-sm" aria-current={isNow && running ? 'step' : undefined}>
                  <span
                    className={cx(
                      'grid size-6 shrink-0 place-items-center rounded-full text-xs font-bold',
                      isFail
                        ? 'bg-red-600 text-white'
                        : isDone
                          ? 'ora-fill text-white'
                          : isNow
                            ? 'ring-2 ring-ora-pink/70'
                            : 'bg-stone-900/5 text-stone-500 ring-1 ring-stone-900/10 dark:bg-white/5 dark:text-stone-400 dark:ring-white/10',
                    )}
                  >
                    {isFail ? <Icon name="alert" className="size-3.5" /> : isDone ? <Icon name="check" className="size-3.5" /> : isNow ? <Spinner className="size-3.5" /> : i + 1}
                  </span>
                  <span className={cx(isNow ? 'font-semibold' : isDone ? 'text-stone-700 dark:text-stone-300' : 'text-stone-500 dark:text-stone-400')}>{name(s)}</span>
                </li>
              )
            })}
          </ol>
        </div>

        <div className="min-w-0 space-y-4">
          {done && (
            <>
              <Alert tone="ok" title={t('oraOS ist installiert', 'oraOS is installed')}>
                {t(
                  `Nach dem Neustart meldest du dich im Browser als „${status.user ?? ''}“ mit dem Passwort aus der Installation an. Die Adresse zeigt das Gerät am Bildschirm an.`,
                  `After restarting, sign in in the browser as “${status.user ?? ''}” with the password you set during installation. The device shows its address on screen.`,
                )}
              </Alert>
              <Alert tone="warn" title={t('Installationsmedium entfernen', 'Remove the installation medium')}>
                {t('Zieh den USB-Stick ab bzw. wirf die ISO aus, bevor das Gerät neu startet.', 'Unplug the USB stick or eject the ISO before the device restarts.')}
              </Alert>
            </>
          )}
          {failed && (
            <Alert tone="crit" title={t('Die Installation wurde abgebrochen', 'The installation was aborted')}>
              {status.error || t('Unbekannter Fehler.', 'Unknown error.')}
              <span className="mt-1 block text-xs opacity-80">
                {t('Details stehen im Protokoll. Starte neu, um es noch einmal zu versuchen.', 'Details are in the log. Restart to try again.')}
              </span>
            </Alert>
          )}
          {status.warnings?.map((w) => (
            <Alert key={w} tone="warn">
              {w}
            </Alert>
          ))}
          {pollErr != null && (
            <Alert tone="warn" title={t('Verbindung unterbrochen', 'Connection lost')}>
              {installErrorText(pollErr, t)}
            </Alert>
          )}
          {powerErr != null && <Alert tone="crit">{installErrorText(powerErr, t)}</Alert>}
          {logFailed && pollErr == null && (
            <Alert tone="warn">{t('Protokoll vorübergehend nicht verfügbar. Wird erneut abgerufen.', 'Log temporarily unavailable. Retrying.')}</Alert>
          )}
          <LogView entries={log} lang={lang} />
        </div>
      </div>
    </Window>
  )
}

function Elapsed({ from, to }: { from: string; to?: string }) {
  const { t } = usePrefs()
  const now = useNow(1000)
  const start = Date.parse(from)
  const end = to ? Date.parse(to) : now.getTime()
  if (!Number.isFinite(start) || !Number.isFinite(end)) return null
  const sec = Math.max(0, Math.round((end - start) / 1000))
  const mm = Math.floor(sec / 60)
  const ss = String(sec % 60).padStart(2, '0')
  return (
    <span className="tabular-nums">
      {to ? t('Dauer', 'Duration') : t('Läuft seit', 'Running for')} {mm}:{ss} {t('Min.', 'min')}
    </span>
  )
}

const levelCls: Record<LogEntry['level'], string> = {
  info: 'text-stone-300',
  cmd: 'text-ora-cyan',
  warn: 'text-amber-300',
  error: 'text-red-400',
}

function LogView({ entries, lang }: { entries: LogEntry[]; lang: Lang }) {
  const { t } = usePrefs()
  const box = useRef<HTMLDivElement>(null)
  const stick = useRef(true)

  // Neue Zeilen: mitscrollen, solange man unten ist.
  useEffect(() => {
    const el = box.current
    if (el && stick.current) el.scrollTop = el.scrollHeight
  }, [entries])

  const time = (s: string) => {
    const d = new Date(s)
    return Number.isNaN(d.getTime()) ? '' : d.toLocaleTimeString(lang === 'en' ? 'en-GB' : 'de-DE')
  }

  return (
    <div className="overflow-hidden rounded-lg ring-1 ring-stone-900/15 dark:ring-white/10">
      <div className="flex items-center gap-2 border-b border-white/10 bg-ink px-3 py-2 text-xs font-semibold text-stone-300">
        <Icon name="log" className="size-4 text-ora-cyan" />
        {t('Protokoll', 'Log')}
        <span className="ml-auto font-normal text-stone-500 tabular-nums">{entries.length}</span>
      </div>
      <div
        ref={box}
        role="log"
        aria-live="off"
        tabIndex={0}
        aria-label={t('Installationsprotokoll', 'Installation log')}
        onScroll={(e) => {
          const el = e.currentTarget
          stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24
        }}
        className="h-72 overflow-auto bg-ink/90 p-3 font-mono text-xs leading-relaxed focus-visible:outline-2 focus-visible:outline-ora-cyan md:h-80"
      >
        {entries.length === 0 ? (
          <p className="text-stone-500">{t('Noch keine Einträge …', 'No entries yet …')}</p>
        ) : (
          entries.map((e) => (
            <div key={e.seq} className={cx('break-words whitespace-pre-wrap', levelCls[e.level] ?? 'text-stone-300')}>
              <span className="text-stone-600 select-none">{time(e.time)} </span>
              {e.level === 'cmd' && <span className="select-none">$ </span>}
              {e.text}
            </div>
          ))
        )}
      </div>
    </div>
  )
}
