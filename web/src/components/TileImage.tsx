// Bildauswahl für Kacheln auf der Startseite: im Dialog „Bild ändern“ (App oder Link) und
// im Link-Formular. Das Bild kommt aus einer Datei oder über den Server aus dem Internet.
// Der Browser verkleinert es auf 128 px, gespeichert wird es pro Benutzer erst auf Wunsch.
import { useEffect, useId, useRef, useState } from 'react'
import { errorText, sessionEnd } from '../api/client'
import { fetchIcon, prepareIcon, setHomeIcon, useHomeIcons } from '../lib/homeIcons'
import { useT } from '../lib/prefs'
import { Icon } from './icons'
import { Button, ErrorText, Field, Input, Modal, Spinner } from './ui'

export type TileImageTarget = { key: string; name: string; fallback?: string }

type Source = { name: string; current?: string; fallback?: string; busy: boolean; removable?: boolean }

// useTileImage hält die Auswahl, ohne sie zu speichern. draft: undefined = unverändert,
// '' = Standardbild, sonst das neue Bild. fields enthält ein eigenes Formular für die
// Bild-URL und gehört deshalb neben andere Formulare, nicht hinein.
export function useTileImage({ name, current, fallback, busy, removable }: Source) {
  const t = useT()
  const input = useRef<HTMLInputElement>(null)
  const [draft, setDraft] = useState<string>()
  const [err, setErr] = useState('')
  const [url, setUrl] = useState('')
  const [work, setWork] = useState<'file' | 'url' | null>(null)
  const urlId = useId()
  const loading = work === 'url'

  // Neue Eingabe, andere Datei und Schließen brechen das laufende Laden ab.
  const job = useRef<AbortController | null>(null)
  useEffect(() => () => job.current?.abort(), [])
  const stop = () => {
    job.current?.abort()
    setWork(null)
  }
  const discard = () => {
    stop()
    setDraft(undefined)
    setErr('')
  }
  const reset = () => {
    discard()
    setUrl('')
  }
  const prepare = async (kind: 'file' | 'url', make: (signal: AbortSignal) => Promise<string>) => {
    discard()
    setWork(kind)
    const request = new AbortController()
    job.current = request
    const signal = AbortSignal.any([request.signal, sessionEnd()])
    try {
      const img = await make(signal)
      if (!signal.aborted) setDraft(img)
    } catch (e) {
      if (!signal.aborted) setErr(errorText(e))
    } finally {
      if (job.current === request && !request.signal.aborted) setWork(null)
    }
  }
  const pick = (f: File | undefined) => {
    if (!f) return
    setUrl('')
    void prepare('file', () => prepareIcon(f, t))
  }
  const fetchUrl = () => {
    if (busy || loading || !url.trim()) return
    void prepare('url', (signal) => fetchIcon(url, t, signal))
  }

  const letter = name.trim().slice(0, 1).toUpperCase()
  const own = draft ?? current
  const shown = own || fallback
  const fields = (
    <>
      <div className="flex flex-col items-center gap-4 sm:flex-row sm:items-center">
        <span className="grid size-24 shrink-0 place-items-center rounded-[22%] bg-white p-3 shadow-[0_8px_20px_-10px_rgb(40_20_80/0.5)] ring-1 ring-stone-900/10 dark:bg-[#14141f] dark:ring-ora-purple/30">
          {loading ? (
            <Spinner className="size-8 text-brand-500" />
          ) : shown ? (
            <img src={shown} alt={t('Vorschau', 'Preview')} className="size-full object-contain" />
          ) : letter ? (
            <span className="font-display text-4xl font-bold text-brand-500">{letter}</span>
          ) : (
            <Icon name="image" className="size-9 text-brand-500" />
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
          <div className="flex flex-wrap justify-center gap-2 sm:justify-start">
            <Button icon="image" disabled={busy} onClick={() => input.current?.click()}>
              {t('Bild wählen …', 'Choose image …')}
            </Button>
            {removable && own && (
              <Button
                variant="ghost"
                icon="trash"
                disabled={busy}
                onClick={(e) => {
                  // Der Knopf verschwindet gleich, der Fokus soll im Formular bleiben.
                  ;(e.currentTarget.previousElementSibling as HTMLElement | null)?.focus()
                  reset()
                  if (current) setDraft('')
                }}
              >
                {t('Bild entfernen', 'Remove image')}
              </Button>
            )}
          </div>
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
                discard()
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
        {loading ? t('Bild wird geladen …', 'Loading image …') : draft ? t('Vorschau bereit', 'Preview ready') : draft === '' ? t('Standardbild ausgewählt', 'Default image selected') : ''}
      </p>
      <ErrorText error={err} reveal />
    </>
  )
  // missing: Eine Adresse ist eingetragen, ihr Bild aber (noch) nicht geladen.
  return { draft, working: work !== null, missing: !!url.trim() && !draft, fields, stop, reset, fail: setErr }
}

export function TileImageModal({ target, onClose }: { target: TileImageTarget | null; onClose: () => void }) {
  const t = useT()
  const icons = useHomeIcons()
  const [busy, setBusy] = useState(false)
  const current = target ? icons[target.key] : undefined
  const image = useTileImage({ name: target?.name ?? '', current, fallback: target?.fallback, busy })
  const close = () => {
    if (busy) return
    image.reset()
    onClose()
  }
  const save = async (img: string | null) => {
    if (!target) return
    image.stop()
    setBusy(true)
    image.fail('')
    try {
      await setHomeIcon(target.key, img)
      image.reset()
      onClose()
    } catch (e) {
      image.fail(errorText(e))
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
          {current && !image.draft && (
            <Button variant="ghost" icon="trash" className="mr-auto" disabled={busy} onClick={() => void save(null)}>
              {t('Standardbild', 'Default image')}
            </Button>
          )}
          <Button variant="ghost" disabled={busy} onClick={close}>
            {t('Abbrechen', 'Cancel')}
          </Button>
          <Button variant="primary" icon="check" busy={busy} disabled={!image.draft} onClick={() => void save(image.draft ?? null)}>
            {t('Übernehmen', 'Apply')}
          </Button>
        </>
      }
    >
      {image.fields}
    </Modal>
  )
}
