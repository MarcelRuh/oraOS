// Kleines DOM für Tests, die Komponenten mit react-dom wirklich bedienen: Ereignisse,
// Fokus, modale Dialoge und das Absenden von Formularen wie im Browser, ohne Layout.
const inert = (el) => {
  const top = document.modals.at(-1)
  return !!top && !top.contains(el)
}

class Node {
  childNodes = []
  parentNode = null
  #listeners = []
  constructor(nodeType, nodeName, ownerDocument) {
    Object.assign(this, { nodeType, nodeName, ownerDocument })
  }
  get firstChild() { return this.childNodes[0] ?? null }
  get lastChild() { return this.childNodes.at(-1) ?? null }
  get nextSibling() { return this.parentNode?.childNodes[this.parentNode.childNodes.indexOf(this) + 1] ?? null }
  get parentElement() { return this.parentNode?.nodeType === 1 ? this.parentNode : null }
  get isConnected() { return document.contains(this) }
  get textContent() { return this.nodeType === 3 ? this.nodeValue : this.childNodes.map((n) => n.textContent).join('') }
  set textContent(text) {
    if (this.nodeType === 3) { this.nodeValue = text; return }
    for (const n of [...this.childNodes]) this.removeChild(n)
    if (text) this.appendChild(this.ownerDocument.createTextNode(text))
  }
  contains(node) {
    for (let n = node; n; n = n.parentNode) if (n === this) return true
    return false
  }
  appendChild(node) { return this.insertBefore(node, null) }
  insertBefore(node, before) {
    node.parentNode?.removeChild(node)
    this.childNodes.splice(before ? this.childNodes.indexOf(before) : this.childNodes.length, 0, node)
    node.parentNode = this
    return node
  }
  removeChild(node) {
    this.childNodes.splice(this.childNodes.indexOf(node), 1)
    node.parentNode = null
    return node
  }
  addEventListener(type, fn, options) {
    const capture = options === true || !!options?.capture
    if (!this.#listeners.some((l) => l.type === type && l.fn === fn && l.capture === capture)) this.#listeners.push({ type, fn, capture })
  }
  removeEventListener(type, fn, options) {
    const capture = options === true || !!options?.capture
    this.#listeners = this.#listeners.filter((l) => l.type !== type || l.fn !== fn || l.capture !== capture)
  }
  emit(event, capture) {
    event.currentTarget = this
    for (const l of this.#listeners) if (l.type === event.type && l.capture === capture) l.fn.call(this, event)
  }
}

class Element extends Node {
  #attributes = new Map()
  style = { setProperty() {} }
  value = ''
  constructor(tag, doc) {
    super(1, tag.toUpperCase(), doc)
    this.tagName = this.nodeName
  }
  get attributes() { return [...this.#attributes].map(([name, value]) => ({ name, value })) }
  getAttribute(name) { return this.#attributes.get(name) ?? null }
  hasAttribute(name) { return this.#attributes.has(name) }
  setAttribute(name, value) { this.#attributes.set(name, String(value)) }
  removeAttribute(name) { this.#attributes.delete(name) }
  get id() { return this.getAttribute('id') ?? '' }
  get type() { return this.getAttribute('type') ?? { INPUT: 'text', BUTTON: 'submit' }[this.tagName] ?? '' }
  set type(v) { this.setAttribute('type', v) }
  get name() { return this.getAttribute('name') ?? '' }
  set name(v) { this.setAttribute('name', v) }
  get open() { return this.hasAttribute('open') }
  get disabled() { return this.hasAttribute('disabled') }
  get dataset() { return Object.fromEntries(this.attributes.filter((a) => a.name.startsWith('data-')).map((a) => [a.name.slice(5), a.value])) }
  get classList() { return { toggle() {}, add() {}, remove() {} } }
  get children() { return this.childNodes.filter((n) => n.nodeType === 1) }
  get options() { return this.querySelectorAll('option') }
  // Wie im Browser: Bei Textfeldern mit mehreren Zeilen ist der Vorgabewert der Inhalt.
  get defaultValue() { return this.tagName === 'TEXTAREA' ? this.textContent : (this.getAttribute('value') ?? '') }
  set defaultValue(v) {
    if (this.tagName === 'TEXTAREA') this.textContent = String(v)
    else this.setAttribute('value', v)
  }
  get previousElementSibling() { return this.parentElement?.children[this.parentElement.children.indexOf(this) - 1] ?? null }
  get form() {
    const id = this.getAttribute('form')
    return id ? document.getElementById(id) : this.closest('form')
  }

  // Nur, was die Oberfläche braucht: Tag, [attr], [attr="wert"], :not([attr]), „:scope > …“.
  matches(selector, scope) {
    return selector.split(',').some((raw) => {
      let s = raw.trim()
      if (s.startsWith(':scope > ')) {
        if (this.parentNode !== scope) return false
        s = s.slice(9)
      }
      const rest = s.replace(/^[a-z][a-z0-9]*|(:not\()?\[([\w-]+)(?:="([^"]*)")?\]\)?/g, (part, not, name, value) => {
        const ok = name ? (value === undefined ? this.hasAttribute(name) : this.getAttribute(name) === value) !== !!not : this.tagName.toLowerCase() === part
        return ok ? '' : '!'
      })
      if (/[^!]/.test(rest)) throw new Error('Selektor nicht nachgebaut: ' + selector)
      return rest === ''
    })
  }
  closest(selector) {
    for (let el = this; el; el = el.parentElement) if (el.matches(selector)) return el
    return null
  }
  querySelectorAll(selector, scope = this) {
    return this.children.flatMap((el) => [...(el.matches(selector, scope) ? [el] : []), ...el.querySelectorAll(selector, scope)])
  }
  querySelector(selector) { return this.querySelectorAll(selector)[0] ?? null }

  getBoundingClientRect() { return { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 } }
  scrollIntoView() {}
  select() {}
  focus() {
    const can = this.hasAttribute('tabindex') || (this.tagName === 'A' && this.hasAttribute('href')) || ['BUTTON', 'INPUT'].includes(this.tagName)
    if (can && !this.disabled && this.isConnected && !inert(this)) document.active = this
  }
  showModal() {
    if (this.open) throw new Error('Der Dialog ist schon offen.')
    this.setAttribute('open', '')
    this.before = document.activeElement
    document.modals.push(this)
    this.querySelectorAll('button, input, a').find((el) => !el.disabled)?.focus()
  }
  close() {
    if (!this.open) return
    this.removeAttribute('open')
    document.modals = document.modals.filter((d) => d !== this)
    this.before?.focus()
    queueMicrotask(() => fire(this, 'close', { bubbles: false }))
  }
}

class Document extends Node {
  oninput = null
  visibilityState = 'visible'
  modals = []
  active = null
  constructor() {
    super(9, '#document', null)
    this.documentElement = this.appendChild(this.createElement('html'))
    this.body = this.documentElement.appendChild(this.createElement('body'))
  }
  // Mit seiner Kachel oder seinem Knopf verschwindet auch der Fokus.
  get activeElement() { return this.active?.isConnected && !inert(this.active) ? this.active : this.body }
  get defaultView() { return globalThis }
  createElement(tag) { return new Element(tag, this) }
  createElementNS(_, tag) { return new Element(tag, this) }
  createTextNode(text) { return Object.assign(new Node(3, '#text', this), { nodeValue: String(text) }) }
  // React gleicht darüber Auswahlfelder mit demselben Namen ab.
  querySelectorAll(selector) { return this.documentElement.querySelectorAll(selector) }
  getElementById(id) { return this.documentElement.querySelectorAll(`[id="${id}"]`)[0] ?? null }
}

export const document = new Document()
const view = new Node(0, '#window', document)
Object.assign(globalThis, {
  window: globalThis,
  document,
  Element,
  HTMLElement: Element,
  HTMLIFrameElement: class {},
  innerHeight: 800,
  requestAnimationFrame: (fn) => setTimeout(fn),
  cancelAnimationFrame: clearTimeout,
  addEventListener: view.addEventListener.bind(view),
  removeEventListener: view.removeEventListener.bind(view),
})

// fire schickt ein Ereignis wie der Browser erst nach unten, dann nach oben.
export function fire(target, type, { bubbles = true, ...init } = {}) {
  let stopped = false
  const event = {
    type, target, bubbles, cancelable: true, defaultPrevented: false, timeStamp: performance.now(), ...init,
    preventDefault() { this.defaultPrevented = true },
    stopPropagation() { stopped = true },
  }
  const path = []
  for (let n = target; n; n = n.parentNode) path.push(n)
  for (const n of [...path].reverse()) if (!stopped) n.emit(event, true)
  for (const n of bubbles ? path : [target]) if (!stopped) n.emit(event, false)
  return !event.defaultPrevented
}

// Hinter einem offenen Dialog und auf gesperrten Knöpfen kommt kein Klick an.
export function click(el) {
  if (inert(el)) throw new Error('Das Element liegt hinter einem Dialog.')
  if (el.disabled) return
  el.focus()
  if (fire(el, 'click', { detail: 1, button: 0 }) && el.type === 'submit' && el.form) fire(el.form, 'submit')
}

// Enter im Feld klickt den Absenden-Knopf; ist er gesperrt, passiert nichts.
export function enter(input) {
  const { form } = input
  const submit = document.documentElement.querySelectorAll('button').find((b) => b.type === 'submit' && b.form === form)
  if (submit) click(submit)
  else fire(form, 'submit')
}

export function input(el, value) {
  if (el.disabled) throw new Error('Das Feld ist gesperrt.')
  el.focus()
  el.value = value
  fire(el, 'input')
}
