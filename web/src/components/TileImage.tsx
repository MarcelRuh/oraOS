// Dialog „Bild ändern“ für eine Kachel (App oder Link) auf der Startseite.
// Das gewählte Bild wird im Browser auf 128 px verkleinert und pro Benutzer gespeichert.
import { useRef, useState } from 'react'
import { errorText } from '../api/client'
import { prepareIcon, setHomeIcon, useHomeIcons } from '../lib/homeIcons'
import { useT } from '../lib/prefs'
import { Button, ErrorText, Modal } from './ui'

export type TileImageTarget = { key: string; name: string; fallback?: string }

export function TileImageModal({ target, onClose }: { target: TileImageTarget | null; onClose: () => void }) {
  const t = useT()
  const icons = useHomeIcons()
  const input = useRef<HTMLInputElement>(null)
  const [preview, setPreview] = useState<string | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  const selection = useRef(0)
  const current = target ? icons[target.key] : undefined
  const shown = preview ?? current ?? target?.fallback
  const close = () => {
    if (busy) return
    selection.current++
    setPreview(null)
    setErr('')
    onClose()
  }
  const pick = async (f: File | undefined) => {
    if (!f) return
    const id = ++selection.current
    setPreview(null)
    setErr('')
    try {
      const img = await prepareIcon(f, t)
      if (id === selection.current) setPreview(img)
    } catch (e) {
      if (id === selection.current) setErr(errorText(e))
    }
  }
  const save = async (img: string | null) => {
    if (!target) return
    selection.current++
    setBusy(true)
    setErr('')
    try {
      await setHomeIcon(target.key, img)
      setPreview(null)
      onClose()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      open={!!target}
      closeDisabled={busy}
      onClose={close}
      title={t(`Bild für „${target?.name ?? ''}“`, `Image for “${target?.name ?? ''}”`)}
      footer={
        <>
          {current && !preview && (
            <Button variant="ghost" icon="trash" className="mr-auto" disabled={busy} onClick={() => void save(null)}>
              {t('Standardbild', 'Default image')}
            </Button>
          )}
          <Button variant="ghost" disabled={busy} onClick={close}>
            {t('Abbrechen', 'Cancel')}
          </Button>
          <Button variant="primary" icon="check" busy={busy} disabled={!preview} onClick={() => void save(preview)}>
            {t('Übernehmen', 'Apply')}
          </Button>
        </>
      }
    >
      <div className="flex flex-col items-center gap-4 sm:flex-row sm:items-center">
        <span className="grid size-24 shrink-0 place-items-center rounded-[22%] bg-white p-3 shadow-[0_8px_20px_-10px_rgb(40_20_80/0.5)] ring-1 ring-stone-900/10 dark:bg-[#14141f] dark:ring-ora-purple/30">
          {shown ? (
            <img src={shown} alt={t('Vorschau', 'Preview')} className="size-full object-contain" />
          ) : (
            <span className="font-display text-4xl font-bold text-brand-500">{target?.name.slice(0, 1).toUpperCase()}</span>
          )}
        </span>
        <div className="min-w-0 space-y-2 text-center sm:text-left">
          <input
            ref={input}
            type="file"
            accept="image/png,image/jpeg,image/webp,image/gif,image/svg+xml,image/avif,image/bmp"
            className="sr-only"
            tabIndex={-1}
            aria-hidden="true"
            onChange={(e) => {
              void pick(e.target.files?.[0])
              e.target.value = ''
            }}
          />
          <Button icon="image" disabled={busy} onClick={() => input.current?.click()}>
            {t('Bild wählen …', 'Choose image …')}
          </Button>
          <p className="text-xs text-stone-500 dark:text-stone-400">
            {t(
              'PNG, JPEG, WebP oder SVG. Am besten quadratisch mit transparentem Hintergrund – es wird auf 128 px verkleinert.',
              'PNG, JPEG, WebP or SVG. Ideally square with a transparent background – it is scaled to 128 px.',
            )}
          </p>
        </div>
      </div>
      <div className="mt-3">
        <ErrorText error={err} />
      </div>
    </Modal>
  )
}
