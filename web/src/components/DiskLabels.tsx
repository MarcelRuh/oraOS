// Etiketten für Laufwerke auswählen und drucken. Der QR-Code entsteht im Browser.
import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { diskLabels, qrCode, qrPath, type DiskLabel } from '../lib/diskLabels'
import type { LookColor, Rack } from '../lib/diskMap'
import { usePrefs } from '../lib/prefs'
import { Alert, Button, Field, Modal, Select, cx } from './ui'

type Size = 'small' | 'large'

// Als Rahmen, weil Browser Hintergründe beim Drucken meist weglassen.
const edge: Record<LookColor, string> = {
  '': 'border-l-stone-300',
  violet: 'border-l-violet-500',
  blue: 'border-l-sky-500',
  teal: 'border-l-teal-500',
  rose: 'border-l-rose-500',
  sand: 'border-l-amber-500',
  slate: 'border-l-slate-500',
}

function Label({ label, size }: { label: DiskLabel; size: Size }) {
  const { path, width } = useMemo(() => {
    const grid = qrCode(label.text)
    return { path: qrPath(grid), width: grid.length + 8 }
  }, [label.text])
  const large = size === 'large'
  return (
    <div className={cx('flex break-inside-avoid items-center gap-[1.5mm] overflow-hidden rounded-[1mm] border border-l-[2mm] border-stone-300 bg-white p-[1mm] text-black', edge[label.color], large ? 'h-[36mm] w-[80mm]' : 'h-[20mm] w-[56mm]')}>
      <svg viewBox={`0 0 ${width} ${width}`} shapeRendering="crispEdges" aria-hidden="true" className={cx('shrink-0', large ? 'size-[33mm]' : 'size-[17mm]')}>
        <rect width={width} height={width} fill="#fff" />
        <path d={path} fill="#000" />
      </svg>
      <div className="min-w-0 flex-1 leading-tight">
        <p className={cx('font-semibold wrap-anywhere', large ? 'line-clamp-3 text-[13pt]' : 'line-clamp-2 text-[8pt]')}>{label.title}</p>
        <p className={cx('truncate', large ? 'text-[9pt]' : 'text-[6.5pt]')}>{label.note}</p>
        <p className={cx('font-mono', large ? 'mt-[1mm] text-[11pt]' : 'text-[8pt]')}>{label.code}</p>
      </div>
    </div>
  )
}

/** Liegt neben der Oberfläche; solange der Dialog offen ist, druckt der Browser nur diese Seite. */
function Sheet({ labels, size }: { labels: DiskLabel[]; size: Size }) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const page = ['print:h-auto!', 'print:overflow-visible!', 'print:bg-white!', 'print:bg-none!']
    const around = [document.documentElement, document.body]
    const others = [...document.body.children].filter((el) => el !== ref.current)
    around.forEach((el) => el.classList.add(...page))
    others.forEach((el) => el.classList.add('print:hidden!'))
    return () => {
      around.forEach((el) => el.classList.remove(...page))
      others.forEach((el) => el.classList.remove('print:hidden!'))
    }
  }, [])
  return createPortal(
    <div ref={ref} aria-hidden="true" data-label-sheet className="hidden bg-white print:block">
      <div className="flex flex-wrap gap-[3mm]">{labels.map((l) => <Label key={l.id} label={l} size={size} />)}</div>
    </div>,
    document.body,
  )
}

export function DiskLabels({ racks, onClose }: { racks: Rack[]; onClose: () => void }) {
  const { t, lang } = usePrefs()
  const id = useId()
  const [size, setSize] = useState<Size>('small')
  // Gemerkt wird die Abwahl: Ein neu angestecktes Laufwerk ist gleich dabei.
  const [off, setOff] = useState<string[]>([])
  const labels = diskLabels(racks, t, lang)
  const chosen = labels.filter((l) => !off.includes(l.id))
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t('Etiketten drucken', 'Print labels')}
      footer={
        <>
          <Button onClick={onClose}>{t('Schließen', 'Close')}</Button>
          <Button variant="primary" disabled={!chosen.length} onClick={() => window.print()}>
            {t(chosen.length === 1 ? '1 Etikett drucken' : `${chosen.length} Etiketten drucken`, chosen.length === 1 ? 'Print 1 label' : `Print ${chosen.length} labels`)}
          </Button>
        </>
      }
    >
      <p className="text-sm text-stone-600 dark:text-stone-300">
        {t(
          'So erkennst du ein Laufwerk auch ausgebaut wieder. Name und Farbe änderst du beim Laufwerk unter „Name und Aussehen“.',
          'So you can recognise a drive even when it is removed. Change name and colour on the drive under “Name and look”.',
        )}
      </p>
      {labels.length ? (
        <>
          <Field label={t('Größe', 'Size')} htmlFor={id + 'size'}>
            <Select id={id + 'size'} value={size} onChange={(e) => setSize(e.target.value as Size)}>
              <option value="small">{t('Klein – 56 × 20 mm', 'Small – 56 × 20 mm')}</option>
              <option value="large">{t('Groß – 80 × 36 mm', 'Large – 80 × 36 mm')}</option>
            </Select>
          </Field>
          <fieldset>
            <legend className="mb-2 text-sm font-medium">{t('Laufwerke', 'Drives')}</legend>
            <ul className="grid gap-3 sm:grid-cols-2">
              {labels.map((l) => (
                <li key={l.id} className="min-w-0">
                  <label className="flex min-h-11 cursor-pointer items-center gap-3 text-sm">
                    <input type="checkbox" className="size-5 shrink-0" checked={!off.includes(l.id)} onChange={(e) => setOff(e.target.checked ? off.filter((x) => x !== l.id) : [...off, l.id])} />
                    <span className="min-w-0 wrap-anywhere">{l.title} <span className="text-stone-600 dark:text-stone-300">({l.code})</span></span>
                  </label>
                  <div className={cx('max-w-full overflow-x-auto', off.includes(l.id) && 'opacity-40')}><Label label={l} size={size} /></div>
                </li>
              ))}
            </ul>
          </fieldset>
          <p className="text-sm text-stone-600 dark:text-stone-300">
            {t(
              'Im QR-Code stehen nur Name und Kurzkennung, keine Seriennummer und keine Adresse. Die Kurzkennung findest du auch in den Einzelheiten des Laufwerks. Drucke mit 100 % Größe.',
              'The QR code only contains the name and short ID, no serial number and no address. You also find the short ID in the drive details. Print at 100% scale.',
            )}
          </p>
        </>
      ) : (
        <Alert tone="info">{t('Kein Laufwerk hat eine feste Kennung. Ohne sie lässt sich ein Etikett nicht sicher zuordnen.', 'No drive has a permanent ID. Without one a label cannot be matched reliably.')}</Alert>
      )}
      {chosen.length > 0 && <Sheet labels={chosen} size={size} />}
    </Modal>
  )
}
