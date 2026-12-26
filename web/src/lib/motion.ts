import { useLayoutEffect, useRef, type RefObject } from 'react'

type ElementRef = RefObject<HTMLElement | null>

// Nur das sichtbare Feedback animieren. Fokus, hidden und Navigation gelten sofort.
export function playMotion(el: HTMLElement, id: string, frames: Keyframe[], duration: number, delay = 0) {
  const doc = el.ownerDocument
  const reduce = doc.defaultView?.matchMedia?.('(prefers-reduced-motion: reduce)')
  if (!reduce?.addEventListener || reduce.matches || doc.hidden || typeof el.animate !== 'function') return

  const animation = el.animate(frames, { id, duration, delay, fill: 'backwards', easing: 'cubic-bezier(.2,.8,.2,1)' })
  const detach = () => reduce.removeEventListener('change', stop)
  const stop = () => {
    detach()
    animation.cancel()
  }
  reduce.addEventListener('change', stop)
  animation.addEventListener('finish', detach, { once: true })
  animation.addEventListener('cancel', detach, { once: true })
  return stop
}

const center = (r: DOMRect) => r.left + r.width / 2

// Der Ausgangspunkt hängt von der sichtbaren Leiste und ihrer Scrollposition ab.
// Bei nicht angehefteten Programmen auf dem Handy führt der Weg über „Mehr“.
function origin(win: HTMLElement, box: DOMRect) {
  const items = win.ownerDocument.querySelectorAll<HTMLElement>(
    '.ora-dock [aria-current="page"], .ora-tabs [aria-current="page"], .ora-tabs button[aria-haspopup="dialog"]',
  )
  for (const item of items) {
    const rect = item.getBoundingClientRect()
    if (rect.width && center(rect) >= 0 && center(rect) <= document.documentElement.clientWidth) {
      return center(rect) - center(box)
    }
  }
  return 0
}

export function useWindowMotion(ref: ElementRef, active: boolean, maxed: boolean) {
  const before = useRef<DOMRect | undefined>(undefined)
  useLayoutEffect(() => {
    const from = before.current
    before.current = undefined
    const win = ref.current
    if (!active || !win) return
    const box = win.getBoundingClientRect()
    if (!box.width || !box.height) return
    if (from) {
      const dx = center(from) - center(box)
      const dy = from.top - box.top + (from.height - box.height) / 2
      const page = win.querySelector<HTMLElement>('[data-window-page]')
      // Vollflächige Ansichten wie das Terminal nur leicht skalieren.
      const ratio = from.width / box.width
      const x = page ? ratio : Math.max(0.94, Math.min(1.06, ratio))
      const transform = `translate(${dx}px,${dy}px) scale(${x},${from.height / box.height})`
      const stop = playMotion(win, 'ora-resize', [{ transform }, { transform: 'none' }], 240)
      if (!stop || !page) return stop

      // Die zentrierte Seite bleibt beim Wachsen des Rahmens gleich breit.
      // Stützpunkte für die inverse Breite, ohne Layoutmessung pro Bild.
      const frames = Array.from({ length: 9 }, (_, i) => ({
        transform: `scaleX(${1 / (x + (1 - x) * i / 8)})`,
      }))
      const fixed = [page, ...win.querySelectorAll<HTMLElement>(':scope > header > [data-window-label]')]
      const fits = fixed.map(el => playMotion(el, 'ora-fit', frames, 240))
      return () => {
        stop()
        fits.forEach(cancel => cancel?.())
      }
    }
    const compact = box.width < 720
    const dx = origin(win, box) * (compact ? 0.1 : 0.18)
    const dy = Math.min(box.height * 0.11, compact ? 38 : 88)
    const transform = `translate(${dx}px,${dy}px) scale(${compact ? 0.94 : 0.84})`
    return playMotion(win, 'ora-open', [{ transform, opacity: 0.25 }, { transform: 'none', opacity: 1 }], compact ? 250 : 320)
  }, [ref, active, maxed])

  // Auch beim Doppelklick während des Öffnens vom gerade sichtbaren Bild ausgehen.
  return () => { before.current = ref.current?.getBoundingClientRect() }
}

// Nur die Markierung bewegt sich. Die Schaltflächen bleiben an ihrem Platz.
export function useMarkerMotion(ref: ElementRef, current?: string, selector = '[aria-current="page"], [aria-selected="true"]') {
  const previous = useRef<HTMLElement | null>(null)
  useLayoutEffect(() => {
    const bar = ref.current
    const next = bar?.querySelector<HTMLElement>(selector) ?? null
    const last = previous.current
    previous.current = next
    const marker = next?.querySelector<HTMLElement>('[data-ora-marker]')
    if (!bar || !next || !marker || !last || next === last || !bar.contains(last)) return
    const a = last.getBoundingClientRect()
    const b = next.getBoundingClientRect()
    if (!a.width || !b.width) return
    const bounds = bar.getBoundingClientRect()
    if (a.right < bounds.left || a.left > bounds.right) return
    const transform = `translateX(${center(a) - center(b)}px) scaleX(${a.width / b.width})`
    const stop = playMotion(marker, 'ora-marker', [{ transform }, { transform: 'none' }], 245)
    // Beim Minimieren ins Dock zurückkehren, ohne Fensterinhalte länger zu zeigen.
    const tile = next.getAttribute('href') === '/' && last.hasAttribute('data-running')
      ? last.querySelector<HTMLElement>('.app-tile') : null
    if (!tile) return stop
    const land = playMotion(tile, 'ora-minimize', [
      { transform: 'translateY(-38px) scale(1.36)' },
      { transform: 'none' },
    ], 300)
    return () => { stop?.(); land?.() }
  }, [ref, current, selector])
}
