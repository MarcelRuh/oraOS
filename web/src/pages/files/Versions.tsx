// Frühere Stände einer Datei aus den ZFS-Snapshots ihres Speicherbereichs.
// Wiederherstellen legt immer eine Kopie daneben; die aktuelle Datei bleibt, wie sie ist.
import { useEffect, useRef, useState } from 'react'
import { api, enc, errorText, type S } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { useApi } from '../../lib/useApi'
import { bytes, dateTime } from '../../lib/format'
import { Alert, Button, Empty, ErrorText, Loading, Modal } from '../../components/ui'
import { DownloadLink } from './DownloadLink'

export function VersionsDialog({ path, name, onRestored, onClose }: { path: string; name: string; onRestored: () => void; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const versions = useApi<S['FileVersionList']>('/files/versions?path=' + enc(path))
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [copy, setCopy] = useState('')
  const sent = useRef(false) // gegen doppelte Kopien, auch vor dem nächsten Rendern
  const result = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (error || copy) result.current?.focus()
  }, [error, copy])

  const restore = async (version: string) => {
    if (sent.current) return
    sent.current = true
    setBusy(version)
    setError('')
    setCopy('')
    try {
      const made = await api.post<S['FilePath']>('/files/versions/restore', { path, version })
      setCopy(made.path.slice(made.path.lastIndexOf('/') + 1))
      onRestored()
    } catch (e) {
      setError(errorText(e))
    } finally {
      sent.current = false
      setBusy('')
    }
  }

  const list = versions.data
  return (
    <Modal open wide onClose={onClose} closeDisabled={!!busy} title={t('Frühere Versionen', 'Earlier versions')}>
      <p className="text-sm font-semibold [overflow-wrap:anywhere]">{name}</p>
      <div ref={result} tabIndex={-1} className="outline-none empty:hidden">
        {error && <ErrorText error={error} />}
        {copy && (
          <Alert tone="ok">
            <span className="[overflow-wrap:anywhere]">{t(`Als „${copy}“ neben die Datei gelegt.`, `Saved as “${copy}” next to the file.`)}</span>
          </Alert>
        )}
      </div>
      {versions.loading && <Loading />}
      {versions.error && <ErrorText error={versions.error} />}
      {list?.reason ? (
        <Alert tone="info">{list.reason}</Alert>
      ) : (
        list?.items.length === 0 && (
          <Empty icon="undo" title={t('Keine früheren Versionen', 'No earlier versions')}>
            {t('In den Snapshots dieses Speicherbereichs steht kein anderer Stand der Datei.', 'The snapshots of this storage area contain no other version of the file.')}
          </Empty>
        )
      )}
      {list && list.items.length > 0 && (
        <>
          <p className="text-sm text-stone-600 dark:text-stone-400">
            {t('„Wiederherstellen“ legt den Stand als Kopie neben die Datei. Die aktuelle Datei bleibt unverändert.', '“Restore” saves the version as a copy next to the file. The current file stays unchanged.')}
          </p>
          <ul className="divide-y divide-stone-200 dark:divide-ora-purple/15">
            {list.items.map((v) => {
              const when = dateTime(v.modifiedAt, lang)
              return (
                <li key={v.snapshot} className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3">
                  <div className="min-w-0 grow basis-56">
                    <p className="font-medium">{when}</p>
                    <p className="text-xs text-stone-600 [overflow-wrap:anywhere] dark:text-stone-400">
                      {bytes(v.size, lang)} · {t('Snapshot vom', 'snapshot from')} {dateTime(v.snapshotAt, lang)}
                    </p>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <DownloadLink href={`/api/v1/files/versions/download?path=${enc(path)}&version=${enc(v.snapshot)}`} name={name} label={t(`Stand vom ${when} herunterladen`, `Download version from ${when}`)}>
                      {t('Herunterladen', 'Download')}
                    </DownloadLink>
                    <Button icon="restore" busy={busy === v.snapshot} disabled={!!busy} onClick={() => void restore(v.snapshot)} aria-label={t(`Stand vom ${when} wiederherstellen`, `Restore version from ${when}`)}>
                      {t('Wiederherstellen', 'Restore')}
                    </Button>
                  </div>
                </li>
              )
            })}
          </ul>
        </>
      )}
      {!!list?.skipped && (
        <Alert tone="warn">{t(`${list.skipped} Snapshots ließen sich nicht lesen. Es kann weitere Versionen geben.`, `${list.skipped} snapshots could not be read. There may be more versions.`)}</Alert>
      )}
      {list?.truncated && <p className="text-sm text-stone-600 dark:text-stone-400">{t('Durchsucht wurden nur die neuesten Snapshots.', 'Only the most recent snapshots were searched.')}</p>}
    </Modal>
  )
}
