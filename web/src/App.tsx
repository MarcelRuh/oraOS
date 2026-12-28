// Einstieg: Ersteinrichtung → Anmeldung → Desktop-Oberfläche mit Fenstern.
import { Component, type ReactNode, lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api, ApiError, checkSession, errorText, sessionEnd, setSession, setSessionHandler, type S } from './api/client'
import { startEvents, stopEvents, useEvents } from './lib/events'
import { usePrefs } from './lib/prefs'
import { navigate, Link } from './lib/router'
import { SessionContext, type SessionCtx } from './lib/session'
import { Shell } from './components/Shell'
import { BootScreen, MessageScreen } from './components/Screen'
import { Alert, Button, Empty, Loading, Modal } from './components/ui'
import { LoginPage, SetupPage } from './pages/Auth'

// Große Fenster erst beim Öffnen laden. Der Schreibtisch bleibt währenddessen bedienbar.
const WelcomePage = lazy(() => import('./pages/Welcome').then((m) => ({ default: m.WelcomePage })))
const DisksPage = lazy(() => import('./pages/Disks').then((m) => ({ default: m.DisksPage })))
const StoragePage = lazy(() => import('./pages/Storage').then((m) => ({ default: m.StoragePage })))
const SharesPage = lazy(() => import('./pages/Shares').then((m) => ({ default: m.SharesPage })))
const AccountsPage = lazy(() => import('./pages/Accounts').then((m) => ({ default: m.AccountsPage })))
const AppsPage = lazy(() => import('./pages/Apps').then((m) => ({ default: m.AppsPage })))
const TasksPage = lazy(() => import('./pages/Tasks').then((m) => ({ default: m.TasksPage })))
const VirtualizationPage = lazy(() => import('./pages/Virtualization').then((m) => ({ default: m.VirtualizationPage })))
const TerminalPage = lazy(() => import('./pages/Terminal').then((m) => ({ default: m.TerminalPage })))
const FilesPage = lazy(() => import('./pages/Files').then((m) => ({ default: m.FilesPage })))
const NotificationsPage = lazy(() => import('./pages/Notifications').then((m) => ({ default: m.NotificationsPage })))
const SystemPage = lazy(() => import('./pages/System').then((m) => ({ default: m.SystemPage })))
const BackupPage = lazy(() => import('./pages/Backup').then((m) => ({ default: m.BackupPage })))
const MePage = lazy(() => import('./pages/Me').then((m) => ({ default: m.MePage })))
const NetworkConfirmPage = lazy(() => import('./pages/Network').then((m) => ({ default: m.NetworkConfirmPage })))

// Wird beim Laden einmal festgestellt; die Seite navigiert nicht weiter.
const confirmPage = location.pathname === '/network-confirm'

type Boot = { kind: 'loading' } | { kind: 'offline' } | { kind: 'setup' } | { kind: 'login' } | { kind: 'ready'; session: S['Session'] }

function useSessionSync() {
  // Zwischen Tabs nur den Anlass zum Abgleich melden. Die Sitzung kommt immer vom Server.
  const channel = useRef<BroadcastChannel | null>(null)
  useEffect(() => {
    if (confirmPage) return
    const refresh = () => void checkSession()
    // Nur echte Eingaben zählen. Auch Terminal und VM-Konsole funktionieren
    // über längere Zeit ohne eigene HTTP-Anfragen.
    let lastInput = 0
    const input = (event: Event) => {
      if (!event.isTrusted || document.hidden) return
      const now = Date.now()
      if (now >= lastInput && now - lastInput < 65_000) return
      lastInput = now
      void checkSession(undefined, true)
    }
    const inputs = ['pointerdown', 'keydown', 'wheel', 'touchstart', 'click']
    for (const type of inputs) document.addEventListener(type, input, { capture: true, passive: true })
    const visible = () => {
      if (!document.hidden) refresh()
    }
    const restored = (event: PageTransitionEvent) => {
      if (event.persisted) refresh()
    }
    document.addEventListener('visibilitychange', visible)
    window.addEventListener('pageshow', restored)
    try {
      channel.current = new BroadcastChannel('ora.session')
      channel.current.onmessage = refresh
    } catch {
      // Bei gesperrtem Speicher bleibt der Abgleich beim Zurückkehren.
    }
    return () => {
      for (const type of inputs) document.removeEventListener(type, input, true)
      document.removeEventListener('visibilitychange', visible)
      window.removeEventListener('pageshow', restored)
      channel.current?.close()
      channel.current = null
    }
  }, [])
  return useCallback(() => channel.current?.postMessage('changed'), [])
}

export function App() {
  const { t } = usePrefs()
  const [boot, setBoot] = useState<Boot>({ kind: 'loading' })
  const [welcome, setWelcome] = useState<S['SystemInfo'] | null>(null)
  const [logoutError, setLogoutError] = useState('')
  const [loggingOut, setLoggingOut] = useState(false)

  const leave = useCallback(() => {
    stopEvents()
    setSession(null)
    setWelcome(null)
    setLogoutError('')
    setBoot({ kind: 'login' })
  }, [])

  const enter = useCallback((s: S['Session']) => {
    stopEvents() // die alte Verbindung gehört noch zur vorigen Sitzung
    setSession(s)
    startEvents()
    setWelcome(null)
    setLogoutError('')
    setBoot({ kind: 'ready', session: s })
    if (s.user.role === 'admin') {
      const signal = sessionEnd()
      api
        .get<S['SystemInfo']>('/system/info', signal)
        .then((i) => !signal.aborted && setWelcome(i.wizardDone ? null : i))
        .catch(() => undefined)
    }
  }, [])

  const load = useCallback(async () => {
    if (confirmPage) return
    try {
      const st = await api.get<{ needed: boolean }>('/setup')
      if (st.needed) {
        setBoot({ kind: 'setup' })
        return
      }
      enter(await api.get<S['Session']>('/auth/session'))
    } catch (e) {
      setBoot({ kind: e instanceof ApiError && e.status === 401 ? 'login' : 'offline' })
    }
  }, [enter])

  useEffect(() => {
    // Daten vom Server laden (setState erst nach dem await)
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load()
  }, [load])

  useEffect(() => {
    setSessionHandler((s) => (s ? enter(s) : leave()))
    return () => setSessionHandler(null)
  }, [enter, leave])

  const notifyTabs = useSessionSync()
  useEvents(['ws.closed', 'ws.reconnected'], () => void checkSession())

  const signedIn = (s: S['Session']) => {
    enter(s)
    notifyTabs()
  }

  const logout = useCallback(async () => {
    const signal = sessionEnd()
    setLoggingOut(true)
    try {
      await api.post('/auth/logout')
    } catch (e) {
      // Das Cookie gilt noch: Nur so zu tun, als wäre man abgemeldet, wäre gefährlich.
      if (!(e instanceof ApiError && e.status === 401)) {
        if (!signal.aborted) setLogoutError(errorText(e))
        return
      }
    } finally {
      setLoggingOut(false)
    }
    if (!signal.aborted) leave()
    notifyTabs()
    navigate('/', true)
  }, [leave, notifyTabs])

  const session = boot.kind === 'ready' ? boot.session : null
  const ctx = useMemo<SessionCtx | null>(() => (session ? { user: session.user, isAdmin: session.user.role === 'admin', logout } : null), [session, logout])

  // Öffentliche Bestätigungsseite nach einer Netzwerkänderung (ohne Anmeldung).
  if (confirmPage) return <PageBoundary fullscreen><NetworkConfirmPage /></PageBoundary>
  if (boot.kind === 'loading') return <BootScreen />
  if (boot.kind === 'offline')
    return (
      <MessageScreen
        title={t('oraOS ist gerade nicht erreichbar', 'oraOS is not reachable right now')}
        actions={
          <Button variant="primary" icon="refresh" onClick={() => void load()}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        }
      >
        {t('Vielleicht startet das Gerät gerade neu. Warte einen Moment und versuche es erneut.', 'The device may be restarting. Wait a moment and try again.')}
      </MessageScreen>
    )
  if (boot.kind === 'setup') return <SetupPage onDone={signedIn} />
  if (boot.kind === 'login' || !ctx) return <LoginPage onDone={signedIn} />

  return (
    <SessionContext.Provider value={ctx}>
      {welcome ? (
        <PageBoundary fullscreen><WelcomePage info={welcome} onDone={() => setWelcome(null)} /></PageBoundary>
      ) : (
        <Shell key={`${ctx.user.id}:${ctx.user.role}:${ctx.user.name}`} render={(p, apps) => <PageBoundary key={p}>{pageFor(p, ctx.isAdmin, apps)}</PageBoundary>} />
      )}
      <Modal
        open={!!logoutError}
        onClose={() => setLogoutError('')}
        closeDisabled={loggingOut}
        title={t('Du bist noch angemeldet', 'You are still signed in')}
        footer={
          <>
            <Button disabled={loggingOut} onClick={() => setLogoutError('')}>{t('Schließen', 'Close')}</Button>
            <Button variant="primary" icon="logout" busy={loggingOut} onClick={() => void logout()}>
              {t('Erneut abmelden', 'Sign out again')}
            </Button>
          </>
        }
      >
        <Alert tone="crit">{logoutError}</Alert>
      </Modal>
    </SessionContext.Provider>
  )
}

// Fehlt nach einem Update ein Modul auch nach dem automatischen Neuladen,
// bleiben die übrigen Fenster benutzbar. React merkt sich fehlgeschlagene Imports.
class PageBoundary extends Component<{ children: ReactNode; fullscreen?: boolean }> {
  state = { failed: false }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  render() {
    if (this.state.failed) return <PageFailure />
    return <Suspense fallback={this.props.fullscreen ? <BootScreen /> : <Loading />}>{this.props.children}</Suspense>
  }
}

function PageFailure() {
  const { t } = usePrefs()
  return (
    <div role="alert" className="flex flex-col items-center gap-4 p-6 text-center">
      <Empty icon="info" title={t('Die Ansicht konnte nicht geladen werden.', 'Could not load this view.')} />
      <Button onClick={() => location.reload()}>{t('Seite neu laden', 'Reload page')}</Button>
    </div>
  )
}

// Liefert die Seite zu einem Pfad. Jede Seite läuft in ihrem eigenen Fenster.
function pageFor(path: string, isAdmin: boolean, apps?: S['App'][]) {
  const p = path.replace(/\/+$/, '') || '/'
  switch (p) {
    case '/shares':
      return <SharesPage />
    case '/me':
      return <MePage />
  }
  if (isAdmin) {
    switch (p) {
      case '/disks':
        return <DisksPage />
      case '/storage':
        return <StoragePage />
      case '/accounts':
        return <AccountsPage />
      case '/apps':
        return <AppsPage />
      case '/tasks':
        return <TasksPage apps={apps} />
      case '/vms':
        return <VirtualizationPage />
      case '/terminal':
        return <TerminalPage />
      case '/files':
        return <FilesPage />
      case '/notifications':
        return <NotificationsPage />
      case '/backup':
        return <BackupPage />
      case '/system':
        return <SystemPage />
    }
  }
  return <NotFound />
}

function NotFound() {
  const { t } = usePrefs()
  return (
    <div className="flex flex-col items-center gap-4 py-16 text-center">
      <Empty icon="info" title={t('Diese Seite gibt es nicht', 'This page does not exist')} />
      <Link to="/" className="inline-flex min-h-11 items-center font-medium text-brand-700 underline dark:text-brand-400">
        {t('Zum Schreibtisch', 'Back to desktop')}
      </Link>
    </div>
  )
}
