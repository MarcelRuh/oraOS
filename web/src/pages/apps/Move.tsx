// Umzug: App-Daten und Einstellungen gemeinsam auf einen anderen Speicher bringen.
import { useState } from 'react'
import { api, enc, errorText, type S } from '../../api/client'
import { bytes } from '../../lib/format'
import type { RootsResponse } from '../../lib/fileRoots'
import { usePrefs } from '../../lib/prefs'
import { moveBlocked, moveProblem, type MovePlan } from '../../lib/resources'
import { systemStorage } from '../../lib/singleStorage'
import { useApi } from '../../lib/useApi'
import { Alert, Button, cx, ErrorText, Loading, Modal } from '../../components/ui'
import { SYSTEM_DISK } from './form'

export function AppMoveModal({ app, onClose, onJob }: { app: { id: string; name: string }; onClose: () => void; onJob: (jobId: string) => void }) {
  const { t, lang } = usePrefs()
  const path = `/apps/${enc(app.id)}/move`
  const { data, error, reload } = useApi<MovePlan>(path)
  const roots = useApi<RootsResponse>('/files/roots')
  const place = (pool: string) => (pool === SYSTEM_DISK ? systemStorage(roots.data?.roots, t) : pool)
  const [picked, setPicked] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const free = data?.targets.filter((x) => !x.problem) ?? []
  // Das einzige Ziel ist nur vorgewählt, solange noch keins feststeht.
  const target = picked === undefined ? (free.length === 1 ? free[0]!.pool : undefined) : free.find((x) => x.pool === picked)?.pool
  const ready = !!data && !data.blocked && target !== undefined

  const start = async () => {
    if (!ready || busy) return
    setBusy(true)
    setErr('')
    setPicked(target) // Fällt es gleich weg, rückt kein anderes nach.
    try {
      onJob((await api.post<S['JobStarted']>(path, { pool: target })).jobId)
    } catch (e) {
      setErr(errorText(e))
      setBusy(false)
      // Der Stand kann sich geändert haben, etwa durch eine getrennte Platte.
      void reload()
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={t(`${app.name} verschieben`, `Move ${app.name}`)}
      footer={
        <>
          <Button className="grow sm:grow-0" disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="primary" className="grow sm:grow-0" busy={busy} disabled={!ready} onClick={() => void start()}>{t('Anhalten und verschieben', 'Stop and move')}</Button>
        </>
      }
    >
      {!data ? (
        error ? (
          <Alert tone="crit" title={error}>
            <Button size="sm" icon="refresh" onClick={() => void reload()}>{t('Erneut versuchen', 'Try again')}</Button>
          </Alert>
        ) : <Loading />
      ) : (
        <div className="space-y-4 text-sm">
          <p>
            {t('Jetzt auf: ', 'Now on: ')}<strong>{place(data.pool)}</strong>
            {data.dataBytes !== undefined && ` · ${bytes(data.dataBytes, lang)}`}
          </p>
          {data.blocked ? (
            <Alert tone="warn">{moveBlocked(data.blocked, t)}</Alert>
          ) : data.targets.length === 0 ? (
            <Alert tone="info">{t('Es gibt keinen anderen Speicher. Lege zuerst unter „Speicher“ einen Pool an.', 'There is no other storage. Create a pool under “Storage” first.')}</Alert>
          ) : (
            <>
              <fieldset className="space-y-2" disabled={busy}>
                <legend className="mb-2 font-medium">{t('Neuer Speicher', 'New storage')}</legend>
                {data.targets.map((x) => (
                  <label key={x.pool} className={cx('flex min-h-11 items-center gap-3 rounded-xl px-3 py-2 ring-1 ring-stone-200/90 dark:ring-white/[0.07]', x.problem ? 'opacity-70' : 'cursor-pointer', x.pool === target && 'bg-brand-50 ring-brand-500! dark:bg-white/[0.06]')}>
                    <input type="radio" name="move-target" className="size-4 accent-brand-600" value={x.pool} checked={x.pool === target} disabled={!!x.problem} onChange={() => setPicked(x.pool)} />
                    <span className="min-w-0 flex-1">
                      <span className="block font-medium break-words">{place(x.pool)}</span>
                      <span className="block text-xs text-stone-600 dark:text-stone-400">
                        {[x.freeBytes !== undefined && t(`${bytes(x.freeBytes, lang)} frei`, `${bytes(x.freeBytes, lang)} free`), x.problem && moveProblem(x.problem, t)].filter(Boolean).join(' · ')}
                      </span>
                    </span>
                  </label>
                ))}
              </fieldset>
              <ul className="list-disc space-y-1 pl-5 text-stone-600 dark:text-stone-400">
                <li>{t('Die App ist während des Kopierens nicht erreichbar.', 'The app is unavailable while its data is copied.')}</li>
                <li>{t('Die bisherigen Daten bleiben am alten Ort, bis du sie löschst.', 'The previous data stays in the old place until you delete it.')}</li>
                <li>{t('Schnappschüsse und Freigaben des alten Ordners ziehen nicht mit um. Prüfe danach deine Sicherungen.', 'Snapshots and shares of the old folder do not move along. Check your backups afterwards.')}</li>
              </ul>
            </>
          )}
          <ErrorText error={err} />
        </div>
      )}
    </Modal>
  )
}
