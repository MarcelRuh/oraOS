import assert from 'node:assert/strict'
import { beforeEach, test } from 'node:test'
import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { registerComponents } from './components.mjs'

const store = globalThis.reportTest = {}
globalThis.location = { pathname: '/system', search: '' }
globalThis.sessionStorage = { getItem: () => JSON.stringify(store.guide) }
registerComponents({
  '/lib/useApi.ts': 'export const useApi = (p) => ({data: reportTest[p], error: "", loading: false}); export const useInterval = () => {}',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({lang: reportTest.lang, t: (de,en) => reportTest.lang === "de" ? de : en}); export const useT = () => usePrefs().t',
  '/lib/webApp.ts': 'export const useWebApp = () => "manual"',
})
const { Reports } = await import('../src/pages/Reports.tsx')
const { SetupGuide } = await import('../src/pages/SetupGuide.tsx')
const server = { name: 'Test Pi', address: '192.168.11.3:443' }
const view = (section) => {
  location.search = '?tab=reports&section=' + section
  return renderToStaticMarkup(h(Reports))
}
let report
beforeEach(() => {
  store.lang = 'de'
  report = store['/system/reports'] = {
    preferences: { revision: '1', slots: {}, servers: [server], alerts: true, weekly: false },
    limits: [], missing: [], at: 1, lastWeekly: 0, disks: [], weeklyDisks: [], space: [], coverage: [],
  }
})

test('Alle vier Berichtsbereiche stehen schmal in zwei Reihen und breit nebeneinander', () => {
  const html = view('overview')
  assert.match(html, /^<div class="[^"]*@container/)
  const [bar] = html.match(/<div[^>]*role="tablist".*?<\/div>/)
  assert.match(bar, /grid-cols-2/)
  assert.match(bar, /@lg:flex/)
  assert.equal(bar.match(/role="tab"/g).length, 4)
})

test('Bericht trennt fehlenden Messwert, knappen Platz und überfällige Sicherung', () => {
  report.space.push({ name: 'pool', free: 500, total: 1000, samples: 1 })
  report.missing.push('smart')
  assert.match(view('overview'), /Keine Prognose/)
  assert.match(view('overview'), /Nicht verfügbar.*SMART/)
  report.space[0].days = 5
  report.coverage.push({ name: 'Archiv', kind: 'folder', state: 'done' }, { name: 'Medien', kind: 'folder', state: 'late' })
  assert.match(view('overview'), /Platz wird knapp.*Voll in ca. 5 Tagen/)
  assert.match(view('coverage'), /Medien.*Überfällig.*tab=folders.*Archiv.*Lauf erfolgreich/)
  report.coverage.push({ name: 'Ubuntu', kind: 'lxc', state: 'missing' })
  assert.match(view('coverage'), /Ubuntu.*vms\?tab=lxc/)
})

test('Server mit abweichendem Zertifikat hat keine Verwaltungslinks', () => {
  store['/system/fleet'] = [{ ...server, state: 'certificate' }]
  assert.match(view('servers'), /Zertifikat prüfen/)
  assert.doesNotMatch(view('servers'), /href="https:\/\//)
  store['/system/fleet'][0] = { ...server, state: 'online', version: '0.75.0', uptime: 91 }
  assert.ok(view('servers').includes('href="https://' + server.address + '/apps?view=installed"'))
})

test('Wochenbericht bleibt vom aktuellen Plattenzustand getrennt', () => {
  const d = { id: 'id', model: 'SSD', size: 1024, serial: 'XYZ', device: '/dev/sda' }
  report.disks = [{...d, health:'ok'}]
  report.lastWeekly = 1
  report.weeklyDisks = [{...d, health:'warning'}]
  assert.match(view('drives'), /XYZ.*Gesund.*Letzter Plattenbericht.*XYZ.*Auffällig/)
})

test('Einrichtung führt in den richtigen Bereich und verwirft ungültige Schritte', () => {
  store.lang = 'en'
  for (const [profile,index,target] of [['nas',2,'/shares'],['media',2,'find=Jellyfin'],['smart',1,'find=Home%20Assistant'],['oops',50,'/storage']]) {
    store.guide = { profile,index }
    assert.ok(renderToStaticMarkup(h(SetupGuide)).includes(target))
  }
})

test('Eine Warnung öffnet genau die gemeldete Platte, mehrere die Liste der Befunde', () => {
  const d = { id: 'ata-Disk+1&2', device: '/dev/sda', health: 'warning', size: 1024 }
  report.disks = [d]
  assert.ok(view('overview').includes('href="/disks?drive=ata-Disk%2B1%262"'))
  report.disks.push({ ...d, id:'ssd2', device:'/dev/sdb', health:'failing' })
  assert.ok(view('overview').includes('href="/system?tab=reports&amp;section=drives"'))
  const drives = view('drives')
  assert.ok(drives.includes('href="/disks?drive=ata-Disk%2B1%262"'))
  assert.ok(drives.includes('href="/disks?drive=ssd2"'))
  report.disks = [{ ...d, id:'' }]
  assert.ok(view('overview').includes('href="/disks"'))
})
