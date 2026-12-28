import assert from 'node:assert/strict'
import { readFileSync, readdirSync } from 'node:fs'
import test from 'node:test'
import { cpuUsage, percent, percentSign } from '../src/lib/format.ts'

const src = new URL('../src/', import.meta.url)
const read = (f) => readFileSync(new URL(f, src), 'utf8')

test('Prozentwerte: Deutsch mit Abstand, Englisch ohne', () => {
  assert.match(percent(80, 'de'), /^80\s%$/)
  assert.equal(percent(80, 'en'), '80%')
  assert.match(cpuUsage(0.05, 'de'), /^< 0,1\s%$/)
  assert.equal(cpuUsage(0.05, 'en'), '< 0.1%')
  assert.equal(cpuUsage(undefined, 'en'), '–')
  assert.equal(percentSign('en'), '%')
})

test('Lesbarkeit: keine Schrift unter 11 px, kein zu helles Rot auf Weiß', () => {
  for (const e of readdirSync(src, { recursive: true, withFileTypes: true })) {
    if (!e.name.endsWith('.tsx')) continue
    const s = readFileSync(`${e.parentPath}/${e.name}`, 'utf8')
    for (const [cls, n, unit] of s.matchAll(/text-\[([\d.]+)(rem|px)\]/g)) {
      assert.ok(Number(n) * (unit === 'rem' ? 16 : 1) >= 11, `${e.name}: ${cls}`)
    }
    assert.doesNotMatch(s, /(?<![\w-])text-red-600(?![\w/])/, e.name)
  }
})

test('Kontrastmodus und reduzierte Bewegung sind berücksichtigt', () => {
  const css = read('index.css')
  assert.match(css, /@media \(forced-colors: active\)/)
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)/)
})

test('Installer und Weboberfläche berücksichtigen Displayränder und beide Farbschemata', () => {
  for (const page of ['../index.html', '../installer.html']) {
    const html = read(page)
    assert.match(html, /name="viewport"[^>]+viewport-fit=cover/)
    for (const theme of ['dark', 'light']) {
      assert.ok(html.includes('name="theme-color" media="(prefers-color-scheme: ' + theme + ')"'))
    }
  }
})
