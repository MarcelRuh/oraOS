// Einstieg: Ersteinrichtung → Anmeldung → Oberfläche mit Seiten.
import { useCallback, useEffect, useMemo, useState } from 'react'
import { api, setCsrf, setUnauthorizedHandler, type S } from './api/client'
import { startEvents, stopEvents } from './lib/events'
import { usePrefs } from './lib/prefs'
import { navigate, usePath, Link } from './lib/router'
import { SessionContext, type SessionCtx } from './lib/session'
import { Layout } from './components/Layout'
import { Button, Empty, Loading } from './components/ui'
import { LoginPage, SetupPage } from './pages/Auth'
import { WelcomePage } from './pages/Welcome'
import { DashboardPage } from './pages/Dashboard'
import { DisksPage } from './pages/Disks'
import { StoragePage } from './pages/Storage'
import { SharesPage } from './pages/Shares'
import { AccountsPage } from './pages/Accounts'
import { AppsPage } from './pages/Apps'
import { NotificationsPage } from './pages/Notifications'
import { SystemPage } from './pages/System'
import { MePage } from './pages/Me'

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

  if (boot.kind === 'loading') return <Loading />
  if (boot.kind === 'offline')
    return (
      <div className="flex min-h-dvh flex-col items-center justify-center gap-4 p-6 text-center">
        <Empty icon="alert" title={t('oraOS ist gerade nicht erreichbar', 'oraOS is not reachable right now')} />
        <p className="max-w-md text-stone-600 dark:text-stone-400">{t('Vielleicht startet das Gerät gerade neu. Warte einen Moment und versuche es erneut.', 'The device may be restarting. Wait a moment and try again.')}</p>
        <Button variant="primary" icon="refresh" onClick={() => void load()}>
          {t('Erneut versuchen', 'Try again')}
        </Button>
      </div>
    )
  if (boot.kind === 'setup') return <SetupPage onDone={enter} />
  if (boot.kind === 'login' || !ctx) return <LoginPage onDone={enter} />

  return (
    <SessionContext.Provider value={ctx}>
      {welcome ? (
        <WelcomePage info={welcome} onDone={() => setWelcome(null)} />
      ) : (
        <Layout>
          <Routes isAdmin={ctx.isAdmin} />
        </Layout>
      )}
    </SessionContext.Provider>
  )
}

function Routes({ isAdmin }: { isAdmin: boolean }) {
  const path = usePath()
  const p = path.replace(/\/+$/, '') || '/'
  switch (p) {
    case '/':
      return <DashboardPage />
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
      case '/notifications':
        return <NotificationsPage />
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
        {t('Zur Übersicht', 'Back to overview')}
      </Link>
    </div>
  )
}
