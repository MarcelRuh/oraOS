// Programme, Reiter und Startmenü-Suche passen zusammen (in beiden Sprachen).
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

const { appForPath, appsFor, systemApps } = await import('../src/lib/apps.ts')
const read = (file) => readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8')

// Seiten mit Reitern. „ohne“: Reiter, die kein eigenes Suchziel brauchen.
const pages = {
  '/accounts': { file: 'Accounts', without: ['Benutzer'] },
  '/notifications': { file: 'Notifications', without: [] },
  '/storage': { file: 'Storage', without: ['Übersicht'] },
  '/system': { file: 'System', without: [] },
  '/tasks': { file: 'Tasks', without: ['Apps', 'VMs', 'LXC'] },
  '/vms': { file: 'Virtualization', without: [] },
}
const tabsOf = (file) =>
  // Nur Tab-Listen auswerten. Auch Optionsgruppen haben id und label.
  [...read(`pages/${file}.tsx`).matchAll(/(?:tabs=\{|const tabs:[^\n]*?=\s*)\[([\s\S]*?)\n\s*\]/g)]
    .flatMap(([, list]) => [...list.matchAll(/\{ id: '\w+', label: (?:t\('([^']+)', '([^']+)'\)|'([^']+)')/g)]).map((m) => [m[1] ?? m[3], m[2] ?? m[3]])
// Die Sicherung hat Bereiche mit Unterseiten. Die Suche öffnet sie über ihre Adresse (?tab=…).
const backupPages = [...read('pages/Backup.tsx').matchAll(/\{ tab: '(\w+)', label: (?:t\('([^']+)', '([^']+)'\)|'([^']+)')/g)].map((m) => ({ id: m[1], label: [m[2] ?? m[4], m[3] ?? m[4]] }))
const targets = read('components/LauncherSearch.tsx')
  .split('\n')
  .filter((line) => line.startsWith("  { app: '"))
  .map((line) => ({
    app: line.match(/app: '([^']+)'/)[1],
    label: line.match(/label: \['([^']+)', '([^']+)'\]/).slice(1),
    tab: line.match(/tab: \['([^']+)', '([^']+)'\]/)?.slice(1),
    open: line.match(/open: '(\w+)'/)?.[1],
  }))

test('Jedes Programm hat genau einen Pfad und vollständige Texte', () => {
  assert.equal(new Set(systemApps.map((a) => a.path)).size, systemApps.length)
  for (const a of systemApps) for (const key of ['de', 'en', 'descDe', 'descEn']) assert.ok(a[key], `${a.path} ${key}`)
})

test('Benutzer ohne Verwaltung sehen nur ihre Programme', () => {
  assert.deepEqual(appsFor(false).map((a) => a.path), ['/shares', '/me'])
  assert.equal(appForPath('/system', false), undefined)
  assert.equal(appForPath('/apps/123', true)?.path, '/apps')
})

test('Suchziele nennen Reiter, die es auf der Seite gibt', () => {
  for (const x of targets) {
    assert.ok(appForPath(x.app, true), x.app)
    if (x.tab && x.app !== '/backup') assert.ok(tabsOf(pages[x.app].file).some((tab) => tab.join() === x.tab.join()), `${x.app}: ${x.tab}`)
  }
  for (const lang of [0, 1]) {
    const names = targets.map((x) => x.app + x.label[lang])
    assert.equal(new Set(names).size, names.length)
  }
})

test('Jeder Reiter ist über die Suche erreichbar', () => {
  for (const [app, { file, without }] of Object.entries(pages)) {
    const tabs = tabsOf(file)
    assert.ok(tabs.length > 1, file)
    for (const tab of tabs) {
      const found = targets.some((x) => x.app === app && x.tab?.join() === tab.join())
      assert.equal(found, !without.includes(tab[0]), `${app}: ${tab}`)
    }
  }
})

test('Jede Unterseite der Sicherung ist über die Suche direkt erreichbar', () => {
  assert.equal(backupPages.length, 10)
  const found = targets.filter((x) => x.app === '/backup')
  for (const x of found) assert.ok(backupPages.some((p) => p.id === x.open), `${x.label[0]}: ${x.open}`)
  for (const p of backupPages) assert.ok(found.some((x) => x.open === p.id), p.id)
})
