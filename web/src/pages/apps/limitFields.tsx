// Eingaben für Grenzen, gemeinsam für Apps und virtuelle Maschinen.
// Prozent beziehen sich auf einen Kern: 150 = anderthalb Kerne.
import { useId } from 'react'
import { Field, Select, TextField } from '../../components/ui'
import type { T } from './form'

export type CpuPriority = '' | 'low' | 'high'

export const MIN_CPU = 10

// Leer heißt „keine Grenze“ (0); null ist keine brauchbare Zahl.
export function parseLimit(v: string, min: number, max: number): number | null {
  const s = v.trim()
  if (s === '') return 0
  if (!/^\d+$/.test(s)) return null
  const n = Number(s)
  return n === 0 || (n >= min && n <= max) ? n : null
}

export const limitText = (n: number | undefined) => (n ? String(n) : '')

export function priorityText(p: string | undefined, t: T): string {
  return p === 'low' ? t('Priorität niedrig', 'low priority') : p === 'high' ? t('Priorität hoch', 'high priority') : ''
}

// Gesetzte Grenzen in einer Zeile; leer, wenn es keine gibt.
export function limitsLine(l: { cpuLimit?: number; memoryMiB?: number; cpuPriority?: string } | undefined, t: T): string {
  if (!l) return ''
  return [l.cpuLimit ? t(`${l.cpuLimit} % CPU`, `${l.cpuLimit}% CPU`) : '', l.memoryMiB ? `${l.memoryMiB} MiB RAM` : '', priorityText(l.cpuPriority, t)].filter(Boolean).join(' · ')
}

export function CpuFields({
  cpu,
  onCpu,
  priority,
  onPriority,
  max,
  hint,
  disabled,
  t,
}: {
  cpu: string
  onCpu: (v: string) => void
  priority: CpuPriority
  onPriority: (v: CpuPriority) => void
  max: number
  hint: string
  disabled: boolean
  t: T
}) {
  const id = useId()
  const bad = parseLimit(cpu, MIN_CPU, max) === null
  return (
    <>
      <TextField
        label={t('CPU-Grenze in Prozent eines Kerns', 'CPU limit in percent of one core')}
        inputMode="numeric"
        autoComplete="off"
        placeholder={t('keine Grenze', 'no limit')}
        value={cpu}
        disabled={disabled}
        onChange={(e) => onCpu(e.target.value)}
        error={bad ? t(`Bitte eine ganze Zahl von ${MIN_CPU} bis ${max} eintragen oder leer lassen.`, `Enter a whole number from ${MIN_CPU} to ${max}, or leave it empty.`) : undefined}
        hint={hint}
      />
      <Field
        label={t('CPU-Priorität', 'CPU priority')}
        htmlFor={id}
        hint={t('Zählt nur, wenn der Prozessor voll ausgelastet ist: Dann bekommt „Hoch“ mehr und „Niedrig“ weniger Rechenzeit.', 'Only matters when the processor is fully busy: “High” then gets more and “Low” less computing time.')}
      >
        <Select id={id} value={priority} disabled={disabled} onChange={(e) => onPriority(e.target.value as CpuPriority)}>
          <option value="low">{t('Niedrig', 'Low')}</option>
          <option value="">{t('Normal', 'Normal')}</option>
          <option value="high">{t('Hoch', 'High')}</option>
        </Select>
      </Field>
    </>
  )
}
