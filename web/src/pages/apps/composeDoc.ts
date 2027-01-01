// Eigene Apps bearbeiten: Ordner, Ports und Variablen aus einer vorhandenen
// Compose-Datei lesen und gezielt zurückschreiben – bei beliebig vielen
// Diensten. Geändert wird nur die betroffene Stelle im Text; Kommentare,
// Reihenfolge, Schreibweise und alles, was das Formular nicht kennt, bleiben
// Zeichen für Zeichen stehen. Was sich nicht sicher abbilden lässt (Bereiche,
// tmpfs, YAML-Anker …), nennt das Formular nur und lässt es unberührt.
import { isAlias, isMap, isScalar, isSeq, parseDocument, visit, type Node, type Pair, type Scalar, type YAMLMap, type YAMLSeq } from 'yaml'
import { blankVar, cleanPath, hasControl, pathError, portError, portOk, type RowErrors, type T, type XFolder, type XPort, type XVar } from './form'
import { dirSlug, dollarError, envKeys, PRESET_VARS } from './compose'

export type ListKey = 'volumes' | 'ports' | 'environment'
const LISTS: ListKey[] = ['volumes', 'ports', 'environment']

export type ServiceRows = {
  name: string
  image: string
  hostNetwork: boolean
  locked: boolean // ganzer Dienst nur in der Datei änderbar (Alias, geteilter Anker)
  folders: XFolder[]
  ports: XPort[]
  vars: XVar[]
  only: Record<ListKey, string[]> // Einträge, die nur in der Datei änderbar sind
  fixed: Record<ListKey, boolean> // hier sind keine neuen Zeilen möglich
}

// error = die Datei lässt sich nicht lesen, volumes = oben benannte Volumes.
export type ComposeFile = { error: string; services: ServiceRows[]; volumes: string[] }

// ------------------------------------------------------------------- Lesen

type Entry = { id: string; from: number; to: number; line: number; row: boolean; node?: Scalar | YAMLMap; pair?: Pair }
type List = { pair?: Pair; node?: YAMLMap | YAMLSeq; entries: Entry[] }
type Service = { rows: ServiceRows; node?: YAMLMap; indent: string; step: string; lists: Record<ListKey, List> }
type Scan = ComposeFile & { scans: Service[]; rest: string }

const none = <V>(v: () => V): Record<ListKey, V> => ({ volumes: v(), ports: v(), environment: v() })
const startOfLine = (text: string, pos: number) => (pos > 0 ? text.lastIndexOf('\n', pos - 1) + 1 : 0)
// Anfang der nächsten Zeile (steht pos schon an einem Zeilenanfang, bleibt es dabei).
const afterLine = (text: string, pos: number) => {
  if (pos > 0 && text[pos - 1] === '\n') return pos
  const i = text.indexOf('\n', pos)
  return i < 0 ? text.length : i + 1
}

// Ende des Inhalts ohne nachfolgende Kommentare und Leerzeilen.
function endOf(n: unknown): number {
  if ((isMap(n) || isSeq(n)) && !n.flow && n.items.length > 0) {
    const last: unknown = n.items[n.items.length - 1]
    return isMap(n) ? endOf((last as Pair).value ?? (last as Pair).key) : endOf(last)
  }
  return (n as Node | null)?.range?.[1] ?? 0
}

// Einzeiliger Text ohne Tag – nur solche Werte ändert das Formular.
const isLine = (n: unknown): n is Scalar<string> => isScalar(n) && typeof n.value === 'string' && !n.tag && !/[\r\n]/.test(n.value) && !n.type?.startsWith('BLOCK')
const isEmpty = (n: unknown) => n == null || (isLine(n) && !!n.range && n.range[0] === n.range[1])
const pairOf = (m: YAMLMap, key: string) => m.items.find((p) => isScalar(p.key) && p.key.value === key)

// Feld einer Langform: undefined = fehlt, null = nicht abbildbar.
function field(m: YAMLMap, key: string): string | null | undefined {
  const p = pairOf(m, key)
  if (!p) return undefined
  return isLine(p.value) ? p.value.value : null
}

// Kurzform an den Doppelpunkten trennen, nicht innerhalb von ${VAR:-vorgabe}.
function splitShort(v: string): string[] {
  const out = ['']
  let depth = 0
  for (let i = 0; i < v.length; i++) {
    if (v[i] === '$' && v[i + 1] === '{') depth++
    else if (v[i] === '}' && depth > 0) depth--
    if (v[i] === ':' && depth === 0) out.push('')
    else out[out.length - 1] += v[i]
  }
  return out
}

const isVar = (v: string) => /^\$(\{[^{}]+\}|[A-Za-z_]\w*)$/.test(v)
const hostPort = (v: string) => /^\d+$/.test(v) || isVar(v)
const isPath = (v: string) => /^([/~$]|\.\.?(\/|$))/.test(v)

function folderRow(id: string, n: unknown): XFolder | null {
  if (isLine(n)) {
    const p = splitShort(n.value)
    if (p.length < 2 || p.length > 3 || !p[0] || !p[1]) return null
    return { id, folder: p[0], path: p[1], readOnly: (p[2] ?? '').split(',').includes('ro') }
  }
  if (!isMap(n)) return null
  const [type, source, target, ro] = ['type', 'source', 'target', 'read_only'].map((k) => field(n, k))
  if ((type !== 'bind' && type !== 'volume') || !source || !target || ro === null) return null
  return { id, folder: source, path: target, readOnly: /^(true|yes|on)$/i.test(ro ?? '') }
}

function portRow(id: string, n: unknown): XPort | null {
  if (isLine(n)) {
    const p = splitShort(n.value)
    const c = /^(\d+)(?:\/(tcp|udp))?$/.exec(p[p.length - 1])
    const host = p[p.length - 2] ?? ''
    if (!c || !hostPort(host)) return null
    const ip = p.slice(0, -2).join(':')
    return { id, container: c[1], host, protocol: c[2] === 'udp' ? 'udp' : 'tcp', ...(ip ? { ip } : {}) }
  }
  if (!isMap(n)) return null
  const [target, published, protocol, ip] = ['target', 'published', 'protocol', 'host_ip'].map((k) => field(n, k))
  if (!target || !/^\d+$/.test(target) || !published || !hostPort(published) || ip === null) return null
  if (protocol !== undefined && protocol !== 'tcp' && protocol !== 'udp') return null
  return { id, container: target, host: published, protocol: protocol ?? 'tcp', ...(ip ? { ip } : {}) }
}

function varRow(id: string, n: unknown, pair?: Pair): XVar | null {
  const row = (key: string, value: string, inherit: boolean): XVar => ({ id, key, value, catalog: false, locked: false, ...(inherit ? { inherit } : {}) })
  if (pair) {
    if (!isLine(pair.key) || !pair.key.value || pair.key.value === '<<') return null
    if (isEmpty(pair.value)) return row(pair.key.value, '', true)
    return isLine(pair.value) ? row(pair.key.value, pair.value.value, false) : null
  }
  if (!isLine(n)) return null
  const i = n.value.indexOf('=')
  const key = i < 0 ? n.value : n.value.slice(0, i)
  return key ? row(key, i < 0 ? '' : n.value.slice(i + 1), i < 0) : null
}

function scan(text: string): Scan {
  const out: Scan = { error: '', services: [], volumes: [], scans: [], rest: '' }
  // failsafe: alle Werte bleiben so, wie sie dastehen (0440, yes, 22:22 …).
  const doc = parseDocument(text, { schema: 'failsafe', keepSourceTokens: true })
  const root = doc.contents
  const services = isMap(root) ? root.get('services', true) : undefined
  if (doc.errors.length > 0) return { ...out, error: doc.errors[0].message.split('\n')[0].replace(/:$/, '') }
  if (!isMap(root) || !isMap(services)) return { ...out, error: 'services: ?' }
  const top = root.get('volumes', true)
  if (isMap(top)) out.volumes = top.items.flatMap((p) => (isScalar(p.key) ? [String(p.key.value)] : []))

  // Eine Stelle mit Alias oder mehrfach genutztem Anker gehört nicht nur
  // diesem Dienst – dort ändert das Formular nichts.
  const used = new Set<string>()
  visit(doc, { Alias: (_, a) => void used.add(a.source) })
  const anchored = (n: unknown) => isAlias(n) || !!(n as Node & { anchor?: string } | null)?.anchor && used.has((n as Node & { anchor: string }).anchor)
  const shared = (n: unknown) => {
    let hit = false
    visit(n as Node, {
      Node: (_, x) => {
        if (anchored(x)) hit = true
        return hit ? visit.BREAK : undefined
      },
    })
    return hit
  }
  const snippet = (from: number, to: number) => {
    const s = text.slice(from, to).replace(/\s+/g, ' ').trim()
    return s.length > 120 ? `${s.slice(0, 119)}…` : s
  }

  services.items.forEach((sp, si) => {
    const name = isScalar(sp.key) ? String(sp.key.value) : ''
    if (!name || name === '<<') return
    const node = isMap(sp.value) ? sp.value : undefined
    const image = node?.get('image')
    const rows: ServiceRows = {
      name,
      image: typeof image === 'string' ? image : '',
      hostNetwork: node?.get('network_mode') === 'host',
      locked: !node || node.items.length === 0 || anchored(node) || anchored(services),
      folders: [],
      ports: [],
      vars: [],
      only: none(() => []),
      fixed: none(() => false),
    }
    const first = node?.items[0]?.key as Node | undefined
    const indentAt = (pos = 0) => text.slice(startOfLine(text, pos), pos)
    const indent = indentAt(first?.range?.[0])
    const step = ' '.repeat(Math.max(2, indent.length - indentAt((sp.key as Node).range?.[0]).length))
    const lists = none<List>(() => ({ entries: [] }))
    const svc: Service = { rows, node, indent, step, lists }
    out.services.push(rows)
    out.scans.push(svc)
    if (rows.locked || !node) return
    // Neue Schlüssel nur, wo sie als eigene Zeile hinpassen – und nicht, wenn
    // sie eine per << übernommene Liste im Stillen ersetzen würden.
    const roomy = !node.flow && indent.trim() === ''
    const merged = !!pairOf(node, '<<')

    for (const key of LISTS) {
      const pair = pairOf(node, key)
      const list = lists[key]
      if (!pair) {
        rows.fixed[key] = !roomy || merged
        if (merged) rows.only[key].push('<<')
        continue
      }
      list.pair = pair
      const v: unknown = pair.value
      if (isEmpty(v)) {
        rows.fixed[key] = !roomy
        continue
      }
      if (anchored(v) || !(isSeq(v) || (key === 'environment' && isMap(v))) || v.tag) {
        rows.fixed[key] = true
        rows.only[key].push(snippet((v as Node).range?.[0] ?? 0, endOf(v)))
        continue
      }
      list.node = v
      if (v.items.length === 0) rows.fixed[key] = !roomy
      // Bei Listen beginnt die Zeile am Strich, bei Maps am Schlüssel.
      const dashes = (v.srcToken as { items?: { start: { type: string; offset: number }[] }[] } | undefined)?.items ?? []
      v.items.forEach((it: unknown, i) => {
        const p = isMap(v) ? (it as Pair) : undefined
        const from = ((p ? p.key : it) as Node | null)?.range?.[0] ?? 0
        const to = p ? endOf(p.value ?? p.key) : endOf(it)
        const line = v.flow || p ? from : (dashes[i]?.start.find((s) => s.type === 'seq-item-ind')?.offset ?? -1)
        const id = `${si}.${key}.${i}`
        const entry: Entry = { id, from, to, line, row: false, ...(p ? { pair: p } : { node: it as Scalar | YAMLMap }) }
        list.entries.push(entry)
        const tidy = v.flow || (line >= 0 && indentAt(line).trim() === '')
        if (!tidy) rows.fixed[key] = true
        const free = tidy && !shared(p ? p.key : it) && !(p && shared(p.value)) && !(isMap(it) && (pairOf(it, '<<') || it.tag))
        const row = !free ? null : key === 'volumes' ? folderRow(id, it) : key === 'ports' ? portRow(id, it) : varRow(id, it, p)
        if (!row) {
          rows.only[key].push(snippet(from, to))
          return
        }
        entry.row = true
        if (key === 'volumes') rows.folders.push(row as XFolder)
        else if (key === 'ports') rows.ports.push(row as XPort)
        else rows.vars.push(row as XVar)
      })
    }
  })

  // Alles außer den drei Listen – muss nach jeder Änderung gleich sein.
  const js = doc.toJS() as { services: Record<string, Record<string, unknown> | null> }
  out.rest = JSON.stringify({
    ...js,
    services: Object.entries(js.services).map(([n, s]) => [n, s && typeof s === 'object' ? Object.entries(s).filter(([k]) => !LISTS.includes(k as ListKey)) : s]),
  })
  return out
}

export function readCompose(text: string): ComposeFile {
  try {
    const { error, services, volumes } = scan(text)
    return { error, services, volumes }
  } catch (e) {
    return { error: e instanceof Error ? e.message : String(e), services: [], volumes: [] }
  }
}

// --------------------------------------------------------------- Schreiben

type Edit = { from: number; to: number; text: string; rank: number }

// Ohne Anführungszeichen nur, was auch Docker sicher als denselben Text liest:
// keine Zahlen wie 022, kein yes/no, kein Datum, keine Sonderzeichen vorn.
function plainOk(v: string, flow: boolean): boolean {
  if (!/^([A-Za-z0-9_/$]|\.\.?\/|~\/)/.test(v) || hasControl(v)) return false
  if (/:(\s|$)|\s#|\s$/.test(v) || (flow && /[,[\]{}]/.test(v))) return false
  if (/^(y|yes|n|no|true|false|on|off|null)$/i.test(v) || /^\d{4}-\d/.test(v)) return false
  return /^(0|[1-9]\d{0,14})$/.test(v) || !/^\.?\d[\d_.:a-fxo+-]*$/i.test(v)
}

function quoted(v: string, like: Scalar['type'], flow: boolean): string {
  if (like === 'QUOTE_SINGLE' && !hasControl(v)) return `'${v.replaceAll("'", "''")}'`
  return like === 'PLAIN' && plainOk(v, flow) ? v : JSON.stringify(v)
}

const portText = (p: XPort, tcp = false) => `${p.ip ? `${p.ip}:` : ''}${p.host}:${p.container}${p.protocol === 'udp' ? '/udp' : tcp ? '/tcp' : ''}`

// Vergleichswert ohne ids.
const content = (s: ServiceRows) =>
  JSON.stringify([
    s.name,
    s.folders.map((f) => [f.folder, f.path, f.readOnly]),
    s.ports.map((p) => [p.ip ?? '', p.host, p.container, p.protocol]),
    s.vars.map((v) => [v.key, v.value]),
    s.only,
  ])

// Die Zeilen, wie sie in der Datei stehen sollen: Zeilen aus skip (unfertig)
// bleiben wie bisher oder fallen weg, leere Ordner werden ein eigener Ordner
// bei den App-Daten.
function wanted(old: ServiceRows, next: ServiceRows, skip: ReadonlySet<string>, used: Set<string>): ServiceRows {
  const rows = <R extends { id: string }>(was: R[], now: R[], tidy: (r: R, o?: R) => R): R[] =>
    now.flatMap((r) => {
      const o = was.find((x) => x.id === r.id)
      return skip.has(r.id) ? (o ? [o] : []) : [tidy(r, o)]
    })
  return {
    ...old,
    folders: rows(old.folders, next.folders, (r, o) => {
      const path = o && cleanPath(r.path) === cleanPath(o.path) ? o.path : cleanPath(r.path)
      let folder = r.folder === o?.folder ? r.folder : r.folder.trim()
      if (!folder) {
        const base = dirSlug(path)
        let n = base
        for (let i = 2; used.has(n); i++) n = `${base}-${i}`
        used.add(n)
        folder = `./${n}`
      }
      return { ...r, folder, path }
    }),
    ports: rows(old.ports, next.ports, (r) => ({ ...r, host: r.host.trim(), container: r.container.trim() })),
    vars: rows(
      old.vars,
      next.vars.filter((v) => !blankVar(v)),
      (r, o) => ({ ...r, key: r.key === o?.key ? r.key : r.key.trim() }),
    ),
  }
}

// Schreibt die geänderten Zeilen in den Text. null = die Änderung ließ sich
// nicht sicher übernehmen (das Ergebnis wird dafür erneut gelesen und verglichen).
export function writeCompose(text: string, services: ServiceRows[], skip: ReadonlySet<string> = new Set()): string | null {
  try {
    return write(text, services, skip)
  } catch {
    return null
  }
}

function write(text: string, services: ServiceRows[], skip: ReadonlySet<string>): string | null {
  const file = scan(text)
  if (file.error || services.length !== file.scans.length) return null
  const eol = text.includes('\r\n') ? '\r\n' : '\n'
  const edits: Edit[] = []
  // Ordner bei den App-Daten, die schon vergeben sind (./config …).
  const used = new Set(services.flatMap((s) => s.folders.flatMap((f) => /^\.\/([^/]+)/.exec(f.folder.trim())?.[1] ?? [])))

  const insert = (pos: number, s: string, rank = 0) => edits.push({ from: pos, to: pos, text: s, rank })
  const insertLines = (pos: number, lines: string[], rank: number) => {
    const open = pos > 0 && text[pos - 1] !== '\n' // letzte Zeile ohne Zeilenende
    insert(pos, lines.map((l) => (open ? eol + l : l + eol)).join(''), rank)
  }
  const replace = (n: Scalar, v: string, flow: boolean) => {
    const [from, to] = n.range ?? [0, 0]
    edits.push({ from, to, text: quoted(v, n.type, flow), rank: 0 })
  }
  // Wert eines Schlüssels setzen; fehlt der Wert, kommt er hinter den Doppelpunkt.
  const setValue = (p: Pair, v: string, flow: boolean, raw = false) => {
    if (isLine(p.value) && !isEmpty(p.value)) {
      if (raw) edits.push({ from: p.value.range?.[0] ?? 0, to: p.value.range?.[1] ?? 0, text: v, rank: 0 })
      else replace(p.value, v, flow)
      return
    }
    const end = (p.key as Scalar).range?.[1] ?? 0
    const colon = (p.srcToken?.sep ?? []).find((s) => s.type === 'map-value-ind')?.offset
    insert(colon === undefined ? end : colon + 1, `${colon === undefined ? ':' : ''} ${raw ? v : quoted(v, undefined, flow)}`)
  }
  // Feld einer Langform setzen oder in gleicher Einrückung ergänzen.
  const setField = (m: YAMLMap, key: string, v: string, flow: boolean, raw = false) => {
    const p = pairOf(m, key)
    if (p) return setValue(p, v, flow, raw)
    const last = m.items[m.items.length - 1]
    const end = endOf(last.value ?? last.key)
    const line = `${key}: ${raw ? v : quoted(v, undefined, flow)}`
    if (m.flow) return void insert(end, `, ${line}`)
    const at = (m.items[0].key as Node).range?.[0] ?? 0
    insertLines(afterLine(text, end), [' '.repeat(at - startOfLine(text, at)) + line], 0)
  }

  const goal = file.scans.map((svc, i) => {
    if (svc.rows.locked || !svc.node) return svc.rows
    const old = svc.rows
    const next = wanted(old, services[i], skip, used)

    const each = <R extends { id: string }>(key: ListKey, was: R[], now: R[], change: (e: Entry, o: R, n: R, flow: boolean) => void, add: (n: R, flow: boolean, like: Scalar['type']) => string) => {
      const list = svc.lists[key]
      const flow = !!list.node?.flow
      const fresh = now.filter((n) => !was.some((o) => o.id === n.id))
      const gone = list.entries.filter((e) => e.row && !now.some((n) => n.id === e.id))
      for (const e of list.entries) {
        const o = was.find((r) => r.id === e.id)
        const n = now.find((r) => r.id === e.id)
        if (o && n) change(e, o, n, flow)
      }
      if (fresh.length + gone.length === 0) return
      // Neue Zeilen schreiben wie ihre Nachbarn: mit oder ohne Anführungszeichen.
      const near = list.entries.map((e) => (e.pair ? e.pair.value : e.node)).filter((n): n is Scalar<string> => isLine(n) && !isEmpty(n))
      const like = near[near.length - 1]?.type ?? 'QUOTE_DOUBLE'
      const dash = key === 'environment' && !isSeq(list.node) ? '' : '- '
      const items = fresh.map((n) => add(n, flow && list.entries.length > 0, like))
      const keep = list.entries.filter((e) => !gone.includes(e))
      const last = list.entries[list.entries.length - 1]
      if (!list.pair) {
        insertLines(afterLine(text, endOf(svc.node)), [`${svc.indent}${key}:`, ...items.map((s) => svc.indent + svc.step + dash + s)], 2)
      } else if (!last) {
        // „volumes:“ ohne Inhalt oder mit [] bzw. {}: Zeilen darunter anlegen.
        let end = (list.pair.key as Scalar).range?.[1] ?? 0
        if (list.node?.range) {
          let from = list.node.range[0]
          end = list.node.range[1]
          while (text[from - 1] === ' ') from--
          edits.push({ from, to: end, text: '', rank: 0 })
        }
        insertLines(afterLine(text, end), items.map((s) => svc.indent + svc.step + dash + s), 1)
      } else if (flow) {
        const tail = keep.length ? list.entries.indexOf(keep[keep.length - 1]) : -1
        list.entries.forEach((e, k) => {
          if (gone.includes(e) && k < tail) edits.push({ from: e.from, to: list.entries[k + 1].from, text: '', rank: 0 })
        })
        if (tail < list.entries.length - 1) edits.push({ from: tail < 0 ? list.entries[0].from : list.entries[tail].to, to: last.to, text: '', rank: 0 })
        if (items.length) insert(last.to, (keep.length ? ', ' : '') + items.join(', '), 1)
      } else {
        for (const e of gone) edits.push({ from: startOfLine(text, e.line), to: afterLine(text, e.to), text: '', rank: 0 })
        if (items.length) insertLines(afterLine(text, last.to), items.map((s) => text.slice(startOfLine(text, last.line), last.line) + dash + s), 1)
        else if (!keep.length) {
          const colon = (list.pair.srcToken?.sep ?? []).find((s) => s.type === 'map-value-ind')?.offset ?? 0
          insert(colon + 1, dash ? ' []' : ' {}')
        }
      }
    }

    each(
      'volumes',
      old.folders,
      next.folders,
      ({ node }, o, n, flow) => {
        if (o.folder === n.folder && o.path === n.path && o.readOnly === n.readOnly) return
        if (isMap(node)) {
          const f = flow || !!node.flow
          if (o.folder !== n.folder) {
            const now = isPath(n.folder) ? 'bind' : 'volume'
            setField(node, 'source', n.folder, f)
            if (field(node, 'type') !== now) {
              // Die Zusatzangaben unter bind: bzw. volume: passen dann nicht mehr.
              if (pairOf(node, 'bind') || pairOf(node, 'volume')) throw new Error('volume type')
              setField(node, 'type', now, f, true)
            }
          }
          if (o.path !== n.path) setField(node, 'target', n.path, f)
          if (o.readOnly !== n.readOnly) setField(node, 'read_only', String(n.readOnly), f, true)
        } else if (node) {
          let opts = (splitShort(String(node.value))[2] ?? '').split(',').filter(Boolean)
          if (o.readOnly !== n.readOnly) opts = [...(n.readOnly ? ['ro'] : []), ...opts.filter((x) => x !== 'ro' && x !== 'rw')]
          replace(node, [n.folder, n.path, ...(opts.length ? [opts.join(',')] : [])].join(':'), flow)
        }
      },
      (n, flow, like) => quoted(`${n.folder}:${n.path}${n.readOnly ? ':ro' : ''}`, like, flow),
    )
    each(
      'ports',
      old.ports,
      next.ports,
      ({ node }, o, n, flow) => {
        if (o.host === n.host && o.container === n.container && o.protocol === n.protocol) return
        if (isMap(node)) {
          const f = flow || !!node.flow
          if (o.container !== n.container) setField(node, 'target', n.container, f)
          if (o.host !== n.host) setField(node, 'published', n.host, f)
          if (o.protocol !== n.protocol) setField(node, 'protocol', n.protocol, f, true)
        } else if (node) {
          replace(node, portText({ ...n, ip: o.ip }, o.protocol === n.protocol && String(node.value).endsWith('/tcp')), flow)
        }
      },
      (n, flow) => quoted(portText(n), 'QUOTE_DOUBLE', flow),
    )
    each(
      'environment',
      old.vars,
      next.vars,
      ({ node, pair }, o, n, flow) => {
        if (o.key === n.key && o.value === n.value) return
        if (pair) {
          if (o.key !== n.key) replace(pair.key as Scalar, n.key, flow)
          if (o.value !== n.value) setValue(pair, n.value, flow)
        } else if (isScalar(node)) {
          replace(node, o.inherit && n.value === '' ? n.key : `${n.key}=${n.value}`, flow)
        }
      },
      (n, flow, like) => (isSeq(svc.lists.environment.node) ? quoted(`${n.key}=${n.value}`, like, flow) : `${quoted(n.key, 'PLAIN', flow)}: ${quoted(n.value, like, flow)}`),
    )
    return next
  })
  if (edits.length === 0) return text

  edits.sort((a, b) => a.from - b.from || a.to - b.to || a.rank - b.rank)
  let out = ''
  let pos = 0
  for (const e of edits) {
    if (e.from < pos) return null
    out += text.slice(pos, e.from) + e.text
    pos = e.to
  }
  out += text.slice(pos)
  // Gegenprobe: genau die gewünschten Zeilen, und sonst nichts anders.
  const after = scan(out)
  if (after.error || after.rest !== file.rest || after.services.length !== goal.length) return null
  return goal.every((g, i) => content(g) === content(after.services[i])) ? out : null
}

// ---------------------------------------------------------------- Prüfungen

// Nur neue und geänderte Angaben werden geprüft – was schon in der Datei steht,
// hat der Server angenommen und darf bleiben.
export function composeErrors(file: ComposeFile, services: ServiceRows[], env: string, t: T): RowErrors {
  const out: RowErrors = {}
  const add = (id: string, key: string, msg?: string) => {
    if (!msg) return
    out[id] ??= {}
    out[id][key] ??= msg
  }
  const known = new Set([...PRESET_VARS, ...envKeys(env)])
  const twice = t('Doppelt eingetragen.', 'Listed twice.')
  const sock = (p: XPort) => (p.host.trim() === '' || isVar(p.host.trim()) ? '' : `${Number(p.host)}/${p.protocol}`)
  const allPorts = services.flatMap((s) => (s.hostNetwork ? [] : s.ports))

  services.forEach((s, i) => {
    const was = file.services[i]
    if (!was || s.locked) return
    for (const f of s.folders) {
      const o = was.folders.find((r) => r.id === f.id)
      const src = f.folder.trim()
      if (src && src !== o?.folder) {
        if (splitShort(src).length > 1 || /['"\\]/.test(src) || hasControl(src) || src.length > 300) add(f.id, 'folder', t('Ohne : \' " \\ und höchstens 300 Zeichen.', 'Without : \' " \\ and at most 300 characters.'))
        else if (!isPath(src) && !file.volumes.includes(src)) add(f.id, 'folder', t('Beginnt mit / oder ./ – oder ist ein Volume aus dieser Datei.', 'Starts with / or ./ – or is a volume from this file.'))
        else add(f.id, 'folder', dollarError(src, known, t))
      }
      const p = cleanPath(f.path)
      if (!o || p !== cleanPath(o.path)) {
        const e = pathError(p, t)
        // Auch gegen Einträge, die nur in der Datei stehen (z. B. tmpfs).
        const taken = s.folders.some((r) => r.id !== f.id && cleanPath(r.path) === p) || s.only.volumes.some((l) => l.split(/[\s:,'"{}]+/).includes(p))
        add(f.id, 'path', e ?? (taken ? twice : undefined))
      }
    }
    for (const p of s.ports) {
      const o = was.ports.find((r) => r.id === p.id)
      const h = p.host.trim()
      if (o?.host !== h) add(p.id, 'host', isVar(h) ? dollarError(h, known, t) : portError(h, t))
      if (o?.container !== p.container.trim()) add(p.id, 'container', portError(p.container.trim(), t))
      const moved = !o || o.host !== h || o.protocol !== p.protocol
      if (moved && portOk(h) && allPorts.some((r) => r.id !== p.id && sock(r) === sock(p) && (!r.ip || !p.ip || r.ip === p.ip))) add(p.id, 'host', t('Dieser Port ist schon vergeben.', 'This port is already in use.'))
    }
    for (const v of s.vars) {
      if (blankVar(v)) continue
      const o = was.vars.find((r) => r.id === v.id)
      const k = v.key.trim()
      if (k !== o?.key) {
        if (!/^[A-Za-z_][A-Za-z0-9_.-]{0,127}$/.test(k)) add(v.id, 'key', t('Buchstaben, Ziffern und _ . -, nicht mit einer Ziffer am Anfang.', 'Letters, digits and _ . -, not starting with a digit.'))
        else if (s.vars.some((r) => r.id !== v.id && r.key.trim() === k)) add(v.id, 'key', twice)
      }
      if (v.value !== (o?.value ?? '')) add(v.id, 'value', v.value.length > 4096 ? t('Höchstens 4096 Zeichen.', 'At most 4096 characters.') : dollarError(v.value, known, t))
    }
  })
  return out
}
