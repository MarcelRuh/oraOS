import type { ReactNode } from 'react'
import { cx } from '../../components/ui'
import { Icon } from '../../components/icons'

// Download als echter Link im Aussehen eines Knopfs: Der Browser lädt selbst, ohne Umweg über JavaScript.
export function DownloadLink({ href, name, label, primary, className, children }: { href: string; name: string; label?: string; primary?: boolean; className?: string; children: ReactNode }) {
  return (
    <a
      href={href}
      download={name}
      aria-label={label}
      className={cx(
        'ora-press inline-flex min-h-11 items-center justify-center gap-2 rounded-md px-4 text-sm font-semibold focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand-500',
        primary ? 'bg-linear-to-r from-brand-600 to-ora-purple text-white hover:brightness-110' : 'bg-white text-stone-800 ring-1 ring-stone-300 hover:bg-stone-100 dark:bg-white/[0.04] dark:text-stone-100 dark:ring-ora-purple/30 dark:hover:bg-ora-purple/12',
        className,
      )}
    >
      <Icon name="download" className="size-4" />
      {children}
    </a>
  )
}
