// Kontextmenü für Kacheln (Rechtsklick, Kontextmenü-Taste oder „⋯“ beim Anordnen):
// liegt per Portal über allem, bleibt im Fenster (auch bei 320 px), Pfeiltasten,
// Pos1/Ende, Esc und Klick daneben schließen bzw. bedienen es wie ein Systemmenü.
import { useEffect, useLayoutEffect, useRef, type KeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import { cx } from './ui'
import { Icon, type IconName } from './icons'

export type TileMenuItem = {
  id: string
  label: string
  icon: IconName
  danger?: boolean
  disabled?: boolean
  iconClass?: string
  sep?: boolean
}

// container: Ziel des Portals (Standard document.body). In einem modalen <dialog>
// muss das Menü im Dialog selbst liegen, sonst ist es unsichtbar bzw. inert.
export function TileMenu({
  x,
  y,
  title,
  subtitle,
  items,
  onSelect,
  onClose,
  container,
}: {
  x: number
  y: number
  title: string
  subtitle?: string
  items: TileMenuItem[]
  onSelect: (id: string) => void
  onClose: (refocus: boolean) => void
  container?: Element | null
}) {
  const ref = useRef<HTMLDivElement>(null)
  const close = useRef(onClose)
  useLayoutEffect(() => {
    close.current = onClose
  })

  // Position: am Zeiger, aber immer ganz im sichtbaren Bereich.
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const m = 8
    // offsetWidth/-Height statt getBoundingClientRect: Das Menü erscheint mit scale(), das
    // Rechteck wäre im ersten Bild zu klein und das Ende läge unter dem Bildschirmrand.
    const r = { width: el.offsetWidth, height: el.offsetHeight }
    const vw = document.documentElement.clientWidth
    const vh = window.innerHeight
    let left = x
    let top = y
    if (left + r.width > vw - m) left = x - r.width >= m ? x - r.width : vw - m - r.width
    if (top + r.height > vh - m) top = y - r.height >= m ? y - r.height : vh - m - r.height
    el.style.left = `${Math.max(m, left)}px`
    el.style.top = `${Math.max(m, top)}px`
    el.classList.toggle('origin-top-right', left < x)
    el.querySelector<HTMLElement>('[role="menuitem"]:not([disabled])')?.focus({
      preventScroll: true,
    })
  }, [x, y])

  useEffect(() => {
    const down = (e: Event) => {
      if (!ref.current?.contains(e.target as Node)) close.current(false)
    }
    const away = () => close.current(false)
    const scrolled = (e: Event) => {
      if (!ref.current?.contains(e.target as Node)) close.current(false)
    }
    // Nach langem Drücken kann der Fokus außerhalb liegen – Escape schließt trotzdem.
    const escape = (e: globalThis.KeyboardEvent) => {
      if (e.key !== 'Escape' || ref.current?.contains(e.target as Node)) return
      e.preventDefault()
      e.stopPropagation()
      close.current(true)
    }
    document.addEventListener('keydown', escape, true)
    document.addEventListener('pointerdown', down, true)
    window.addEventListener('resize', away)
    window.addEventListener('blur', away)
    window.addEventListener('scroll', scrolled, true)
    return () => {
      document.removeEventListener('keydown', escape, true)
      document.removeEventListener('pointerdown', down, true)
      window.removeEventListener('resize', away)
      window.removeEventListener('blur', away)
      window.removeEventListener('scroll', scrolled, true)
    }
  }, [])

  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const all = Array.from(ref.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not([disabled])') ?? [])
    const i = all.indexOf(document.activeElement as HTMLButtonElement)
    let j: number
    if (e.key === 'ArrowDown') j = (i + 1) % all.length
    else if (e.key === 'ArrowUp') j = (i - 1 + all.length) % all.length
    else if (e.key === 'Home') j = 0
    else if (e.key === 'End') j = all.length - 1
    else if (e.key === 'Escape' || e.key === 'Tab') {
      e.preventDefault()
      e.stopPropagation()
      close.current(true)
      return
    } else return
    e.preventDefault()
    e.stopPropagation()
    all[j]?.focus()
  }

  return createPortal(
    <div
      ref={ref}
      role="menu"
      aria-label={title}
      onKeyDown={onKey}
      onContextMenu={(e) => e.preventDefault()}
      className="fixed top-0 left-0 z-[100] max-h-[calc(100dvh-1rem)] w-60 max-w-[calc(100vw-1rem)] overflow-y-auto origin-top-left animate-window-in rounded-xl bg-white/95 p-1.5 text-stone-800 shadow-2xl ring-1 ring-stone-900/10 backdrop-blur-xl dark:bg-[#17172a]/95 dark:text-stone-100 dark:ring-white/10"
    >
      <div className="truncate px-3 pt-1.5 pb-2 text-xs font-semibold text-stone-500 dark:text-stone-400" aria-hidden="true">
        {title}
        {subtitle && <span className="block truncate font-normal">{subtitle}</span>}
      </div>
      {items.map((it) => (
        <div key={it.id}>
          {it.sep && <div role="separator" className="mx-2 my-1 h-px bg-stone-900/10 dark:bg-white/10" />}
          <button
            type="button"
            role="menuitem"
            disabled={it.disabled}
            onClick={() => {
              close.current(true)
              onSelect(it.id)
            }}
            className={cx(
              'flex min-h-10 w-full items-center gap-3 rounded-lg px-3 py-2 text-left text-sm font-medium outline-none disabled:cursor-not-allowed disabled:opacity-45',
              it.danger
                ? 'text-red-700 hover:bg-red-50 focus-visible:bg-red-50 dark:text-red-400 dark:hover:bg-red-500/15 dark:focus-visible:bg-red-500/15'
                : 'hover:bg-stone-900/[0.06] focus-visible:bg-stone-900/[0.06] dark:hover:bg-white/10 dark:focus-visible:bg-white/10',
            )}
          >
            <Icon name={it.icon} className={cx('size-4 shrink-0', !it.danger && 'text-stone-500 dark:text-stone-400', it.iconClass)} />
            <span className="min-w-0 flex-1 truncate">{it.label}</span>
          </button>
        </div>
      ))}
    </div>,
    container ?? document.body,
  )
}
