// useLongPress: gemeinsames „gedrückt halten“ für Kacheln, Dock und Startmenü.
//
//  • Bewegt sich der Finger vor Ablauf der Zeit (> 8 px), passiert nichts – die Seite
//    scrollt normal.
//  • Zeit abgelaufen und losgelassen → onLong (Kontextmenü), der folgende Klick fällt weg.
//  • Zeit abgelaufen und bewegt → onDrag (Ziehen beginnt), kein Menü. Ab da blockiert
//    ein nicht-passiver touchmove-Listener das Scrollen, bis der Finger loslässt.
//  • Maus mit onDrag: Ziehen beginnt schon bei Bewegung > 8 px, ohne vorher zu halten.
//  • Rechtsklick bzw. Kontextmenü-Taste (Maus/Tastatur) → sofort onLong. Das native
//    Kontextmenü auf Touch (Android) wird unterdrückt, damit es kein doppeltes Menü gibt.
import { useEffect, useRef, type MouseEvent, type PointerEvent } from 'react'

export type LongPressStart = {
  pointerId: number
  x0: number
  y0: number
  x: number
  y: number
}

type Opts = {
  onLong: (key: string, x: number, y: number, el: HTMLElement) => void
  onDrag?: (key: string, start: LongPressStart, el: HTMLElement) => void
  disabled?: boolean
  delay?: number
}

const SLOP = 8

// Nach dem Loslassen kommt noch ein Klick – auf Touch an der Stelle des Fingers, also
// womöglich schon auf dem frisch geöffneten Menü. Den einen Klick dokumentweit schlucken;
// der nächste Druck (oder 600 ms) hebt die Sperre auf.
function swallowNextClick() {
  const stop = (e: Event) => {
    e.preventDefault()
    e.stopPropagation()
    done()
  }
  const done = () => {
    window.clearTimeout(timer)
    document.removeEventListener('click', stop, true)
    document.removeEventListener('pointerdown', done, true)
  }
  const timer = window.setTimeout(done, 600)
  document.addEventListener('click', stop, true)
  document.addEventListener('pointerdown', done, true)
}

export function useLongPress({ onLong, onDrag, disabled = false, delay = 550 }: Opts) {
  const opts = useRef({ onLong, onDrag, disabled, delay })
  useEffect(() => {
    opts.current = { onLong, onDrag, disabled, delay }
  })
  const st = useRef({
    timer: 0,
    key: '',
    id: -1,
    x: 0,
    y: 0,
    fired: false,
    block: false,
    touch: false,
    el: null as HTMLElement | null,
  })
  const suppress = useRef(false)

  useEffect(() => {
    const s = st.current
    // Muss von Anfang an registriert sein: Chrome entscheidet beim Aufsetzen des Fingers,
    // ob touchmove blockieren darf. preventDefault nur, solange ein Druck „gezündet“ hat.
    const onMove = (e: TouchEvent) => {
      if (s.block && e.cancelable) e.preventDefault()
    }
    const onEnd = () => {
      s.block = false
    }
    document.addEventListener('touchmove', onMove, { passive: false })
    document.addEventListener('touchend', onEnd)
    document.addEventListener('touchcancel', onEnd)
    return () => {
      window.clearTimeout(s.timer)
      document.removeEventListener('touchmove', onMove)
      document.removeEventListener('touchend', onEnd)
      document.removeEventListener('touchcancel', onEnd)
    }
  }, [])

  const reset = () => {
    const s = st.current
    window.clearTimeout(s.timer)
    s.timer = 0
    s.id = -1
    s.fired = false
    s.el = null
  }

  const down = (e: PointerEvent<HTMLElement>, key: string) => {
    reset()
    const s = st.current
    s.touch = e.pointerType !== 'mouse'
    suppress.current = false
    if (opts.current.disabled || e.button !== 0 || !e.isPrimary) return
    s.key = key
    s.id = e.pointerId
    s.x = e.clientX
    s.y = e.clientY
    s.el = e.currentTarget
    s.timer = window.setTimeout(() => {
      s.timer = 0
      s.fired = true
      s.block = s.touch
      navigator.vibrate?.(10)
    }, opts.current.delay)
  }

  const move = (e: PointerEvent<HTMLElement>) => {
    const s = st.current
    if (s.id !== e.pointerId) return
    if (Math.hypot(e.clientX - s.x, e.clientY - s.y) <= SLOP) return
    // Maus: Ziehen beginnt sofort (kein Halten nötig) – Scrollen gibt es dabei nicht.
    if (!s.fired && !(!s.touch && opts.current.onDrag)) {
      reset()
      return
    }
    const el = s.el
    const start: LongPressStart = {
      pointerId: e.pointerId,
      x0: s.x,
      y0: s.y,
      x: e.clientX,
      y: e.clientY,
    }
    const key = s.key
    suppress.current = true
    reset()
    if (el && opts.current.onDrag) opts.current.onDrag(key, start, el)
    else st.current.block = false
  }

  const up = (e: PointerEvent<HTMLElement>) => {
    const s = st.current
    if (s.id !== e.pointerId) return
    const fired = s.fired
    const el = s.el
    const { key, x, y } = s
    reset()
    s.block = false
    if (fired && el) {
      suppress.current = true
      swallowNextClick()
      opts.current.onLong(key, x, y, el)
    }
  }

  const cancel = (e: PointerEvent<HTMLElement>) => {
    if (st.current.id !== e.pointerId) return
    reset()
    st.current.block = false
  }

  const context = (e: MouseEvent<HTMLElement>, key: string) => {
    e.preventDefault()
    const s = st.current
    const pt = (e.nativeEvent as { pointerType?: string }).pointerType
    // Auf Touch/Stift kommt das Menü über das eigene lange Drücken.
    if (pt === 'touch' || pt === 'pen' || (pt === undefined && s.touch && e.clientX !== 0)) return
    reset()
    if (opts.current.disabled) return
    let x = e.clientX
    let y = e.clientY
    const el = e.currentTarget
    if (x === 0 && y === 0) {
      const r = el.getBoundingClientRect()
      x = r.left + r.width / 2
      y = r.top + r.height / 2
    }
    opts.current.onLong(key, x, y, el)
  }

  const click = (e: MouseEvent<HTMLElement>) => {
    if (!suppress.current) return
    suppress.current = false
    e.preventDefault()
    e.stopPropagation()
  }

  // bind liefert die Handler für ein Element; key wird an onLong/onDrag durchgereicht.
  const bind = (key: string) => ({
    onPointerDown: (e: PointerEvent<HTMLElement>) => down(e, key),
    onPointerMove: move,
    onPointerUp: up,
    onPointerCancel: cancel,
    onContextMenu: (e: MouseEvent<HTMLElement>) => context(e, key),
    onClickCapture: click,
  })

  return { bind, reset }
}

export type LongPressBind = ReturnType<ReturnType<typeof useLongPress>['bind']>
