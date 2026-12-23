import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { test } from 'node:test'

registerHooks({
  resolve: (name, context, next) => next(name === './events' ? './events.ts' : name, context),
})

function page({ main = '/assets/main-a.js', styles = ['/assets/start-a.css'] } = {}) {
  return {
    head: {
      querySelector: () => main ? { getAttribute: () => main } : null,
      querySelectorAll: () => styles.map((href) => ({ getAttribute: () => href })),
    },
  }
}

for (const [name, server, expected] of [
  ['Nachgeladene Fenster-Styles lösen keinen Update-Hinweis aus', {}, false],
  ['Eine fremde Anmeldeseite ist kein Update', { main: null }, false],
  ['Ein neues Hauptskript löst den Hinweis aus', { main: '/assets/main-b.js' }, true],
  ['Ein geändertes Start-Stylesheet löst den Hinweis aus', { styles: ['/assets/start-b.css'] }, true],
]) {
  test(name, async (t) => {
    const styles = ['/assets/start-a.css']
    globalThis.document = page({ styles })
    globalThis.DOMParser = class { parseFromString() { return page(server) } }
    t.after(() => {
      delete globalThis.document
      delete globalThis.DOMParser
    })
    t.mock.method(globalThis, 'fetch', async () => new Response('', { headers: { 'Content-Type': 'text/html' } }))
    const { checkUi } = await import('../src/lib/uiVersion.ts?' + encodeURIComponent(name))
    // Bei direktem Einstieg kann das erste Fenster schon vor der ersten Prüfung laden.
    styles.push('/assets/Storage-c.css')
    assert.equal(await checkUi(true), expected)
    styles.push('/assets/session-d.css')
    assert.equal(await checkUi(true), expected)
  })
}
