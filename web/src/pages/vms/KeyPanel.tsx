// Tasten für die Konsole: für Handys ohne Tastatur und für Kombinationen, die
// der Browser selbst abfängt. Text wird Zeichen für Zeichen getippt.
import { useEffect, useRef, useState, type FormEvent, type RefObject } from 'react'
import type RFB from '@novnc/novnc'
import { usePrefs } from '../../lib/prefs'
import { Button, Input, Select } from '../../components/ui'
import { fKey, KEYS, press, strokesFor, type Layout, type Mods } from './keymap'

const PAUSE = 25 // ms zwischen zwei Zeichen, sonst verschluckt ein träger Gast Tasten
const wait = (ms: number) => new Promise((done) => window.setTimeout(done, ms))

export function KeyPanel({ rfb, connected, layout, onLayout }: { rfb: RefObject<RFB | null>; connected: boolean; layout: Layout; onLayout: (l: Layout) => void }) {
  const { t } = usePrefs()
  const [mods, setMods] = useState<Mods>({ ctrl: false, alt: false })
  const [text, setText] = useState('')
  const [typing, setTyping] = useState(false)
  const [note, setNote] = useState({ error: false, text: '' })
  const alive = useRef(false)
  const busy = useRef(false)

  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
    }
  }, [])

  const key = (s: Parameters<typeof press>[1]) => {
    if (!rfb.current || busy.current) return
    press(rfb.current, s, mods)
    setMods({ ctrl: false, alt: false })
  }

  const type = async (enter: boolean) => {
    if (busy.current || (!text && !enter)) return
    const missing = [...new Set([...text].filter((c) => !strokesFor(c, layout)))]
    if (missing.length) {
      setNote({
        error: true,
        text: t(`Mit dieser Tastaturbelegung nicht tippbar: ${missing.join(' ')}`, `Cannot be typed with this keyboard layout: ${missing.join(' ')}`),
      })
      return
    }
    busy.current = true
    setTyping(true)
    setNote({ error: false, text: '' })
    const strokes = [...text].flatMap((c) => strokesFor(c, layout) ?? [])
    if (enter) strokes.push(KEYS.enter)
    let sent = 0
    for (const s of strokes) {
      if (!alive.current || !rfb.current) break
      press(rfb.current, s, mods)
      sent++
      await wait(PAUSE)
    }
    busy.current = false
    if (!alive.current) return
    setTyping(false)
    setMods({ ctrl: false, alt: false })
    if (sent === strokes.length) {
      setText('')
      setNote({ error: false, text: t('Gesendet.', 'Sent.') })
    } else setNote({ error: true, text: t('Die Verbindung wurde getrennt. Der Text ist nur teilweise angekommen.', 'The connection was lost. Only part of the text arrived.') })
  }

  const submit = (e: FormEvent) => {
    e.preventDefault()
    void type(true)
  }
  const off = !connected || typing

  return (
    <div role="group" aria-label={t('Tasten senden', 'Send keys')} className="max-h-[50dvh] shrink-0 space-y-3 overflow-y-auto border-b border-ora-purple/25 bg-card px-3 py-3">
      <div className="flex flex-wrap gap-1.5 pointer-coarse:*:min-w-11">
        <Button size="sm" disabled={off} onClick={() => rfb.current?.sendCtrlAltDel()}>
          {t('Strg+Alt+Entf', 'Ctrl+Alt+Del')}
        </Button>
        <Button size="sm" disabled={off} aria-pressed={mods.ctrl} onClick={() => setMods((m) => ({ ...m, ctrl: !m.ctrl }))} className="aria-pressed:ring-2 aria-pressed:ring-brand-500">
          {t('Strg', 'Ctrl')}
        </Button>
        <Button size="sm" disabled={off} aria-pressed={mods.alt} onClick={() => setMods((m) => ({ ...m, alt: !m.alt }))} className="aria-pressed:ring-2 aria-pressed:ring-brand-500">
          Alt
        </Button>
        <Button size="sm" disabled={off} onClick={() => key(KEYS.esc)}>
          Esc
        </Button>
        <Button size="sm" disabled={off} onClick={() => key(KEYS.tab)}>
          Tab
        </Button>
        <Button size="sm" disabled={off} onClick={() => key(KEYS.enter)}>
          {t('Eingabe', 'Enter')}
        </Button>
        <Button size="sm" disabled={off} onClick={() => key(KEYS.backspace)}>
          {t('Rücktaste', 'Backspace')}
        </Button>
        <Button size="sm" disabled={off} onClick={() => key(KEYS.del)}>
          {t('Entf', 'Del')}
        </Button>
        <Button size="sm" disabled={off} aria-label={t('Pfeil links', 'Arrow left')} onClick={() => key(KEYS.left)}>
          ←
        </Button>
        <Button size="sm" disabled={off} aria-label={t('Pfeil hoch', 'Arrow up')} onClick={() => key(KEYS.up)}>
          ↑
        </Button>
        <Button size="sm" disabled={off} aria-label={t('Pfeil runter', 'Arrow down')} onClick={() => key(KEYS.down)}>
          ↓
        </Button>
        <Button size="sm" disabled={off} aria-label={t('Pfeil rechts', 'Arrow right')} onClick={() => key(KEYS.right)}>
          →
        </Button>
        {Array.from({ length: 12 }, (_, i) => (
          <Button key={i} size="sm" disabled={off} onClick={() => key(fKey(i + 1))}>
            {`F${i + 1}`}
          </Button>
        ))}
      </div>
      <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
        <div className="min-w-48 flex-1 space-y-1">
          <label htmlFor="vm-text" className="block text-xs font-medium">
            {t('Text an die VM senden', 'Send text to the VM')}
          </label>
          <Input id="vm-text" value={text} onChange={(e) => setText(e.target.value)} readOnly={typing} autoComplete="off" autoCapitalize="off" autoCorrect="off" spellCheck={false} enterKeyHint="send" aria-describedby="vm-text-note" />
        </div>
        <div className="space-y-1">
          <label htmlFor="vm-layout" className="block text-xs font-medium">
            {t('Tastatur in der VM', 'Keyboard in the VM')}
          </label>
          <Select id="vm-layout" value={layout} onChange={(e) => onLayout(e.target.value === 'us' ? 'us' : 'de')} disabled={typing}>
            <option value="de">{t('Deutsch', 'German')}</option>
            <option value="us">{t('Englisch (US)', 'English (US)')}</option>
          </Select>
        </div>
        <Button type="submit" variant="primary" busy={typing} disabled={!connected}>
          {t('Senden + Eingabe', 'Send + Enter')}
        </Button>
        <Button disabled={off || !text} onClick={() => void type(false)}>
          {t('Nur Text', 'Text only')}
        </Button>
      </form>
      <p id="vm-text-note" role="status" className={note.error ? 'text-sm font-medium text-red-300' : 'text-sm text-stone-300'}>
        {note.text}
      </p>
    </div>
  )
}
