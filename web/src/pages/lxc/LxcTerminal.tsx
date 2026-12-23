// Kommandozeile im Container, bildschirmfüllend über der Seite. Gleiches Protokoll wie das Terminal
// des Geräts, nur mit eigener Adresse. Endet die Verbindung, verschwindet auch der Inhalt.
import { WindowActive } from '../../lib/windowActive'
import { useContext, useEffect, useLayoutEffect, useRef, useState, type PointerEvent, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { enc } from '../../api/client'
import { Alert, Button, IconButton, Toggle } from '../../components/ui'
import { usePrefs } from '../../lib/prefs'
import type { Session } from '../terminal/session'

type Phase = 'insecure' | 'connecting' | 'open' | 'ended' | 'failed' | 'module'

const HINT = 'lxc-terminal-hint'
const keys: { text: string; de: string; en: string; input: string }[] = [
  { text: 'Esc', de: 'Escape', en: 'Escape', input: '\x1b' },
  { text: 'Tab', de: 'Tabulator', en: 'Tab', input: '\t' },
  { text: '^C', de: 'Strg+C, abbrechen', en: 'Ctrl+C, cancel', input: '\x03' },
  { text: '^D', de: 'Strg+D, beenden', en: 'Ctrl+D, exit', input: '\x04' },
  { text: '←', de: 'Pfeil links', en: 'Left arrow', input: '\x1b[D' },
  { text: '↑', de: 'Pfeil hoch', en: 'Up arrow', input: '\x1b[A' },
  { text: '↓', de: 'Pfeil runter', en: 'Down arrow', input: '\x1b[B' },
  { text: '→', de: 'Pfeil rechts', en: 'Right arrow', input: '\x1b[C' },
]
const keepFocus = (e: PointerEvent) => e.preventDefault() // sonst klappt die Bildschirmtastatur zu

export function LxcTerminal({ name, onClose }: { name: string; onClose: () => void }) {
  const { t } = usePrefs()
  const [phase, setPhase] = useState<Phase>(() => (location.protocol === 'https:' ? 'connecting' : 'insecure'))
  const [reader, setReader] = useState(false)
  const [attempt, setAttempt] = useState(0)
  const dialog = useRef<HTMLDialogElement>(null)
  const header = useRef<HTMLDivElement>(null)
  const host = useRef<HTMLDivElement>(null)
  const session = useRef<Session | null>(null)
  const secure = phase !== 'insecure'

  // Ein Sprachwechsel darf die Sitzung nicht neu starten.
  const latest = useRef(t)
  useEffect(() => {
    latest.current = t
  })

  const visible = useContext(WindowActive)
  useLayoutEffect(() => {
    if (!visible) return
    const opener = document.activeElement
    const root = document.getElementById('root')
    if (root) root.inert = true
    header.current?.querySelector<HTMLElement>('[data-close]')?.focus()
    return () => {
      if (root) root.inert = false
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus({ preventScroll: true })
    }
  }, [visible])

  // Die Bildschirmtastatur verkleinert nur den sichtbaren Ausschnitt; das Terminal bleibt darüber.
  useEffect(() => {
    const view = window.visualViewport
    if (!view) return
    const fit = () => {
      const el = dialog.current
      if (!el) return
      const zoomed = view.scale > 1.01 // beim Vergrößern nichts verschieben
      el.style.height = zoomed ? '' : `${view.height}px`
      el.style.top = zoomed ? '' : `${view.offsetTop}px`
    }
    fit()
    view.addEventListener('resize', fit)
    view.addEventListener('scroll', fit)
    return () => {
      view.removeEventListener('resize', fit)
      view.removeEventListener('scroll', fit)
    }
  }, [])

  useEffect(() => {
    if (!secure) return
    let gone = false
    const end = (next: Phase) => {
      if (gone) return
      gone = true
      session.current?.close()
      session.current = null
      setPhase(next)
      header.current?.querySelector<HTMLElement>('[data-close]')?.focus()
    }
    const font = document.fonts.load('14px "JetBrains Mono Variable"').catch(() => [])
    Promise.all([import('../terminal/session'), font])
      .then(([{ openSession }]) => {
        if (gone || !host.current) return
        const say = latest.current
        session.current = openSession(host.current, {
          path: `/api/v1/lxc/${enc(name)}/terminal`,
          screenReader: reader,
          label: say(`Terminal-Eingabe für ${name}`, `Terminal input for ${name}`),
          tooMuch: say('Zu viel Ausgabe zum Vorlesen. Bitte zeilenweise durch den Text gehen.', 'Too much output to announce. Navigate to the rows to read them.'),
          describedBy: HINT,
          onOpen: () => {
            if (gone) return
            setPhase('open')
            session.current?.focus()
          },
          onEnd: (opened) => end(opened ? 'ended' : 'failed'),
          onLeave: () => header.current?.querySelector<HTMLElement>('[data-close]')?.focus(),
        })
      })
      .catch(() => end('module'))
    return () => {
      gone = true
      session.current?.close()
      session.current = null
    }
  }, [name, reader, attempt, secure])

  const again = () => {
    setPhase('connecting')
    setAttempt((n) => n + 1)
  }
  const live = phase === 'connecting' || phase === 'open'
  const status = phase === 'open' ? t('Verbunden', 'Connected') : phase === 'connecting' ? t('Verbindet …', 'Connecting …') : t('Nicht verbunden', 'Not connected')
  const retry = (
    <Button size="sm" icon="refresh" className="mt-3" onClick={again}>
      {t('Neu verbinden', 'Reconnect')}
    </Button>
  )
  const notes: Partial<Record<Phase, ReactNode>> = {
    insecure: (
      <Alert tone="warn" title={t('Nur über HTTPS', 'HTTPS only')}>
        {t('Das Terminal öffnet sich nur über eine verschlüsselte Verbindung. Bitte oraOS mit https:// am Anfang der Adresse aufrufen.', 'The terminal only opens over an encrypted connection. Please open oraOS with https:// at the start of the address.')}
      </Alert>
    ),
    ended: (
      <Alert tone="info" title={t('Die Sitzung ist beendet', 'The session has ended')}>
        <p>{t('Vielleicht wurde sie mit „exit“ verlassen oder der Container ist aus.', 'It may have been closed with “exit”, or the container is off.')}</p>
        {retry}
      </Alert>
    ),
    failed: (
      <Alert tone="crit" title={t('Keine Verbindung zum Container', 'No connection to the container')}>
        <p>{t('Der Container muss laufen. Kurz nach dem Start kann es einen Moment dauern.', 'The container must be running. Right after starting, this can take a moment.')}</p>
        {retry}
      </Alert>
    ),
    module: (
      <Alert tone="crit" title={t('Das Terminal konnte nicht geladen werden', 'The terminal could not be loaded')}>
        <p>{t('Bitte die Verbindung zum Gerät prüfen und die Seite neu laden.', 'Check the connection to the device and reload the page.')}</p>
        {retry}
      </Alert>
    ),
  }

  return createPortal(
    <dialog
      ref={dialog}
      open={visible}
      style={visible ? undefined : { display: 'none' }}
      aria-modal="true"
      aria-label={t(`Terminal von ${name}`, `Terminal of ${name}`)}
      onKeyDown={(e) => {
        // Im Terminal gehört Escape dem Programm im Container.
        if (e.key === 'Escape' && !host.current?.contains(e.target as Node)) onClose()
      }}
      className="dark fixed inset-0 z-50 m-0 flex h-dvh max-h-none w-full max-w-none flex-col border-0 bg-ink p-0 text-stone-100"
    >
      <div ref={header} className="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-1 border-b border-ora-purple/25 bg-card px-3 pt-[max(0.375rem,env(safe-area-inset-top))] pb-1.5">
        <div className="min-w-0 flex-1">
          <h2 className="truncate text-sm font-semibold">{name}</h2>
          <p role="status" className="flex items-center gap-1.5 text-xs text-stone-300">
            <span aria-hidden="true" className={phase === 'open' ? 'size-2 rounded-full bg-emerald-400' : phase === 'connecting' ? 'size-2 rounded-full bg-sky-400' : 'size-2 rounded-full bg-red-400'} />
            {status}
          </p>
        </div>
        <p id={HINT} className="text-right text-xs text-stone-300 max-md:sr-only">
          {t('Terminal verlassen: Strg+Umschalt+Leertaste', 'Leave the terminal: Ctrl+Shift+Space')}
        </p>
        {secure && (
          <Toggle
            checked={reader}
            label={t('Ausgabe vorlesen', 'Announce output')}
            hint={t('Verbindet neu', 'Reconnects')}
            onChange={(on) => {
              setPhase('connecting')
              setReader(on)
            }}
          />
        )}
        <IconButton data-close icon="x" label={t('Terminal schließen', 'Close terminal')} onClick={onClose} className="shrink-0" />
      </div>
      {live ? (
        <>
          <div className="min-h-0 flex-1 p-2">
            <div key={`${reader}-${attempt}`} ref={host} className="size-full overflow-hidden" />
          </div>
          <div role="group" aria-label={t('Zusatztasten', 'Extra keys')} className="hidden shrink-0 gap-1 overflow-x-auto border-t border-ora-purple/25 bg-card px-2 pt-1.5 pb-[max(0.375rem,env(safe-area-inset-bottom))] pointer-coarse:flex">
            {keys.map((key) => (
              <button
                key={key.text}
                type="button"
                aria-label={t(key.de, key.en)}
                disabled={phase !== 'open'}
                onPointerDown={keepFocus}
                onClick={() => session.current?.input(key.input)}
                className="ora-press min-h-11 min-w-11 flex-1 rounded-md px-2 font-mono text-sm ring-1 ring-ora-purple/35 hover:bg-ora-purple/12 disabled:opacity-50"
              >
                {key.text}
              </button>
            ))}
          </div>
        </>
      ) : (
        <div className="mx-auto w-full max-w-xl p-4 sm:p-6">{notes[phase]}</div>
      )}
    </dialog>,
    document.body,
  )
}
