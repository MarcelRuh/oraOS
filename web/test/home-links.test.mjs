// Links auf der Startseite: Bild direkt im Formular wählen und Links im geöffneten Ordner
// bedienen. Launchpad, Dialoge und Menü sind echt, Server und Bildverarbeitung nachgebaut.
import assert from 'node:assert/strict'
import { afterEach, beforeEach, test } from 'node:test'
import { registerComponents } from './components.mjs'
import { click, document, enter, fire, input } from './dom.mjs'

const none = 'export const AppRemoveModal = () => null, AppUsageModal = () => null, JobProgress = () => null'
registerComponents({
  '/components/AppRemove.tsx': none,
  '/components/AppUsage.tsx': none,
  '/components/JobProgress.tsx': none,
  '/lib/prefs.tsx': `
    export const useT = () => (de, en) => (globalThis.lang === 'en' ? en : de)
    export const usePrefs = () => ({ t: useT(), lang: globalThis.lang })`,
  '/lib/session.tsx': 'export const useSession = () => ({ user: { id: 1 }, isAdmin: globalThis.admin })',
  '/lib/appInstalls.ts': 'export const useAppInstalls = () => [], installStep = () => undefined',
  '/lib/homePrefs.ts': 'const prefs = { favorites: [], stats: false }; export const useHomePrefs = () => [prefs, () => {}], toggleFavorite = (f) => f',
  '/lib/useAppUsage.ts': 'export const useAppUsage = () => ({})',
  '/lib/liveStats.ts': 'export const useEnergy = () => "eco"',
})

const png = (text) => 'data:image/png;base64,' + btoa(text)
const small = (source) => 'data:image/webp;base64,' + btoa('klein ' + source.slice(-16))
const old = small(png('alt'))
const sources = [] // alles, was der Browser zum Verkleinern lädt
const warnings = [] // z. B. verschachtelte Formulare
let server, calls, hold, root, held

Object.assign(globalThis, {
  IS_REACT_ACT_ENVIRONMENT: true,
  Image: class {
    naturalWidth = 64
    naturalHeight = 64
    set src(source) {
      this.source = source
      sources.push(source)
      const done = () => (source === png('kaputt') ? this.onerror() : this.onload())
      if (held) held.push(done)
      else queueMicrotask(done)
    }
  },
  FileReader: class {
    async readAsDataURL(file) {
      this.result = `data:${file.type};base64,${btoa(await file.text())}`
      this.onload()
    }
  },
  // Wie der Server: Bilder kommen nur zurück, wenn sich welche geändert haben.
  async fetch(url, { method = 'GET', body, signal } = {}) {
    const call = `${method} ${url.replace('/api/v1/home', '')}`
    const data = body && JSON.parse(body)
    if (method !== 'GET') calls.push({ call, ...data })
    if (hold?.call === call) {
      const answer = await new Promise((resolve, reject) => {
        hold.answer = resolve
        signal?.addEventListener('abort', () => reject(signal.reason))
      })
      if (answer) return answer
    }
    if (call === 'POST /icons/fetch') return Response.json({ image: png(data.url.includes('kaputt') ? 'kaputt' : 'netz') })
    if (call === 'PUT /folders') server.folders = data.folders
    if (call === 'PUT /order') server.order = data.order
    if (call === 'PUT /links') {
      const before = JSON.stringify(server.icons)
      for (const l of server.links) if (!data.links.some((x) => x.id === l.id)) delete server.icons['link:' + l.id]
      server.links = data.links
      if (data.icon?.image) server.icons[data.icon.key] = data.icon.image
      else if (data.icon) delete server.icons[data.icon.key]
      return Response.json({ links: server.links, ...((data.icon || before !== JSON.stringify(server.icons)) && { icons: server.icons }) })
    }
    const key = url.split('/').at(-1)
    return Response.json({ [key]: server[key] })
  },
})
const create = document.createElement.bind(document)
document.createElement = (tag) => {
  if (tag !== 'canvas') return create(tag)
  let source
  return { getContext: () => ({ drawImage: (img) => { source = img.source } }), toDataURL: () => small(source) }
}
console.error = (...args) => warnings.push(args.join(' '))

const { act, createElement } = await import('react')
const { createRoot } = await import('react-dom/client')
const { setSession } = await import('../src/api/client.ts')
const { Launchpad } = await import('../src/components/Launchpad.tsx')

const settle = async () => { for (let i = 0; i < 4; i++) await new Promise((done) => setImmediate(done)) }
const run = (fn) => act(async () => { await fn(); await settle() })
const top = () => document.modals.at(-1) ?? document.body
const title = () => document.modals.at(-1)?.querySelector('h2').textContent
const label = (el) => el.getAttribute('aria-label') ?? el.textContent
// Ein offenes Menü liegt über dem Dialog, seine Einträge gehen vor.
const find = (text) => (top().querySelector('[role="menu"]') ?? top()).querySelectorAll('button, a').find((el) => label(el) === text)
const press = (text) => run(() => click(find(text) ?? assert.fail(`„${text}“ fehlt`)))
const field = (type) => top().querySelectorAll('input').filter((el) => el.type === type)
const name = () => field('text')[0]
const address = () => field('url')[0]
const imageUrl = () => field('url').at(-1)
const type = (el, value) => run(() => input(el, value))
const file = (text, mime = 'image/png') => new File([text], 'bild', { type: mime })
const choose = (f) => run(() => { const el = field('file')[0]; el.files = [f]; fire(el, 'change') })
const preview = () => top().querySelector('img')?.getAttribute('src')
const tile = (key) => document.body.querySelectorAll(`li[data-key="${key}"]`).at(-1)
const tileImage = (key) => tile(key)?.querySelector('img')?.getAttribute('src')
const menu = () => top().querySelectorAll('[role="menuitem"]').map(label)
const face = (key) => tile(key).querySelector(':scope > a, :scope > button')
const rightClick = (key) => run(() => fire(face(key), 'contextmenu', { clientX: 5, clientY: 5, pointerType: 'mouse' }))
const error = (text) => top().textContent.includes(text)

const wiki = { id: 'wiki', name: 'Wiki', url: 'https://wiki.example/' }
const router = { id: 'router', name: 'Router', url: 'http://192.168.1.1' }
const app = { id: 'x', name: 'Xeno', state: 'stopped', containers: [] }

async function open({ links = [wiki, router], icons = {}, folders = [], admin = false, apps = [] } = {}) {
  server = { links, icons: { ...icons }, folders, order: [] }
  globalThis.admin = admin
  const host = document.body.appendChild(create('div'))
  root = createRoot(host)
  const loaded = { data: { apps }, error: '', loading: false, reload: async () => {}, set() {} }
  await run(() => root.render(createElement(Launchpad, { apps: loaded })))
}
const openEdit = async () => {
  await rightClick('link:wiki')
  await press(globalThis.lang === 'en' ? 'Edit' : 'Bearbeiten')
}
const openFolder = () => run(() => click(tile('folder:f').querySelector('button')))
const keysIn = (ul) => ul.querySelectorAll(':scope > li[data-key]').map((li) => li.getAttribute('data-key'))
const folderKeys = () => keysIn(top().querySelector('ul'))
const homeKeys = () => keysIn(document.body.querySelectorAll('ul').find((ul) => !ul.closest('dialog')))
// Taste auf dem fokussierten Element, wie im Browser; true, wenn die Seite sie selbst verarbeitet hat.
const key = async (name) => {
  let used
  await run(() => { used = !fire(document.activeElement, 'keydown', { key: name }) })
  return used
}
// Reihenfolgen dürfen gebündelt gespeichert werden: alle Wartezeiten ablaufen lassen.
const wait = (t) => run(() => t.mock.timers.tick(1000))
const addButton = () => document.body.querySelectorAll('button').find((b) => /Hinzufügen|Link hinzufügen|Add/.test(label(b)))

beforeEach(() => {
  setSession({ user: { id: 1, name: 'a', role: 'user', lang: 'de' }, csrfToken: 'token' })
  globalThis.lang = 'de'
  calls = []
  hold = held = undefined
  sources.length = warnings.length = 0
})
afterEach(async () => {
  await run(() => root.unmount())
  document.body.textContent = ''
  document.active = null
  assert.deepEqual(document.modals, [])
  // Nie eine fremde Adresse im Browser, nie verschachtelte Formulare.
  assert.deepEqual(sources.filter((s) => !/^(data|blob):/.test(s)), [])
  assert.deepEqual(warnings, [])
})

test('Links zeigen auf Home und im Ordner den Namen ohne Adresszeile', async () => {
  await open({ folders: [{ id: 'f', name: 'Büro', items: ['link:router'] }] })
  for (const link of [wiki, router]) {
    if (link === router) await openFolder()
    const anchor = face('link:' + link.id)
    assert.ok(anchor.textContent.includes(link.name))
    assert.ok(!anchor.textContent.includes(new URL(link.url).host))
    assert.equal(anchor.getAttribute('href'), link.url)
    assert.ok(anchor.getAttribute('title').includes(link.url))
  }
})

test('Neuer Link: Bild aus Datei oder URL wird zusammen mit dem Link gespeichert', async () => {
  await open({ links: [wiki] })
  for (const [i, from] of ['datei', 'netz'].entries()) {
    await run(() => click(addButton()))
    assert.equal(title(), 'Link hinzufügen')
    await type(name(), 'Neu ' + from)
    await type(address(), 'neu.example')
    if (from === 'datei') await choose(file('datei'))
    else {
      await type(imageUrl(), 'https://bilder.example/logo.png')
      await run(() => enter(imageUrl()))
      assert.deepEqual(calls.splice(0), [{ call: 'POST /icons/fetch', url: 'https://bilder.example/logo.png' }], 'Enter lädt nur das Bild')
    }
    assert.equal(preview(), small(png(from)))
    await press('Speichern')
    const [{ call, links, icon }] = calls.splice(0)
    const link = links.at(-1)
    assert.equal(call, 'PUT /links')
    assert.deepEqual([links.length, link.name, link.url], [i + 2, 'Neu ' + from, 'https://neu.example'])
    assert.deepEqual(icon, { key: 'link:' + link.id, image: small(png(from)) })
    assert.equal(title(), undefined)
    assert.equal(tileImage('link:' + link.id), small(png(from)))
  }
})

test('Bearbeiten schickt ein Bild nur, wenn es sich geändert hat', async () => {
  await open({ icons: { 'link:wiki': old } })
  await openEdit()
  assert.equal(preview(), old)
  await type(name(), 'Lexikon')
  await press('Speichern')
  assert.deepEqual(calls.splice(0), [{ call: 'PUT /links', links: [{ ...wiki, name: 'Lexikon' }, router] }])
  assert.equal(tileImage('link:wiki'), old)

  await openEdit()
  await choose(file('neu'))
  await press('Speichern')
  assert.deepEqual(calls.splice(0)[0].icon, { key: 'link:wiki', image: small(png('neu')) })
  assert.equal(tileImage('link:wiki'), small(png('neu')))
})

test('Bild entfernen setzt beim Speichern auf das Standardbild zurück', async () => {
  await open({ icons: { 'link:wiki': old } })
  await openEdit()
  await press('Bild entfernen')
  assert.equal(preview(), undefined)
  assert.equal(find('Bild entfernen'), undefined)
  assert.equal(label(document.activeElement), 'Bild wählen …')
  assert.ok(error('Standardbild ausgewählt'))
  assert.deepEqual(calls, [])
  await press('Speichern')
  assert.deepEqual(calls.splice(0)[0].icon, { key: 'link:wiki', image: '' })
  assert.equal(tileImage('link:wiki'), undefined)

  // Ohne gespeichertes Bild fällt nur die neue Auswahl weg.
  await openEdit()
  await choose(file('neu'))
  await press('Bild entfernen')
  await press('Speichern')
  assert.equal('icon' in calls.splice(0)[0], false)
})

test('Abbrechen und eine fehlgeschlagene Vorschau speichern nichts', async () => {
  await open({ icons: { 'link:wiki': old } })
  await openEdit()
  await choose(file('neu'))
  await press('Abbrechen')
  await openEdit()
  assert.equal(preview(), old, 'kein Rest der letzten Auswahl')

  await choose(file('kaputt'))
  assert.ok(error('Das ist kein Bild'))
  assert.equal(preview(), old)
  await press('Schließen')
  assert.deepEqual(calls, [])

  await openEdit()
  await type(imageUrl(), 'https://bilder.example/kaputt.png')
  await press('Laden')
  assert.ok(error('Das ist kein Bild'))
  assert.equal(preview(), old)
  await type(imageUrl(), '')
  await press('Speichern')
  assert.deepEqual(calls.map((c) => [c.call, 'icon' in c]), [['POST /icons/fetch', false], ['PUT /links', false]])
  assert.equal(tileImage('link:wiki'), old)
})

test('Ein Fehler beim Speichern behält Name, Adresse und Bild', async () => {
  await open({ icons: { 'link:wiki': old } })
  await openEdit()
  await type(name(), 'Lexikon')
  await choose(file('neu'))
  hold = { call: 'PUT /links' }
  await press('Speichern')
  await press('Abbrechen')
  assert.equal(title(), 'Link bearbeiten', 'während des Speicherns bleibt das Formular offen')
  await run(() => hold.answer(Response.json({ error: { code: 'bad_request', message: 'Zu viele eigene Bilder' } }, { status: 400 })))
  assert.ok(error('Zu viele eigene Bilder'))
  assert.deepEqual([name().value, preview()], ['Lexikon', small(png('neu'))])
  assert.equal(tileImage('link:wiki'), old)
  hold = undefined
  await press('Speichern')
  assert.equal(calls.length, 2)
  assert.deepEqual(calls[1], calls[0])
  assert.equal(tileImage('link:wiki'), small(png('neu')))
})

test('Solange ein Bild lädt oder nur seine Adresse dasteht, wird nicht gespeichert', async () => {
  await open()
  await openEdit()
  await type(imageUrl(), 'https://bilder.example/logo.png')
  await press('Speichern')
  assert.ok(error('Das Bild ist noch nicht geladen.'))
  assert.deepEqual(calls, [])

  hold = { call: 'POST /icons/fetch' }
  await press('Laden')
  assert.equal(find('Speichern').disabled, true)
  await run(() => enter(name()))
  await run(() => fire(name().form, 'submit'))
  assert.deepEqual(calls.splice(0).map((c) => c.call), ['POST /icons/fetch'])
  await press('Stoppen')
  assert.equal(find('Speichern').disabled, false)
  await type(imageUrl(), '')

  held = []
  await choose(file('langsam'))
  assert.equal(find('Speichern').disabled, true)
  await run(() => held.shift()())
  await press('Speichern')
  assert.equal(calls[0].icon.image, small(png('langsam')))
})

test('Schließen bricht das Laden ab, ein spätes Bild taucht nirgends auf', async () => {
  await open()
  await openEdit()
  held = []
  await choose(file('zu spaet'))
  await press('Abbrechen')
  await openEdit()
  await run(() => held.shift()())
  assert.equal(preview(), undefined)
  assert.equal(find('Speichern').disabled, false)
  await press('Speichern')
  assert.equal('icon' in calls[0], false)
})

test('Löschen schickt kein Bild und übernimmt die aufgeräumten Bilder', async () => {
  await open({ icons: { 'link:wiki': old, 'link:router': old } })
  await rightClick('link:wiki')
  await press('Entfernen …')
  await press('Entfernen')
  assert.deepEqual(calls.splice(0), [{ call: 'PUT /links', links: [router] }])
  assert.equal(tile('link:wiki'), undefined)
  assert.equal(tileImage('link:router'), old)

  await rightClick('link:router')
  await press('Bearbeiten')
  await press('Entfernen')
  assert.deepEqual(calls, [{ call: 'PUT /links', links: [] }])
  assert.equal(tile('link:router'), undefined)
})

test('Ordner: Links haben auch ohne Adminrechte Rechtsklick und Menüknopf', async () => {
  const folders = [{ id: 'f', name: 'Büro', items: ['link:wiki', 'app:x', 'link:router'] }]
  const items = ['Öffnen', 'Bearbeiten', 'Bild ändern …', 'Verschieben', 'An den Anfang', 'Ans Ende', 'Herausnehmen', 'Entfernen …']
  await open({ folders, icons: { 'link:wiki': old } })
  await openFolder()
  assert.equal(title(), 'Büro')
  await rightClick('link:wiki')
  assert.deepEqual(menu(), items)
  await press('Bearbeiten')
  assert.equal(title(), 'Link bearbeiten')
  assert.equal(name().value, 'Wiki')
  await choose(file('neu'))
  await press('Speichern')
  assert.equal(title(), 'Büro')
  assert.equal(document.activeElement, tile('link:wiki').querySelector('a'), 'Fokus zurück auf der Kachel')
  assert.equal(tileImage('link:wiki'), small(png('neu')))

  await press('Aktionen für „Wiki“')
  assert.deepEqual(menu(), items)
  await press('Bild ändern …')
  assert.equal(title(), 'Bild für „Wiki“')
  await press('Abbrechen')
  assert.equal(label(document.activeElement), 'Aktionen für „Wiki“')
  assert.deepEqual(calls.map((c) => c.call), ['PUT /links'])

  await run(() => root.unmount())
  await open({ folders, admin: true, apps: [app] })
  await openFolder()
  assert.ok(find('Aktionen für „Xeno“'))
  await press('Aktionen für „Xeno“')
  assert.deepEqual(menu().slice(-5), ['Verschieben', 'An den Anfang', 'Ans Ende', 'Herausnehmen', 'Deinstallieren …'])
})

test('Ordner: Entfernen räumt auf, behält den Fokus und schließt den leeren Ordner', async () => {
  await open({ folders: [{ id: 'f', name: 'Büro', items: ['link:wiki', 'link:router'] }], links: [wiki, router, { id: 'rest', name: 'Rest', url: 'https://rest.example' }] })
  await openFolder()
  await rightClick('link:wiki')
  await press('Entfernen …')
  await press('Entfernen')
  assert.equal(title(), 'Büro')
  assert.deepEqual(server.folders.map((f) => f.items), [['link:router']])
  assert.equal(document.activeElement, tile('link:router').querySelector('a'))

  await press('Aktionen für „Router“')
  await press('Bearbeiten')
  await press('Entfernen')
  assert.equal(title(), undefined)
  assert.deepEqual(server.folders, [])
  assert.equal(document.activeElement, tile('link:rest').querySelector('a'))
})

test('Bildauswahl und Ordnermenü auf Englisch', async () => {
  globalThis.lang = 'en'
  await open({ icons: { 'link:wiki': old }, folders: [{ id: 'f', name: 'Office', items: ['link:wiki'] }] })
  await openFolder()
  assert.equal(find('Actions for “Wiki”').getAttribute('title'), 'Edit, change image or remove')
  await rightClick('link:wiki')
  assert.deepEqual(menu(), ['Open', 'Edit', 'Change image …', 'Move', 'Move to start', 'Move to end', 'Take out', 'Remove …'])
  await press('Edit')
  for (const text of ['Image (optional)', 'Choose image …', 'Remove image', 'Or image URL', 'Load']) assert.ok(error(text), text)
  await press('Remove image')
  assert.ok(error('Default image selected'))
  await type(imageUrl(), 'https://bilder.example/logo.png')
  await press('Save')
  assert.ok(error('The image has not been loaded yet.'))
  assert.deepEqual(calls, [])
})

// Verschieben im geöffneten Ordner. „weg“ und „fort“ kennt diese Oberfläche nicht: Ohne Adminrechte
// liefert der Server keine Apps, und auch sonst kann eine App gerade fehlen.
const nas = { id: 'nas', name: 'NAS', url: 'https://nas.example' }
const rest = { id: 'rest', name: 'Rest', url: 'https://rest.example' }
const mixed = () => ({
  links: [wiki, router, nas, rest],
  folders: [
    { id: 'g', name: 'Gast', items: ['app:fremd', 'link:rest'] },
    { id: 'f', name: 'Büro', items: ['app:weg', 'link:wiki', 'link:router', 'app:fort', 'link:nas'] },
    { id: 'h', name: 'Unsichtbar', items: ['app:geheim'] },
  ],
})
const shown = (items) => items.filter((k) => k.startsWith('link:'))
// Gespeichert ist genau diese sichtbare Reihenfolge. Nichts geht verloren, alles andere bleibt unberührt.
function savedOrder(...ids) {
  const before = mixed().folders
  assert.deepEqual([...new Set(calls.map((c) => c.call))], ['PUT /folders'], 'nur die Ordner, nie die Reihenfolge auf Home')
  assert.deepEqual(server.folders.map((f) => [f.id, f.name]), before.map((f) => [f.id, f.name]))
  const [other, f, hidden] = server.folders
  assert.deepEqual(shown(f.items), ids.map((id) => 'link:' + id))
  assert.deepEqual([...f.items].sort(), [...before[1].items].sort(), 'auch unsichtbare Apps bleiben im Ordner')
  assert.deepEqual([other, hidden], [before[0], before[2]], 'andere Ordner bleiben gleich')
  assert.deepEqual(folderKeys(), shown(f.items), 'angezeigt wie gespeichert')
}

test('Ordner: „Verschieben“ per Rechtsklick und Menüknopf, dann mit den Pfeiltasten', async (t) => {
  await open(mixed())
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const home = homeKeys()
  await openFolder()
  await rightClick('link:wiki')
  await press('Verschieben')
  assert.equal(title(), 'Büro')
  assert.ok(find('„Wiki“ herausnehmen'), 'der Ordner wird bearbeitet')
  assert.equal(document.activeElement, face('link:wiki'), 'Fokus auf der Kachel, nicht im Namensfeld')
  await wait(t)
  assert.deepEqual(calls, [], 'Verschieben allein speichert nichts')

  assert.equal(await key('ArrowRight'), true)
  await wait(t)
  savedOrder('router', 'wiki', 'nas')
  assert.equal(document.activeElement, face('link:wiki'), 'die Kachel behält den Fokus')
  await key('ArrowRight')
  await wait(t)
  savedOrder('router', 'nas', 'wiki')
  await key('ArrowLeft')
  await wait(t)
  savedOrder('router', 'wiki', 'nas')
  assert.equal(await key('a'), false, 'andere Tasten bleiben frei')
  assert.deepEqual(homeKeys(), home)
  await press('Fertig')
  await wait(t)
  assert.equal(title(), undefined)

  await openFolder()
  assert.deepEqual(folderKeys(), ['link:router', 'link:wiki', 'link:nas'])
  await press('Aktionen für „NAS“')
  await press('Verschieben')
  assert.equal(document.activeElement, face('link:nas'))
  await key('ArrowLeft')
  await wait(t)
  savedOrder('router', 'nas', 'wiki')
})

test('Ordner: Pos1, Ende und der Rand, dort wird nichts gespeichert', async (t) => {
  await open(mixed())
  t.mock.timers.enable({ apis: ['setTimeout'] })
  await openFolder()
  await rightClick('link:wiki')
  await press('Verschieben')
  for (const name of ['ArrowLeft', 'Home']) await key(name)
  await wait(t)
  assert.deepEqual(calls, [])
  await key('End')
  await wait(t)
  savedOrder('router', 'nas', 'wiki')
  calls = []
  for (const name of ['ArrowRight', 'End']) await key(name)
  await wait(t)
  assert.deepEqual(calls, [])
  await key('Home')
  await wait(t)
  savedOrder('wiki', 'router', 'nas')
  assert.equal(document.activeElement, face('link:wiki'))
})

test('Ordner: Pfeil hoch und runter richten sich nach den Spalten im Ordner, nicht auf Home', async (t) => {
  const many = ['a', 'b', 'c', 'd', 'e'].map((id) => ({ id, name: id.toUpperCase(), url: `https://${id}.example` }))
  await open({ links: [...many, wiki, router, nas, rest], folders: [{ id: 'f', name: 'Büro', items: many.map((l) => 'link:' + l.id) }] })
  t.mock.timers.enable({ apis: ['setTimeout'] })
  await openFolder()
  await rightClick('link:a')
  await press('Verschieben')
  // Zwei Spalten im Ordner; auf Home liegt alles in einer Zeile.
  for (const li of top().querySelector('ul').children) {
    const at = () => li.parentNode.children.indexOf(li)
    const box = { offsetLeft: () => (at() % 2) * 100, offsetTop: () => Math.floor(at() / 2) * 100, offsetWidth: () => 100, offsetHeight: () => 100 }
    for (const [name, get] of Object.entries(box)) Object.defineProperty(li, name, { get })
    li.getBoundingClientRect = () => ({ left: li.offsetLeft, top: li.offsetTop, right: li.offsetLeft + 100, bottom: li.offsetTop + 100, width: 100, height: 100 })
  }
  for (const [name, order] of [['ArrowDown', 'bcade'], ['ArrowRight', 'bcdae'], ['ArrowUp', 'bacde']]) {
    await key(name)
    await wait(t)
    assert.deepEqual(server.folders[0].items, [...order].map((id) => 'link:' + id), name)
    assert.deepEqual(folderKeys(), server.folders[0].items)
  }
  assert.deepEqual([...new Set(calls.map((c) => c.call))], ['PUT /folders'])
})

test('Ordner: „An den Anfang“ und „Ans Ende“ gelten im Ordner', async (t) => {
  await open(mixed())
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const home = homeKeys()
  await openFolder()
  const off = async (id) => {
    await rightClick(id)
    const out = ['An den Anfang', 'Ans Ende'].map((text) => find(text).disabled)
    await run(() => fire(document.activeElement, 'keydown', { key: 'Escape' }))
    assert.deepEqual(menu(), [])
    return out
  }
  // Maßgeblich ist, was zu sehen ist: Vor „Wiki“ liegt nur eine unsichtbare App.
  assert.deepEqual([await off('link:wiki'), await off('link:router'), await off('link:nas')], [[true, false], [false, false], [false, true]])

  await rightClick('link:router')
  await press('An den Anfang')
  await wait(t)
  savedOrder('router', 'wiki', 'nas')
  assert.equal(document.activeElement, face('link:router'))
  await press('Aktionen für „Router“')
  await press('Ans Ende')
  await wait(t)
  savedOrder('wiki', 'nas', 'router')
  assert.equal(title(), 'Büro')
  assert.deepEqual(homeKeys(), home)
})

test('Ordner: Apps lassen sich wie Links verschieben', async (t) => {
  const yes = { id: 'y', name: 'Yes', state: 'running', webUrl: 'http://yes.example', containers: [] }
  const folders = [{ id: 'f', name: 'Büro', items: ['app:x', 'link:wiki', 'app:weg', 'app:y'] }]
  await open({ folders, admin: true, apps: [app, yes] })
  t.mock.timers.enable({ apis: ['setTimeout'] })
  await openFolder()
  await rightClick('app:x')
  await press('Verschieben')
  assert.equal(document.activeElement, face('app:x'))
  await key('ArrowRight')
  await wait(t)
  assert.deepEqual(folderKeys(), ['link:wiki', 'app:x', 'app:y'])
  await press('Fertig')
  await openFolder()
  await press('Aktionen für „Yes“')
  await press('An den Anfang')
  await wait(t)
  assert.deepEqual(folderKeys(), ['app:y', 'link:wiki', 'app:x'])
  assert.deepEqual(server.folders[0].items.filter((k) => k !== 'app:weg'), folderKeys())
  assert.ok(server.folders[0].items.includes('app:weg'))
  assert.deepEqual([...new Set(calls.map((c) => c.call))], ['PUT /folders'])
})

test('Ordner: „Herausnehmen“ legt die Kachel direkt neben den Ordner', async (t) => {
  await open({ links: [wiki, router, nas, rest], folders: [{ id: 'f', name: 'Büro', items: ['link:wiki', 'link:router', 'link:nas'] }] })
  t.mock.timers.enable({ apis: ['setTimeout'] })
  assert.deepEqual(homeKeys(), ['link:rest', 'folder:f'])
  await openFolder()
  await rightClick('link:router')
  await press('Herausnehmen')
  await wait(t)
  assert.equal(title(), 'Büro')
  assert.deepEqual(folderKeys(), ['link:wiki', 'link:nas'])
  assert.deepEqual(server.folders, [{ id: 'f', name: 'Büro', items: ['link:wiki', 'link:nas'] }])
  assert.deepEqual(homeKeys(), ['link:rest', 'folder:f', 'link:router'])
  assert.deepEqual(server.order, homeKeys())
})

test('Ordner: Hineinlegen und Herausnehmen bewahren nicht sichtbare Apps und den Fokus', async (t) => {
  const hidden = { id: 'h', name: 'Gast', items: ['app:geheim'] }
  const f = { id: 'f', name: 'Büro', items: ['app:weg', 'link:wiki'] }
  await open({ links: [wiki, router], folders: [f, hidden] })
  t.mock.timers.enable({ apis: ['setTimeout'] })
  await rightClick('link:router')
  await press('In „Büro“ legen')
  await wait(t)
  assert.deepEqual(server.folders, [{ ...f, items: [...f.items, 'link:router'] }, hidden])
  await openFolder()
  await rightClick('link:router')
  await press('Herausnehmen')
  await wait(t)
  assert.deepEqual(server.folders, [f, hidden])
  assert.equal(document.activeElement, face('link:wiki'))
  await rightClick('link:wiki')
  await press('Herausnehmen')
  await wait(t)
  assert.equal(title(), undefined)
  assert.deepEqual(server.folders, [{ ...f, items: ['app:weg'] }, hidden])
  assert.deepEqual(homeKeys(), ['link:wiki', 'link:router'])
  assert.equal(document.activeElement, face('link:wiki'))
})

test('Ordner: Schnelles Verschieben endet beim letzten Stand, auch mit neuem Namen und „Fertig“', async (t) => {
  await open({ links: [wiki, router, nas], folders: [{ id: 'f', name: 'Büro', items: ['link:wiki', 'link:router', 'link:nas'] }] })
  t.mock.timers.enable({ apis: ['setTimeout'] })
  await openFolder()
  await rightClick('link:wiki')
  await press('Verschieben')
  hold = { call: 'PUT /folders' }
  await key('ArrowRight')
  await wait(t)
  const { answer } = hold
  assert.ok(answer, 'das erste Speichern läuft noch')
  hold = undefined
  await key('ArrowRight')
  await key('ArrowLeft')
  await key('ArrowRight')
  await wait(t)
  await run(() => answer())
  await wait(t)
  assert.deepEqual(server.folders, [{ id: 'f', name: 'Büro', items: ['link:router', 'link:nas', 'link:wiki'] }])

  await type(name(), 'Arbeit')
  await run(() => face('link:wiki').focus())
  await key('Home')
  await press('Fertig')
  await wait(t)
  assert.deepEqual(server.folders, [{ id: 'f', name: 'Arbeit', items: ['link:wiki', 'link:router', 'link:nas'] }])
  assert.deepEqual([...new Set(calls.map((c) => c.call))], ['PUT /folders'])
})

test('Ordner: Scheitert das Speichern, gilt wieder die Reihenfolge vom Server', async (t) => {
  await open(mixed())
  t.mock.timers.enable({ apis: ['setTimeout'] })
  await openFolder()
  await rightClick('link:wiki')
  await press('Verschieben')
  hold = { call: 'PUT /folders' }
  await key('End')
  await wait(t)
  assert.deepEqual(folderKeys(), ['link:router', 'link:nas', 'link:wiki'], 'sofort sichtbar')
  const { answer } = hold
  hold = undefined
  await run(() => answer(Response.json({ error: { code: 'internal', message: 'Speicher voll' } }, { status: 500 })))
  await wait(t)
  assert.ok(document.body.textContent.includes('Speicher voll'))
  assert.deepEqual(folderKeys(), ['link:wiki', 'link:router', 'link:nas'])
  await key('ArrowRight')
  await wait(t)
  savedOrder('router', 'wiki', 'nas')
})
