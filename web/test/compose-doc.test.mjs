// Compose-Dateien eigener Apps: Ordner, Ports und Variablen lesen und ändern,
// ohne den Rest der Datei anzutasten.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { registerComponents } from './components.mjs'

registerComponents({
  '/lib/useApi.ts': 'export const useApi = () => ({ data: undefined })',
  '/lib/prefs.tsx': 'export const usePrefs = () => ({ lang: "de", t: (de) => de }); export const useT = () => usePrefs().t',
})
const { composeErrors, readCompose, writeCompose } = await import('../src/pages/apps/composeDoc.ts')
const t = (de) => de

// change bekommt die Zeilen der Datei und ändert sie direkt.
function edit(text, change) {
  const { error, services } = readCompose(text)
  assert.equal(error, '')
  const rows = structuredClone(services)
  change(rows)
  return writeCompose(text, rows)
}
// Erwartet genau diese Zeilen-Ersetzungen und sonst keinen Unterschied.
function expect(text, change, ...swaps) {
  let want = text
  for (const [from, to] of swaps) {
    assert.equal(want.split(from).length, 2, `kommt genau einmal vor: ${from}`)
    want = want.replace(from, () => to)
  }
  assert.equal(edit(text, change), want)
}
const row = (more) => ({ id: 'n1', folder: '/DATA/Neu', path: '/neu', readOnly: false, ...more })
const env = (key, value, id = 'n1') => ({ id, key, value, catalog: false, locked: false })

const STACK = `# Mein Stapel
name: medien   # Projektname
x-log: &log
  logging: { driver: json-file }

services:
  sonarr:
    image: lscr.io/linuxserver/sonarr:latest # fest
    container_name: sonarr
    user: "\${PUID}:\${PGID}"
    environment:
      - PUID=\${PUID}   # wie der Rest
      - 'TZ=\${TZ}'
      - UMASK=002
      - TOKEN
    volumes:
      # Einstellungen
      - ./config:/config
      - "/DATA/Media/TV:/tv:ro,z"   # Serien
      - downloads:/downloads
      - type: bind
        source: /DATA/Extra
        target: /extra
        bind:
          create_host_path: true
      - type: tmpfs
        target: /tmp/cache
    ports:
      - 8989:8989
      - "127.0.0.1:9000:9000/tcp"
      - 3000-3005:3000-3005
      - target: 53
        published: "5353"
        protocol: udp
        mode: host
    secrets:
      - source: key
        mode: 0440
    <<: *log
    restart: unless-stopped

  db: # Datenbank
    image: postgres:16
    environment:
      POSTGRES_DB: app
      POSTGRES_PASSWORD: 'ge"heim'
      LEER:
      SQL: |
        select 1
    volumes: [ db:/var/lib/postgresql/data, "./init:/docker-entrypoint-initdb.d:ro" ]

volumes:
  db:
  downloads:
    external: true
`

test('liest alle Dienste und nennt, was nur in der Datei änderbar ist', () => {
  const { services: [sonarr, db], volumes } = readCompose(STACK)
  assert.deepEqual(volumes, ['db', 'downloads'])
  assert.deepEqual(sonarr.folders.map((f) => [f.folder, f.path, f.readOnly]), [['./config', '/config', false], ['/DATA/Media/TV', '/tv', true], ['downloads', '/downloads', false], ['/DATA/Extra', '/extra', false]])
  assert.deepEqual(sonarr.ports.map((p) => [p.ip, p.host, p.container, p.protocol]), [[undefined, '8989', '8989', 'tcp'], ['127.0.0.1', '9000', '9000', 'tcp'], [undefined, '5353', '53', 'udp']])
  assert.deepEqual(sonarr.vars.map((v) => [v.key, v.value, !!v.inherit]), [['PUID', '${PUID}', false], ['TZ', '${TZ}', false], ['UMASK', '002', false], ['TOKEN', '', true]])
  assert.deepEqual(sonarr.only, { volumes: ['type: tmpfs target: /tmp/cache'], ports: ['3000-3005:3000-3005'], environment: [] })
  assert.equal(sonarr.image, 'lscr.io/linuxserver/sonarr:latest')
  assert.deepEqual(db.folders.map((f) => [f.folder, f.readOnly]), [['db', false], ['./init', true]])
  assert.deepEqual(db.vars.map((v) => [v.key, v.value, !!v.inherit]), [['POSTGRES_DB', 'app', false], ['POSTGRES_PASSWORD', 'ge"heim', false], ['LEER', '', true]])
  assert.equal(db.only.environment.length, 1)
})

test('ohne Änderung bleibt die Datei Zeichen für Zeichen gleich', () => {
  for (const text of [STACK, STACK.replaceAll('\n', '\r\n'), STACK.trimEnd()]) assert.equal(edit(text, () => {}), text)
})

test('ändert nur die betroffene Stelle', () => {
  expect(STACK, ([s]) => { s.folders[0].path = '/app/config' }, ['./config:/config', './config:/app/config'])
  expect(STACK, ([s]) => { s.folders[1].readOnly = false }, ['/tv:ro,z"', '/tv:z"'])
  expect(STACK, ([s]) => { s.folders[2].readOnly = true }, ['downloads:/downloads\n', 'downloads:/downloads:ro\n'])
  expect(STACK, ([s]) => { Object.assign(s.folders[3], { folder: '/DATA/B', path: '/b', readOnly: true }) },
    ['source: /DATA/Extra', 'source: /DATA/B'], ['target: /extra', 'target: /b'], ['          create_host_path: true\n', '          create_host_path: true\n        read_only: true\n'])
  expect(STACK, ([s]) => { Object.assign(s.ports[0], { host: '80', protocol: 'udp' }) }, ['- 8989:8989', '- 80:8989/udp'])
  // 22:22 ohne Anführungszeichen läse YAML 1.1 als Zahl.
  expect(STACK, ([s]) => { s.ports[0].host = '22' }, ['- 8989:8989', '- "22:8989"'])
  expect(STACK, ([s]) => { s.ports[1].host = '9100' }, ['127.0.0.1:9000:9000/tcp', '127.0.0.1:9100:9000/tcp'])
  expect(STACK, ([s]) => { Object.assign(s.ports[2], { host: '54', protocol: 'tcp' }) }, ['published: "5353"', 'published: "54"'], ['protocol: udp', 'protocol: tcp'])
  expect(STACK, ([s]) => { s.vars[1].value = "L'Ile" }, ["'TZ=${TZ}'", "'TZ=L''Ile'"])
  expect(STACK, ([s]) => { s.vars[3].value = 'abc: #1' }, ['- TOKEN', '- "TOKEN=abc: #1"'])
  expect(STACK, ([, d]) => { d.vars[1].value = 'neu' }, [`'ge"heim'`, "'neu'"])
  expect(STACK, ([, d]) => { d.vars[2].value = 'yes' }, ['LEER:', 'LEER: "yes"'])
  expect(STACK, ([, d]) => { d.vars[0].value = '0123' }, ['POSTGRES_DB: app', 'POSTGRES_DB: "0123"'])
  expect(STACK, ([, d]) => { d.folders[0].path = '/data,1' }, ['db:/var/lib/postgresql/data,', '"db:/data,1",'])
})

test('fügt Zeilen an und entfernt sie, auch in mehreren Diensten zugleich', () => {
  expect(STACK, ([s, d]) => {
    s.folders.splice(1, 1)
    s.folders.push(row({ readOnly: true }))
    s.ports.push({ id: 'n2', container: '80', host: '8081', protocol: 'udp' })
    s.vars.splice(2, 1)
    s.vars.push(env('A', 'x y'))
    d.folders.shift()
    d.vars.push(env('B', 'true'))
  },
  ['      - "/DATA/Media/TV:/tv:ro,z"   # Serien\n', ''],
  ['        target: /tmp/cache\n', '        target: /tmp/cache\n      - /DATA/Neu:/neu:ro\n'],
  ['        mode: host\n', '        mode: host\n      - "8081:80/udp"\n'],
  ['      - UMASK=002\n', ''],
  ['      - TOKEN\n', '      - TOKEN\n      - A=x y\n'],
  ['[ db:/var/lib/postgresql/data, ', '[ '],
  ['        select 1\n', '        select 1\n      B: \'true\'\n'])
})

test('legt fehlende, leere und kurze Listen passend an', () => {
  const one = 'services:\n    web:\n        image: nginx\n        ports:\n        volumes: []\n        environment: {} # leer\n'
  assert.equal(edit(one, ([s]) => {
    s.folders.push(row({ folder: '', path: '/config' }))
    s.ports.push({ id: 'n2', container: '80', host: '8080', protocol: 'tcp' })
    s.vars.push(env('A', '1'))
  }), 'services:\n    web:\n        image: nginx\n        ports:\n            - "8080:80"\n        volumes:\n            - "./config:/config"\n        environment: # leer\n            A: "1"\n')
  // Ganz ohne Listen und ohne Zeilenende am Schluss.
  assert.equal(edit('services:\r\n  web:\r\n    image: nginx', ([s]) => {
    s.folders.push(row())
    s.vars.push(env('A', '1'), env('B', '', 'n2'))
  }), 'services:\r\n  web:\r\n    image: nginx\r\n    volumes:\r\n      - "/DATA/Neu:/neu"\r\n    environment:\r\n      A: "1"\r\n      B: ""')
  // Letzter Eintrag weg: gültige leere Liste statt eines Schlüssels ohne Wert.
  assert.equal(edit('services:\n  a:\n    image: x\n    volumes:\n    - ./a:/a\n    environment:\n      A: 1\n', ([s]) => {
    s.folders = []
    s.vars = []
  }), 'services:\n  a:\n    image: x\n    volumes: []\n    environment: {}\n')
  // Strich in gleicher Höhe wie der Schlüssel.
  expect('services:\n  a:\n    volumes:\n    - ./a:/a\n    image: x\n', ([s]) => s.folders.push(row()), ['- ./a:/a\n', '- ./a:/a\n    - /DATA/Neu:/neu\n'])
})

test('Flow-Listen: anfügen, ersetzen und leeren', () => {
  const text = 'services:\n  a:\n    image: x\n    ports: ["80:80", "81:81", "82:82"]\n'
  const port = { id: 'n1', container: '90', host: '90', protocol: 'tcp' }
  expect(text, ([s]) => s.ports.push(port), ['"82:82"]', '"82:82", "90:90"]'])
  expect(text, ([s]) => { s.ports = [s.ports[1]] }, ['"80:80", "81:81", "82:82"', '"81:81"'])
  expect(text, ([s]) => { s.ports = [port] }, ['"80:80", "81:81", "82:82"', '"90:90"'])
  expect(text, ([s]) => { s.ports = [] }, ['"80:80", "81:81", "82:82"', ''])
})

test('Anker, Aliase und übernommene Listen bleiben unberührt', () => {
  const text = `x-env: &env
  TZ: Europe/Berlin
x-base: &base
  volumes: [./a:/a]
services:
  a:
    image: x
    environment: *env
    volumes: &vols
      - ./b:/b
  b:
    <<: *base
    image: y
    volumes: *vols
  c: &c
    image: z
  d: *c
  e:
    <<: *base
    environment:
      <<: *env
      A: b
`
  const { error, services: [a, b, c, d, e] } = readCompose(text)
  assert.equal(error, '')
  assert.deepEqual([a.fixed, b.fixed.volumes, b.fixed.ports], [{ volumes: true, ports: false, environment: true }, true, true])
  assert.deepEqual([a.only.environment, b.only.volumes, c.locked, d.locked], [['*env'], ['*vols'], true, true])
  assert.deepEqual([e.only.environment, e.vars.map((v) => v.key), e.only.volumes], [['<<: *env'], ['A'], ['<<']])
  expect(text, (s) => { s[4].vars[0].value = 'c' }, ['A: b', 'A: c'])
})

test('was sich nicht sicher schreiben lässt, wird abgelehnt statt beschädigt', () => {
  // bind-Angaben passen nicht zu einem benannten Volume.
  assert.equal(edit(STACK, ([s]) => { s.folders[3].folder = 'db' }), null)
  assert.equal(edit(STACK, ([s]) => { s.folders[0].folder = 'a:b' }), null)
  assert.equal(writeCompose(STACK, []), null)
  assert.match(readCompose('services:\n  a: [').error, /\S/)
  for (const text of ['', 'a: 1', 'services:', 'services: []', 'services:\n  a: 1\n  a: 2']) assert.notEqual(readCompose(text).error, '', text)
})

test('Langform: fehlende Angaben werden ergänzt, der Typ passt zur Quelle', () => {
  const text = 'services:\n  a:\n    volumes:\n      - type: volume\n        source: db\n        target: /db\n      - {type: bind, source: /a, target: /a, read_only: true}\n    ports:\n      - target: 53\n        published: 53\nvolumes: {db: }\n'
  expect(text, ([s]) => {
    s.folders[0].folder = '/DATA/db'
    s.folders[1].readOnly = false
    s.ports[0].protocol = 'udp'
  }, ['type: volume', 'type: bind'], ['source: db', 'source: /DATA/db'], ['read_only: true', 'read_only: false'], ['published: 53\n', 'published: 53\n        protocol: udp\n'])
})

test('prüft nur Neues und Geändertes – je Dienst und mit Ports über alle Dienste', () => {
  const file = readCompose(STACK)
  const errors = (change, dotenv = '') => {
    const rows = structuredClone(file.services)
    change(rows)
    return Object.values(composeErrors(file, rows, dotenv, t)).map((e) => Object.entries(e).map(([k, v]) => `${k}: ${v}`)).flat()
  }
  assert.deepEqual(errors(() => {}), [])
  assert.deepEqual(errors(([s]) => { s.folders[0].path = '/tv' }), ['path: Doppelt eingetragen.'])
  assert.deepEqual(errors(([s]) => { s.folders[0].path = '/tmp/cache' }), ['path: Doppelt eingetragen.'])
  assert.deepEqual(errors(([, d]) => { d.folders[0].path = '/tv' }), []) // anderer Dienst
  assert.match(errors(([s]) => { s.folders[0].path = '/etc' })[0], /reserviert/)
  assert.match(errors(([s]) => { s.folders[0].folder = 'media' })[0], /Volume aus dieser Datei/)
  assert.deepEqual(errors(([s]) => { s.folders[0].folder = 'db' }), [])
  assert.deepEqual(errors(([, d]) => d.ports.push({ id: 'n1', container: '80', host: '8989', protocol: 'tcp' })), ['host: Dieser Port ist schon vergeben.'])
  assert.deepEqual(errors(([, d]) => d.ports.push({ id: 'n1', container: '80', host: '8989', protocol: 'udp' })), [])
  assert.deepEqual(errors(([, d]) => d.vars.push(env('LEER', 'x'))), ['key: Doppelt eingetragen.'])
  assert.equal(errors(([, d]) => d.vars.push(env('A', '${FEHLT}'))).length, 1)
  assert.deepEqual(errors(([, d]) => d.vars.push(env('A', '${FEHLT}')), 'FEHLT=1'), [])
  assert.deepEqual(errors(([, d]) => d.vars.push(env('', ''))), [])
})
