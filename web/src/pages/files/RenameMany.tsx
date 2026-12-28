// Mehrere Einträge eines Ordners nach einer Regel umbenennen. Der Server rechnet die
// neuen Namen aus und benennt nur um, was genau so in der Vorschau stand.
import { useState } from 'react'
import { api, errorText, type S } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { Alert, Badge, Button, Empty, ErrorText, Select, TextField, Toggle } from '../../components/ui'
import { EMPTY_RULE, RENAME_MAX, ruleActive, type RenameItem, type RenamePreview, type RenameRule } from './toolData'
import { post, useRun } from './toolRun'

const check = 'size-4 shrink-0 accent-brand-600'

export function RenamePanel({ folder, entries, canWrite, onBusy, onDone }: {
  folder: string
  entries: S['FileEntry'][]
  canWrite: boolean
  onBusy: (busy: boolean) => void
  onDone: () => void
}) {
  const { t } = usePrefs()
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set())
  const [rule, setRule] = useState<RenameRule>(EMPTY_RULE)
  const preview = useRun<RenamePreview>()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [done, setDone] = useState(0)

  const free = entries.filter((e) => !e.protected)
  // Die Reihenfolge der Liste bestimmt auch die laufende Nummer.
  const names = free.filter((e) => picked.has(e.name)).map((e) => e.name)
  const tooMany = names.length > RENAME_MAX

  // Eine Vorschau gilt nur für genau diese Auswahl und Regel.
  const discard = () => {
    preview.stop()
    setErr('')
    setDone(0)
  }
  const pick = (next: Iterable<string>) => {
    setPicked(new Set(next))
    discard()
  }
  const change = (next: Partial<RenameRule>) => {
    setRule({ ...rule, ...next })
    discard()
  }
  const toggle = (name: string, on: boolean) => pick(on ? [...picked, name] : [...picked].filter((n) => n !== name))

  const apply = async () => {
    if (!preview.data || busy) return
    setBusy(true)
    onBusy(true)
    setErr('')
    try {
      const res = await api.post<{ items: { from: string; to: string }[] }>('/files/tools/rename', { folder, names, rule, token: preview.data.token })
      preview.stop()
      setPicked(new Set())
      setRule(EMPTY_RULE)
      setDone(res.items.length)
    } catch (e) {
      setErr(errorText(e))
      preview.stop()
    } finally {
      setBusy(false)
      onBusy(false)
      // Auch nach einem Fehler kann ein Teil schon den neuen Namen haben.
      onDone()
    }
  }

  if (!canWrite) return <Alert>{t('In diesem Ordner kann nichts umbenannt werden.', 'Nothing can be renamed in this folder.')}</Alert>
  return (
    <>
      <p className="text-sm text-stone-600 dark:text-stone-400">
        {t('Wähle Einträge und eine Regel. Die Vorschau zeigt jeden neuen Namen, bevor sich etwas ändert.', 'Choose items and a rule. The preview shows every new name before anything changes.')}
      </p>
      {done > 0 && <div ref={intoView}><Alert tone="ok" title={t(`${done} ${done === 1 ? 'Eintrag' : 'Einträge'} umbenannt.`, `${done} ${done === 1 ? 'item' : 'items'} renamed.`)} /></div>}
      {free.length === 0 ? (
        <Empty icon="folder" title={t('Hier gibt es nichts zum Umbenennen', 'There is nothing to rename here')} />
      ) : (
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault()
            setErr('')
            setDone(0)
            void preview.run((signal) => post<RenamePreview>('/files/tools/rename/preview', { folder, names, rule }, signal))
          }}
        >
          <fieldset disabled={busy} className="min-w-0 space-y-2">
            <legend className="text-sm font-semibold">{t('Einträge', 'Items')}</legend>
            <label className="flex items-center gap-2 text-sm pointer-coarse:py-2">
              <input type="checkbox" className={check} checked={names.length === free.length} onChange={(e) => pick(e.target.checked ? free.map((f) => f.name) : [])} />
              {t(`Alle auswählen (${names.length} von ${free.length})`, `Select all (${names.length} of ${free.length})`)}
            </label>
            <ul className="max-h-56 overflow-y-auto rounded-xl px-3 py-1 ring-1 ring-stone-200/90 dark:ring-white/[0.07]">
              {entries.map((e) => (
                <li key={e.name}>
                  <label className="flex items-center gap-2 py-1 text-sm pointer-coarse:py-2">
                    <input type="checkbox" className={check} disabled={e.protected} checked={!e.protected && picked.has(e.name)} onChange={(ev) => toggle(e.name, ev.target.checked)} />
                    <span className="min-w-0 [overflow-wrap:anywhere]">{e.name}{e.kind === 'dir' && '/'}</span>
                    {e.protected && <span className="text-xs text-stone-600 dark:text-stone-400">{t('geschützt', 'protected')}</span>}
                  </label>
                </li>
              ))}
            </ul>
            {tooMany && <ErrorText error={t(`Höchstens ${RENAME_MAX} Einträge auf einmal.`, `At most ${RENAME_MAX} items at once.`)} />}
          </fieldset>

          <fieldset disabled={busy} className="min-w-0 space-y-3">
            <legend className="mb-2 text-sm font-semibold">{t('Regel', 'Rule')}</legend>
            <div className="grid gap-3 sm:grid-cols-2">
              <TextField label={t('Suchen', 'Find')} value={rule.find} autoComplete="off" onChange={(e) => change({ find: e.target.value })} />
              <TextField label={t('Ersetzen durch', 'Replace with')} value={rule.replace} autoComplete="off" onChange={(e) => change({ replace: e.target.value })} />
              <TextField label={t('Davor einfügen', 'Add before')} value={rule.prefix} autoComplete="off" onChange={(e) => change({ prefix: e.target.value })} />
              <TextField label={t('Danach einfügen', 'Add after')} value={rule.suffix} autoComplete="off" onChange={(e) => change({ suffix: e.target.value })} />
              <TextField label={t('Ganzen Namen ersetzen', 'Replace the whole name')} hint={t('Leer lassen, um den bisherigen Namen zu behalten.', 'Leave empty to keep the current name.')} value={rule.name} autoComplete="off" onChange={(e) => change({ name: e.target.value })} />
              <label className="text-sm">
                {t('Groß- und Kleinschreibung', 'Upper and lower case')}
                <Select value={rule.case} onChange={(e) => change({ case: e.target.value as RenameRule['case'] })}>
                  <option value="">{t('nicht ändern', 'keep')}</option>
                  <option value="lower">{t('alles klein', 'all lower case')}</option>
                  <option value="upper">{t('alles groß', 'all upper case')}</option>
                </Select>
              </label>
            </div>
            <Toggle checked={rule.number} disabled={busy} onChange={(number) => change({ number })} label={t('Laufende Nummer anhängen', 'Append a running number')} />
            {rule.number && (
              <div className="grid gap-3 sm:grid-cols-2">
                <TextField label={t('Beginnen bei', 'Start at')} type="number" min={0} max={1000000} step={1} required value={rule.start} onChange={(e) => change({ start: Math.trunc(Number(e.target.value)) })} />
                <TextField label={t('Mindestens so viele Stellen', 'At least this many digits')} type="number" min={1} max={9} step={1} required value={rule.digits} onChange={(e) => change({ digits: Math.trunc(Number(e.target.value)) })} />
              </div>
            )}
            {rule.find && <Toggle checked={rule.ignoreCase} disabled={busy} onChange={(ignoreCase) => change({ ignoreCase })} label={t('Beim Suchen Groß- und Kleinschreibung ignorieren', 'Ignore case when finding')} />}
            {(rule.find || rule.case) && <Toggle checked={rule.extension} disabled={busy} onChange={(extension) => change({ extension })} label={t('Auch die Dateiendung ändern', 'Change the file extension too')} />}
          </fieldset>

          <Button type="submit" variant={preview.data ? 'secondary' : 'primary'} busy={preview.busy} disabled={busy || names.length === 0 || tooMany || !ruleActive(rule)}>
            {t('Vorschau anzeigen', 'Show preview')}
          </Button>
        </form>
      )}
      <ErrorText error={preview.error || err} />
      {preview.data && <PreviewTable data={preview.data} busy={busy} onApply={() => void apply()} />}
    </>
  )
}

/** Vorschau (unten) und Erfolgsmeldung (oben) lägen im gescrollten Dialog sonst außer Sicht. */
const intoView = (el: HTMLElement | null) => el?.scrollIntoView({ block: 'nearest' })

export function PreviewTable({ data, busy, onApply }: { data: RenamePreview; busy: boolean; onApply: () => void }) {
  const { t } = usePrefs()
  const status = (i: RenameItem) =>
    ({
      ok: '',
      same: t('unverändert', 'unchanged'),
      invalid: t('Name nicht erlaubt', 'name not allowed'),
      conflict: t('Name schon vergeben', 'name already in use'),
      protected: t('geschützt', 'protected'),
      missing: t('nicht mehr vorhanden', 'no longer exists'),
    })[i.status]
  return (
    <section ref={intoView} aria-label={t('Vorschau', 'Preview')} className="space-y-3">
      <p role="status" className="text-sm font-semibold">
        {data.changes === 0 && data.problems === 0
          ? t('Mit dieser Regel ändert sich kein Name.', 'This rule changes no names.')
          : t(`${data.changes} ${data.changes === 1 ? 'Name ändert' : 'Namen ändern'} sich.`, `${data.changes} ${data.changes === 1 ? 'name changes' : 'names change'}.`)}
        {data.problems > 0 && ' ' + t(`${data.problems} ${data.problems === 1 ? 'Problem' : 'Probleme'}: Bitte Regel oder Auswahl anpassen.`, `${data.problems} ${data.problems === 1 ? 'problem' : 'problems'}: adjust the rule or the selection.`)}
      </p>
      <div className="max-h-72 overflow-auto rounded-xl ring-1 ring-stone-200/90 dark:ring-white/[0.07]">
        <table className="w-full text-left text-sm">
          <thead>
            <tr className="border-b border-stone-200 dark:border-white/10">
              <th scope="col" className="px-3 py-2">{t('Bisher', 'Current')}</th>
              <th scope="col" className="px-3 py-2">{t('Neu', 'New')}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-stone-200 dark:divide-white/[0.07]">
            {data.items.map((i) => (
              <tr key={i.path} className="align-top">
                <td className="px-3 py-1.5 [overflow-wrap:anywhere]">{i.from}</td>
                <td className="px-3 py-1.5 [overflow-wrap:anywhere]">
                  {i.to}
                  {i.status !== 'ok' && <Badge tone={i.status === 'same' ? 'neutral' : 'crit'}>{status(i)}</Badge>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <Button variant="primary" busy={busy} disabled={data.changes === 0 || data.problems > 0} onClick={onApply}>
        {t(`${data.changes} ${data.changes === 1 ? 'Eintrag' : 'Einträge'} umbenennen`, `Rename ${data.changes} ${data.changes === 1 ? 'item' : 'items'}`)}
      </Button>
    </section>
  )
}
