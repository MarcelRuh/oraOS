// Anmeldung, Einrichtung und Willkommen: Der Bogen stimmt, Passwortmanager finden
// ihre Felder, und die Gestaltung hält CSP und „weniger Bewegung“ ein.
import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { beforeEach, test } from 'node:test'
import ts from 'typescript'

const stubs = {
  '/lib/useApi.ts': 'export const useApi = () => ({ data: store.zones, error: "", loading: !store.zones, reload: async () => {} }); export const useInterval = () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: store.lang, setLang() {}, wallpaper: "nebula", t: (de, en) => (store.lang === "en" ? en : de) }); export const useT = () => usePrefs().t',
  '/lib/session.tsx': 'export const useSession = () => ({ isAdmin: true })',
  '/pages/passkeys.ts': 'export const passkeySupport = () => store.support; export const supportText = () => "Grund."; export const passkeyError = () => ""; export const loginWithPasskey = async () => {}',
}
const compilerOptions = { target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.ESNext, jsx: ts.JsxEmit.ReactJSX }

registerHooks({
  resolve(name, context, next) {
    if (!name.startsWith('.') || !/\.tsx?$/.test(context.parentURL ?? '')) return next(name, context)
    if (/\.(svg|css|webp|png)$/.test(name)) return { url: 'data:text/javascript,export default ""', shortCircuit: true }
    return next(name + (existsSync(new URL(name + '.ts', context.parentURL)) ? '.ts' : '.tsx'), context)
  },
  load(url, context, next) {
    const stub = Object.keys(stubs).find((path) => url.endsWith(path))
    if (!stub && !url.endsWith('.tsx')) return next(url, context)
    const source = stub ? stubs[stub] : ts.transpileModule(readFileSync(new URL(url), 'utf8'), { compilerOptions }).outputText
    return { format: 'module', source, shortCircuit: true }
  },
})

const store = {}
Object.assign(globalThis, { store, location: { pathname: '/', search: '' } })

const { createElement } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const { Arc, LoginPage, SetupPage } = await import('../src/pages/Auth.tsx')
const { WelcomePage } = await import('../src/pages/Welcome.tsx')

const draw = (page, props = {}) => renderToStaticMarkup(createElement(page, { onDone() {}, info: { hostname: 'test-ora', timezone: 'Europe/Berlin' }, ...props }))
const all = (html, pattern) => [...html.matchAll(pattern)].map((m) => m[1])
const lit = (html) => Number(html.match(/stroke-dasharray="([\d.]+) 1000"/)?.[1] ?? 0)

beforeEach(() => Object.assign(store, { lang: 'de', support: 'ok', zones: { timezones: ['Europe/Berlin', 'UTC'] } }))

test('Bogen: Anfang, Mitte und Ende sitzen auf dem Halbkreis, Werte außerhalb werden begrenzt', () => {
  const at = (value) => {
    const html = draw(Arc, { value })
    const dot = html.match(/<circle cx="([\d.-]+)" cy="([\d.-]+)" r="5"/)
    return [lit(html), Number(dot[1]), Number(dot[2])]
  }
  assert.deepEqual(at(0), [0, 10, 200])
  assert.deepEqual(at(0.5), [500, 200, 10])
  assert.deepEqual(at(1), [1000, 390, 200])
  assert.deepEqual(at(-1), at(0))
  assert.deepEqual(at(7), at(1))
})

test('Anmeldung: Bogen folgt der Uhr, Felder für den Passwortmanager, Passkey nur wenn möglich', (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: new Date(2026, 11, 26, 18, 0) })
  const html = draw(LoginPage)
  assert.equal(lit(html), 750)
  assert.match(html, /<time [^>]*>.*18:00.*<\/time>/s)
  assert.deepEqual(all(html, /autoComplete="([^"]*)"/gi), ['username', 'current-password'])
  assert.match(html, /Mit Passkey anmelden/)
  store.support = 'address'
  assert.doesNotMatch(draw(LoginPage), /Mit Passkey anmelden/)
  assert.match(draw(LoginPage), /Mit dem Passwort kannst du dich weiterhin anmelden/)
})

test('Einrichtung: vier Felder mit passenden Kennungen, Uhr bleibt weg', () => {
  const html = draw(SetupPage)
  assert.deepEqual(all(html, /autoComplete="([^"]*)"/gi), ['one-time-code', 'username', 'new-password', 'new-password'])
  assert.equal(lit(html), 250, 'nur der vorgeschlagene Benutzername ist schon ausgefüllt')
  assert.doesNotMatch(html, /<time/)
})

test('Willkommen: Schritte sind benannt, Zeitzonen laden sichtbar', () => {
  const html = draw(WelcomePage)
  assert.equal(lit(html), 500)
  assert.match(html, /<ol [^>]*aria-label="Fortschritt"><li aria-current="step">Grundeinstellungen<\/li><li>Loslegen/)
  assert.match(html, /<main [^>]*aria-labelledby="welcome-title"/)
  assert.match(html, /<select [^>]*id="tz"/)
  store.zones = undefined
  assert.doesNotMatch(draw(WelcomePage), /<select/)
})

test('Alle Seiten: eine Überschrift, beide Sprachen, keine Inline-Stile, Bogen ist für Vorleser unsichtbar', () => {
  for (const [page, de, en] of [
    [LoginPage, 'Anmelden', 'Sign in'],
    [SetupPage, 'Willkommen bei oraOS', 'Welcome to oraOS'],
    [WelcomePage, 'Fast geschafft!', 'Almost done!'],
  ]) {
    for (const [lang, title] of [['de', de], ['en', en]]) {
      store.lang = lang
      const html = draw(page)
      assert.deepEqual(all(html, /<h1[^>]*>(.*?)<\/h1>/g), [title])
      assert.doesNotMatch(html, / style=/, 'die CSP verbietet Inline-Stile')
      assert.match(html, /<svg [^>]*class="auth-arc" aria-hidden="true"/)
    }
  }
})

test('auth.css: Bewegung nur ohne „weniger Bewegung“, nichts endlos, nichts von außen, nur .auth-*', () => {
  const css = readFileSync(new URL('../src/pages/auth.css', import.meta.url), 'utf8').replace(/\/\*.*?\*\//gs, '')
  const start = css.indexOf('@media (prefers-reduced-motion: no-preference)')
  const end = css.indexOf('\n}', start)
  const rest = css.slice(0, start) + css.slice(end)
  assert.ok(start > 0 && css.slice(start, end).includes('animation:'))
  assert.doesNotMatch(rest, /\b(animation|transition)\b/)
  assert.doesNotMatch(css, /infinite|url\(|@import/)
  for (const selector of all(css.slice(0, css.indexOf('@keyframes')), /(?:^|[{}])\s*([^{}@]+)\{/g)) {
    for (const part of selector.split(',')) assert.match(part.trim(), /^(\.dark )?\.auth-/)
  }
})
