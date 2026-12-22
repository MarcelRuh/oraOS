// Terminal: Kommandozeile des Geräts im Browser. Verbunden wird nur auf Knopfdruck;
// die Anmeldung mit einem Linux-Konto läuft danach im Terminal selbst. Endet die
// Verbindung, verschwindet auch der Inhalt des Bildschirms.
import { useEffect, useRef, useState } from 'react'
import { usePrefs } from '../lib/prefs'
import { useApi } from '../lib/useApi'
import { Icon } from '../components/icons'
import { Alert, Button, Card, ErrorText, Loading, PageHeader, Toggle } from '../components/ui'
import type { operations } from '../api/schema'
import type { Session } from './terminal/session'

type Status = operations['terminalStatus']['responses'][200]['content']['application/json']
type Notice = 'closed' | 'ended' | 'failed' | 'module'

const HINT = 'terminal-hint'

export function TerminalPage() {
  const { t } = usePrefs()
  const status = useApi<Status>('/terminal/status')
  const [active, setActive] = useState(false)
  const [connected, setConnected] = useState(false)
  const [notice, setNotice] = useState<Notice | null>(null)
  const [reader, setReader] = useState(false)
  const root = useRef<HTMLDivElement>(null)
  const host = useRef<HTMLDivElement>(null)
  const startButton = useRef<HTMLDivElement>(null)
  const endButton = useRef<HTMLDivElement>(null)
  const wasActive = useRef(false)

  // Aktuelle Werte für die Sitzung: Ein Sprachwechsel darf sie nicht neu starten
  const latest = useRef({ t, reader, reload: status.reload })
  useEffect(() => {
    latest.current = { t, reader, reload: status.reload }
  })

  // Fokus nur holen, wenn er nicht gerade in einem anderen Fenster gebraucht wird
  const mayFocus = () => {
    const at = document.activeElement
    return !at || at.contains(root.current) || Boolean(root.current?.contains(at))
  }

  useEffect(() => {
    if (active === wasActive.current) return
    wasActive.current = active
    if (mayFocus()) (active ? endButton : startButton).current?.querySelector('button')?.focus()
  }, [active])

  useEffect(() => {
    if (!active) return
    let gone = false
    let session: Session | undefined
    const end = (n: Notice) => {
      if (gone) return
      setActive(false)
      setConnected(false)
      setNotice(n)
      void latest.current.reload()
    }
    const font = document.fonts.load('14px "JetBrains Mono Variable"').catch(() => undefined) // vor dem Messen der Zeichenbreite
    Promise.all([import('./terminal/session'), font])
      .then(([{ openSession }]) => {
        if (gone || !host.current) return
        const now = latest.current
        session = openSession(host.current, {
          screenReader: now.reader,
          label: now.t('Terminal-Eingabe', 'Terminal input'),
          tooMuch: now.t('Zu viel Ausgabe zum Vorlesen. Bitte zeilenweise durch den Text gehen.', 'Too much output to announce. Navigate to the rows to read them.'),
          describedBy: HINT,
          onOpen: () => {
            setConnected(true)
            if (mayFocus()) session?.focus()
          },
          onEnd: (opened) => end(opened ? 'ended' : 'failed'),
          onLeave: () => endButton.current?.querySelector('button')?.focus(),
        })
      })
      .catch(() => end('module'))
    return () => {
      gone = true
      session?.close()
    }
  }, [active])

  const connect = () => {
    setNotice(null)
    setActive(true)
  }
  const disconnect = () => {
    setActive(false)
    setConnected(false)
    setNotice('closed')
  }

  const secure = location.protocol === 'https:'

  return (
    <div ref={root} className="flex min-h-0 flex-1 flex-col">
      {active ? (
        <section aria-label={t('Terminal-Sitzung', 'Terminal session')} className="dark flex min-h-0 flex-1 flex-col bg-ink text-stone-100">
          <div className="flex shrink-0 items-center gap-3 border-b border-ora-purple/25 bg-card px-3 py-1.5">
            <Icon name="terminal" className="size-5 shrink-0 text-brand-400 max-sm:hidden" />
            <div className="min-w-0 flex-1">
              <p className="truncate text-sm font-semibold">{location.hostname}</p>
              <p role="status" className="flex items-center gap-1.5 text-xs text-stone-300">
                <span aria-hidden="true" className={connected ? 'size-2 rounded-full bg-emerald-400' : 'size-2 rounded-full bg-sky-400'} />
                {connected ? t('Verbunden', 'Connected') : t('Verbindet …', 'Connecting …')}
              </p>
            </div>
            <p id={HINT} className="text-right text-xs text-stone-300 max-md:sr-only">
              {t('Terminal verlassen: Strg+Umschalt+Leertaste', 'Leave the terminal: Ctrl+Shift+Space')}
            </p>
            <div ref={endButton} className="shrink-0">
              <Button size="sm" icon="x" onClick={disconnect}>
                {t('Trennen', 'Disconnect')}
              </Button>
            </div>
          </div>
          <div className="min-h-0 flex-1 p-2">
            <div ref={host} className="size-full overflow-hidden" />
          </div>
        </section>
      ) : (
        <div className="scroll-thin min-h-0 flex-1 overflow-y-auto">
          <div className="mx-auto max-w-3xl space-y-6 px-4 py-6 sm:px-8 sm:py-8">
            <PageHeader title="Terminal" subtitle={t('Kommandozeile dieses Geräts', 'Command line of this device')} />
            {notice && <NoticeAlert notice={notice} />}
            {!secure ? (
              <Alert tone="warn" title={t('Nur über HTTPS', 'HTTPS only')}>
                {t(
                  'Das Terminal überträgt Passwörter und Befehle und ist deshalb nur über eine verschlüsselte Verbindung nutzbar. Bitte oraOS über die Adresse mit https:// öffnen.',
                  'The terminal transfers passwords and commands, so it only works over an encrypted connection. Please open oraOS using its https:// address.',
                )}
              </Alert>
            ) : status.data ? (
              status.data.available ? (
                <Card>
                  <div className="space-y-5">
                    <ul className="list-disc space-y-2 pl-5 text-sm leading-relaxed marker:text-brand-500">
                      <li>
                        {t(
                          'Melde dich mit einem Linux-Konto dieses Geräts an. Bei einer ISO-Installation kannst du das Konsolenkonto aus dem Installer verwenden.',
                          'Sign in with a Linux account on this device. For ISO installations, you can use the console account created by the installer.',
                        )}
                      </li>
                      <li>{t('Befehle wirken sofort und ohne Rückfrage auf das ganze Gerät.', 'Commands take effect on the whole device immediately, without confirmation.')}</li>
                      <li>{t('Beim Trennen, beim Schließen des Fensters und nach 15 Minuten ohne Eingabe endet die Sitzung.', 'The session ends when you disconnect, close the window or type nothing for 15 minutes.')}</li>
                      <li>{t('Kopieren und Einfügen geht über das Kontextmenü des Browsers.', 'Copy and paste using the browser’s context menu.')}</li>
                    </ul>
                    <Toggle
                      checked={reader}
                      onChange={setReader}
                      label={t('Ausgabe vorlesen lassen', 'Announce output')}
                      hint={t('Für Screenreader. Gilt ab dem nächsten Verbinden.', 'For screen readers. Applies the next time you connect.')}
                    />
                    <div ref={startButton}>
                      <Button variant="primary" icon="terminal" onClick={connect} className="max-sm:w-full">
                        {t('Verbinden', 'Connect')}
                      </Button>
                    </div>
                  </div>
                </Card>
              ) : (
                <Alert tone="warn" title={t('Das Terminal ist nicht verfügbar', 'The terminal is not available')}>
                  {status.data.reason && <p>{status.data.reason}</p>}
                  <Retry reload={status.reload} />
                </Alert>
              )
            ) : status.error ? (
              <div className="space-y-3">
                <ErrorText error={status.error} />
                <Retry reload={status.reload} />
              </div>
            ) : (
              <Loading />
            )}
          </div>
        </div>
      )}
    </div>
  )
}

function Retry({ reload }: { reload: () => Promise<void> }) {
  const { t } = usePrefs()
  const [busy, setBusy] = useState(false)
  return (
    <Button
      size="sm"
      className="mt-3"
      busy={busy}
      onClick={() => {
        setBusy(true)
        void reload().finally(() => setBusy(false))
      }}
    >
      {t('Erneut prüfen', 'Check again')}
    </Button>
  )
}

function NoticeAlert({ notice }: { notice: Notice }) {
  const { t } = usePrefs()
  switch (notice) {
    case 'closed':
      return <Alert tone="info" title={t('Verbindung getrennt', 'Disconnected')} />
    case 'ended':
      return (
        <Alert tone="info" title={t('Die Sitzung ist beendet', 'The session has ended')}>
          {t(
            'Das passiert nach dem Abmelden, nach 15 Minuten ohne Eingabe oder wenn die Verbindung zum Gerät abbricht.',
            'This happens after signing out, after 15 minutes without input or when the connection to the device is lost.',
          )}
        </Alert>
      )
    case 'failed':
      return (
        <Alert tone="crit" title={t('Keine Verbindung zum Terminal', 'No connection to the terminal')}>
          {t(
            'Das Gerät hat die Verbindung nicht angenommen. Bitte erneut versuchen. Läuft oraOS hinter einem Proxy, muss dieser WebSockets erlauben.',
            'The device did not accept the connection. Please try again. If oraOS runs behind a proxy, it must allow WebSockets.',
          )}
        </Alert>
      )
    case 'module':
      return (
        <Alert tone="crit" title={t('Das Terminal konnte nicht geladen werden', 'The terminal could not be loaded')}>
          <p>{t('Bitte die Verbindung zum Gerät prüfen und die Seite neu laden.', 'Check the connection to the device and reload the page.')}</p>
          <Button size="sm" className="mt-3" onClick={() => location.reload()}>
            {t('Seite neu laden', 'Reload page')}
          </Button>
        </Alert>
      )
  }
}
