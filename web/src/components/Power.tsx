// Ein/Aus: Neustart und Ausschalten des Geräts aus Kontrollzentrum, Startmenü und System-App.
// Ein gemeinsamer Ablauf: Rückfrage → Befehl → Wartebildschirm, der nach dem Neustart selbst neu lädt.
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react'
import { api, errorText, sessionEnd } from '../api/client'
import { usePrefs } from '../lib/prefs'
import { Icon } from './icons'
import { Button, ErrorText, Modal, Spinner, cx } from './ui'

export type PowerAction = 'reboot' | 'poweroff'
type Step = 'choose' | PowerAction

// Zustand außerhalb von React, damit jeder Knopf den Ablauf öffnen kann.
let asked: Step | null = null
let running: PowerAction | null = null
const subs = new Set<() => void>()
const emit = () => subs.forEach((f) => f())
const subscribe = (f: () => void) => {
  subs.add(f)
  return () => {
    subs.delete(f)
  }
}

function resetPower() {
  asked = null
  running = null
  emit()
}

// openPower öffnet die Rückfrage – ohne Aktion zuerst die Auswahl Neu starten/Ausschalten.
export function openPower(action?: PowerAction) {
  sessionEnd().addEventListener('abort', resetPower, { once: true })
  asked = action ?? 'choose'
  emit()
}

function setAsked(s: Step | null) {
  asked = s
  emit()
}

function setRunning(a: PowerAction) {
  asked = null
  running = a
  emit()
}

// PowerHost einmal in der Oberfläche einbinden (Shell).
export function PowerHost() {
  const step = useSyncExternalStore(subscribe, () => asked)
  const run = useSyncExternalStore(subscribe, () => running)
  return (
    <>
      <PowerDialog step={step} />
      {run && <PowerWait action={run} />}
    </>
  )
}

function PowerDialog({ step }: { step: Step | null }) {
  const { t } = usePrefs()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const close = () => {
    if (busy) return
    setErr('')
    setAsked(null)
  }
  const go = async (a: PowerAction) => {
    setBusy(true)
    setErr('')
    try {
      const signal = sessionEnd()
      await api.post('/system/power', { action: a })
      if (!signal.aborted) setRunning(a)
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const title = step === 'reboot' ? t('Jetzt neu starten?', 'Restart now?') : step === 'poweroff' ? t('Jetzt ausschalten?', 'Shut down now?') : t('Ein/Aus', 'Power')
  return (
    <Modal
      open={!!step}
      closeDisabled={busy}
      onClose={close}
      title={title}
      footer={
        step === 'choose' ? (
          <Button onClick={close}>{t('Abbrechen', 'Cancel')}</Button>
        ) : (
          <>
            <Button disabled={busy} onClick={close}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant={step === 'poweroff' ? 'danger' : 'primary'} icon={step === 'poweroff' ? 'power' : 'refresh'} busy={busy} onClick={() => step && void go(step)}>
              {step === 'reboot' ? t('Neu starten', 'Restart') : t('Ausschalten', 'Shut down')}
            </Button>
          </>
        )
      }
    >
      {step === 'choose' ? (
        <div className="grid gap-3 sm:grid-cols-2">
          <ChoiceButton
            icon="refresh"
            label={t('Neu starten', 'Restart')}
            hint={t('Das Gerät fährt herunter und startet automatisch wieder.', 'The device shuts down and restarts automatically.')}
            onClick={() => setAsked('reboot')}
          />
          <ChoiceButton
            icon="power"
            danger
            label={t('Ausschalten', 'Shut down')}
            hint={t('Wieder an nur über den Knopf am Gerät.', 'Turn it back on with the button on the device.')}
            onClick={() => setAsked('poweroff')}
          />
        </div>
      ) : (
        <>
          <p>
            {t(
              'Freigaben und Apps sind währenddessen nicht erreichbar. Laufende Kopiervorgänge werden abgebrochen.',
              'Shares and apps are unavailable meanwhile. Running copy jobs will be interrupted.',
            )}
          </p>
          {step === 'poweroff' && (
            <p className="text-sm text-stone-600 dark:text-stone-400">
              {t('Zum Wiedereinschalten musst du den Knopf am Gerät drücken.', 'To turn it back on you need to press the button on the device.')}
            </p>
          )}
        </>
      )}
      <ErrorText error={err} />
    </Modal>
  )
}

function ChoiceButton({ icon, label, hint, danger, onClick }: { icon: 'refresh' | 'power'; label: string; hint: string; danger?: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="ora-press flex min-h-11 items-start gap-3 rounded-lg p-4 text-left ring-1 ring-stone-200 hover:bg-stone-900/5 dark:ring-ora-purple/25 dark:hover:bg-ora-purple/10"
    >
      <span
        className={cx(
          'grid size-10 shrink-0 place-items-center rounded-full ring-1',
          danger ? 'bg-red-500/10 text-red-700 ring-red-500/30 dark:text-red-300' : 'bg-ora-purple/10 text-ora-purple ring-ora-purple/30 dark:text-violet-300',
        )}
      >
        <Icon name={icon} className="size-5" />
      </span>
      <span className="min-w-0">
        <span className="block font-semibold">{label}</span>
        <span className="mt-0.5 block text-sm text-stone-600 dark:text-stone-400">{hint}</span>
      </span>
    </button>
  )
}

type Phase = 'going' | 'down' | 'back'

// Wartebildschirm: fragt /health ab. Neustart: Sobald das Gerät weg war (oder die Laufzeit
// kleiner wurde) und wieder antwortet, wird die Oberfläche neu geladen.
function PowerWait({ action }: { action: PowerAction }) {
  const { t } = usePrefs()
  const [phase, setPhase] = useState<Phase>('going')
  const [slow, setSlow] = useState(false)
  const dialog = useRef<HTMLDialogElement>(null)
  useLayoutEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])

  useEffect(() => {
    let stop = false
    let wasDown = false
    let firstUptime: number | null = null
    const slowTimer = window.setTimeout(() => setSlow(true), 180_000)
    let request: AbortController
    let timer: number
    const tick = async () => {
      if (stop) return
      request = new AbortController()
      const timeout = window.setTimeout(() => request.abort(), 5_000)
      try {
        const res = await fetch('/api/v1/health', { cache: 'no-store', signal: request.signal })
        if (!res.ok) throw new Error(String(res.status))
        const body = (await res.json()) as { uptimeSeconds?: number }
        if (stop) return
        const up = typeof body.uptimeSeconds === 'number' ? body.uptimeSeconds : null
        if (firstUptime === null && up !== null) firstUptime = up
        const restarted = up !== null && firstUptime !== null && up < firstUptime
        if (action === 'reboot' && (wasDown || restarted)) {
          setPhase('back')
          stop = true
          timer = window.setTimeout(() => location.reload(), 800)
          return
        }
        setPhase(wasDown ? 'back' : 'going')
      } catch {
        wasDown = true
        if (!stop) setPhase('down')
      } finally {
        window.clearTimeout(timeout)
      }
      if (!stop) timer = window.setTimeout(() => void tick(), 3000)
    }
    timer = window.setTimeout(() => void tick(), 2500)
    return () => {
      stop = true
      request?.abort()
      window.clearTimeout(timer)
      window.clearTimeout(slowTimer)
    }
  }, [action])

  const reboot = action === 'reboot'
  const title = phase === 'back'
    ? t('oraOS ist wieder da', 'oraOS is back')
    : reboot ? t('Gerät startet neu', 'Device is restarting')
    : phase === 'down'
      ? t('Gerät nicht erreichbar', 'Device unreachable')
      : t('Gerät wird ausgeschaltet', 'Device is shutting down')
  const text = reboot
    ? phase === 'back'
      ? t('Die Oberfläche wird neu geladen …', 'Reloading the interface …')
      : t('Diese Seite lädt neu, sobald oraOS wieder erreichbar ist.', 'This page reloads when oraOS is back online.')
    : phase === 'back'
      ? t('Das Gerät antwortet wieder. Du kannst die Weboberfläche neu laden.', 'The device is responding again. You can reload the interface.')
    : phase === 'down'
      ? t('Prüfe direkt am Gerät, ob es vollständig ausgeschaltet ist, bevor du es vom Strom trennst.', 'Check the device itself to make sure it has fully shut down before unplugging it.')
      : t('Warte, bis das Gerät aus ist, bevor du es vom Strom trennst.', 'Wait until the device is off before unplugging it.')
  const unreachable = !reboot && phase === 'down'
  const canReload = phase === 'back' ? !reboot : slow && !unreachable

  return (
    <dialog
      ref={dialog}
      onCancel={(event) => event.preventDefault()}
      role="alertdialog"
      aria-modal="true"
      aria-labelledby="power-wait-title"
      className="fixed inset-0 m-0 h-dvh max-h-none w-full max-w-none animate-fade-in items-center justify-center bg-transparent p-4 text-inherit open:flex backdrop:bg-stone-950/55 backdrop:backdrop-blur-md"
    >
      <div className="glass-strong w-full max-w-md animate-window-in overflow-hidden rounded-xl p-6 text-center sm:p-8">
        <div className="relative mx-auto mb-5 grid size-20 place-items-center">
          {!unreachable && <div className="absolute inset-1 animate-glow rounded-full bg-ora-purple/30 blur-xl" aria-hidden="true" />}
          <span className="relative grid size-16 place-items-center rounded-full bg-white/60 text-ora-purple ring-1 ring-ora-purple/30 dark:bg-ink/70 dark:text-violet-300">
            {unreachable ? <Icon name="power" className="size-8" /> : phase === 'back' ? <Icon name="check" className="size-8" /> : <Spinner className="size-8" />}
          </span>
        </div>
        <h2 id="power-wait-title" className="text-xl font-bold tracking-tight">
          {title}
        </h2>
        <p role="status" className="mt-2 text-stone-600 dark:text-stone-300">
          {text}
        </p>
        {canReload && (
          <div className="mt-6 space-y-3">
            {phase !== 'back' && <p className="text-sm text-stone-600 dark:text-stone-400">{reboot ? t('Falls du einen Umzug von /DATA vorgemerkt hast, kann der Neustart Stunden dauern. Bitte lass das Gerät eingeschaltet.', 'If you scheduled a /DATA move, the restart can take hours. Keep the device powered on.') : t('Das dauert länger als üblich.', 'This is taking longer than usual.')}</p>}
            <Button variant="primary" icon="refresh" onClick={() => location.reload()}>
              {t('Seite neu laden', 'Reload page')}
            </Button>
          </div>
        )}
      </div>
    </dialog>
  )
}
