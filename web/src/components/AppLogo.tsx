import { useState } from 'react'
import { cx } from './ui'

const iconSizes = {
  xs: { box: 'size-6 @md:size-7', text: 'text-xs' },
  sm: { box: 'size-10', text: 'text-base' },
  md: { box: 'size-14', text: 'text-xl' },
  lg: { box: 'size-16', text: 'text-2xl' },
  xl: { box: 'size-20 @xl:size-28', text: 'text-3xl @xl:text-4xl' },
}

export function AppLogo({ src, name, size = 'md' }: { src?: string; name: string; size?: keyof typeof iconSizes }) {
  const [broken, setBroken] = useState<string>()
  const s = iconSizes[size]
  if (!src || broken === src)
    return (
      <span className={cx('flex shrink-0 items-center justify-center rounded-xl bg-brand-100 font-display font-bold text-brand-700 ring-1 ring-brand-500/30 dark:bg-brand-500/10 dark:text-brand-300', s.box, s.text)} aria-hidden="true">
        {name.slice(0, 1).toUpperCase()}
      </span>
    )
  return <img src={src} alt="" loading="lazy" decoding="async" className={cx('app-tile shrink-0 object-contain', s.box)} onError={() => setBroken(src)} />
}
