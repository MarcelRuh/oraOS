// Einstieg: Ersteinrichtung → Anmeldung → Desktop-Oberfläche mit Fenstern.
import { useCallback, useEffect, useMemo, useState } from 'react'
import { api, setCsrf, setUnauthorizedHandler, type S } from './api/client'
import { startEvents, stopEvents } from './lib/events'
import { usePrefs } from './lib/prefs'
import { navigate, Link } from './lib/router'
import { SessionContext, type SessionCtx } from './lib/session'
import { Shell } from './components/Shell'
import { BootScreen, MessageScreen } from './components/Screen'
import { Button, Empty } from './components/ui'
import { LoginPage, SetupPage } from './pages/Auth'
import { WelcomePage } from './pages/Welcome'
import { DisksPage } from './pages/Disks'
import { StoragePage } from './pages/Storage'
import { SharesPage } from './pages/Shares'
import { AccountsPage } from './pages/Accounts'
import { AppsPage } from './pages/Apps'
import { TasksPage } from './pages/Tasks'
import { VmsPage } from './pages/Vms'
import { TerminalPage } from './pages/Terminal'
import { FilesPage } from './pages/Files'
import { NotificationsPage } from './pages/Notifications'
import { SystemPage } from './pages/System'
import { BackupPage } from './pages/Backup'
import { MePage } from './pages/Me'
import { NetworkConfirmPage } from './pages/Network'

// Wird beim Laden einmal festgestellt; die Seite navigiert nicht weiter.
const confirmPage = location.pathname === '/network-confirm'

type Boot = { kind: 'loading' } | { kind: 'offline' } | { kind: 'setup' } | { kind: 'login' } | { kind: 'ready'; session: S['Session'] }

export function App() {
  const { t } = usePrefs()
  const [boot, setBoot] = useState<Boot>({ kind: 'loading' })
  const [welcome, setWelcome] = useState<S['SystemInfo'] | null>(null)

  const enter = useCallback((s: S['Session']) => {
    setCsrf(s.csrfToken)
    startEvents()
    setBoot({ kind: 'ready', session: s })
    if (s.user.role === 'admin') {
      api
        .get<S['SystemInfo']>('/system/info')
        .then((i) => setWelcome(i.wizardDone ? null : i))
        .catch(() => setWelcome(null))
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
      try {
        enter(await api.get<S['Session']>('/auth/session'))
      } catch {
        setBoot({ kind: 'login' })
      }
    } catch {
      setBoot({ kind: 'offline' })
    }
  }, [enter])

  useEffect(() => {
    // Daten vom Server laden (setState erst nach dem await)
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load()
  }, [load])

  useEffect(() => {
    setUnauthorizedHandler(() => {
      stopEvents()
      setCsrf('')
      setBoot({ kind: 'login' })
    })
    return () => setUnauthorizedHandler(null)
  }, [])

  const logout = useCallback(async () => {
    try {
      await api.post('/auth/logout')
    } catch {
      // trotzdem lokal abmelden
    }
    stopEvents()
    setCsrf('')
    setWelcome(null)
    setBoot({ kind: 'login' })
    navigate('/', true)
  }, [])

  const session = boot.kind === 'ready' ? boot.session : null
  const ctx = useMemo<SessionCtx | null>(() => (session ? { user: session.user, isAdmin: session.user.role === 'admin', logout } : null), [session, logout])

  // Öffentliche Bestätigungsseite nach einer Netzwerkänderung (ohne Anmeldung).
  if (confirmPage) return <NetworkConfirmPage />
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
  if (boot.kind === 'setup') return <SetupPage onDone={enter} />
  if (boot.kind === 'login' || !ctx) return <LoginPage onDone={enter} />

  return <SessionContext.Provider value={ctx}>{welcome ? <WelcomePage info={welcome} onDone={() => setWelcome(null)} /> : <Shell render={(p, apps) => pageFor(p, ctx.isAdmin, apps)} />}</SessionContext.Provider>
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
        return <VmsPage />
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
      <Link to="/" className="font-medium text-brand-700 underline dark:text-brand-400">
        {t('Zum Schreibtisch', 'Back to desktop')}
      </Link>
    </div>
  )
}
