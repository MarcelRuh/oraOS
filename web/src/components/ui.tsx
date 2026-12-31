// Gemeinsame Bausteine: Knöpfe, Kacheln, Formularfelder, Dialoge, Hinweise.
import {
  createContext,
  useContext,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ButtonHTMLAttributes,
  type InputHTMLAttributes,
  type ReactNode,
  type SelectHTMLAttributes,
  type TextareaHTMLAttributes,
} from 'react'
import { Icon, type IconName } from './icons'
import { useT } from '../lib/prefs'
import { useMarkerMotion } from '../lib/motion'
import { WindowActive } from '../lib/windowActive'

export function cx(...c: (string | false | null | undefined)[]): string {
  return c.filter(Boolean).join(' ')
}

type Variant = 'primary' | 'secondary' | 'danger' | 'ghost'

const variants: Record<Variant, string> = {
  primary:
    'bg-linear-to-r from-brand-600 to-ora-purple text-white shadow-md shadow-brand-700/15 hover:shadow-lg hover:shadow-violet-600/25 motion-safe:hover:enabled:-translate-y-0.5',
  secondary:
    'bg-white text-stone-800 ring-1 ring-stone-300 hover:bg-stone-50 hover:ring-ora-purple/50 dark:bg-white/[0.05] dark:text-stone-100 dark:ring-white/15 dark:hover:bg-white/10 dark:hover:ring-white/25',
  danger: 'bg-red-500 text-stone-950 shadow-[0_0_16px_-6px_rgb(255_84_0/0.8)] hover:bg-red-400',
  ghost: 'text-stone-700 hover:bg-stone-200/70 dark:text-stone-300 dark:hover:bg-ora-purple/12 dark:hover:text-white',
}

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: Variant
  icon?: IconName
  busy?: boolean
  size?: 'md' | 'sm'
}

export function Button({ variant = 'secondary', icon, busy, size = 'md', className, children, disabled, type = 'button', ...rest }: ButtonProps) {
  return (
    <button
      type={type}
      disabled={disabled || busy}
      className={cx(
        'ora-press inline-flex items-center justify-center gap-2 rounded-md font-medium disabled:cursor-not-allowed disabled:opacity-50',
        size === 'md' ? 'min-h-11 px-4 text-sm' : 'min-h-9 pointer-coarse:min-h-11 pointer-coarse:min-w-11 px-3 text-sm',
        variants[variant],
        className,
      )}
      {...rest}
    >
      {busy ? <Spinner className="size-4" /> : icon ? <Icon name={icon} className="size-4" /> : null}
      {children}
    </button>
  )
}

export function IconButton({ icon, label, className, ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { icon: IconName; label: string }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      className={cx(
        'ora-press inline-flex size-10 pointer-coarse:min-h-11 pointer-coarse:min-w-11 items-center justify-center rounded-md text-stone-600 hover:bg-stone-200/70 hover:text-brand-600 disabled:cursor-not-allowed disabled:opacity-40 dark:text-stone-300 dark:hover:bg-ora-purple/12 dark:hover:text-brand-400',
        className,
      )}
      {...rest}
    >
      <Icon name={icon} />
    </button>
  )
}

export function Spinner({ className = 'size-5' }: { className?: string }) {
  return (
    <svg className={cx('animate-spin', className)} viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <circle cx="12" cy="12" r="9" stroke="currentColor" strokeOpacity="0.25" strokeWidth="3" />
      <path d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" strokeWidth="3" strokeLinecap="round" />
    </svg>
  )
}

export function Loading({ label }: { label?: string }) {
  const t = useT()
  return (
    <div className="flex items-center gap-3 py-10 text-stone-600 dark:text-stone-400" role="status">
      <Spinner />
      <span>{label ?? t('Wird geladen …', 'Loading …')}</span>
    </div>
  )
}

export function Card({
  children,
  className,
  title,
  actions,
  icon,
  glass,
}: {
  children: ReactNode
  className?: string
  title?: ReactNode
  actions?: ReactNode
  icon?: IconName
  glass?: boolean
}) {
  return (
    <section
      className={cx(
        'min-w-0 rounded-xl p-4 sm:p-6',
        glass ? 'glass' : 'ora-panel',
        className,
      )}
    >
      {(title || actions) && (
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
          {title && (
            <h2 className="flex items-center gap-2 text-base font-semibold tracking-tight">
              {icon && <Icon name={icon} className="size-5 text-brand-600 drop-shadow-[0_0_6px_rgb(255_0_110/0.5)] dark:text-brand-400" />}
              {title}
            </h2>
          )}
          {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
        </div>
      )}
      {children}
    </section>
  )
}

export function PageHeader({ title, subtitle, actions }: { title: string; subtitle?: string; actions?: ReactNode }) {
  return (
    <div className="mb-6 flex flex-wrap items-end justify-between gap-4">
      <div>
        <div className="ora-fill mb-3 h-0.5 w-12 rounded-full shadow-[0_0_10px_rgb(255_0_110/0.6)]" aria-hidden="true" />
        <h1 className="ora-title text-2xl font-bold sm:text-3xl">{title}</h1>
        {subtitle && <p className="mt-1 max-w-2xl text-stone-600 dark:text-stone-400">{subtitle}</p>}
      </div>
      {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
    </div>
  )
}

type Tone = 'ok' | 'warn' | 'crit' | 'info' | 'neutral'

const badgeTones: Record<Tone, string> = {
  ok: 'bg-emerald-500/12 text-emerald-800 ring-emerald-500/35 dark:text-emerald-300',
  warn: 'bg-amber-400/15 text-amber-800 ring-amber-500/40 dark:text-amber-300',
  crit: 'bg-red-500/12 text-red-800 ring-red-500/40 dark:text-red-300',
  info: 'bg-sky-500/12 text-sky-800 ring-sky-500/35 dark:text-sky-300',
  neutral: 'bg-stone-500/10 text-stone-700 ring-stone-500/25 dark:text-stone-300',
}

export function Badge({ tone = 'neutral', children }: { tone?: Tone; children: ReactNode }) {
  return <span className={cx('inline-flex items-center gap-1 rounded-sm px-2 py-0.5 text-xs font-semibold ring-1 ring-inset', badgeTones[tone])}>{children}</span>
}

const alertTones: Record<Tone, { box: string; icon: IconName }> = {
  ok: { box: 'bg-emerald-50 text-emerald-900 ring-emerald-300 dark:bg-emerald-500/8 dark:text-emerald-200 dark:ring-emerald-500/35', icon: 'check' },
  warn: { box: 'bg-amber-50 text-amber-950 ring-amber-300 dark:bg-amber-400/8 dark:text-amber-200 dark:ring-amber-400/35', icon: 'alert' },
  crit: { box: 'bg-brand-50 text-brand-900 ring-brand-300 dark:bg-brand-500/10 dark:text-brand-200 dark:ring-brand-500/45', icon: 'alert' },
  info: { box: 'bg-sky-50 text-sky-950 ring-sky-300 dark:bg-sky-500/8 dark:text-sky-200 dark:ring-sky-500/35', icon: 'info' },
  neutral: { box: 'bg-stone-50 text-stone-800 ring-stone-300 dark:bg-white/[0.03] dark:text-stone-200 dark:ring-ora-purple/40', icon: 'info' },
}

export function Alert({ tone = 'info', title, children, className }: { tone?: Tone; title?: string; children?: ReactNode; className?: string }) {
  const a = alertTones[tone]
  return (
    <div role={tone === 'crit' ? 'alert' : 'status'} className={cx('flex gap-3 rounded-md p-4 text-sm ring-1', a.box, className)}>
      <Icon name={a.icon} className="mt-0.5 size-5 shrink-0" />
      <div className="min-w-0 space-y-1">
        {title && <p className="font-semibold">{title}</p>}
        {children && <div className="leading-relaxed">{children}</div>}
      </div>
    </div>
  )
}

const intoView = (el: HTMLElement | null) => el?.scrollIntoView({ block: 'nearest' })

/** reveal holt eine neue Meldung unter einem langen Formular in den sichtbaren Bereich. */
export function ErrorText({ error, reveal }: { error: string; reveal?: boolean }) {
  if (!error) return null
  const alert = <Alert tone="crit">{error}</Alert>
  return reveal ? <div key={error} ref={intoView}>{alert}</div> : alert
}

export function Empty({ icon, title, children }: { icon: IconName; title: string; children?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-3 rounded-lg border border-dashed border-ora-purple/35 bg-ora-purple/[0.03] px-6 py-12 text-center">
      <Icon name={icon} className="size-10 text-ora-purple drop-shadow-[0_0_10px_rgb(131_56_236/0.6)] dark:text-[#a98bff]" />
      <p className="text-lg font-semibold">{title}</p>
      {children && <div className="max-w-md text-stone-600 dark:text-stone-400">{children}</div>}
    </div>
  )
}

// Hinweis und Fehler gehören zum Feld mit der id aus htmlFor. Es meldet sie von selbst.
const FieldMessage = createContext<{ id: string; message: string; invalid: boolean } | null>(null)

function useFieldMessage(id?: string) {
  const f = useContext(FieldMessage)
  return f && f.id === id ? { 'aria-describedby': f.message, 'aria-invalid': f.invalid || undefined } : undefined
}

export function Field({ label, hint, error, children, htmlFor }: { label: string; hint?: ReactNode; error?: string; children: ReactNode; htmlFor?: string }) {
  const kind = error ? 'error' : hint ? 'hint' : ''
  const message = useMemo(() => (htmlFor && kind ? { id: htmlFor, message: `${htmlFor}-${kind}`, invalid: kind === 'error' } : null), [htmlFor, kind])
  return (
    <div className="space-y-1.5">
      <label htmlFor={htmlFor} className="block text-sm font-medium">
        {label}
      </label>
      <FieldMessage value={message}>{children}</FieldMessage>
      {hint && !error && <p id={htmlFor ? `${htmlFor}-hint` : undefined} className="text-xs text-stone-500 dark:text-stone-400">{hint}</p>}
      {error && <p id={htmlFor ? `${htmlFor}-error` : undefined} className="text-xs font-medium text-red-700 dark:text-red-400">{error}</p>}
    </div>
  )
}

const inputCls =
  'block w-full min-h-11 rounded-md border-0 bg-white px-3 py-2 text-base ring-1 ring-stone-500/75 transition-shadow placeholder:text-stone-500 focus:shadow-[0_0_0_4px_rgb(255_0_110/0.15)] focus:ring-2 focus:ring-brand-500 focus:outline-none disabled:opacity-60 aria-invalid:not-focus:ring-2 aria-invalid:ring-red-600 sm:text-sm dark:bg-ink/70 dark:ring-violet-400/65 dark:placeholder:text-stone-500 dark:aria-invalid:ring-red-400'

export function Input({ className, ...rest }: InputHTMLAttributes<HTMLInputElement>) {
  return <input className={cx(inputCls, className)} {...useFieldMessage(rest.id)} {...rest} />
}

export function TextArea({ className, ...rest }: TextareaHTMLAttributes<HTMLTextAreaElement>) {
  return <textarea className={cx(inputCls, 'font-mono text-sm', className)} {...useFieldMessage(rest.id)} {...rest} />
}

export function Select({ className, children, ...rest }: SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <select className={cx(inputCls, 'pr-8', className)} {...useFieldMessage(rest.id)} {...rest}>
      {children}
    </select>
  )
}

// TextField = Field + Input mit automatisch verknüpfter id.
export function TextField({ label, hint, error, id: suppliedId, 'aria-describedby': description, ...rest }: InputHTMLAttributes<HTMLInputElement> & { label: string; hint?: ReactNode; error?: string }) {
  const generatedId = useId()
  const id = suppliedId ?? generatedId
  const message = error ? `${id}-error` : hint ? `${id}-hint` : undefined
  return (
    <Field label={label} hint={hint} error={error} htmlFor={id}>
      <Input id={id} aria-describedby={[description, message].filter(Boolean).join(' ') || undefined} aria-invalid={error ? true : undefined} {...rest} />
    </Field>
  )
}

export function Toggle({ checked, onChange, label, hint, disabled }: { checked: boolean; onChange: (v: boolean) => void; label: string; hint?: ReactNode; disabled?: boolean }) {
  const id = useId()
  return (
    <div className="flex items-start gap-3 pointer-coarse:py-2.5">
      <button
        id={id}
        type="button"
        role="switch"
        aria-checked={checked}
        disabled={disabled}
        onClick={() => onChange(!checked)}
        className={cx(
          'ora-press relative mt-0.5 inline-flex h-6 w-11 shrink-0 rounded-full after:absolute after:inset-x-0 after:-inset-y-2.5 disabled:opacity-50',
          checked ? 'bg-linear-to-r from-brand-600 to-ora-purple shadow-[0_0_12px_-2px_rgb(255_0_110/0.7)]' : 'bg-stone-500/80 dark:bg-white/10 dark:ring-1 dark:ring-white/35',
        )}
      >
        <span className={cx('absolute top-0.5 size-5 rounded-full bg-white shadow transition-transform', checked ? 'translate-x-5.5' : 'translate-x-0.5')} />
      </button>
      <label htmlFor={id} className="cursor-pointer text-sm">
        <span className="font-medium">{label}</span>
        {hint && <span className="block text-xs text-stone-600 dark:text-stone-400">{hint}</span>}
      </label>
    </div>
  )
}

export function Bar({ value, max = 100, label }: { value: number; max?: number; label: string }) {
  const p = max > 0 ? (value / max) * 100 : 0
  return <progress className={cx('bar', p >= 90 ? 'crit' : p >= 80 ? 'warn' : '')} value={value} max={max} aria-label={label} />
}

export function Modal({
  open,
  onClose,
  title,
  children,
  footer,
  wide,
  closeDisabled,
}: {
  open: boolean
  onClose: () => void
  title: string
  children: ReactNode
  footer?: ReactNode
  wide?: boolean
  closeDisabled?: boolean
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const t = useT()
  const titleId = useId()
  // Mit seinem Fenster verschwindet auch der Dialog und kommt samt Eingaben zurück.
  const shown = useContext(WindowActive) && open
  useLayoutEffect(() => {
    const d = ref.current
    if (!shown || !d) return
    if (!d.open) {
      d.showModal()
      // Innere Dialoge gehen vor dem äußeren auf und lägen sonst darunter.
      d.querySelectorAll<HTMLDialogElement>('dialog[open]').forEach((inner) => {
        inner.close()
        inner.showModal()
      })
      // showModal() setzt den Fokus auf das erste Bedienelement (Schließen-Knopf) und
      // überschreibt damit Reacts autoFocus – gewünschtes Feld per data-autofocus nachziehen.
      d.querySelector<HTMLElement>('[data-autofocus]')?.focus()
    }
    return () => d.close()
  }, [shown])
  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      onCancel={(e) => {
        // Bei verschachtelten Fenstern nur das oberste schließen
        e.preventDefault()
        e.stopPropagation()
        if (!closeDisabled) onClose()
      }}
      onClose={(e) => {
        // Zweimal Escape schließt das Fenster in Chrome ohne onCancel.
        e.stopPropagation()
        if (!shown || e.target !== e.currentTarget || e.currentTarget.open) return
        if (closeDisabled) e.currentTarget.showModal()
        else onClose()
      }}
      className={cx(
        'ora-dialog m-auto max-h-[92dvh] w-[calc(100%-1.5rem)] animate-window-in overflow-hidden rounded-2xl bg-white p-0 text-stone-900 shadow-2xl ring-1 ring-stone-200 dark:bg-card dark:text-stone-100 dark:shadow-black/40 dark:ring-white/15',
        wide ? 'max-w-3xl' : 'max-w-lg',
      )}
    >
      {open && (
        <div className="ora-dialog-frame flex max-h-[inherit] flex-col overflow-y-auto overscroll-contain">
          <div className="ora-fill-3 h-0.5 shrink-0" aria-hidden="true" />
          <div className="ora-dialog-head flex shrink-0 items-center justify-between gap-4 border-b border-stone-200 px-5 py-3 dark:border-white/10">
            <h2 id={titleId} className="text-lg font-semibold tracking-tight [overflow-wrap:anywhere]">{title}</h2>
            <IconButton icon="x" label={t('Schließen', 'Close')} disabled={closeDisabled} onClick={onClose} />
          </div>
          <div className="ora-dialog-body scroll-thin min-h-0 space-y-4 overflow-y-auto overscroll-contain p-5">{children}</div>
          {footer && <div className="ora-dialog-actions flex shrink-0 flex-wrap justify-end gap-2 border-t border-stone-200 bg-stone-50/75 px-5 py-3 dark:border-white/10 dark:bg-black/20">{footer}</div>}
        </div>
      )}
    </dialog>
  )
}

export function Details({ summary, children }: { summary: string; children: ReactNode }) {
  return (
    <details className="group rounded-md bg-stone-50 ring-1 ring-stone-200 dark:bg-ink/60 dark:ring-ora-purple/20">
      <summary className="flex min-h-11 cursor-pointer list-none items-center gap-2 rounded-md px-4 py-3 text-sm font-medium text-stone-600 transition-colors hover:text-stone-900 dark:text-stone-400 dark:hover:text-white [&::-webkit-details-marker]:hidden">
        <Icon name="chevron" className="size-4 shrink-0 transition-transform group-open:rotate-90" />
        {summary}
      </summary>
      <div className="px-4 pb-4 text-sm">{children}</div>
    </details>
  )
}

export function CopyText({ text, mono = true }: { text: string; mono?: boolean }) {
  const t = useT()
  const ref = useRef<HTMLSpanElement>(null)
  const [state, setState] = useState<'' | 'done' | 'failed'>('')
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text)
      setState('done')
    } catch {
      // Ohne HTTPS evtl. nicht erlaubt: Text markieren, damit Kopieren von Hand geht.
      if (ref.current) window.getSelection()?.selectAllChildren(ref.current)
      setState('failed')
    }
    window.setTimeout(() => setState(''), 2500)
  }
  const label = state === 'done' ? t('Kopiert', 'Copied') : state === 'failed' ? t('Bitte von Hand kopieren', 'Please copy manually') : t('Kopieren', 'Copy')
  return (
    <span className="inline-flex max-w-full items-center gap-1">
      <span ref={ref} className={cx('min-w-0 wrap-anywhere select-all', mono && 'font-mono text-sm')}>
        {text}
      </span>
      <button
        type="button"
        onClick={copy}
        aria-label={t('Kopieren', 'Copy')}
        title={label}
        className="ora-press grid shrink-0 place-items-center rounded-sm p-1.5 text-stone-500 hover:bg-stone-200 hover:text-brand-600 pointer-coarse:-my-1 pointer-coarse:size-11 dark:hover:bg-ora-purple/15 dark:hover:text-brand-400"
      >
        <Icon name={state === 'done' ? 'check' : state === 'failed' ? 'alert' : 'copy'} className="size-4" />
      </button>
      <span role="status" className="sr-only">
        {state && label}
      </span>
    </span>
  )
}

// grid: Statt seitlich zu scrollen, stehen die Reiter auf schmaler Fläche zu
// zweit nebeneinander, alle gleichzeitig sichtbar. Maß ist der @container darum.
// grid={3}: zu dritt, für viele kurze Reiter – eine Reihe erst, wenn alle hineinpassen.
export function Tabs<T extends string>({ tabs, value, onChange, grid = false }: { tabs: { id: T; label: string; count?: number }[]; value: T; onChange: (v: T) => void; grid?: boolean | 3 }) {
  const t = useT()
  const list = useRef<HTMLDivElement>(null)
  // Auf dem Handy passen nicht alle Reiter nebeneinander: den gewählten in den
  // Blick holen. Nur waagerecht, damit die Seite selbst nicht springt.
  useLayoutEffect(() => {
    const bar = list.current
    const on = bar?.querySelector<HTMLElement>('[aria-selected="true"]')
    if (!bar || !on) return
    const b = bar.getBoundingClientRect()
    const r = on.getBoundingClientRect()
    if (r.left < b.left || r.right > b.right) bar.scrollLeft += r.left + r.width / 2 - b.left - b.width / 2
  }, [value])
  useMarkerMotion(list, value)
  return (
    <div
      ref={list}
      role="tablist"
      aria-label={t('Bereiche', 'Sections')}
      className={cx(
        'mb-6 gap-1 rounded-md bg-stone-200/70 p-1 ring-1 ring-stone-300/60 dark:bg-white/[0.03] dark:ring-ora-purple/20',
        grid === 3 ? 'grid grid-cols-3 @3xl:flex @3xl:overflow-x-auto' : grid ? 'grid grid-cols-2 @lg:flex @lg:overflow-x-auto' : 'flex overflow-x-auto',
      )}
    >
      {tabs.map((tab, index) => (
        <button
          key={tab.id}
          role="tab"
          type="button"
          aria-selected={value === tab.id}
          tabIndex={value === tab.id ? 0 : -1}
          onKeyDown={(e) => {
            if (e.altKey || e.ctrlKey || e.metaKey) return
            let next: number
            switch (e.key) {
              case 'ArrowRight': next = (index + 1) % tabs.length; break
              case 'ArrowLeft': next = (index + tabs.length - 1) % tabs.length; break
              case 'Home': next = 0; break
              case 'End': next = tabs.length - 1; break
              default: return
            }
            e.preventDefault()
            e.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>('[role="tab"]')[next]?.focus({ preventScroll: true })
            onChange(tabs[next].id)
          }}
          onClick={() => onChange(tab.id)}
          className={cx(
            'ora-press relative min-h-10 pointer-coarse:min-h-11 shrink-0 rounded-sm text-sm font-medium',
            grid === 3 ? 'min-w-0 px-1 wrap-break-word @3xl:px-3 @3xl:whitespace-nowrap @4xl:px-4'
              : grid ? 'min-w-0 px-2 wrap-break-word @lg:px-4 @lg:whitespace-nowrap' : 'px-4 whitespace-nowrap',
            value === tab.id
              ? 'bg-white text-stone-900 dark:bg-brand-500/10 dark:text-white'
              : 'text-stone-600 hover:text-stone-900 dark:text-stone-400 dark:hover:bg-white/[0.04] dark:hover:text-white',
          )}
        >
          {value === tab.id && <span aria-hidden="true" data-ora-marker className="pointer-events-none absolute inset-x-0 bottom-0 h-0.5 rounded-full bg-brand-500" />}
          {tab.label}
          {tab.count !== undefined && <span className="ml-1.5 text-xs text-stone-600 tabular-nums dark:text-stone-400">{tab.count}</span>}
        </button>
      ))}
    </div>
  )
}

export function KV({ items }: { items: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-1 gap-x-6 gap-y-3 text-sm sm:grid-cols-[max-content_1fr]">
      {items.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-stone-500 dark:text-stone-400">{k}</dt>
          <dd className="min-w-0 font-medium break-words">{v}</dd>
        </div>
      ))}
    </dl>
  )
}
