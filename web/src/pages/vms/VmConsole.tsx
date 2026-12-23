// Browserkonsole: Bildschirm, Maus und Tastatur einer laufenden VM (noVNC). Der
// Betrachter wird erst beim Öffnen geladen. Die Konsole liegt als eigene Ebene
// direkt im Body statt in showModal(): noVNC hängt auf Touch-Geräten seinen
// Zeiger an den Body, und der wäre hinter der obersten Ebene unsichtbar. Der
// Rest der Oberfläche ist währenddessen inaktiv (inert).
import { WindowActive } from '../../lib/windowActive'
import { useContext, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent as ReactKey } from 'react'
import { createPortal } from 'react-dom'
import type RFB from '@novnc/novnc'
import { enc } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { Button, IconButton, Spinner } from '../../components/ui'
import { Icon } from '../../components/icons'
import { KeyPanel } from './KeyPanel'
import { releaseKeys, type Layout } from './keymap'
import type { Vm } from './types'

type Phase = 'loading' | 'connecting' | 'connected' | 'closed' | 'module' | 'refused'

export function VmConsole({ vm, onClose }: { vm: Vm; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const [phase, setPhase] = useState<Phase>('loading')
  const [attempt, setAttempt] = useState(0)
  const [fit, setFit] = useState(true)
  const [panel, setPanel] = useState(false)
  const [full, setFull] = useState(false)
  const [layout, setLayout] = useState<Layout>(lang === 'de' ? 'de' : 'us')
  const host = useRef<HTMLDivElement>(null)
  const rfb = useRef<RFB | null>(null)
  const keysButton = useRef<HTMLButtonElement>(null)
  const id = vm.id
  const screenLabel = t(
    `Bildschirm von ${vm.name}. Tasten gehen an die VM; Strg+Umschalt+Leertaste verlässt den Bildschirm.`,
    `Screen of ${vm.name}. Keys go to the VM; Ctrl+Shift+Space leaves the screen.`,
  )
  const label = useRef(screenLabel)
  useEffect(() => {
    label.current = screenLabel
    host.current?.querySelector('canvas')?.setAttribute('aria-label', screenLabel)
  }, [screenLabel])

  // Oberfläche dahinter stilllegen, Fokus herein- und am Ende zurückholen
  const visible = useContext(WindowActive)
  useLayoutEffect(() => {
    if (!visible) return
    const opener = document.activeElement
    const root = document.getElementById('root')
    if (root) root.inert = true
    keysButton.current?.focus()
    const onFull = () => setFull(document.fullscreenElement !== null)
    document.addEventListener('fullscreenchange', onFull)
    return () => {
      document.removeEventListener('fullscreenchange', onFull)
      if (document.fullscreenElement) void document.exitFullscreen().catch(() => undefined)
      if (root) root.inert = false
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus()
    }
  }, [visible])

  useEffect(() => {
    const parent = host.current
    if (!parent) return
    const mount = document.createElement('div')
    mount.className = 'size-full'
    parent.append(mount)
    let gone = false
    let view: RFB | undefined
    const end = (p: Phase) => {
      if (gone) return
      rfb.current = null
      setPhase((old) => (old === 'refused' ? old : p))
    }
    import('@novnc/novnc').then(
      ({ default: Viewer }) => {
        if (gone) return
        const url = new URL(`/api/v1/vms/${enc(id)}/console`, window.location.href)
        url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
        setPhase('connecting')
        try {
          view = new Viewer(mount, url.href, { shared: true })
        } catch {
          end('closed')
          return
        }
        view.background = 'transparent'
        view.scaleViewport = true
        view.showDotCursor = true
        const canvas = mount.querySelector('canvas')
        if (canvas) {
          canvas.tabIndex = 0
          canvas.setAttribute('role', 'application')
          canvas.setAttribute('aria-label', label.current)
        }
        view.addEventListener('connect', () => {
          if (gone || !view) return
          rfb.current = view
          setPhase('connected')
          // Nur übernehmen, wenn gerade nichts eingegeben wird
          if (!(document.activeElement instanceof HTMLInputElement)) view.focus({ preventScroll: true })
        })
        view.addEventListener('disconnect', () => {
          // Nach dem Gast-Shutdown ist die Verbindung bereits beendet.
          view = undefined
          end('closed')
        })
        const refuse = () => {
          if (gone) return
          setPhase('refused')
          view?.disconnect()
        }
        view.addEventListener('credentialsrequired', refuse)
        view.addEventListener('securityfailure', refuse)
      },
      () => end('module'),
    )
    return () => {
      gone = true
      rfb.current = null
      view?.disconnect()
      mount.remove()
    }
  }, [attempt, id])

  // Einpassen oder Originalgröße: mit der Maus über Bildlaufleisten, auf
  // Touch-Geräten durch Ziehen des Ausschnitts.
  useEffect(() => {
    const view = rfb.current
    if (!view) return
    const touch = window.matchMedia('(pointer: coarse)').matches
    view.scaleViewport = fit
    view.clipViewport = !fit && touch
    view.dragViewport = !fit && touch
  }, [fit, phase])

  const connected = phase === 'connected'
  const off = vm.state === 'stopped' || vm.state === 'failed'
  const waiting = phase === 'loading' || phase === 'connecting'
  const retry = () => {
    setPhase('loading')
    setAttempt((n) => n + 1)
  }
  const toggleFull = () => {
    const change = document.fullscreenElement ? document.exitFullscreen() : document.documentElement.requestFullscreen()
    change.catch(() => undefined)
  }
  const leaveScreen = (e: ReactKey) => {
    if (e.ctrlKey && e.shiftKey && e.code === 'Space' && e.target instanceof HTMLCanvasElement) {
      e.preventDefault()
      e.stopPropagation()
      keysButton.current?.focus()
    }
  }
  const onKey = (e: ReactKey) => {
    if (e.key !== 'Escape' || e.nativeEvent.isComposing) return
    e.preventDefault()
    if (panel) {
      setPanel(false)
      keysButton.current?.focus()
    } else onClose()
  }

  const status = connected
    ? t('Verbunden', 'Connected')
    : waiting
      ? t('Verbindet …', 'Connecting …')
      : t('Getrennt', 'Disconnected')
  const problem =
    phase === 'module'
      ? {
          title: t('Die Konsole konnte nicht geladen werden', 'The console could not be loaded'),
          text: t('Bitte die Verbindung zum Gerät prüfen. Hilft das nicht, die Seite neu laden.', 'Check the connection to the device. If that does not help, reload the page.'),
        }
      : phase === 'refused'
        ? {
            title: t('Die Konsole wurde abgelehnt', 'The console was refused'),
            text: t('Die VM verlangt eine Anmeldung, die oraOS nicht erwartet. Bitte die VM neu starten.', 'The VM asks for a sign-in that oraOS does not expect. Please restart the VM.'),
          }
        : off
          ? { title: t('Die VM ist ausgeschaltet', 'The VM is off'), text: t('Nach dem nächsten Start lässt sich die Konsole wieder öffnen.', 'The console can be opened again after the next start.') }
          : {
              title: t('Keine Verbindung zur Konsole', 'No connection to the console'),
              text: t('Die Verbindung zur VM wurde beendet oder kam nicht zustande.', 'The connection to the VM ended or could not be established.'),
            }

  return createPortal(
    <dialog
      open={visible}
      style={visible ? undefined : { display: 'none' }}
      aria-modal="true"
      aria-label={t(`Konsole: ${vm.name}`, `Console: ${vm.name}`)}
      onKeyDown={onKey}
      className="dark fixed inset-0 z-50 m-0 flex h-dvh max-h-none w-full max-w-none flex-col border-0 bg-ink p-0 text-stone-100"
    >
      <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-b border-ora-purple/25 bg-card px-3 pt-[max(0.375rem,env(safe-area-inset-top))] pb-1.5">
        <Icon name="vm" className="size-5 shrink-0 text-brand-400 max-sm:hidden" />
        <div className="min-w-20 flex-1">
          <h2 className="truncate text-sm font-semibold">{vm.name}</h2>
          <p role="status" className="flex items-center gap-1.5 text-xs text-stone-300">
            <span aria-hidden="true" className={connected ? 'size-2 rounded-full bg-emerald-400' : waiting ? 'size-2 rounded-full bg-sky-400' : 'size-2 rounded-full bg-red-400'} />
            {status}
          </p>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Button size="sm" className="max-sm:hidden" disabled={!connected} onClick={() => rfb.current?.sendCtrlAltDel()}>
            {t('Strg+Alt+Entf', 'Ctrl+Alt+Del')}
          </Button>
          <button
            ref={keysButton}
            type="button"
            aria-expanded={panel}
            onClick={() => setPanel((p) => !p)}
            className="ora-press inline-flex min-h-9 items-center gap-2 rounded-md px-3 text-sm font-medium ring-1 ring-ora-purple/35 hover:bg-ora-purple/12 aria-expanded:bg-ora-purple/25 pointer-coarse:min-h-11"
          >
            <Icon name="keyboard" className="size-4" />
            {t('Tasten', 'Keys')}
          </button>
          <IconButton icon="monitor" label={t('Originalgröße', 'Actual size')} aria-pressed={!fit} onClick={() => setFit((f) => !f)} className="aria-pressed:bg-ora-purple/25" />
          {document.fullscreenEnabled && (
            <IconButton icon={full ? 'restore' : 'maximize'} label={full ? t('Vollbild beenden', 'Exit full screen') : t('Vollbild', 'Full screen')} onClick={toggleFull} />
          )}
          <IconButton icon="x" label={t('Konsole schließen', 'Close console')} onClick={onClose} />
        </div>
      </div>
      {panel && <KeyPanel rfb={rfb} connected={connected} layout={layout} onLayout={setLayout} />}
      <div className="relative min-h-0 flex-1 bg-black focus-within:outline-2 focus-within:-outline-offset-2 focus-within:outline-brand-500">
        <div
          ref={host}
          className="absolute inset-0"
          onKeyDownCapture={leaveScreen}
          onBlur={(e) => {
            if (e.target instanceof HTMLCanvasElement) releaseKeys(e.target)
          }}
        />
        {!connected && (
          <div className="absolute inset-0 flex items-center justify-center overflow-y-auto bg-ink p-4">
            {waiting ? (
              <p className="flex items-center gap-3 text-stone-300">
                <Spinner />
                {t('Konsole wird verbunden …', 'Connecting console …')}
              </p>
            ) : (
              <div role="alert" className="max-w-md space-y-3 text-center">
                <Icon name="monitor" className="mx-auto size-10 text-stone-400" />
                <p className="text-lg font-semibold">{problem.title}</p>
                <p className="text-sm text-stone-300">{problem.text}</p>
                <div className="flex flex-wrap justify-center gap-2 pt-1">
                  {phase === 'module' && <Button onClick={() => window.location.reload()}>{t('Seite neu laden', 'Reload page')}</Button>}
                  {!off && (
                    <Button variant="primary" icon="refresh" onClick={retry}>
                      {t('Erneut verbinden', 'Reconnect')}
                    </Button>
                  )}
                  <Button onClick={onClose}>{t('Schließen', 'Close')}</Button>
                </div>
              </div>
            )}
          </div>
        )}
      </div>
      <p className="shrink-0 border-t border-ora-purple/25 bg-card px-3 pt-1.5 pb-[max(0.375rem,env(safe-area-inset-bottom))] text-xs text-stone-300">
        <span className="pointer-coarse:hidden">{t('Strg+Umschalt+Leertaste gibt die Tastatur wieder frei.', 'Ctrl+Shift+Space releases the keyboard.')}</span>
        <span className="hidden pointer-coarse:inline">
          {t('Tippen = Klick · lange drücken = Rechtsklick · zwei Finger = Scrollen', 'Tap = click · long press = right click · two fingers = scroll')}
        </span>
      </p>
    </dialog>,
    document.body,
  )
}
