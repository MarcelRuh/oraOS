// Tastendrücke für die VM. Übertragen wird die Lage der Taste (code), nicht das
// Zeichen; deshalb muss zum Senden von Text die Tastaturbelegung bekannt sein,
// die im Gast eingestellt ist.
import type RFB from '@novnc/novnc'

export type Layout = 'de' | 'us'
export type Mods = { ctrl: boolean; alt: boolean }
type Stroke = { keysym: number; code: string; shift?: boolean; altgr?: boolean }

const ROWS = [
  ['Backquote', 'Digit1', 'Digit2', 'Digit3', 'Digit4', 'Digit5', 'Digit6', 'Digit7', 'Digit8', 'Digit9', 'Digit0', 'Minus', 'Equal'],
  ['KeyQ', 'KeyW', 'KeyE', 'KeyR', 'KeyT', 'KeyY', 'KeyU', 'KeyI', 'KeyO', 'KeyP', 'BracketLeft', 'BracketRight'],
  ['KeyA', 'KeyS', 'KeyD', 'KeyF', 'KeyG', 'KeyH', 'KeyJ', 'KeyK', 'KeyL', 'Semicolon', 'Quote', 'Backslash'],
]
const LAST = ['KeyZ', 'KeyX', 'KeyC', 'KeyV', 'KeyB', 'KeyN', 'KeyM', 'Comma', 'Period', 'Slash']
const CODES: Record<Layout, string[]> = {
  us: [...ROWS.flat(), ...LAST],
  de: [...ROWS.flat(), 'IntlBackslash', ...LAST],
}
const PLAIN: Record<Layout, string> = {
  us: "`1234567890-=qwertyuiop[]asdfghjkl;'\\zxcvbnm,./",
  de: '^1234567890ß´qwertzuiopü+asdfghjklöä#<yxcvbnm,.-',
}
const SHIFTED: Record<Layout, string> = {
  us: '~!@#$%^&*()_+QWERTYUIOP{}ASDFGHJKL:"|ZXCVBNM<>?',
  de: '°!"§$%&/()=?`QWERTZUIOPÜ*ASDFGHJKLÖÄ\'>YXCVBNM;:_',
}
const ALTGR_DE: Record<string, string> = {
  '@': 'KeyQ',
  '€': 'KeyE',
  '{': 'Digit7',
  '[': 'Digit8',
  ']': 'Digit9',
  '}': 'Digit0',
  '\\': 'Minus',
  '~': 'BracketRight',
  '|': 'IntlBackslash',
  '²': 'Digit2',
  '³': 'Digit3',
  µ: 'KeyM',
}
const DEAD_DE = '^´`' // tote Tasten: erst mit der Leertaste erscheint das Zeichen

const symOf = (c: string) => {
  const cp = c.codePointAt(0) ?? 0
  return cp <= 0xff ? cp : 0x01000000 | cp
}
const SPACE: Stroke = { keysym: 0x20, code: 'Space' }

// strokesFor liefert die Tasten für ein Zeichen, null = nicht auf der Belegung.
export function strokesFor(c: string, layout: Layout): Stroke[] | null {
  if (c === ' ') return [SPACE]
  if (c === '\t') return [KEYS.tab]
  const plain = PLAIN[layout].indexOf(c)
  const shifted = SHIFTED[layout].indexOf(c)
  let s: Stroke
  if (plain >= 0) s = { keysym: symOf(c), code: CODES[layout][plain] }
  else if (shifted >= 0) s = { keysym: symOf(c), code: CODES[layout][shifted], shift: true }
  else if (layout === 'de' && c in ALTGR_DE) s = { keysym: symOf(c), code: ALTGR_DE[c], altgr: true }
  else return null
  return layout === 'de' && DEAD_DE.includes(c) ? [s, SPACE] : [s]
}

export const KEYS = {
  esc: { keysym: 0xff1b, code: 'Escape' },
  tab: { keysym: 0xff09, code: 'Tab' },
  enter: { keysym: 0xff0d, code: 'Enter' },
  backspace: { keysym: 0xff08, code: 'Backspace' },
  del: { keysym: 0xffff, code: 'Delete' },
  left: { keysym: 0xff51, code: 'ArrowLeft' },
  up: { keysym: 0xff52, code: 'ArrowUp' },
  right: { keysym: 0xff53, code: 'ArrowRight' },
  down: { keysym: 0xff54, code: 'ArrowDown' },
} satisfies Record<string, Stroke>

export const fKey = (n: number): Stroke => ({ keysym: 0xffbd + n, code: `F${n}` })

export function press(rfb: RFB, s: Stroke, mods?: Mods) {
  const held: [number, string][] = []
  if (mods?.ctrl) held.push([0xffe3, 'ControlLeft'])
  if (mods?.alt) held.push([0xffe9, 'AltLeft'])
  if (s.shift) held.push([0xffe1, 'ShiftLeft'])
  if (s.altgr) held.push([0xfe03, 'AltRight'])
  for (const [sym, code] of held) rfb.sendKey(sym, code, true)
  rfb.sendKey(s.keysym, s.code)
  for (const [sym, code] of held.reverse()) rfb.sendKey(sym, code, false)
}

const MODIFIERS = ['ControlLeft', 'ControlRight', 'ShiftLeft', 'ShiftRight', 'AltLeft', 'AltRight', 'MetaLeft', 'MetaRight']

// releaseKeys lässt gehaltene Umschalttasten los, wenn der VM-Bildschirm den
// Fokus verliert. Sonst bliebe z. B. Strg im Gast gedrückt.
export function releaseKeys(screen: HTMLElement) {
  for (const code of MODIFIERS) {
    screen.dispatchEvent(new KeyboardEvent('keyup', { code, key: code.replace(/Left|Right/, ''), bubbles: false, cancelable: true }))
  }
}
