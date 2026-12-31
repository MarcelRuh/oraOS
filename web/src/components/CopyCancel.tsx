// Den eigenen Kopierauftrag abbrechen: Erst die Rückfrage, dann die Anfrage an den Server.
// Wer das zeichnet, gibt die Kennung des Auftrags als key mit: Eine offene Rückfrage gilt nur für ihn.
import { useId, useRef, useState, type MouseEvent } from 'react'
import { errorText } from '../api/client'
import { useT } from '../lib/prefs'
import { Button, ErrorText, cx } from './ui'

// Ein zweiter Klick an derselben Stelle kann den neu eingeblendeten Knopf treffen.
const DOUBLE_CLICK_MS = 500

/** onCancel endet mit dem neuen Stand und scheitert, wenn der Server nicht zu erreichen war. */
export function CopyCancel({ className, onCancel }: { className?: string; onCancel: () => Promise<void> }) {
  const t = useT()
  const id = useId()
  const [step, setStep] = useState<'idle' | 'ask' | 'back'>('idle')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const sending = useRef(false)
  const opened = useRef({ at: 0, x: 0, y: 0 })

  const back = () => {
    setErr('')
    setStep('back')
  }
  const send = async (e: MouseEvent) => {
    const { at, x, y } = opened.current
    if (sending.current) return
    if (e.detail > 0 && e.timeStamp - at < DOUBLE_CLICK_MS && Math.hypot(e.clientX - x, e.clientY - y) <= 8) return
    sending.current = true
    setBusy(true)
    setErr('')
    try {
      await onCancel()
      setStep('back')
    } catch (e) {
      setErr(errorText(e))
    } finally {
      sending.current = false
      setBusy(false)
    }
  }

  if (step !== 'ask') {
    return (
      <div className={className}>
        <Button
          size="sm"
          icon="x"
          autoFocus={step === 'back'}
          onClick={(e) => {
            opened.current = { at: e.timeStamp, x: e.clientX, y: e.clientY }
            setStep('ask')
          }}
        >
          {t('Kopieren abbrechen', 'Cancel copying')}
        </Button>
      </div>
    )
  }
  return (
    <div
      role="group"
      // Ein Klick auf den Text behält den Fokus hier, sonst schließt Escape das ganze Aktivitätszentrum.
      tabIndex={-1}
      aria-labelledby={`${id}-title`}
      aria-describedby={`${id}-text`}
      className={cx('basis-full space-y-2 text-sm outline-none', className)}
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return
        // Escape schließt nur die Rückfrage, nicht auch das Aktivitätszentrum.
        e.preventDefault()
        e.stopPropagation()
        if (!busy) back()
      }}
    >
      <p id={`${id}-title`} className="font-semibold">{t('Kopieren abbrechen?', 'Cancel copying?')}</p>
      <p id={`${id}-text`} className="text-stone-700 dark:text-stone-300">
        {t(
          'Vollständig eingefügte Elemente bleiben erhalten. Am Ziel wird die unfertige Datei oder der ganze ausgewählte Ordner verworfen. Die Quelle bleibt unverändert.',
          'Completed copies stay in place. The unfinished copy of the current file or entire selected folder will be discarded. The originals stay intact.',
        )}
      </p>
      <ErrorText error={err} />
      <div className="flex flex-wrap gap-2">
        <Button size="sm" autoFocus disabled={busy} onClick={back}>{t('Weiter kopieren', 'Keep copying')}</Button>
        <Button size="sm" variant="danger" busy={busy} onClick={(e) => void send(e)}>{t('Jetzt abbrechen', 'Cancel now')}</Button>
      </div>
    </div>
  )
}
