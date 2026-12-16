// Grundgerüst: Seitenleiste (Desktop), Menü (Handy), Farbschema und Sprache.
import { useEffect, useState, type ReactNode } from 'react'
import { Link, usePath } from '../lib/router'
import { usePrefs, type Theme } from '../lib/prefs'
import { useSession } from '../lib/session'
import { useEvents } from '../lib/events'
import { Icon, type IconName } from './icons'
import { cx, IconButton } from './ui'

type NavItem = { to: string; icon: IconName; de: string; en: string }

const adminNav: NavItem[] = [
  { to: '/', icon: 'home', de: 'Übersicht', en: 'Overview' },
  { to: '/storage', icon: 'storage', de: 'Speicher', en: 'Storage' },
  { to: '/disks', icon: 'disk', de: 'Festplatten', en: 'Disks' },
  { to: '/shares', icon: 'share', de: 'Freigaben', en: 'Shares' },
  { to: '/apps', icon: 'apps', de: 'Apps', en: 'Apps' },
  { to: '/accounts', icon: 'users', de: 'Benutzer', en: 'Users' },
  { to: '/notifications', icon: 'bell', de: 'Benachrichtigungen', en: 'Notifications' },
  { to: '/system', icon: 'settings', de: 'System', en: 'System' },
]

const userNav: NavItem[] = [
  { to: '/', icon: 'home', de: 'Übersicht', en: 'Overview' },
  { to: '/shares', icon: 'share', de: 'Freigaben', en: 'Shares' },
  { to: '/me', icon: 'key', de: 'Mein Konto', en: 'My account' },
]

function isActive(path: string, to: string) {
  return to === '/' ? path === '/' : path === to || path.startsWith(to + '/')
}

const themeNext: Record<Theme, Theme> = { system: 'light', light: 'dark', dark: 'system' }
const themeIcon: Record<Theme, IconName> = { system: 'monitor', light: 'sun', dark: 'moon' }

export function Layout({ children }: { children: ReactNode }) {
  const { t, lang, setLang, theme, setTheme } = usePrefs()
  const { user, isAdmin, logout } = useSession()
  const path = usePath()
  const [menu, setMenu] = useState(false)
  const [offline, setOffline] = useState(false)
  const nav = isAdmin ? adminNav : userNav

  useEvents(['ws.open', 'ws.closed'], (m) => setOffline(m.type === 'ws.closed'))

  useEffect(() => {
    // Menü schließen und nach oben scrollen, wenn die Seite wechselt
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setMenu(false)
    window.scrollTo(0, 0)
  }, [path])

  const themeLabel =
    theme === 'system' ? t('Farbschema: automatisch', 'Theme: automatic') : theme === 'light' ? t('Farbschema: hell', 'Theme: light') : t('Farbschema: dunkel', 'Theme: dark')

  const navList = (
    <nav className="space-y-1" aria-label={t('Hauptmenü', 'Main menu')}>
      {nav.map((n) => (
        <Link
          key={n.to}
          to={n.to}
          aria-current={isActive(path, n.to) ? 'page' : undefined}
          className={cx(
            'flex min-h-11 items-center gap-3 rounded-xl px-3 text-[15px] font-medium transition-colors',
            isActive(path, n.to)
              ? 'bg-brand-600 text-white dark:bg-brand-500 dark:text-stone-950'
              : 'text-stone-700 hover:bg-stone-200/70 dark:text-stone-300 dark:hover:bg-stone-800',
          )}
        >
          <Icon name={n.icon} />
          {t(n.de, n.en)}
        </Link>
      ))}
    </nav>
  )

  const footer = (
    <div className="space-y-3 border-t border-stone-200 pt-4 dark:border-stone-800">
      <div className="flex items-center gap-1">
        <IconButton icon={themeIcon[theme]} label={themeLabel} onClick={() => setTheme(themeNext[theme])} />
        <button
          type="button"
          onClick={() => setLang(lang === 'de' ? 'en' : 'de')}
          className="inline-flex h-10 items-center gap-1.5 rounded-xl px-3 text-sm font-semibold text-stone-600 hover:bg-stone-200/70 dark:text-stone-300 dark:hover:bg-stone-800"
          aria-label={t('Sprache wechseln', 'Change language')}
          title={t('Sprache wechseln', 'Change language')}
        >
          <Icon name="globe" className="size-4" />
          {lang === 'de' ? 'DE' : 'EN'}
        </button>
        <IconButton icon="logout" label={t('Abmelden', 'Sign out')} className="ml-auto" onClick={() => void logout()} />
      </div>
      <Link to="/me" className="block truncate px-1 text-sm text-stone-500 hover:underline dark:text-stone-400">
        {t('Angemeldet als', 'Signed in as')} <span className="font-semibold text-stone-700 dark:text-stone-200">{user.name}</span>
      </Link>
    </div>
  )

  const brand = (
    <Link to="/" className="flex items-center gap-2.5 px-1 text-xl font-bold tracking-tight">
      <img src="/favicon.svg" alt="" className="size-8" />
      oraOS
    </Link>
  )

  return (
    <div className="min-h-dvh lg:flex">
      <aside className="sticky top-0 hidden h-dvh w-64 shrink-0 flex-col gap-6 border-r border-stone-200 bg-white/70 p-4 lg:flex dark:border-stone-800 dark:bg-stone-900/60">
        {brand}
        <div className="flex-1 overflow-y-auto">{navList}</div>
        {footer}
      </aside>

      <header className="sticky top-0 z-20 flex items-center justify-between border-b border-stone-200 bg-white/90 px-4 py-2 backdrop-blur lg:hidden dark:border-stone-800 dark:bg-stone-900/90">
        {brand}
        <IconButton icon={menu ? 'x' : 'menu'} label={t('Menü', 'Menu')} aria-expanded={menu} onClick={() => setMenu(!menu)} />
      </header>
      {menu && (
        <div className="fixed inset-x-0 top-14 bottom-0 z-10 flex flex-col gap-6 overflow-y-auto bg-white p-4 lg:hidden dark:bg-stone-900">
          {navList}
          {footer}
        </div>
      )}

      <main className="min-w-0 flex-1 px-4 py-6 sm:px-8 sm:py-8">
        {offline && (
          <div className="mb-4 flex items-center gap-2 rounded-xl bg-amber-100 px-4 py-2 text-sm text-amber-900 dark:bg-amber-950 dark:text-amber-200" role="status">
            <Icon name="alert" className="size-4" />
            {t('Verbindung unterbrochen – wird automatisch wiederhergestellt …', 'Connection lost – reconnecting …')}
          </div>
        )}
        <div className="mx-auto max-w-6xl">{children}</div>
      </main>
    </div>
  )
}
