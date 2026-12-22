// Neue virtuelle Maschine: Vorlage, Name, ISO-Datei, CPUs, RAM und Platte. Das Anlegen
// kopiert die ISO und kann dauern; die Anfrage gehört deshalb der Seite, und
// dieser Dialog lässt sich währenddessen schließen.
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { usePrefs } from '../../lib/prefs'
import { bytes } from '../../lib/format'
import { baseName, parentOf } from '../../lib/fileRoots'
import { Link } from '../../lib/router'
import { Alert, Button, cx, ErrorText, Field, Input, Modal, Select, Spinner, TextField } from '../../components/ui'
import { IsoPicker } from './IsoPicker'
import { TemplateIcon } from './TemplateIcon'
import {
  blocked,
  FIELD_ORDER,
  initialForm,
  MAX_DISK,
  memory,
  needed,
  sizeFields,
  suggestion,
  TEMPLATE_ORDER,
  TEMPLATES,
  templateName,
  toDraft,
  validate,
  type FormField,
  type IsoSource,
  type VmDraft,
  type VmList,
  type VmTemplate,
} from './types'

const fieldId = (f: FormField) => `vm-${f}`
const RAM_STEPS = [1024, 2048, 4096, 8192, 16384]

export function CreateVm({
  open,
  list,
  creating,
  error,
  noLink,
  clearError,
  onSubmit,
  onClose,
}: {
  open: boolean
  list: VmList
  creating: boolean
  error: string
  noLink: boolean
  clearError: () => void
  onSubmit: (d: VmDraft) => void
  onClose: () => void
}) {
  const { t, lang } = usePrefs()
  const [form, setForm] = useState(() => initialForm(list))
  const [iso, setIso] = useState({ path: '', size: 0 }) // Größe ist nur nach der Auswahl bekannt
  const [picking, setPicking] = useState(false)
  const [checked, setChecked] = useState(false) // Fehler erst nach dem ersten Absenden zeigen
  const formRef = useRef<HTMLFormElement>(null)
  const progress = useRef<HTMLDivElement>(null)

  // Fortschritt und Fehler stehen unten im Dialog – beim Wechsel ins Bild holen
  useEffect(() => {
    if (creating || error) progress.current?.scrollIntoView({ block: 'nearest' })
  }, [creating, error])

  const isoSize = form.source === 'file' && iso.path === form.iso.trim() ? iso.size : 0
  const found = validate(form, list, isoSize, t, lang)
  const errors = checked ? found : {}
  const draft = toDraft(form)
  const { min } = TEMPLATES[form.template]
  const set = (f: FormField, v: string) => setForm((p) => ({ ...p, [f]: v }))
  // Name und ISO bleiben beim Wechsel der Vorlage stehen, die Ausstattung nicht
  const changeSource = (source: IsoSource) => {
    clearError()
    setChecked(false)
    setForm({ ...form, source })
  }
  const choose = (v: VmTemplate) => {
    clearError()
    setForm((p) => ({ ...p, template: v, source: v === 'custom' ? 'file' : v === 'windows11' && lang === 'en' ? 'auto:en' : 'auto', ...sizeFields(suggestion(v, list)) }))
  }
  const field = (f: FormField) => ({
    id: fieldId(f),
    value: form[f],
    error: errors[f],
    disabled: creating,
    onChange: (e: { target: { value: string } }) => set(f, e.target.value),
  })

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (creating) return
    setChecked(true)
    const first = FIELD_ORDER.find((f) => found[f])
    if (first) {
      formRef.current?.querySelector<HTMLElement>('#' + fieldId(first))?.focus()
      return
    }
    progress.current?.focus() // der gedrückte Knopf verschwindet gleich
    onSubmit(draft)
  }

  const isoHelp = errors.iso ? `${fieldId('iso')}-error` : `${fieldId('iso')}-hint`

  return (
    <>
      <Modal
        open={open}
        onClose={onClose}
        wide
        title={t('Neue virtuelle Maschine', 'New virtual machine')}
        footer={
          creating ? (
            // Der zweite Klick eines Doppelklicks auf „Erstellen“ landet hier – nicht werten
            <Button onClick={(e) => e.detail < 2 && onClose()} className="grow select-none sm:grow-0">
              {t('Im Hintergrund weiter', 'Continue in background')}
            </Button>
          ) : (
            <>
              <Button onClick={onClose} className="grow sm:grow-0">
                {t('Abbrechen', 'Cancel')}
              </Button>
              <Button type="submit" form="vm-create" variant="primary" icon="plus" className="grow sm:grow-0">
                {t('Erstellen', 'Create')}
              </Button>
            </>
          )
        }
      >
        <form id="vm-create" ref={formRef} noValidate onSubmit={submit} className="space-y-4">
          <fieldset disabled={creating}>
            <legend className="mb-1.5 text-sm font-medium">{t('Vorlage', 'Template')}</legend>
            <div className="grid gap-2 md:grid-cols-3">
              {TEMPLATE_ORDER.map((v) => {
                const on = form.template === v
                const reason = blocked(v, list, t, lang)
                const s = suggestion(v, list)
                const ram = memory(s.memoryMiB, lang).replace(' ', '\u00a0')
                const disk = `${s.diskGiB}\u00a0GiB`
                return (
                  <label
                    key={v}
                    className={cx(
                      'flex min-h-11 items-start gap-2 rounded-xl p-3 ring-1 transition-colors',
                      reason && !on ? 'cursor-not-allowed ring-stone-200 dark:ring-stone-800' : 'cursor-pointer',
                      on ? 'bg-brand-50 ring-2 ring-brand-500 dark:bg-brand-950/40' : !reason && 'ring-stone-200 hover:bg-stone-50 dark:ring-stone-800 dark:hover:bg-stone-800/50',
                    )}
                  >
                    <input
                      type="radio"
                      name="vm-template"
                      value={v}
                      className="order-last mt-1 size-4 shrink-0 accent-brand-600"
                      checked={on}
                      disabled={Boolean(reason) && !on}
                      onChange={() => choose(v)}
                      data-autofocus={on ? '' : undefined}
                    />
                    <span className="min-w-0 flex-1 space-y-1">
                      <span className={cx('flex items-center gap-2 text-sm font-semibold', reason && !on && 'opacity-60')}>
                        <TemplateIcon template={v} />
                        {templateName(v, t)}
                      </span>
                      <span className="block text-xs leading-relaxed text-balance text-stone-600 dark:text-stone-400">
                        {reason ||
                          (v === 'custom'
                            ? t('Für andere Systeme, alles frei wählbar', 'For other systems, everything is up to you')
                            : t(`Vorschlag: ${s.cpus} CPU, ${ram} RAM, ${disk} Platte`, `Suggested: ${s.cpus} CPU, ${ram} memory, ${disk} disk`))}
                      </span>
                    </span>
                  </label>
                )
              })}
            </div>
          </fieldset>
          <TextField label={t('Name', 'Name')} maxLength={40} autoComplete="off" spellCheck={false} required {...field('name')} />
          {form.template !== 'custom' && (
            <Field
              label={t('Installationsmedium', 'Installation media')}
              htmlFor="vm-source"
              hint={form.source !== 'file' && t('oraOS lädt die ISO beim Erstellen und prüft die SHA-256-Prüfsumme.', 'oraOS downloads the ISO during creation and verifies its SHA-256 checksum.')}
            >
              <Select id="vm-source" disabled={creating} value={form.source} aria-describedby={form.source !== 'file' ? 'vm-source-hint' : undefined} onChange={(e) => changeSource(e.target.value as IsoSource)}>
                {form.template === 'windows11' ? (
                  <>
                    <option value="auto">{t('Automatisch · Deutsch (x64)', 'Automatic · German (x64)')}</option>
                    <option value="auto:en">{t('Automatisch · Englisch (x64)', 'Automatic · English (x64)')}</option>
                    <option value="link">{t('Microsoft-Downloadlink', 'Microsoft download link')}</option>
                  </>
                ) : (
                  <option value="auto">{t('Automatisch · Debian 13 Netinst (amd64)', 'Automatic · Debian 13 netinst (amd64)')}</option>
                )}
                <option value="file">{t('Eigene ISO aus „Dateien“', 'My ISO from “Files”')}</option>
              </Select>
            </Field>
          )}
          {form.source === 'link' && (
            <>
              <TextField
                id={fieldId('iso')}
                label={t('Direkter ISO-Link', 'Direct ISO link')}
                type="url"
                maxLength={8192}
                value={form.link}
                onChange={(e) => setForm({ ...form, link: e.target.value })}
                error={errors.iso}
                disabled={creating}
                autoComplete="off"
                spellCheck={false}
                required
                placeholder="https://software.download.prss.microsoft.com/…"
              />
              <p className="text-sm">
                <a
                  className="underline underline-offset-2"
                  href={lang === 'de' ? 'https://www.microsoft.com/de-de/software-download/windows11' : 'https://www.microsoft.com/en-us/software-download/windows11'}
                  target="_blank"
                  rel="noreferrer"
                >
                  {t('Microsoft öffnen', 'Open Microsoft')}
                </a>{' '}
                {t(
                  'und nach der Sprachauswahl den Link für den 64-Bit-Download kopieren. Der Link läuft ab und wird nicht gespeichert.',
                  'and choose the language, then copy the 64-bit download link. The link expires and is not saved.',
                )}
              </p>
            </>
          )}
          {form.source === 'file' && (
            <>
              <Field
                label={t('ISO-Datei des Betriebssystems', 'Operating system ISO file')}
                htmlFor={fieldId('iso')}
                error={errors.iso}
                hint={
                  isoSize > 0
                    ? t(`${bytes(isoSize, lang)} · wird für die VM kopiert`, `${bytes(isoSize, lang)} · will be copied for the VM`)
                    : t('Beim Erstellen wird eine eigene Kopie angelegt (bis 16 GiB).', 'A private copy is made when creating the VM (up to 16 GiB).')
                }
              >
                <div className="flex flex-col gap-2 sm:flex-row">
                  <Input
                    id={fieldId('iso')}
                    value={form.iso}
                    onChange={(e) => set('iso', e.target.value)}
                    disabled={creating}
                    required
                    autoComplete="off"
                    autoCapitalize="off"
                    spellCheck={false}
                    placeholder="/DATA/…/system.iso"
                    aria-describedby={isoHelp}
                    aria-invalid={errors.iso ? true : undefined}
                    className="min-w-0 flex-1"
                  />
                  <Button icon="folder" disabled={creating} onClick={() => setPicking(true)} className="shrink-0">
                    {t('Durchsuchen', 'Browse')}
                  </Button>
                </div>
              </Field>
              <p className="text-xs text-stone-600 dark:text-stone-400">
                {t('Noch keine ISO auf dem Gerät?', 'No ISO on the device yet?')}{' '}
                <Link to="/files" className="font-medium text-brand-700 underline underline-offset-2 dark:text-brand-300">
                  {t('In „Dateien“ hochladen', 'Upload it in “Files”')}
                </Link>
              </p>
            </>
          )}
          <div className="grid gap-4 sm:grid-cols-2">
            <TextField
              label={t('CPU-Kerne', 'CPU cores')}
              type="number"
              inputMode="numeric"
              min={min.cpus}
              max={list.maxCpus}
              required
              hint={t(`${min.cpus} bis ${list.maxCpus}`, `${min.cpus} to ${list.maxCpus}`)}
              {...field('cpus')}
            />
            <TextField
              label={t('Systemplatte (GiB)', 'System disk (GiB)')}
              type="number"
              inputMode="numeric"
              min={min.diskGiB}
              max={MAX_DISK}
              required
              hint={t(
                `${min.diskGiB > 1 ? `Mindestens ${min.diskGiB} · ` : ''}Wird sofort reserviert · ${bytes(list.freeBytes, lang)} frei`,
                `${min.diskGiB > 1 ? `At least ${min.diskGiB} · ` : ''}Reserved immediately · ${bytes(list.freeBytes, lang)} free`,
              )}
              {...field('diskGiB')}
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
              hint={t(
                `${draft.memoryMiB ? memory(draft.memoryMiB, lang) + ' · ' : ''}${min.memoryMiB} bis ${list.maxMemoryMiB} MiB`,
                `${draft.memoryMiB ? memory(draft.memoryMiB, lang) + ' · ' : ''}${min.memoryMiB} to ${list.maxMemoryMiB} MiB`,
              )}
              {...field('memoryMiB')}
            />
            <div role="group" aria-label={t('Arbeitsspeicher schnell wählen', 'Quick memory choice')} className="flex flex-wrap gap-2">
              {RAM_STEPS.filter((m) => m >= min.memoryMiB && m <= list.maxMemoryMiB).map((m) => (
                <Button key={m} size="sm" disabled={creating} aria-pressed={draft.memoryMiB === m} onClick={() => set('memoryMiB', String(m))} className="aria-pressed:ring-2 aria-pressed:ring-brand-500">
                  {memory(m, lang)}
                </Button>
              ))}
            </div>
          </div>
        </form>
        {!found.diskGiB && (
          <p className="text-sm text-stone-600 dark:text-stone-400">
            {t(
              `Platzbedarf auf der Systemplatte: ${bytes(needed(draft.diskGiB, isoSize), lang)} einschließlich 2 GiB Reserve${isoSize ? '' : ', dazu die ISO-Kopie'}.`,
              `Space needed on the system disk: ${bytes(needed(draft.diskGiB, isoSize), lang)} including a 2 GiB reserve${isoSize ? '' : ', plus the ISO copy'}.`,
            )}
          </p>
        )}
        <TemplateInfo template={form.template} />
        <div ref={progress} tabIndex={-1} className="outline-none">
          {creating && (
            <div role="status" className="flex items-start gap-3 rounded-md p-4 text-sm ring-1 ring-ora-purple/30">
              <Spinner className="mt-0.5 size-5 shrink-0" />
              <div>
                <p className="font-semibold">{t(`„${draft.name}“ wird erstellt …`, `Creating “${draft.name}” …`)}</p>
                <p className="mt-1">
                  {form.source !== 'file'
                    ? t(
                        'oraOS lädt und prüft die ISO und reserviert Speicherplatz. Lass diesen Browser-Tab geöffnet.',
                        'oraOS downloads and verifies the ISO and reserves disk space. Keep this browser tab open.',
                      )
                    : t(
                        'ISO wird kopiert und Speicherplatz reserviert. Das kann einige Minuten dauern. Bitte diesen Browser-Tab geöffnet lassen.',
                        'Copying the ISO and reserving space. This may take a few minutes. Please keep this browser tab open.',
                      )}
                </p>
              </div>
            </div>
          )}
          {!creating && <ErrorText error={error} />}
          {!creating && error && noLink && (
            <Button
              className="mt-2"
              onClick={() => {
                changeSource('link')
                requestAnimationFrame(() => formRef.current?.querySelector<HTMLElement>('#vm-iso')?.focus())
              }}
            >
              {t('Microsoft-Link eingeben', 'Enter Microsoft link')}
            </Button>
          )}
        </div>
      </Modal>
      {open && picking && (
        <IsoPicker
          start={form.iso.startsWith('/') && baseName(form.iso) ? parentOf(form.iso) : ''}
          onClose={() => setPicking(false)}
          onPick={(path, size) => {
            setIso({ path, size })
            set('iso', path)
            setPicking(false)
          }}
        />
      )}
    </>
  )
}

// TemplateInfo sagt, welche ISO passt und was die Vorlage nicht abnimmt.
function TemplateInfo({ template }: { template: VmTemplate }) {
  const { t } = usePrefs()
  if (template === 'debian13')
    return (
      <Alert tone="info" title={t('Debian 13 selbst installieren', 'Installing Debian 13')}>
        {t(
          'Starte die VM und öffne die Konsole, um Debian 13 (amd64) zu installieren. Für Netinst brauchst du Internet. Debian bringt die VirtIO-Treiber mit.',
          'Start the VM and open the console to install Debian 13 (amd64). Netinst needs internet access. Debian includes the VirtIO drivers.',
        )}
      </Alert>
    )
  if (template === 'windows11')
    return (
      <Alert tone="info" title={t('Windows 11 selbst installieren', 'Installing Windows 11')}>
        {t(
          'Starte die VM und öffne die Konsole für das Windows-Setup (x64). Du brauchst eine eigene Lizenz und einen unterstützten Prozessor. Die VM hat UEFI mit Secure Boot und TPM 2.0.',
          'Start the VM and open the console for Windows setup (x64). You need your own licence and a supported processor. The VM uses UEFI with Secure Boot and TPM 2.0.',
        )}
      </Alert>
    )
  return (
    <Alert tone="info" title={t('Passende Betriebssysteme', 'Suitable operating systems')}>
      {t(
        'Geeignet sind 64-Bit-Systeme für PCs, die klassisch über BIOS starten. Platte und Netzwerk laufen über VirtIO: Linux und BSD bringen die Treiber mit, bei Windows müssen sie bereits in der ISO enthalten sein.',
        'Use 64-bit PC systems that boot through a classic BIOS. Disk and network use VirtIO: Linux and BSD include the drivers, for Windows they must already be part of the ISO.',
      )}
    </Alert>
  )
}
