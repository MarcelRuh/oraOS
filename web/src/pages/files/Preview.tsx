// Vorschau einer Datei: Text, Bild, Video oder Ton. Die API entscheidet anhand des Inhalts
// und liefert nur feste Formate ohne aktive Inhalte; alles andere gibt es als Download.
import { useState, type ReactNode } from 'react'
import { enc, type S } from '../../api/client'
import { usePrefs } from '../../lib/prefs'
import { useApi } from '../../lib/useApi'
import { bytes, dateTime } from '../../lib/format'
import { Alert, Button, ErrorText, Loading, Modal } from '../../components/ui'
import { DownloadLink } from './DownloadLink'

export function PreviewDialog({ path, name, onShare, onVersions, onClose }: { path: string; name: string; onShare?: () => void; onVersions: () => void; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const preview = useApi<S['FilePreview']>('/files/preview?path=' + enc(path))
  const [broken, setBroken] = useState(false)
  const p = preview.data
  const media = '/api/v1/files/media?path=' + enc(path)
  const fail = () => setBroken(true)

  let body: ReactNode = null
  if (p && broken) {
    body = <Alert tone="info">{t('Dein Browser kann diese Datei nicht anzeigen. Lade sie herunter, um sie zu öffnen.', 'Your browser cannot show this file. Download it to open it.')}</Alert>
  } else if (p?.kind === 'text') {
    body = p.text ? (
      <pre tabIndex={0} aria-label={t('Inhalt der Datei', 'File contents')} className="scroll-thin max-h-[60dvh] overflow-auto rounded-md bg-stone-50 p-4 font-mono text-xs leading-relaxed whitespace-pre-wrap ring-1 ring-stone-200 [overflow-wrap:anywhere] dark:bg-ink/60 dark:ring-ora-purple/20">
        {p.text}
      </pre>
    ) : (
      <p className="text-sm text-stone-600 dark:text-stone-400">{t('Die Datei ist leer.', 'The file is empty.')}</p>
    )
  } else if (p?.kind === 'image') {
    body = <img src={media} alt={name} onError={fail} className="mx-auto max-h-[60dvh] max-w-full rounded-md object-contain" />
  } else if (p?.kind === 'video') {
    body = <video src={media} controls preload="metadata" aria-label={name} onError={fail} className="mx-auto max-h-[60dvh] w-full rounded-md bg-black" />
  } else if (p?.kind === 'audio') {
    body = <audio src={media} controls preload="metadata" aria-label={name} onError={fail} className="w-full" />
  } else if (p) {
    body = <Alert tone="info">{p.reason || t('Für diese Datei gibt es keine Vorschau.', 'There is no preview for this file.')}</Alert>
  }

  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={name}
      footer={
        <>
          <Button icon="undo" onClick={onVersions} className="grow sm:grow-0">
            {t('Frühere Versionen', 'Earlier versions')}
          </Button>
          {onShare && (
            <Button icon="link" onClick={onShare} className="grow sm:grow-0">
              {t('Link teilen', 'Share link')}
            </Button>
          )}
          <DownloadLink href={'/api/v1/files/download?path=' + enc(path)} name={name} primary className="grow sm:grow-0">
            {t('Herunterladen', 'Download')}
          </DownloadLink>
        </>
      }
    >
      {preview.loading && <Loading />}
      {preview.error && <ErrorText error={preview.error} />}
      {body}
      {p?.truncated && <p className="text-sm text-stone-600 dark:text-stone-400">{t('Hier steht nur der Anfang der Datei.', 'Only the beginning of the file is shown.')}</p>}
      {p && (
        <p className="text-sm text-stone-600 dark:text-stone-400">
          {bytes(p.size, lang)} · {t('geändert', 'modified')} {dateTime(p.modifiedAt, lang)}
        </p>
      )}
    </Modal>
  )
}
