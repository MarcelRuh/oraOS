// Felder, die „Neue VM“ und „Bearbeiten“ gemeinsam haben: Ausstattung, Netzwerk
// und Autostart.
import { usePrefs } from '../../lib/prefs'
import { bytes } from '../../lib/format'
import { Button, Field, Select, TextField, Toggle } from '../../components/ui'
import { freeOn, MAX_DELAY, MAX_DISK, MAX_ORDER, memory, storageError, storageLabel, SYSTEM, type FormErrors, type SettingField, type Settings, type Size, type Storages, type VmList } from './types'

const RAM_STEPS = [1024, 2048, 4096, 8192, 16384]

type Props = {
  prefix: string // Anfang der Feld-IDs
  form: Settings
  errors: FormErrors
  list: VmList
  disabled: boolean
  set: (change: Partial<Settings>) => void
}

const bind = ({ prefix, form, errors, disabled, set }: Props, f: SettingField) => ({
  id: prefix + f,
  value: form[f],
  error: errors[f],
  disabled,
  onChange: (e: { target: { value: string } }) => set({ [f]: e.target.value }),
})

export function NameField(props: Props) {
  const { t } = usePrefs()
  return <TextField label={t('Name', 'Name')} maxLength={40} autoComplete="off" spellCheck={false} required {...bind(props, 'name')} />
}

// StorageField wählt den Speicher einer neuen VM. Ohne Einzelfestplatte gibt es nichts zu wählen.
// Eine inzwischen fehlende Platte bleibt sichtbar, statt still zur Systemplatte zu werden.
export function StorageField({ id, value, list, disabled, first, onChange }: { id: string; value: string; list: Storages; disabled: boolean; first?: boolean; onChange: (storage: string) => void }) {
  const { t, lang } = usePrefs()
  const disk = list.singleDisk
  if (!disk && value === SYSTEM) return null
  const error = storageError(list, value, t)
  const options = [SYSTEM, ...(disk ? [disk.id] : []), ...(error ? [value] : [])]
  return (
    <Field label={t('Speicher', 'Storage')} htmlFor={id} error={error} hint={t('Lässt sich später nicht ändern.', 'Cannot be changed later.')}>
      <Select id={id} value={value} disabled={disabled} data-autofocus={first ? '' : undefined} aria-invalid={error ? true : undefined} aria-describedby={`${id}-${error ? 'error' : 'hint'}`} onChange={(e) => onChange(e.target.value)}>
        {options.map((storage) => {
          const free = freeOn(list, storage)
          return (
            <option key={storage} value={storage}>
              {storageLabel(list, storage, t)}
              {free !== undefined && t(` · ${bytes(free, lang)} frei`, ` · ${bytes(free, lang)} free`)}
            </option>
          )
        })}
      </Select>
    </Field>
  )
}

// current ist die vorhandene Plattengröße beim Bearbeiten, storage der Speicher der VM.
export function HardwareFields({ min, current, storage, ...props }: Props & { min: Size; current?: number; storage: string }) {
  const { t, lang } = usePrefs()
  const { form, list, disabled, set } = props
  const ram = Number(form.memoryMiB)
  const shown = ram ? memory(ram, lang) + ' · ' : ''
  const least = min.diskGiB > 1 ? t(`Mindestens ${min.diskGiB} · `, `At least ${min.diskGiB} · `) : ''
  const room = freeOn(list, storage)
  const free = room === undefined ? t('Speicher nicht verfügbar', 'storage not available') : t(`${bytes(room, lang)} frei`, `${bytes(room, lang)} free`)
  return (
    <>
      <div className="grid gap-4 sm:grid-cols-2">
        <TextField
          label={t('CPU-Kerne', 'CPU cores')}
          type="number"
          inputMode="numeric"
          min={min.cpus}
          max={list.maxCpus}
          required
          hint={t(`${min.cpus} bis ${list.maxCpus}`, `${min.cpus} to ${list.maxCpus}`)}
          {...bind(props, 'cpus')}
        />
        <TextField
          label={t('VM-Festplatte (GiB)', 'VM disk (GiB)')}
          type="number"
          inputMode="numeric"
          min={current ?? min.diskGiB}
          max={MAX_DISK}
          required
          hint={
            current
              ? t(`Jetzt ${current} GiB, nur vergrößern möglich · ${free}`, `Now ${current} GiB, can only grow · ${free}`)
              : t(`${least}Wird sofort reserviert · ${free}`, `${least}Reserved immediately · ${free}`)
          }
          {...bind(props, 'diskGiB')}
        />
      </div>
      <div className="space-y-2">
        <TextField
          label={t('Arbeitsspeicher (MiB)', 'Memory (MiB)')}
          type="number"
          inputMode="numeric"
          min={min.memoryMiB}
          max={list.maxMemoryMiB}
          step={256}
          required
          hint={shown + t(`${min.memoryMiB} bis ${list.maxMemoryMiB} MiB`, `${min.memoryMiB} to ${list.maxMemoryMiB} MiB`)}
          {...bind(props, 'memoryMiB')}
        />
        <div role="group" aria-label={t('Arbeitsspeicher schnell wählen', 'Quick memory choice')} className="flex flex-wrap gap-2">
          {RAM_STEPS.filter((m) => m >= min.memoryMiB && m <= list.maxMemoryMiB).map((m) => (
            <Button key={m} size="sm" disabled={disabled} aria-pressed={ram === m} onClick={() => set({ memoryMiB: String(m) })} className="aria-pressed:ring-2 aria-pressed:ring-brand-500">
              {memory(m, lang)}
            </Button>
          ))}
        </div>
      </div>
    </>
  )
}

export function NetworkField({ prefix, form, errors, list, disabled, set }: Props) {
  const { t } = usePrefs()
  const id = prefix + 'lanInterface'
  const lan = form.lanInterface
  const error = errors.lanInterface
  // Eine weggefallene Schnittstelle bleibt sichtbar, statt still zu NAT zu werden
  const gone = lan !== '' && !list.lanInterfaces.includes(lan)
  return (
    <Field
      label={t('Netzwerk', 'Network')}
      htmlFor={id}
      error={error}
      hint={
        lan
          ? t(
              'Die VM bekommt per DHCP eine eigene IP-Adresse vom Router und ist im ganzen Netz erreichbar. Server und VM erreichen sich gegenseitig meist nicht direkt.',
              'The VM gets its own IP address from the router via DHCP and can be reached from the whole network. The server and the VM usually cannot reach each other directly.',
            )
          : t('Die VM erreicht Netzwerk und Internet, ist von außen aber nicht erreichbar.', 'The VM can reach the network and the internet but cannot be reached from outside.') +
            (list.lanInterfaces.length ? '' : ' ' + t('Für LAN fehlt eine geeignete kabelgebundene Schnittstelle.', 'LAN needs a suitable wired interface, none was found.'))
      }
    >
      <Select
        id={id}
        value={lan}
        disabled={disabled}
        aria-invalid={error ? true : undefined}
        aria-describedby={`${id}-${error ? 'error' : 'hint'}`}
        onChange={(e) => set({ lanInterface: e.target.value })}
      >
        <option value="">{t('NAT (Standard)', 'NAT (default)')}</option>
        {list.lanInterfaces.map((name) => (
          <option key={name} value={name}>
            {t(`LAN über ${name}`, `LAN via ${name}`)}
          </option>
        ))}
        {gone && <option value={lan}>{t(`LAN über ${lan} (nicht verfügbar)`, `LAN via ${lan} (not available)`)}</option>}
      </Select>
    </Field>
  )
}

export function AutostartFields(props: Props) {
  const { t } = usePrefs()
  const { form, disabled, set } = props
  return (
    <div className="space-y-4">
      <Toggle
        checked={form.autostart}
        disabled={disabled}
        onChange={(autostart) => set({ autostart })}
        label={t('Automatisch starten', 'Start automatically')}
        hint={t('Startet die VM, wenn der Server hochfährt.', 'Starts the VM when the server boots.')}
      />
      {form.autostart && (
        <div className="grid gap-4 sm:grid-cols-2">
          <TextField
            label={t('Startreihenfolge', 'Start order')}
            type="number"
            inputMode="numeric"
            min={0}
            max={MAX_ORDER}
            required
            hint={t(`0 bis ${MAX_ORDER} · kleinere Zahlen starten zuerst`, `0 to ${MAX_ORDER} · lower numbers start first`)}
            {...bind(props, 'startOrder')}
          />
          <TextField
            label={t('Wartezeit (Sekunden)', 'Delay (seconds)')}
            type="number"
            inputMode="numeric"
            min={0}
            max={MAX_DELAY}
            required
            hint={t(`0 bis ${MAX_DELAY} · Pause vor dem Start dieser VM`, `0 to ${MAX_DELAY} · pause before this VM starts`)}
            {...bind(props, 'startDelay')}
          />
        </div>
      )}
    </div>
  )
}
