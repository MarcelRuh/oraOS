import assert from 'node:assert/strict'
import test from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: globalThis.testLang ?? "de", t: (de, en) => (globalThis.testLang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/api/client.ts': `
    export class ApiError extends Error { constructor(status, code, message) { super(message); this.status = status; this.code = code } }
    export const api = {}; export const enc = encodeURIComponent
    export const errorText = (e) => e.message
    export const sessionEnd = () => new AbortController().signal`,
})
const { createElement: h } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { ApiError } = await import('../src/api/client.ts')
const { nameProblem, workspaceError, workspaceList, workspaceName } = await import('../src/lib/workspaces.ts')
const { WorkspaceBar } = await import('../src/pages/Workspaces.tsx')

const de = (text) => text
const en = (_, text) => text
const items = [{ id: 'default', name: '' }, { id: 'a1', name: 'Arbeit' }]
const bar = (data, editing = false) => renderToStaticMarkup(h(WorkspaceBar, { data, editing, onChange: async () => {} }))

test('Profile: Ohne eigenes Profil gilt der Standard', () => {
  assert.deepEqual(workspaceList(undefined), { active: 'default', items: [{ id: 'default', name: '' }] })
  assert.deepEqual(workspaceList({ active: '', items: [] }).active, 'default')
  assert.deepEqual([workspaceName(items[0], de), workspaceName(items[0], en), workspaceName(items[1], en)], ['Standard', 'Default', 'Arbeit'])
})

test('Profile: Namen werden vor dem Senden geprüft', () => {
  assert.equal(nameProblem(' Medien ', items, de), '')
  assert.match(nameProblem('   ', items, de), /Namen/)
  assert.match(nameProblem('arbeit', items, en), /already exists/)
  assert.match(nameProblem('standard', items, de), /gibt es schon/)
  assert.equal(nameProblem('ARBEIT', items, de, 'a1'), '')
  assert.equal(nameProblem('😀'.repeat(40), items, de), '')
  assert.match(nameProblem('x'.repeat(41), items, de), /40 Zeichen/)
})

test('Profile: Bekannte Fehler gibt es in beiden Sprachen', () => {
  assert.match(workspaceError(new ApiError(409, 'workspace_gone', 'x'), en), /no longer exists/)
  assert.match(workspaceError(new ApiError(409, 'workspace_limit', 'x'), de), /Mehr als 12/)
  assert.equal(workspaceError(new Error('Netz weg'), de), 'Netz weg')
})

test('Profile: Umschalter erscheint erst ab zwei Profilen, beim Anpassen nur die Verwaltung', () => {
  assert.equal(bar({ active: '', items: [] }), '')
  const html = bar({ active: 'a1', items })
  assert.match(html, /aria-pressed="false"[^>]*>Standard</)
  assert.match(html, /aria-pressed="true"[^>]*>Arbeit</)
  const editing = bar({ active: 'a1', items }, true)
  assert.doesNotMatch(editing, /aria-pressed/)
  assert.match(editing, /Profil: <span[^>]*>Arbeit</)
  assert.match(bar({ active: '', items: [] }, true), /Profile<\/button>/)
})
