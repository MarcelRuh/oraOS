// „App übernehmen“: eine App samt Daten aus einem Ordner einrichten, der auf ZimaOS, CasaOS
// oder einem anderen Compose-Server entstanden ist. Erst prüft der Server den Ordner, dann
// bestätigt der Admin Quelle und Stillstand der alten App. Vorhandene Apps bleiben unberührt.
import { useId, useState, type ReactNode } from 'react'
import { api, ApiError, errorText, type S } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { Alert, Button, Details, ErrorText, Field, Input, KV, Modal } from '../../components/ui'
import { Icon } from '../../components/icons'
import { FolderPicker } from '../../components/FolderPicker'
import { JobProgress } from '../../components/JobProgress'
import type { Root } from '../../lib/fileRoots'
import { byService, nameProblem, suggestName, type ImportPreview } from './composeImport'

export function ComposeImport({ taken, onDone }: { taken: string[]; onDone: () => void }) {
  const { t } = usePrefs()
  const [open, setOpen] = useState(false)
  const title = useId()
  return (
    <section aria-labelledby={title} className="ora-panel flex flex-wrap items-center gap-x-4 gap-y-3 rounded-xl px-4 py-3 sm:px-6">
      <Icon name="upload" className="size-6 shrink-0 text-ora-purple dark:text-[#a98bff]" />
      <div className="min-w-0 flex-1 basis-60">
        <h2 id={title} className="text-sm font-semibold">
          {t('Von ZimaOS, CasaOS oder Compose umziehen', 'Move from ZimaOS, CasaOS or Compose')}
        </h2>
        <p className="text-sm text-stone-600 dark:text-stone-400">{t('Richtet eine App mit Compose-Datei und den mitgebrachten Daten neu ein.', 'Sets up an app with its Compose file and the data in the folder.')}</p>
      </div>
      <Button className="@max-lg:w-full" onClick={() => setOpen(true)}>
        {t('App übernehmen', 'Import app')}
      </Button>
      {open && <ImportModal taken={taken} onClose={() => setOpen(false)} onDone={onDone} />}
    </section>
  )
}

// Wechselt der Dialog den Schritt, verschwindet der gedrückte Knopf. Der Fokus geht dann auf den
// neuen Inhalt, sonst begänne die Tastatur wieder ganz vorn. Jeder Schritt beginnt oben.
const focusStep = (el: HTMLElement | null) => {
  if (!el) return
  el.focus({ preventScroll: true })
  el.closest('.ora-dialog-body')?.scrollTo(0, 0)
}

// Der Hauptordner eines externen Laufwerks heißt wie der Einhängepunkt, samt Kennung. Gemeint ist der Name des Laufwerks.
const folderName = (path: string, drive?: Root) => (drive?.path === path ? drive.name : path)

function ImportModal({ taken, onClose, onDone }: { taken: string[]; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [folder, setFolder] = useState('')
  const [drive, setDrive] = useState<Root>() // externes Laufwerk, auf dem der Ordner liegt
  const [name, setName] = useState('')
  const [picking, setPicking] = useState(false)
  const [preview, setPreview] = useState<ImportPreview>()
  const [trusted, setTrusted] = useState(false)
  const [stopped, setStopped] = useState(false)
  const [busy, setBusy] = useState<'' | 'check' | 'start'>('')
  const [err, setErr] = useState('')
  const [job, setJob] = useState('')
  const [result, setResult] = useState<'' | 'ok' | 'failed'>('')
  const nameId = useId()

  const problem = name ? nameProblem(name, taken) : ''
  const ready = !!folder && !!name && !problem

  // Zurück zu Ordner und Name. Jede Prüfung und jede Bestätigung gilt nur für einen Stand.
  const back = (message = '') => {
    setPreview(undefined)
    setTrusted(false)
    setStopped(false)
    setJob('')
    setResult('')
    setErr(message)
  }
  const check = async () => {
    setBusy('check')
    setErr('')
    try {
      setPreview(await api.post<ImportPreview>('/app-backups/import/preview', { folder, name }))
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy('')
    }
  }
  const start = async (revision: string) => {
    setBusy('start')
    setErr('')
    try {
      setJob((await api.post<S['JobStarted']>('/app-backups/import', { folder, name, revision })).jobId)
    } catch (e) {
      // 409: Der Ordner wurde seit der Prüfung geändert oder der Name ist inzwischen belegt.
      if (e instanceof ApiError && e.status === 409) back(e.message)
      else setErr(errorText(e))
    } finally {
      setBusy('')
    }
  }

  const step = job ? 'job' : preview ? 'review' : 'form'
  return (
    <>
      <Modal
        open
        wide={step === 'review'}
        onClose={onClose}
        closeDisabled={busy === 'start'}
        title={step === 'form' ? t('App übernehmen', 'Import app') : t(`${name} übernehmen`, `Import ${name}`)}
        footer={
          job ? (
            <>
              {result === 'failed' && (
                <Button variant="ghost" onClick={() => back()}>
                  {t('Zurück', 'Back')}
                </Button>
              )}
              <Button variant={result === 'ok' ? 'primary' : 'secondary'} onClick={onClose}>
                {result === 'ok' ? t('Fertig', 'Done') : result ? t('Schließen', 'Close') : t('Im Hintergrund weiter', 'Continue in background')}
              </Button>
            </>
          ) : preview ? (
            <>
              <Button variant="ghost" disabled={!!busy} onClick={() => back()}>
                {t('Zurück', 'Back')}
              </Button>
              <Button variant="primary" busy={!!busy} disabled={!trusted || !stopped} onClick={() => void start(preview.revision)}>
                {t('Übernehmen', 'Import')}
              </Button>
            </>
          ) : (
            <>
              <Button variant="ghost" onClick={onClose}>
                {t('Abbrechen', 'Cancel')}
              </Button>
              <Button variant="primary" busy={!!busy} disabled={!ready} onClick={() => void check()}>
                {t('Prüfen', 'Check')}
              </Button>
            </>
          )
        }
      >
        <div key={step} ref={focusStep} tabIndex={-1} className="space-y-4 outline-none">
          {job ? (
            <>
              <JobProgress
                jobId={job}
                onDone={(ok) => {
                  setResult(ok ? 'ok' : 'failed')
                  onDone()
                }}
              />
              {drive && !result && (
                <p className="text-sm text-stone-600 dark:text-stone-400">
                  {t(`Lass das externe Laufwerk „${drive.name}“ angeschlossen, bis die Übernahme fertig ist.`, `Keep the external drive “${drive.name}” connected until the import is finished.`)}
                </p>
              )}
            </>
          ) : preview ? (
            <ImportReview name={name} folder={folder} drive={drive?.name} preview={preview} trusted={trusted} stopped={stopped} busy={!!busy} onTrusted={setTrusted} onStopped={setStopped} />
          ) : (
            <>
              <p>{t('Wähle den Ordner mit Compose-Datei und Daten. Er kann auf diesem Server oder direkt auf einem externen Laufwerk liegen.', 'Choose the folder with the Compose file and data. It can be on this server or directly on an external drive.')}</p>
              <div className="flex flex-wrap items-center gap-3 rounded-md bg-stone-50 p-3 ring-1 ring-stone-300 dark:bg-ink/60 dark:ring-white/15">
                <Icon name="folder" className="size-5 shrink-0 text-ora-purple dark:text-[#a98bff]" />
                <div className="min-w-0 flex-1 basis-40 text-sm wrap-anywhere">
                  <p>{folder ? <span className="font-mono">{folder}</span> : <span className="text-stone-600 dark:text-stone-400">{t('Noch kein Ordner gewählt', 'No folder chosen yet')}</span>}</p>
                  {drive && <p className="text-stone-600 dark:text-stone-400">{t(`Auf dem externen Laufwerk „${drive.name}“`, `On the external drive “${drive.name}”`)}</p>}
                </div>
                <Button size="sm" data-autofocus disabled={!!busy} onClick={() => setPicking(true)}>
                  {folder ? t('Ordner ändern', 'Change folder') : t('Ordner wählen', 'Choose folder')}
                </Button>
              </div>
              <Field
                label={t('Name der neuen App', 'Name of the new app')}
                htmlFor={nameId}
                hint={t('Kleinbuchstaben, Ziffern und -, 2–31 Zeichen.', 'Lowercase letters, digits and -, 2–31 characters.')}
                error={
                  problem === 'taken'
                    ? t('Es gibt schon eine App mit diesem Namen.', 'An app with this name already exists.')
                    : problem
                      ? t('2–31 Zeichen: erst ein Buchstabe, dann Kleinbuchstaben, Ziffern und -.', '2–31 characters: a letter first, then lowercase letters, digits and -.')
                      : undefined
                }
              >
                <Input id={nameId} value={name} maxLength={31} autoComplete="off" spellCheck={false} disabled={!!busy} onChange={(e) => setName(e.target.value.toLowerCase())} />
              </Field>
              <PackageHelp />
            </>
          )}
          {step !== 'job' && <ErrorText error={err} reveal />}
        </div>
      </Modal>
      {picking && (
        <FolderPicker
          purpose="import"
          value={folder}
          title={t('Ordner der App', 'App folder')}
          onClose={() => setPicking(false)}
          onPick={(path, from) => {
            setPicking(false)
            setErr('')
            // Ein selbst getippter Name bleibt, ein Vorschlag wandert mit dem Ordner mit.
            if (!name || name === suggestName(folderName(folder, drive), taken)) setName(suggestName(folderName(path, from), taken))
            setFolder(path)
            setDrive(from)
          }}
        />
      )}
    </>
  )
}

function PackageHelp() {
  const { t } = usePrefs()
  const rows: [string, string][] = [
    ['docker-compose.yml', t('Compose-Datei, auch compose.yaml', 'Compose file, compose.yaml works too')],
    ['.env', t('Variablen, falls vorhanden', 'Variables, if any')],
    ['data/', t('AppData-Ordner der App', 'AppData folder of the app')],
    [`volumes/<${t('Name', 'name')}>/`, t('Benannte Docker-Volumes', 'Named Docker volumes')],
    [`binds/<${t('Pfad', 'path')}>/`, t('Andere Ordner, z. B. binds/DATA/Media', 'Other folders, e.g. binds/DATA/Media')],
  ]
  return (
    <Details summary={t('Was gehört in den Ordner?', 'What goes into the folder?')}>
      <dl className="grid gap-x-4 gap-y-2 sm:grid-cols-[max-content_1fr]">
        {rows.map(([path, text]) => (
          <div key={path} className="contents">
            <dt className="font-mono text-xs leading-5">{path}</dt>
            <dd className="text-stone-600 max-sm:-mt-2 dark:text-stone-400">{text}</dd>
          </div>
        ))}
      </dl>
      <p className="mt-3 text-stone-600 dark:text-stone-400">
        {t(
          'Stoppe zuerst die Quell-App. Das Exportwerkzeug erstellt den Ordner auf dem alten System. Übertrage ihn geschützt, denn er kann Passwörter enthalten.',
          'Stop the source app first. The export tool creates the folder on the old system. Transfer it securely as it may contain passwords.',
        )}
      </p>
      <div className="mt-2 flex flex-wrap gap-x-4 gap-y-2 font-medium text-brand-700 dark:text-brand-400">
        <a className="inline-flex min-h-11 items-center underline" href="https://github.com/MarcelRuh/oraOS/blob/v0.88.0/docs/compose-import.md" target="_blank" rel="noreferrer noopener">
          {t('Anleitung', 'Instructions')}
        </a>
        <a className="inline-flex min-h-11 items-center underline" href="https://github.com/MarcelRuh/oraOS/blob/v0.88.0/scripts/export-compose.py" target="_blank" rel="noreferrer noopener">
          export-compose.py
        </a>
      </div>
    </Details>
  )
}

export function ImportReview({ name, folder, drive, preview, trusted, stopped, busy, onTrusted, onStopped }: { name: string; folder: string; drive?: string; preview: ImportPreview; trusted: boolean; stopped: boolean; busy: boolean; onTrusted: (v: boolean) => void; onStopped: (v: boolean) => void }) {
  const { t } = usePrefs()
  const heading = useId()
  return (
    <>
      <KV
        items={[
          [t('Neue App', 'New app'), name],
          [t('Ordner', 'Folder'), <span className="font-mono wrap-anywhere">{folder}</span>],
          ...(drive ? [[t('Externes Laufwerk', 'External drive'), <span className="wrap-anywhere">{drive}</span>] as [string, ReactNode]] : []),
          [t('Compose-Datei', 'Compose file'), <span className="font-mono wrap-anywhere">{preview.composeFile}</span>],
          [t('Variablen', 'Variables'), preview.hasEnv ? t('Aus der .env-Datei', 'From the .env file') : t('Keine .env-Datei', 'No .env file')],
        ]}
      />
      <section aria-labelledby={heading} className="space-y-2">
        <h3 id={heading} className="text-sm font-semibold">
          {t('Dienste und ihre Daten', 'Services and their data')}
        </h3>
        <ul className="divide-y divide-stone-200 rounded-md ring-1 ring-stone-200 dark:divide-white/10 dark:ring-white/10">
          {byService(preview).map(({ service, mounts }) => (
            <li key={service} className="space-y-1 px-3 py-2.5 text-sm">
              <p className="font-medium wrap-anywhere">{service}</p>
              {mounts.length ? (
                <ul className="space-y-1">
                  {mounts.map((m) => (
                    <li key={m.source + '\n' + m.target} className="flex flex-wrap gap-x-2 font-mono text-xs">
                      <span className="wrap-anywhere">{m.source}</span>
                      <span className="flex min-w-0 items-start gap-2 text-stone-600 dark:text-stone-400">
                        <Icon name="arrow" className="mt-px size-3.5 shrink-0" />
                        <span className="sr-only">{t('nach', 'to')}</span>
                        <span className="min-w-0 wrap-anywhere">{m.target}</span>
                      </span>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="text-xs text-stone-600 dark:text-stone-400">{t('Ohne eigene Daten', 'No data of its own')}</p>
              )}
            </li>
          ))}
        </ul>
      </section>
      <Alert tone="warn">
        <Confirm checked={trusted} disabled={busy} onChange={onTrusted}>
          {t('Ich vertraue der Quelle. Die App startet mit den Programmen aus der Compose-Datei.', 'I trust the source. The app starts the programs named in the Compose file.')}
        </Confirm>
        <Confirm checked={stopped} disabled={busy} onChange={onStopped}>
          {t('Die App war beim Kopieren auf dem alten System gestoppt und bleibt dort aus.', 'The app was stopped on the old system while copying and stays off there.')}
        </Confirm>
      </Alert>
    </>
  )
}

function Confirm({ checked, disabled, onChange, children }: { checked: boolean; disabled: boolean; onChange: (v: boolean) => void; children: string }) {
  return (
    <label className="flex min-h-11 cursor-pointer items-center gap-3 py-1">
      <input type="checkbox" className="size-5 shrink-0 accent-brand-600" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
      <span>{children}</span>
    </label>
  )
}
