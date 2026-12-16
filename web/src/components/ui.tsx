// Gemeinsame Bausteine: Knöpfe, Kacheln, Formularfelder, Dialoge, Hinweise.
import {
  useEffect,
  useId,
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

export function cx(...c: (string | false | null | undefined)[]): string {
  return c.filter(Boolean).join(' ')
}

type Variant = 'primary' | 'secondary' | 'danger' | 'ghost'

const variants: Record<Variant, string> = {
  primary: 'bg-brand-600 text-white hover:bg-brand-700 shadow-sm dark:bg-brand-500 dark:hover:bg-brand-400 dark:text-stone-950',
  secondary:
    'bg-white text-stone-800 ring-1 ring-stone-300 hover:bg-stone-50 dark:bg-stone-800 dark:text-stone-100 dark:ring-stone-700 dark:hover:bg-stone-700',
  danger: 'bg-red-600 text-white hover:bg-red-700 shadow-sm',
  ghost: 'text-stone-700 hover:bg-stone-200/70 dark:text-stone-300 dark:hover:bg-stone-800',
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
        'inline-flex items-center justify-center gap-2 rounded-xl font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50',
        size === 'md' ? 'min-h-11 px-4 text-sm' : 'min-h-9 px-3 text-sm',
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
        'inline-flex size-10 items-center justify-center rounded-xl text-stone-600 transition-colors hover:bg-stone-200/70 disabled:opacity-40 dark:text-stone-300 dark:hover:bg-stone-800',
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
    <div className="flex items-center gap-3 py-10 text-stone-500" role="status">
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
        'rounded-3xl p-5 sm:p-6',
        glass ? 'glass' : 'bg-white shadow-sm ring-1 ring-stone-900/5 dark:bg-stone-900 dark:ring-white/5',
        className,
      )}
    >
      {(title || actions) && (
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
          {title && (
            <h2 className="flex items-center gap-2 text-lg font-semibold">
              {icon && <Icon name={icon} className="size-5 text-brand-600 dark:text-brand-400" />}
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
        <h1 className="text-2xl font-bold tracking-tight sm:text-3xl">{title}</h1>
        {subtitle && <p className="mt-1 max-w-2xl text-stone-600 dark:text-stone-400">{subtitle}</p>}
      </div>
      {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
    </div>
  )
}

type Tone = 'ok' | 'warn' | 'crit' | 'info' | 'neutral'

const badgeTones: Record<Tone, string> = {
  ok: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300',
  warn: 'bg-amber-100 text-amber-900 dark:bg-amber-950 dark:text-amber-300',
  crit: 'bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-300',
  info: 'bg-sky-100 text-sky-800 dark:bg-sky-950 dark:text-sky-300',
  neutral: 'bg-stone-200 text-stone-700 dark:bg-stone-800 dark:text-stone-300',
}

export function Badge({ tone = 'neutral', children }: { tone?: Tone; children: ReactNode }) {
  return <span className={cx('inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs font-semibold', badgeTones[tone])}>{children}</span>
}

const alertTones: Record<Tone, { box: string; icon: IconName }> = {
  ok: { box: 'bg-emerald-50 text-emerald-900 ring-emerald-200 dark:bg-emerald-950/50 dark:text-emerald-200 dark:ring-emerald-900', icon: 'check' },
  warn: { box: 'bg-amber-50 text-amber-950 ring-amber-200 dark:bg-amber-950/40 dark:text-amber-200 dark:ring-amber-900', icon: 'alert' },
  crit: { box: 'bg-red-50 text-red-900 ring-red-200 dark:bg-red-950/40 dark:text-red-200 dark:ring-red-900', icon: 'alert' },
  info: { box: 'bg-sky-50 text-sky-950 ring-sky-200 dark:bg-sky-950/40 dark:text-sky-200 dark:ring-sky-900', icon: 'info' },
  neutral: { box: 'bg-stone-50 text-stone-800 ring-stone-200 dark:bg-stone-900 dark:text-stone-200 dark:ring-stone-800', icon: 'info' },
}

export function Alert({ tone = 'info', title, children, className }: { tone?: Tone; title?: string; children?: ReactNode; className?: string }) {
  const a = alertTones[tone]
  return (
    <div role={tone === 'crit' ? 'alert' : 'status'} className={cx('flex gap-3 rounded-xl p-4 text-sm ring-1', a.box, className)}>
      <Icon name={a.icon} className="mt-0.5 size-5 shrink-0" />
      <div className="min-w-0 space-y-1">
        {title && <p className="font-semibold">{title}</p>}
        {children && <div className="leading-relaxed">{children}</div>}
      </div>
    </div>
  )
}

export function ErrorText({ error }: { error: string }) {
  if (!error) return null
  return <Alert tone="crit">{error}</Alert>
}

export function Empty({ icon, title, children }: { icon: IconName; title: string; children?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-3 rounded-2xl border-2 border-dashed border-stone-300 px-6 py-12 text-center dark:border-stone-700">
      <Icon name={icon} className="size-10 text-stone-400" />
      <p className="text-lg font-semibold">{title}</p>
      {children && <div className="max-w-md text-stone-600 dark:text-stone-400">{children}</div>}
    </div>
  )
}

export function Field({ label, hint, error, children, htmlFor }: { label: string; hint?: ReactNode; error?: string; children: ReactNode; htmlFor?: string }) {
  return (
    <div className="space-y-1.5">
      <label htmlFor={htmlFor} className="block text-sm font-medium">
        {label}
      </label>
      {children}
      {hint && !error && <p className="text-xs text-stone-500 dark:text-stone-400">{hint}</p>}
      {error && <p className="text-xs font-medium text-red-600 dark:text-red-400">{error}</p>}
    </div>
  )
}

const inputCls =
  'block w-full min-h-11 rounded-xl border-0 bg-white px-3 py-2 text-base ring-1 ring-stone-300 placeholder:text-stone-400 focus:ring-2 focus:ring-brand-500 focus:outline-none disabled:opacity-60 sm:text-sm dark:bg-stone-950 dark:ring-stone-700'

export function Input({ className, ...rest }: InputHTMLAttributes<HTMLInputElement>) {
  return <input className={cx(inputCls, className)} {...rest} />
}

export function TextArea({ className, ...rest }: TextareaHTMLAttributes<HTMLTextAreaElement>) {
  return <textarea className={cx(inputCls, 'font-mono text-sm', className)} {...rest} />
}

export function Select({ className, children, ...rest }: SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <select className={cx(inputCls, 'pr-8', className)} {...rest}>
      {children}
    </select>
  )
}

// TextField = Field + Input mit automatisch verknüpfter id.
export function TextField({ label, hint, error, ...rest }: InputHTMLAttributes<HTMLInputElement> & { label: string; hint?: ReactNode; error?: string }) {
  const id = useId()
  return (
    <Field label={label} hint={hint} error={error} htmlFor={id}>
      <Input id={id} aria-invalid={error ? true : undefined} {...rest} />
    </Field>
  )
}

export function Toggle({ checked, onChange, label, hint, disabled }: { checked: boolean; onChange: (v: boolean) => void; label: string; hint?: ReactNode; disabled?: boolean }) {
  const id = useId()
  return (
    <div className="flex items-start gap-3">
      <button
        id={id}
        type="button"
        role="switch"
        aria-checked={checked}
        disabled={disabled}
        onClick={() => onChange(!checked)}
        className={cx(
          'relative mt-0.5 inline-flex h-6 w-11 shrink-0 rounded-full transition-colors disabled:opacity-50',
          checked ? 'bg-brand-600 dark:bg-brand-500' : 'bg-stone-300 dark:bg-stone-700',
        )}
      >
        <span className={cx('absolute top-0.5 size-5 rounded-full bg-white shadow transition-transform', checked ? 'translate-x-5.5' : 'translate-x-0.5')} />
      </button>
      <label htmlFor={id} className="cursor-pointer text-sm">
        <span className="font-medium">{label}</span>
        {hint && <span className="block text-xs text-stone-500 dark:text-stone-400">{hint}</span>}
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
}: {
  open: boolean
  onClose: () => void
  title: string
  children: ReactNode
  footer?: ReactNode
  wide?: boolean
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const t = useT()
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) d.showModal()
    if (!open && d.open) d.close()
  }, [open])
  return (
    <dialog
      ref={ref}
      onCancel={(e) => {
        e.preventDefault()
        onClose()
      }}
      className={cx(
        'm-auto max-h-[92dvh] w-[calc(100%-1.5rem)] overflow-hidden rounded-2xl bg-white p-0 text-stone-900 shadow-2xl ring-1 ring-stone-200 dark:bg-stone-900 dark:text-stone-100 dark:ring-stone-700',
        wide ? 'max-w-3xl' : 'max-w-lg',
      )}
    >
      {open && (
        <div className="flex max-h-[92dvh] flex-col">
          <div className="flex items-center justify-between gap-4 border-b border-stone-200 px-5 py-4 dark:border-stone-800">
            <h2 className="text-lg font-semibold">{title}</h2>
            <IconButton icon="x" label={t('Schließen', 'Close')} onClick={onClose} />
          </div>
          <div className="space-y-4 overflow-y-auto px-5 py-5">{children}</div>
          {footer && <div className="flex flex-wrap justify-end gap-2 border-t border-stone-200 px-5 py-4 dark:border-stone-800">{footer}</div>}
        </div>
      )}
    </dialog>
  )
}

export function Details({ summary, children }: { summary: string; children: ReactNode }) {
  return (
    <details className="group rounded-xl bg-stone-50 ring-1 ring-stone-200 dark:bg-stone-950 dark:ring-stone-800">
      <summary className="flex cursor-pointer list-none items-center gap-2 px-4 py-3 text-sm font-medium text-stone-600 dark:text-stone-400">
        <Icon name="chevron" className="size-4 transition-transform group-open:rotate-90" />
        {summary}
      </summary>
      <div className="px-4 pb-4 text-sm">{children}</div>
    </details>
  )
}

export function CopyText({ text, mono = true }: { text: string; mono?: boolean }) {
  const t = useT()
  const [done, setDone] = useState(false)
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text)
      setDone(true)
      window.setTimeout(() => setDone(false), 1500)
    } catch {
      // ohne HTTPS evtl. nicht erlaubt – Text bleibt markierbar
    }
  }
  return (
    <span className="inline-flex max-w-full items-center gap-1">
      <span className={cx('truncate select-all', mono && 'font-mono text-sm')}>{text}</span>
      <button
        type="button"
        onClick={copy}
        aria-label={t('Kopieren', 'Copy')}
        title={t('Kopieren', 'Copy')}
        className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-200 dark:hover:bg-stone-800"
      >
        <Icon name={done ? 'check' : 'copy'} className="size-4" />
      </button>
    </span>
  )
}

export function Tabs<T extends string>({ tabs, value, onChange }: { tabs: { id: T; label: string; count?: number }[]; value: T; onChange: (v: T) => void }) {
  return (
    <div role="tablist" className="mb-6 flex gap-1 overflow-x-auto rounded-xl bg-stone-200/70 p-1 dark:bg-stone-900">
      {tabs.map((tab) => (
        <button
          key={tab.id}
          role="tab"
          type="button"
          aria-selected={value === tab.id}
          onClick={() => onChange(tab.id)}
          className={cx(
            'min-h-10 shrink-0 rounded-lg px-4 text-sm font-medium whitespace-nowrap transition-colors',
            value === tab.id
              ? 'bg-white text-stone-900 shadow-sm dark:bg-stone-700 dark:text-white'
              : 'text-stone-600 hover:text-stone-900 dark:text-stone-400 dark:hover:text-white',
          )}
        >
          {tab.label}
          {tab.count !== undefined && <span className="ml-1.5 text-xs opacity-70">{tab.count}</span>}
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
