// Ablauf der Rückfragen: Für „Sofort ausschalten“ und „Löschen“ holt die Vorschau
// ein kurzlebiges Token, das nur zum gezeigten Zustand passt. Schlägt die Aktion
// fehl, ist es verbraucht; dann wird gleich eine neue Vorschau geladen.
import { useRef, useState } from 'react'
import { flushSync } from 'react-dom'
import { api, enc, errorText } from '../../api/client'
import type { Vm, VmPreview } from './types'

export type AskAction = 'stop' | 'delete' | 'eject'
export type Asking = {
  vm: Vm
  action: AskAction
  phase: 'loading' | 'ready' | 'failed' | 'running'
  token: string
  message: string
  error: string
}

export function useVmConfirm({ onDone, onFailed }: { onDone: (vm: Vm, action: AskAction) => void; onFailed: () => void }) {
  const [asking, setAsking] = useState<Asking | null>(null)
  const opened = useRef(0) // jede Vorschau zählt weiter; ältere Antworten verfallen
  const executing = useRef(false)

  const load = async (vm: Vm, action: AskAction, error = '') => {
    const mine = ++opened.current
    const base = { vm, action, token: '', message: '', error }
    if (action === 'eject') {
      setAsking({ ...base, phase: 'ready' })
      return
    }
    setAsking({ ...base, phase: 'loading' })
    try {
      const p = await api.post<VmPreview>(`/vms/${enc(vm.id)}/preview`, { action })
      if (opened.current === mine) setAsking({ ...base, phase: 'ready', token: p.token, message: p.message })
    } catch (e) {
      if (opened.current === mine) setAsking({ ...base, phase: 'failed', error: errorText(e) })
    }
  }

  const close = () => {
    if (executing.current) return
    opened.current++
    setAsking(null)
  }

  const confirm = async (name: string) => {
    if (!asking || asking.phase !== 'ready' || executing.current) return
    const { vm, action, token } = asking
    executing.current = true
    setAsking({ ...asking, phase: 'running', error: '' })
    try {
      await api.post(`/vms/${enc(vm.id)}/action`, action === 'eject' ? { action } : { action, token, confirm: name })
      executing.current = false
      opened.current++
      // Erst den Dialog wirklich schließen, danach darf die Seite den Fokus setzen
      flushSync(() => setAsking(null))
      onDone(vm, action)
    } catch (e) {
      executing.current = false
      onFailed()
      await load(vm, action, errorText(e))
    }
  }

  return { asking, ask: (vm: Vm, action: AskAction) => void load(vm, action), retry: () => asking && void load(asking.vm, asking.action), close, confirm }
}
