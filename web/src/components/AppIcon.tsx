// App-Kacheln (farbiger Verlauf mit Symbol) und das Startraster fürs Handy.
import type { SystemApp } from '../lib/apps'
import { appsFor } from '../lib/apps'
import { usePrefs } from '../lib/prefs'
import { Link } from '../lib/router'
import { useSession } from '../lib/session'
import { Icon } from './icons'
import { cx } from './ui'

const sizes = {
  sm: ['size-7 rounded-lg', 'size-4'],
  md: ['size-12 rounded-2xl', 'size-6'],
  lg: ['size-16 rounded-[1.3rem]', 'size-8'],
} as const

export function AppTile({ app, size = 'md', className }: { app: Pick<SystemApp, 'icon' | 'tile'>; size?: keyof typeof sizes; className?: string }) {
  const [box, icon] = sizes[size]
  return (
    <span aria-hidden="true" className={cx('app-tile shrink-0 bg-linear-to-br', app.tile, box, className)}>
      <Icon name={app.icon} className={icon} />
    </span>
  )
}

// Startraster wie auf einem Tablet – nur auf kleinen Bildschirmen sichtbar (dort gibt es kein Dock).
export function HomeGrid({ className }: { className?: string }) {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  return (
    <nav aria-label={t('Programme', 'Programs')} className={className}>
      <ul className="grid grid-cols-4 gap-x-2 gap-y-5">
        {appsFor(isAdmin).map((a) => (
          <li key={a.path}>
            <Link to={a.path} className="flex flex-col items-center gap-1.5 rounded-2xl p-1 text-center">
              <AppTile app={a} size="lg" />
              <span className="line-clamp-2 text-xs leading-tight font-semibold hyphens-auto">{t(a.de, a.en)}</span>
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  )
}
