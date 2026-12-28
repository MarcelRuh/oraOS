import { useEffect, useRef, useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { usePrefs } from '../lib/prefs'
import { reclaimable } from '../lib/backupDates'
import { bytes } from '../lib/format'
import { Button, Card, ErrorText, Toggle } from '../components/ui'
import { FolderPicker } from '../components/FolderPicker'

export function Analysis() {
  const { t, lang } = usePrefs()
  const [path, setPath] = useState('')
  const [pick, setPick] = useState(false)
  const [duplicates, setDuplicates] = useState(false)
  const [data, setData] = useState<S['FolderAnalysis']>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const active = useRef<AbortController | null>(null)
  useEffect(() => () => active.current?.abort(), [])
  const scan = async () => {
    if (active.current) return
    const ctl = new AbortController()
    active.current = ctl
    setError('')
    setBusy(true)
    setData(undefined)
    try {
      const res = await api.raw('POST', '/files/analysis', { path, duplicates }, true, ctl.signal)
      setData((await res.json()) as S['FolderAnalysis'])
    } catch (e) {
      if (!ctl.signal.aborted) setError(errorText(e))
    } finally {
      active.current = null
      setBusy(false)
    }
  }
  const chart = (title: string, rows: S['SizeEntry'][]) => (
    <Card title={title}>
      <ol className="space-y-4 text-sm">
        {rows.map((row) => (
          <li key={row.path}>
            <div className="flex justify-between gap-3">
              <span className="break-all">{row.path}</span>
              <strong className="shrink-0 tabular-nums">{bytes(row.bytes, lang)}</strong>
            </div>
            <progress aria-label={row.path} className="bar mt-1.5" value={row.bytes} max={Math.max(rows[0].bytes, 1)} />
          </li>
        ))}
      </ol>
      {!rows.length && t('Keine Einträge', 'No entries')}
    </Card>
  )
  return (
    <div className="space-y-5">
      <Card title={t('Speicheranalyse', 'Storage analysis')}>
        <div className="space-y-4">
          <div className="flex flex-wrap items-center gap-3">
            <Button icon="folder" disabled={busy} onClick={() => setPick(true)}>
              {t('Ordner wählen', 'Choose folder')}
            </Button>
            <b className="break-all">{path}</b>
          </div>
          <Toggle
            checked={duplicates}
            disabled={busy}
            onChange={(v) => {
              setDuplicates(v)
              setData(undefined)
            }}
            label={t('Gleiche Dateien suchen', 'Find duplicate files')}
            hint={t(
              'Liest bis zu 32 GiB zum Inhaltsvergleich. Hardlinks zählen nicht als Duplikate.',
              'Reads up to 32 GiB to compare file contents. Hard links are excluded from duplicates.',
            )}
          />
          <ErrorText error={error} />
          <div className="flex flex-wrap gap-2">
            <Button variant="primary" busy={busy} disabled={!path} onClick={() => void scan()}>
              {busy ? t('Wird analysiert …', 'Analyzing …') : t('Analysieren', 'Analyze')}
            </Button>
            {busy && <Button onClick={() => active.current?.abort()}>{t('Abbrechen', 'Cancel')}</Button>}
          </div>
          {data && (
            <div role="status">
              {data.count} {t('Dateien', 'files')} · {bytes(data.bytes, lang)}{' '}
              {t(
                'Dateigröße vor Kompression, inklusive Hardlinks. Ordner enthalten ihre Unterordner.',
                'logical size including hard links. Folders include their subfolders.',
              )}
            </div>
          )}
        </div>
      </Card>
      {data && (
        <>
          <div className="grid gap-5 lg:grid-cols-2">
            {chart(t('Größte Ordner', 'Largest folders'), data.folders)}
            {chart(t('Größte Dateien', 'Largest files'), data.files)}
          </div>
          {duplicates && (
            <Card title={t('Duplikate', 'Duplicates')}>
              {!!data.duplicates.length && <p className="mb-3 text-sm" role="status">
                <strong>{t('Mögliche Ersparnis', 'Potential savings')} · {bytes(reclaimable(data.duplicates), lang)}</strong>
                <span className="mt-1 block">{t('Wenn pro angezeigter Gruppe eine Datei bleibt. Kompression und Snapshots können den tatsächlichen Gewinn verringern. Es wird nichts gelöscht.', 'If one file per displayed group is kept. Compression and snapshots may reduce actual savings. No files are removed.')}</span>
              </p>}
              {data.limited && (
                <p>
                  {t('Ergebnis begrenzt. Für eine genauere Suche wähle einen Unterordner.', 'Limited results. Choose a subfolder for a more detailed search.')}
                </p>
              )}
              {data.duplicates.length === 0 && t('Keine Duplikate im geprüften Bereich.', 'No duplicates among the files checked.')}
              {data.duplicates.map((g) => (
                <div key={g.paths[0]} className="py-2 text-sm">
                  <b>
                    {g.paths.length} × {bytes(g.bytes, lang)} · {t('davon doppelt', 'redundant')} {bytes(reclaimable([g]), lang)}
                  </b>
                  {g.paths.map((p) => (
                    <div className="break-all" key={p}>
                      {p}
                    </div>
                  ))}
                </div>
              ))}
            </Card>
          )}
        </>
      )}
      {pick && (
        <FolderPicker
          value={path}
          onClose={() => setPick(false)}
          onPick={(p) => {
            setPath(p)
            setPick(false)
            setData(undefined)
            setError('')
          }}
        />
      )}
    </div>
  )
}
