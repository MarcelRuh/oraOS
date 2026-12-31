// Dialog „Bild ändern“ für eine Kachel (App oder Link) auf der Startseite.
// Das Bild kommt aus einer Datei oder über den Server aus dem Internet. Der Browser
// verkleinert es auf 128 px, gespeichert wird es pro Benutzer erst bei „Übernehmen“.
import { useEffect, useId, useRef, useState } from 'react'
import { errorText, sessionEnd } from '../api/client'
import { fetchIcon, prepareIcon, setHomeIcon, useHomeIcons } from '../lib/homeIcons'
import { useT } from '../lib/prefs'
import { Button, ErrorText, Field, Input, Modal, Spinner } from './ui'

export type TileImageTarget = { key: string; name: string; fallback?: string }

export function TileImageModal({ target, onClose }: { target: TileImageTarget | null; onClose: () => void }) {
  const t = useT()
  const icons = useHomeIcons()
  const input = useRef<HTMLInputElement>(null)
  const [preview, setPreview] = useState<string | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [url, setUrl] = useState('')
  const [loading, setLoading] = useState(false)
  const urlId = useId()

  // Neue Eingabe, andere Datei und Schließen brechen das laufende Laden ab.
  const job = useRef<AbortController | null>(null)
  useEffect(() => () => job.current?.abort(), [])
  const stop = () => {
    job.current?.abort()
    setLoading(false)
  }
  const reset = () => {
    stop()
    setPreview(null)
    setErr('')
  }

  const current = target ? icons[target.key] : undefined
  const shown = preview ?? current ?? target?.fallback
  const close = () => {
    if (busy) return
    reset()
    setUrl('')
    onClose()
  }
  const prepare = async (work: (signal: AbortSignal) => Promise<string>) => {
    reset()
    const request = new AbortController()
    job.current = request
    const signal = AbortSignal.any([request.signal, sessionEnd()])
    try {
      const img = await work(signal)
      if (!signal.aborted) setPreview(img)
    } catch (e) {
      if (!signal.aborted) setErr(errorText(e))
    } finally {
      if (job.current === request && !request.signal.aborted) setLoading(false)
    }
  }
  const pick = (f: File | undefined) => {
    if (!f) return
    setUrl('')
    void prepare(() => prepareIcon(f, t))
  }
  const fetchUrl = () => {
    if (busy || loading || !url.trim()) return
    void prepare((signal) => fetchIcon(url, t, signal))
    setLoading(true)
  }
  const save = async (img: string | null) => {
    if (!target) return
    stop()
    setBusy(true)
    setErr('')
    try {
      await setHomeIcon(target.key, img)
      setPreview(null)
      setUrl('')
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
          {loading ? (
            <Spinner className="size-8 text-brand-500" />
          ) : shown ? (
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
              pick(e.target.files?.[0])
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
      <form
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          fetchUrl()
        }}
      >
        <Field
          label={t('Oder Bild-URL', 'Or image URL')}
          htmlFor={urlId}
          hint={t(
            'Der Server lädt das Bild einmal über eine öffentliche HTTPS-Adresse. PNG, JPEG, WebP oder GIF bis 5 MiB.',
            'The server downloads the image once from a public HTTPS address. PNG, JPEG, WebP or GIF up to 5 MiB.',
          )}
        >
          <div className="flex flex-col gap-2 sm:flex-row">
            <Input
              id={urlId}
              type="url"
              className="min-w-0"
              placeholder="https://"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              enterKeyHint="go"
              disabled={busy}
              value={url}
              onChange={(e) => {
                reset()
                setUrl(e.target.value)
              }}
            />
            {/* Der zweite Klick eines Doppelklicks soll das Laden nicht gleich wieder stoppen. */}
            <Button
              className="shrink-0"
              icon={loading ? 'stop' : 'download'}
              disabled={busy || !url.trim()}
              onClick={(e) => {
                if (!loading) fetchUrl()
                else if (e.detail < 2) stop()
              }}
            >
              {loading ? t('Stoppen', 'Stop') : t('Laden', 'Load')}
            </Button>
          </div>
        </Field>
      </form>
      <p role="status" className="sr-only">
        {loading ? t('Bild wird geladen …', 'Loading image …') : preview ? t('Vorschau bereit', 'Preview ready') : ''}
      </p>
      <ErrorText error={err} reveal />
    </Modal>
  )
}
