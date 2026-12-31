import { useRef, useState, type MouseEvent, type RefObject } from 'react'
import type { S } from '../../api/client'
import { canCopy } from '../../lib/fileClipboard'
import { useSelectionBox } from './useSelectionBox'

type Entry = S['FileEntry']
type Click = MouseEvent<HTMLElement>
type Options = {
  scroller: RefObject<HTMLDivElement | null>
  enabled: boolean
  grid: boolean
  entries: Entry[]
  marking: boolean
  onActions: (entry: Entry, multiple: boolean) => void
}

const opener = (row: HTMLElement) => row.querySelector<HTMLElement>('[data-open]')

// Die primäre Fläche und freie Teile der Zeile gehören zur Auswahl.
// Kästchen, Stern und weitere Aktionen reagieren weiterhin sofort.
const accessory = (target: EventTarget) =>
  (target as Element).closest('label, input, button:not([data-open]), a:not([data-open])')

export function useEntrySelection({ scroller, enabled, grid, entries, marking, onActions }: Options) {
  const [marks, setMarks] = useState<ReadonlySet<string>>(new Set())
  const [anchor, setAnchor] = useState('')
  const pointer = useRef('')
  const reset = (next: ReadonlySet<string> = new Set()) => {
    setMarks(next)
    setAnchor('')
  }
  const startBox = useSelectionBox({ scroller, enabled: enabled && entries.length > 0, marks, onSelect: reset })

  // Der Anfang einer Reihe bleibt beim Verkürzen und beim Richtungswechsel
  // stehen. Ausschlaggebend ist genau die sichtbare, sortierte Reihenfolge.
  const choose = (name: string, range: boolean, add: boolean, fallback = '') => {
    const next = new Set(add ? marks : [])
    const from = range ? entries.findIndex((e) => e.name === (anchor || fallback)) : -1
    if (from >= 0) {
      const to = entries.findIndex((e) => e.name === name)
      for (let i = Math.min(from, to); i <= Math.max(from, to); i++) {
        if (canCopy(entries[i])) next.add(entries[i].name)
      }
      setAnchor(entries[from].name)
    } else {
      setAnchor(name)
      if (entries.some((item) => item.name === name && canCopy(item)) && !next.delete(name)) next.add(name)
    }
    setMarks(next)
  }

  const bindings = (entry: Entry) => {
    const selectable = canCopy(entry)
    const onClickCapture = (e: Click) => {
      // Tastatur, Assistenztechnik und Touch aktivieren den echten Link bzw. Knopf.
      if (!e.detail || e.button !== 0 || e.altKey || accessory(e.target)) return
      const device = (e.nativeEvent as PointerEvent).pointerType || pointer.current
      if (device === 'touch' || device === 'pen') return
      e.preventDefault()
      e.stopPropagation()
      opener(e.currentTarget)?.focus({ preventScroll: true })
      if (e.detail > 1) return
      if (selectable) choose(entry.name, e.shiftKey, e.ctrlKey || e.metaKey || marking)
      else if (!e.ctrlKey && !e.metaKey && !e.shiftKey) reset()
    }
    const onDoubleClick = (e: Click) => {
      if (marking || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey || accessory(e.target)) return
      if (pointer.current === 'touch' || pointer.current === 'pen') return
      e.preventDefault()
      opener(e.currentTarget)?.click()
    }
    const onContextMenu = (e: Click) => {
      if (accessory(e.target) || (entry.protected && entry.kind === 'other')) return
      e.preventDefault()
      e.stopPropagation()
      opener(e.currentTarget)?.focus({ preventScroll: true })
      if (!marks.has(entry.name)) {
        if (selectable) choose(entry.name, false, false)
        else reset()
      }
      onActions(entry, marks.has(entry.name) && marks.size > 1)
    }
    return {
      draggable: selectable && !marking,
      'data-selectable': selectable || undefined,
      'data-marked': marks.has(entry.name) || undefined,
      onClickCapture, onDoubleClick, onContextMenu,
    }
  }

  const navigate = (e: KeyboardEvent, focused: string | undefined) => {
    if (!entries.length || e.altKey) return false
    const index = entries.findIndex((entry) => entry.name === (focused || anchor))
    const add = e.ctrlKey || e.metaKey
    if (e.key === ' ') {
      if (index < 0 || !canCopy(entries[index])) return false
      if (!e.repeat) choose(entries[index].name, e.shiftKey, !e.shiftKey || add)
      return true
    }
    let next: number
    if (e.key === 'Home') next = 0
    else if (e.key === 'End') next = entries.length - 1
    else if (e.key === 'ArrowUp' || e.key === 'ArrowDown' || e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      const vertical = e.key === 'ArrowUp' || e.key === 'ArrowDown'
      const tiles = vertical && grid && scroller.current?.querySelector('ul')
      const step = tiles ? getComputedStyle(tiles).gridTemplateColumns.split(' ').length : 1
      const forward = e.key === 'ArrowRight' || e.key === 'ArrowDown'
      next = index < 0 ? (forward ? 0 : entries.length - 1) : index + (forward ? step : -step)
      next = Math.max(0, Math.min(next, entries.length - 1))
    } else return false
    const item = entries[next]
    // Direkte Kinder statt Selektor mit Dateinamen. Auch geschützte Ordner
    // bleiben per Tastatur erreichbar, obwohl sie nicht kopiert werden können.
    const rows = scroller.current?.querySelector('tbody, ul')
    const row = rows?.children[next] as HTMLElement | undefined
    if (row) opener(row)?.focus()
    if (e.shiftKey || !add) {
      if (canCopy(item) || (e.shiftKey && (anchor || focused))) choose(item.name, e.shiftKey, add, focused)
      else reset()
    }
    return true
  }
  return {
    marks, reset, bindings, navigate,
    mark: (name: string, shift = false) => choose(name, shift, !shift),
    pointerDown: (e: React.PointerEvent<HTMLDivElement>) => {
      pointer.current = e.pointerType
      startBox(e)
    },
  }
}

export type EntryBindings = ReturnType<typeof useEntrySelection>['bindings']
