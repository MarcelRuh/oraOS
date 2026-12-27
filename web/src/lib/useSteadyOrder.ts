import { useEffect, useRef, useState, type FocusEvent } from 'react'
import type { S } from '../api/client'
import { steadyOrder } from './appUsageView'

// Ein ruhender Mauszeiger hält die Liste nicht dauerhaft fest.
const IDLE = 20_000

/**
 * Hält die Zeilen fest, solange der Zeiger über der Liste ist oder der Tastaturfokus
 * darin steht. Eine neue Wahl (key: Sortierung, Favoriten …) ordnet sofort neu.
 */
export function useSteadyOrder(fresh: string[], items: readonly S['AppUsage'][], key: string) {
  const [pointer, setPointer] = useState(false)
  const [focus, setFocus] = useState(false)
  const [kept, setKept] = useState({ key, ids: fresh })
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => () => clearTimeout(timer.current), [])

  const held = (pointer || focus) && kept.key === key
  const ids = held ? steadyOrder(kept.ids, fresh, items) : fresh
  if (kept.key !== key || ids.length !== kept.ids.length || ids.some((id, i) => id !== kept.ids[i])) setKept({ key, ids })

  const over = () => {
    clearTimeout(timer.current)
    timer.current = setTimeout(() => setPointer(false), IDLE)
    setPointer(true)
  }
  return {
    ids,
    handlers: {
      onPointerEnter: over,
      onPointerMove: over,
      onPointerLeave: () => {
        clearTimeout(timer.current)
        setPointer(false)
      },
      // Nur sichtbarer Fokus zählt: Nach einem Mausklick bliebe die Liste sonst stehen.
      onFocus: (e: FocusEvent) => setFocus(e.target.matches(':focus-visible')),
      onBlur: (e: FocusEvent) => {
        if (!e.currentTarget.contains(e.relatedTarget)) setFocus(false)
      },
    },
  }
}
