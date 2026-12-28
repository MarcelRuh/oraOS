// Freiwilliges Aufräumen: alte, unbenannte Images löscht oraOS erst auf Wunsch.
import { useState } from 'react'
import { api, errorText, type S } from '../../api/client'
import { useApi } from '../../lib/useApi'
import { usePrefs } from '../../lib/prefs'
import { Button, ErrorText, Toggle } from '../../components/ui'
import { UnusedView } from './Unused'

export function CleanupCard() {
  const { t } = usePrefs()
  const cleanup = useApi<S['AppCleanup']>('/apps/maintenance/cleanup')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const on = cleanup.data?.enabled

  const save = async (enabled: boolean) => {
    setBusy(true)
    setErr('')
    try {
      await api.put('/apps/maintenance/cleanup', { enabled })
      cleanup.set({ enabled })
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section data-cleanup="" className="space-y-3 rounded-xl bg-white/80 p-4 ring-1 ring-stone-200/90 dark:bg-white/[0.035] dark:ring-white/[0.07]">
      <Toggle
        checked={!!on}
        disabled={busy || on === undefined}
        onChange={(v) => void save(v)}
        label={t('Alte Images automatisch löschen', 'Delete old images automatically')}
        hint={t(
          'Nur Images ohne Namen, die kein Container nutzt und die älter als 7 Tage sind. Volumes, App-Daten und Images mit Namen bleiben immer erhalten.',
          'Only images without a name that no container uses and that are older than 7 days. Volumes, app data and named images are always kept.',
        )}
      />
      {on === undefined && cleanup.error && (
        <div className="flex flex-wrap items-center gap-2">
          <ErrorText error={cleanup.error} />
          <Button size="sm" icon="refresh" onClick={() => void cleanup.reload()}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        </div>
      )}
      <ErrorText error={err} />
      <UnusedView />
    </section>
  )
}
