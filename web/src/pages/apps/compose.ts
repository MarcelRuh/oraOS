// Eigene App: Formular ⇄ Docker Compose. Ein kleiner YAML-Leser für
// Compose-Dateien, ein Leser für „docker run“-Befehle und ein Generator, der
// aus dem Formular eine Compose-Datei schreibt. Was das Formular nicht abbildet,
// meldet der Import als Hinweis (lossy) – dann bleibt YAML die bessere Wahl.
import { newRowId, type Extras, type T, type XFolder, type XPort, type XVar } from './form'

export type Restart = 'unless-stopped' | 'always' | 'on-failure' | 'no'
export const RESTARTS: Restart[] = ['unless-stopped', 'always', 'on-failure', 'no']

export type CustomSpec = Extras & {
  image: string
  restart: Restart
  host: boolean
  command: string
  hostname: string
  devices: string // ein Gerät je Zeile
  capAdd: string // durch Komma oder Leerzeichen getrennt
}

export const blankSpec = (): CustomSpec => ({
  image: '',
  restart: 'unless-stopped',
  host: false,
  command: '',
  hostname: '',
  devices: '',
  capAdd: '',
  ports: [],
  folders: [],
  vars: [],
})

export type Imported = { spec: CustomSpec; name: string; notes: string[]; lossy: boolean }

// Vorgaben, die oraOS für eigene Apps setzt (siehe customVars im Backend).
export const PRESET_VARS = ['TZ', 'PUID', 'PGID', 'AppID', 'ORAOS_DATA']

// ---------------------------------------------------------------- Namen

export function appSlug(v: string): string {
  const s = v.toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^[^a-z]+/, '').replace(/-+/g, '-').slice(0, 31).replace(/-+$/, '')
  return s.length >= 2 ? s : ''
}

// Name aus „name:“ der Datei oder ihrem Dateinamen (nicht „docker-compose“).
export function composeName(text: string, file = ''): string {
  const m = /^name:\s*["']?([^"'#\s]+)/m.exec(text)
  if (m && !m[1].includes('$')) return appSlug(m[1])
  const base = file.replace(/\.(ya?ml)$/i, '')
  return /^(docker-)?compose$/i.test(base) ? '' : appSlug(base)
}

// lscr.io/linuxserver/jellyfin:latest → jellyfin
export function imageName(img: string): string {
  const last = img.trim().split('@')[0].split('/').pop() ?? ''
  return appSlug(last.split(':')[0])
}

// Ordnername bei den App-Daten für einen Pfad im Container: /config → config
export function dirSlug(path: string): string {
  const last = path.replace(/\/+$/, '').split('/').pop() ?? ''
  const s = last.toLowerCase().replace(/[^a-z0-9._-]+/g, '-').replace(/^[-.]+|-+$/g, '')
  return s || 'data'
}

// ---------------------------------------------------------------- Generator

const q = (s: string) => JSON.stringify(s)

export const deviceLines = (s: string) =>
  s
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)
export const capList = (s: string) =>
  s
    .split(/[\s,]+/)
    .map((c) => c.trim())
    .filter(Boolean)

// Schreibt die Compose-Datei. Ein $ bleibt, wie es ist: $VAR setzt Compose
// ein, ein wörtliches $ steht als $$ im Formular (wie in der Datei selbst).
export function toCompose(spec: CustomSpec, name: string): string {
  const svc = appSlug(name) || imageName(spec.image) || 'app'
  const out = ['services:', `  ${svc}:`, `    image: ${q(spec.image.trim())}`, `    restart: ${spec.restart}`]
  if (spec.host) out.push('    network_mode: host')
  if (spec.hostname.trim()) out.push(`    hostname: ${q(spec.hostname.trim())}`)
  if (spec.command.trim()) out.push(`    command: ${q(spec.command.trim())}`)
  const ports = spec.host ? [] : spec.ports.filter((p) => p.host.trim() || p.container.trim())
  if (ports.length) {
    out.push('    ports:')
    for (const p of ports) out.push(`      - ${q(`${p.host.trim()}:${p.container.trim()}${p.protocol === 'udp' ? '/udp' : ''}`)}`)
  }
  const folders = spec.folders.filter((f) => f.path.trim())
  if (folders.length) {
    out.push('    volumes:')
    const used = new Set<string>()
    for (const f of folders) {
      let src = f.folder.trim()
      if (!src) {
        const base = dirSlug(f.path)
        let n = base
        for (let i = 2; used.has(n); i++) n = `${base}-${i}`
        used.add(n)
        src = `./${n}`
      }
      const dst = f.path.trim().replace(/\/+/g, '/').replace(/(.)\/$/, '$1')
      out.push(`      - ${q(`${src}:${dst}${f.readOnly ? ':ro' : ''}`)}`)
    }
  }
  const vars = spec.vars.filter((v) => v.key.trim())
  if (vars.length) {
    out.push('    environment:')
    for (const v of vars) out.push(`      ${v.key.trim()}: ${q(v.value)}`)
  }
  const devs = deviceLines(spec.devices)
  if (devs.length) {
    out.push('    devices:')
    for (const d of devs) out.push(`      - ${q(d.includes(':') ? d : `${d}:${d}`)}`)
  }
  const caps = capList(spec.capAdd)
  if (caps.length) {
    out.push('    cap_add:')
    for (const c of caps) out.push(`      - ${c}`)
  }
  return out.join('\n') + '\n'
}

// ---------------------------------------------------------------- Prüfungen

// Namen aus dem .env-Text (KEY=wert, optional mit „export“).
export function envKeys(env: string): string[] {
  const out: string[] = []
  for (const l of env.split('\n')) {
    const m = /^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=/.exec(l)
    if (m) out.push(m[1])
  }
  return out
}

// Ein $ in Werten, die Compose auflöst: $$ ist ein wörtliches $, $VAR und
// ${VAR} müssen bekannt sein (oder ${VAR:-vorgabe} haben).
export function dollarError(v: string, known: Set<string>, t: T): string | undefined {
  const unknown = (n: string) => t(`Die Variable ${n} gibt es nicht – ein $ im Text schreibst du als $$.`, `There is no variable ${n} – write a literal $ as $$.`)
  for (let i = 0; i < v.length; i++) {
    if (v[i] !== '$') continue
    const n = v[i + 1]
    if (n === '$') {
      i++
      continue
    }
    if (n === '{') {
      const end = v.indexOf('}', i)
      const m = end < 0 ? null : /^([A-Za-z_][A-Za-z0-9_]*)(.*)$/s.exec(v.slice(i + 2, end))
      if (!m) return t('Unvollständiges ${…} – ein $ im Text schreibst du als $$.', 'Incomplete ${…} – write a literal $ as $$.')
      if (!known.has(m[1]) && !/^:?[-+]/.test(m[2])) return unknown(m[1])
      i = end
      continue
    }
    const m = /^[A-Za-z_][A-Za-z0-9_]*/.exec(v.slice(i + 1))
    if (!m) return t('Ein einzelnes $ schreibst du als $$.', 'Write a single $ as $$.')
    if (!known.has(m[0])) return unknown(m[0])
    i += m[0].length
  }
  return undefined
}

export type SpecErrors = { image?: string; command?: string; hostname?: string; devices?: string; capAdd?: string; rows: Record<string, Record<string, string>> }

// Prüft, was extrasErrors nicht abdeckt: Image, Befehl, Geräte, Rechte und $.
export function specErrors(spec: CustomSpec, env: string, t: T): SpecErrors {
  const known = new Set([...PRESET_VARS, ...envKeys(env)])
  const out: SpecErrors = { rows: {} }
  const row = (id: string, f: string, msg?: string) => {
    if (!msg) return
    out.rows[id] ??= {}
    out.rows[id][f] ??= msg
  }
  const img = spec.image.trim()
  if (!img) out.image = t('Bitte ein Image angeben, z. B. nginx:latest.', 'Please enter an image, e.g. nginx:latest.')
  else if (/\s/.test(img) || img.length > 255) out.image = t('Ohne Leerzeichen, höchstens 255 Zeichen.', 'Without spaces, at most 255 characters.')
  else out.image = dollarError(img, known, t)
  if (spec.command.length > 4096) out.command = t('Höchstens 4096 Zeichen.', 'At most 4096 characters.')
  else out.command = dollarError(spec.command, known, t)
  const hn = spec.hostname.trim()
  if (hn && !/^[A-Za-z0-9]([A-Za-z0-9.-]{0,62})$/.test(hn)) out.hostname = t('Buchstaben, Ziffern, . und -, höchstens 63 Zeichen.', 'Letters, digits, . and -, at most 63 characters.')
  for (const d of deviceLines(spec.devices)) {
    if (!/^\/dev\/[^\s'"$\\]+$/.test(d)) {
      out.devices = t(`„${d}“: Geräte beginnen mit /dev/, ohne Leerzeichen.`, `“${d}”: devices start with /dev/, without spaces.`)
      break
    }
  }
  for (const c of capList(spec.capAdd)) {
    if (!/^[A-Z][A-Z_]{1,31}$/.test(c)) {
      out.capAdd = t(`„${c}“: Großbuchstaben und _, z. B. NET_ADMIN.`, `“${c}”: capital letters and _, e.g. NET_ADMIN.`)
      break
    }
  }
  for (const f of spec.folders) row(f.id, 'folder', dollarError(f.folder, known, t))
  for (const v of spec.vars) row(v.id, 'value', dollarError(v.value, known, t))
  return out
}

// ---------------------------------------------------------------- Gemeinsames für den Import

type Notes = { list: string[]; lossy: boolean; t: T }
const note = (n: Notes, de: string, en: string, lossy = true) => {
  const s = n.t(de, en)
  if (!n.list.includes(s)) n.list.push(s)
  if (lossy) n.lossy = true
}

const port = (container: string, host: string, protocol: string): XPort => ({ id: newRowId(), container, host, protocol: protocol === 'udp' ? 'udp' : 'tcp' })
const folder = (src: string, path: string, readOnly: boolean): XFolder => ({ id: newRowId(), folder: src, path, readOnly })
const variable = (key: string, value: string): XVar => ({ id: newRowId(), key, value, catalog: false, locked: false })

// „[ip:][host:]container[/proto]“ wie bei docker run -p und in Compose.
function shortPort(s: string, spec: CustomSpec, n: Notes) {
  let v = s.trim()
  let proto = 'tcp'
  const slash = v.lastIndexOf('/')
  if (slash > 0) {
    proto = v.slice(slash + 1).toLowerCase()
    v = v.slice(0, slash)
  }
  if (v.startsWith('[')) {
    const end = v.indexOf(']')
    v = end > 0 ? v.slice(end + 2) : v
    note(n, 'Die IP-Adresse bei den Ports wurde weggelassen – der Port gilt für alle Adressen.', 'The IP address of a port was dropped – the port applies to all addresses.', false)
  }
  const parts = v.split(':')
  if (parts.length === 3) {
    note(n, 'Die IP-Adresse bei den Ports wurde weggelassen – der Port gilt für alle Adressen.', 'The IP address of a port was dropped – the port applies to all addresses.', false)
    parts.shift()
  }
  const container = parts.length === 2 ? parts[1] : parts[0]
  let host = parts.length === 2 ? parts[0] : ''
  if (!/^\d+$/.test(container) || (host && !/^\d+$/.test(host))) {
    note(n, `Der Port-Bereich „${s}“ wurde nicht übernommen – bitte einzeln eintragen.`, `The port range “${s}” was not taken over – please add the ports one by one.`)
    return
  }
  if (!host) {
    host = container
    note(n, `Für Port ${container} ohne Angabe am Rechner wurde derselbe Port am Rechner gewählt.`, `Port ${container} had no host port – the same port is used on the host.`, false)
  }
  spec.ports.push(port(container, host, proto))
}

// „quelle:ziel[:ro]“. Benannte Docker-Volumes werden Ordner bei den App-Daten.
function shortVolume(s: string, spec: CustomSpec, n: Notes) {
  const parts = s.split(':')
  if (parts.length === 1) {
    spec.folders.push(folder('', parts[0], false))
    return
  }
  const [src, dst, mode = ''] = parts
  const ro = mode.split(',').includes('ro')
  spec.folders.push(folder(namedToDir(src, n), dst, ro))
}

function namedToDir(src: string, n: Notes): string {
  if (src === '' || /^[./~$]/.test(src)) return src
  note(n, `Das Docker-Volume „${src}“ wird ein Ordner bei den App-Daten (./${src}).`, `The Docker volume “${src}” becomes a folder in the app data (./${src}).`, false)
  return `./${src}`
}

function restartOf(v: string, n: Notes): Restart | undefined {
  const r = v.split(':')[0] as Restart
  if (RESTARTS.includes(r)) return r
  note(n, `Die Neustart-Regel „${v}“ ist unbekannt – „unless-stopped“ wurde gewählt.`, `The restart policy “${v}” is unknown – “unless-stopped” was chosen.`, false)
  return undefined
}

// Wörter für einen Befehl wieder zusammensetzen (Anführungszeichen nur, wo nötig).
const shellJoin = (words: string[]) => words.map((w) => (/^[A-Za-z0-9_@%+=:,./${}-]+$/.test(w) ? w : `'${w.replace(/'/g, `'"'"'`)}'`)).join(' ')

// ---------------------------------------------------------------- docker run

export const looksLikeRun = (s: string) => /^\s*(sudo\s+)?(docker|podman|nerdctl)\s+(container\s+)?run\b/.test(s)
export const looksLikeCompose = (s: string) => /^\s*services\s*:/m.test(s)

// Zerlegt einen Shell-Befehl in Wörter wie bash. Ein $ in einfachen
// Anführungszeichen oder als \$ ist wörtlich und wird für Compose zu $$.
function shellWords(src: string, t: T): { words: string[]; more: boolean } {
  const s = src.replace(/[\\`^]\r?\n/g, ' ').replace(/\r/g, '')
  const words: string[] = []
  let cur = ''
  let has = false
  let i = 0
  const push = () => {
    if (has) words.push(cur)
    cur = ''
    has = false
  }
  while (i < s.length) {
    const c = s[i]
    if (c === ' ' || c === '\t') {
      push()
      i++
    } else if (c === '\n' || c === ';' || c === '|' || c === '&') {
      push()
      return { words, more: s.slice(i).replace(/^[\s;|&]+/, '') !== '' }
    } else if (c === '#' && !has) {
      while (i < s.length && s[i] !== '\n') i++
    } else if (c === "'") {
      const end = s.indexOf("'", i + 1)
      if (end < 0) throw new Error(t('Ein einfaches Anführungszeichen wird nicht geschlossen.', 'A single quote is not closed.'))
      cur += s.slice(i + 1, end).replace(/\$/g, '$$$$')
      has = true
      i = end + 1
    } else if (c === '"') {
      i++
      has = true
      for (;;) {
        if (i >= s.length) throw new Error(t('Ein doppeltes Anführungszeichen wird nicht geschlossen.', 'A double quote is not closed.'))
        const d = s[i]
        if (d === '"') break
        if (d === '\\' && '"\\$`'.includes(s[i + 1] ?? '')) {
          cur += s[i + 1] === '$' ? '$$' : s[i + 1]
          i += 2
          continue
        }
        cur += d
        i++
      }
      i++
    } else if (c === '\\') {
      const d = s[i + 1] ?? ''
      cur += d === '$' ? '$$' : d
      has = true
      i += 2
    } else {
      cur += c
      has = true
      i++
    }
  }
  push()
  return { words, more: false }
}

const RUN_VALUE = new Set(
  (
    '-p --publish -v --volume -e --env --env-file --name --restart --network --net -h --hostname --device --cap-add --cap-drop --mount ' +
    '-w --workdir -u --user --entrypoint -l --label --label-file --add-host --dns --dns-search --dns-option --dns-opt -m --memory --memory-swap ' +
    '--memory-reservation --cpus --cpu-shares -c --cpuset-cpus --cpuset-mems --shm-size --log-driver --log-opt --ulimit --pid --ipc --uts ' +
    '--userns --security-opt --sysctl --tmpfs --group-add --platform --pull --stop-signal --stop-timeout --health-cmd --health-interval ' +
    '--health-retries --health-timeout --health-start-period --gpus --runtime --cgroupns --cgroup-parent --expose --link --ip --ip6 ' +
    '--mac-address --network-alias --volumes-from --device-cgroup-rule --pids-limit --oom-score-adj --isolation --blkio-weight ' +
    '--cidfile --domainname -a --attach --detach-keys --annotation --storage-opt --volume-driver --kernel-memory'
  ).split(' '),
)
const RUN_FLAG = new Set('-d --detach -i --interactive -t --tty --rm --init --read-only -P --publish-all --privileged --oom-kill-disable --no-healthcheck -q --quiet --sig-proxy --help'.split(' '))
const SILENT = new Set(['-d', '--detach', '-i', '--interactive', '-t', '--tty', '--rm', '-q', '--quiet', '--sig-proxy', '--pull', '--name', '--detach-keys'])

export function parseRun(text: string, t: T): Imported {
  const { words, more } = shellWords(text, t)
  const n: Notes = { list: [], lossy: false, t }
  if (more) note(n, 'Nur der erste Befehl wurde übernommen (alles nach ;, && oder | fällt weg).', 'Only the first command was taken over (everything after ;, && or | is dropped).')
  let i = 0
  if (words[i] === 'sudo') i++
  if (!['docker', 'podman', 'nerdctl'].includes(words[i] ?? '')) throw new Error(t('Kein „docker run“-Befehl erkannt.', 'No “docker run” command found.'))
  i++
  if (words[i] === 'container') i++
  if (words[i] !== 'run') throw new Error(t('Kein „docker run“-Befehl erkannt.', 'No “docker run” command found.'))
  i++
  const spec = blankSpec()
  let name = ''
  const apply = (opt: string, val: string) => {
    switch (opt) {
      case '-p':
      case '--publish':
        return shortPort(val, spec, n)
      case '-v':
      case '--volume':
        return shortVolume(val, spec, n)
      case '--mount': {
        const kv = new Map<string, string>()
        for (const part of val.split(',')) {
          const [k, ...v] = part.split('=')
          kv.set(k.trim(), v.join('='))
        }
        const type = kv.get('type') ?? 'volume'
        const target = kv.get('target') ?? kv.get('dst') ?? kv.get('destination') ?? ''
        const source = kv.get('source') ?? kv.get('src') ?? ''
        const ro = ['readonly', 'ro'].some((k) => kv.has(k) && !['false', '0'].includes(kv.get(k) ?? ''))
        if (type === 'bind') spec.folders.push(folder(source, target, ro))
        else if (type === 'volume') spec.folders.push(folder(source ? namedToDir(source, n) : '', target, ro))
        else note(n, `„--mount type=${type}“ wurde nicht übernommen.`, `“--mount type=${type}” was not taken over.`)
        return
      }
      case '-e':
      case '--env': {
        const eq = val.indexOf('=')
        if (eq < 0) {
          spec.vars.push(variable(val, ''))
          note(n, `Für ${val} fehlt der Wert – bitte eintragen.`, `${val} has no value – please fill it in.`, false)
        } else spec.vars.push(variable(val.slice(0, eq), val.slice(eq + 1)))
        return
      }
      case '--env-file':
        return note(n, `Die Datei „${val}“ kann oraOS nicht lesen – trag die Variablen bitte selbst ein.`, `oraOS cannot read the file “${val}” – please add the variables yourself.`)
      case '--name':
        name = appSlug(val)
        return
      case '--restart': {
        const r = restartOf(val, n)
        if (r) spec.restart = r
        return
      }
      case '--network':
      case '--net':
        if (val === 'host') spec.host = true
        else if (val !== 'bridge' && val !== 'default') note(n, `Das Netzwerk „${val}“ wurde nicht übernommen.`, `The network “${val}” was not taken over.`)
        return
      case '-h':
      case '--hostname':
        spec.hostname = val
        return
      case '--device':
        spec.devices += (spec.devices ? '\n' : '') + val
        return
      case '--cap-add':
        spec.capAdd += (spec.capAdd ? ', ' : '') + val.toUpperCase().replace(/^CAP_/, '')
        return
      default:
        if (!SILENT.has(opt)) note(n, `Die Option ${opt} wurde nicht übernommen.`, `The option ${opt} was not taken over.`)
    }
  }
  for (; i < words.length; i++) {
    const w = words[i]
    if (w === '--') {
      i++
      break
    }
    if (!w.startsWith('-') || w === '-') break
    if (w.startsWith('--')) {
      const eq = w.indexOf('=')
      const opt = eq > 0 ? w.slice(0, eq) : w
      if (eq > 0) apply(opt, w.slice(eq + 1))
      else if (RUN_FLAG.has(opt)) flag(opt)
      else if (RUN_VALUE.has(opt)) apply(opt, words[++i] ?? '')
      else note(n, `Die Option ${opt} ist unbekannt und wurde nicht übernommen.`, `The option ${opt} is unknown and was not taken over.`)
      continue
    }
    // Kurzoptionen, auch zusammengefasst (-dit) oder mit Wert (-p8080:80)
    for (let k = 1; k < w.length; k++) {
      const opt = `-${w[k]}`
      if (RUN_FLAG.has(opt)) {
        flag(opt)
        continue
      }
      if (RUN_VALUE.has(opt)) {
        apply(opt, k + 1 < w.length ? w.slice(k + 1) : (words[++i] ?? ''))
        break
      }
      note(n, `Die Option ${opt} ist unbekannt und wurde nicht übernommen.`, `The option ${opt} is unknown and was not taken over.`)
    }
  }
  function flag(opt: string) {
    if (opt === '--privileged') note(n, 'Voller Systemzugriff (--privileged) ist bei oraOS nicht erlaubt und wurde weggelassen.', 'Full system access (--privileged) is not allowed on oraOS and was dropped.')
    else if (!SILENT.has(opt)) note(n, `Die Option ${opt} wurde nicht übernommen.`, `The option ${opt} was not taken over.`)
  }
  const image = words[i]
  if (!image) throw new Error(t('Im Befehl fehlt das Image.', 'The command has no image.'))
  spec.image = image
  spec.command = shellJoin(words.slice(i + 1))
  return { spec, name: name || imageName(image), notes: n.list, lossy: n.lossy }
}

// ---------------------------------------------------------------- YAML (Teilmenge für Compose)

export type Y = string | null | Y[] | { [k: string]: Y }
type Line = { indent: number; text: string; raw: string; no: number }

const isMap = (v: Y | undefined): v is { [k: string]: Y } => typeof v === 'object' && v !== null && !Array.isArray(v)

// Entfernt einen Kommentar (# nach Leerzeichen, nicht in Anführungszeichen).
// Anführungszeichen zählen nur am Anfang eines Werts – „it's“ bleibt Text.
function stripComment(s: string): string {
  let quote = ''
  let prev = ''
  for (let i = 0; i < s.length; i++) {
    const c = s[i]
    if (quote) {
      if (quote === "'" && c === "'" && s[i + 1] === "'") i++
      else if (quote === '"' && c === '\\') i++
      else if (c === quote) quote = ''
      continue
    }
    if ((c === '"' || c === "'") && (prev === '' || ':-[{,?'.includes(prev))) quote = c
    else if (c === '#' && (i === 0 || s[i - 1] === ' ' || s[i - 1] === '\t')) return s.slice(0, i).trimEnd()
    if (c !== ' ' && c !== '\t') prev = c
  }
  return s.trimEnd()
}

class YamlReader {
  private lines: Line[] = []
  private pos = 0
  private t: T

  constructor(text: string, t: T) {
    this.t = t
    text.replace(/^\uFEFF/, '')
      .split(/\r?\n/)
      .forEach((raw, i) => {
        const lead = /^[ \t]*/.exec(raw)?.[0] ?? ''
        const text = stripComment(raw.slice(lead.length))
        if (text && lead.includes('\t')) throw this.err(i + 1, 'Tabs zum Einrücken sind in YAML nicht erlaubt.', 'Tabs are not allowed for indentation in YAML.')
        this.lines.push({ indent: lead.length, text, raw, no: i + 1 })
      })
  }

  err(no: number, de: string, en: string) {
    return new Error(this.t(`Zeile ${no}: ${de}`, `Line ${no}: ${en}`))
  }

  // Nächste Zeile mit Inhalt (Leerzeilen und Kommentare überspringen).
  private peek(): Line | undefined {
    while (this.pos < this.lines.length && this.lines[this.pos].text === '') this.pos++
    return this.lines[this.pos]
  }

  read(): Y {
    let l = this.peek()
    if (l && l.indent === 0 && /^---(\s|$)/.test(l.text)) {
      const rest = l.text.slice(3).trim()
      if (rest) this.lines[this.pos] = { ...l, text: rest }
      else this.pos++
      l = this.peek()
    }
    if (!l) return null
    const v = this.block(l.indent)
    const end = this.peek()
    if (end && !(end.indent === 0 && /^(---|\.\.\.)(\s|$)/.test(end.text))) throw this.err(end.no, 'Unerwartete Einrückung.', 'Unexpected indentation.')
    return v
  }

  private block(indent: number): Y {
    const l = this.peek()
    if (!l || l.indent < indent) return null
    if (/^-(\s|$)/.test(l.text)) return this.seq(l.indent)
    if (this.splitKey(l.text, l.no)) return this.map(l.indent)
    this.pos++
    return this.inline(l.text, l, indent - 1)
  }

  private map(indent: number): Y {
    const out: { [k: string]: Y } = {}
    for (;;) {
      const l = this.peek()
      if (!l || l.indent < indent) break
      if (l.indent > indent) throw this.err(l.no, 'Unerwartete Einrückung.', 'Unexpected indentation.')
      if (/^(---|\.\.\.)(\s|$)/.test(l.text) && indent === 0) break
      const kv = this.splitKey(l.text, l.no)
      if (!kv) throw this.err(l.no, 'Hier wird „name: wert“ erwartet.', 'Expected “key: value” here.')
      const [key, rest] = kv
      if (key === '<<') throw this.err(l.no, 'Verweise (<<) kann das Formular nicht lesen – bitte YAML nutzen.', 'References (<<) cannot be read by the form – please use YAML.')
      this.pos++
      out[key] = this.value(rest, l, indent)
    }
    return out
  }

  private seq(indent: number): Y {
    const out: Y[] = []
    for (;;) {
      const l = this.peek()
      if (!l || l.indent !== indent || !/^-(\s|$)/.test(l.text)) {
        if (l && l.indent > indent) throw this.err(l.no, 'Unerwartete Einrückung.', 'Unexpected indentation.')
        break
      }
      const m = /^-(\s+|$)/.exec(l.text)!
      const rest = l.text.slice(m[0].length)
      if (rest === '') {
        this.pos++
        const n = this.peek()
        out.push(n && n.indent > indent ? this.block(indent + 1) : null)
        continue
      }
      // „- name: wert“ oder „- - x“: Rest als eigene Zeile weiter rechts lesen.
      if (/^-(\s|$)/.test(rest) || this.splitKey(rest, l.no)) {
        this.lines[this.pos] = { ...l, indent: indent + m[0].length, text: rest }
        out.push(this.block(indent + 1))
        continue
      }
      this.pos++
      out.push(this.value(rest, l, indent))
    }
    return out
  }

  // Wert nach „key:“ bzw. „- “; indent = Einrückung des Elternteils.
  private value(rest0: string, l: Line, indent: number): Y {
    let rest = rest0
    if (/^[&*]/.test(rest)) throw this.err(l.no, 'Anker und Verweise (& und *) kann das Formular nicht lesen – bitte YAML nutzen.', 'Anchors and aliases (& and *) cannot be read by the form – please use YAML.')
    if (rest.startsWith('!')) rest = rest.replace(/^!\S*\s*/, '')
    if (rest === '') {
      const n = this.peek()
      if (n && n.indent > indent) return this.block(indent + 1)
      if (n && n.indent === indent && /^-(\s|$)/.test(n.text)) return this.seq(indent)
      return null
    }
    if (/^[|>]/.test(rest)) return this.scalarBlock(rest, l, indent)
    return this.inline(rest, l, indent)
  }

  private inline(rest: string, l: Line, indent: number): Y {
    // Flow-Listen/-Maps und Zeichenketten in Anführungszeichen dürfen über
    // mehrere Zeilen gehen.
    if (rest.startsWith('[') || rest.startsWith('{')) {
      let text = rest
      while (!flowClosed(text)) {
        const n = this.lines[this.pos]
        if (!n) throw this.err(l.no, 'Eine Klammer wird nicht geschlossen.', 'A bracket is not closed.')
        this.pos++
        text += ' ' + n.text.trim()
      }
      return new Flow(text, (de, en) => this.err(l.no, de, en)).all()
    }
    if (rest.startsWith('"') || rest.startsWith("'")) {
      let text = rest
      while (!quoteClosed(text)) {
        const n = this.lines[this.pos]
        if (!n) throw this.err(l.no, 'Ein Anführungszeichen wird nicht geschlossen.', 'A quote is not closed.')
        this.pos++
        text += n.raw.trim() === '' ? '\n' : ' ' + n.raw.trim()
      }
      const f = new Flow(text, (de, en) => this.err(l.no, de, en))
      const v = f.quoted()
      if (!f.done()) throw this.err(l.no, 'Nach dem Anführungszeichen folgt noch Text.', 'There is text after the closing quote.')
      return v
    }
    // Einfacher Text, der in weiter eingerückten Zeilen weitergeht.
    let text = rest
    for (;;) {
      const n = this.peek()
      if (!n || n.indent <= indent) break
      text += ' ' + n.text
      this.pos++
    }
    return plain(text)
  }

  private scalarBlock(head: string, l: Line, indent: number): Y {
    const m = /^([|>])([+-]?)(\d?)([+-]?)\s*$/.exec(head)
    if (!m) throw this.err(l.no, 'Unbekannte Block-Angabe.', 'Unknown block header.')
    const fold = m[1] === '>'
    const chomp = m[2] || m[4]
    const body: string[] = []
    let ind = m[3] ? indent + Number(m[3]) : -1
    while (this.pos < this.lines.length) {
      const n = this.lines[this.pos]
      const lead = /^ */.exec(n.raw)![0].length
      if (n.raw.trim() === '') {
        body.push('')
        this.pos++
        continue
      }
      if (ind < 0) ind = lead
      if (lead < ind || lead <= indent) break
      body.push(n.raw.slice(ind))
      this.pos++
    }
    // Leerzeilen am Ende gehören nicht zum Block, sondern zählen nur fürs „+“.
    let trail = 0
    while (body.length && body[body.length - 1] === '') {
      body.pop()
      trail++
    }
    let s = ''
    if (fold) {
      body.forEach((b, i) => {
        if (i === 0) s = b
        else if (b === '' || b.startsWith(' ') || body[i - 1] === '' || body[i - 1].startsWith(' ')) s += '\n' + b
        else s += ' ' + b
      })
    } else s = body.join('\n')
    if (body.length === 0) return ''
    if (chomp === '-') return s
    if (chomp === '+') return s + '\n'.repeat(trail + 1)
    return s + '\n'
  }

  // „key: rest“ → [key, rest]; null, wenn die Zeile kein Schlüssel ist.
  private splitKey(text: string, no: number): [string, string] | null {
    if (text.startsWith('"') || text.startsWith("'")) {
      const f = new Flow(text, (de, en) => this.err(no, de, en))
      let key: string
      try {
        key = f.quoted()
      } catch {
        return null
      }
      const rest = text.slice(f.at()).trimStart()
      if (!/^:(\s|$)/.test(rest)) return null
      return [key, rest.slice(1).trim()]
    }
    if (/^[[{|>!&*-]/.test(text) && !/^-[^\s]/.test(text)) return null
    const m = /:(\s|$)/.exec(text)
    if (!m) return null
    const key = text.slice(0, m.index).trim()
    if (key === '' || key.includes(' #')) return null
    return [key, text.slice(m.index + 1).trim()]
  }
}

function quoteClosed(s: string): boolean {
  const q0 = s[0]
  for (let i = 1; i < s.length; i++) {
    if (q0 === '"' && s[i] === '\\') i++
    else if (s[i] === q0) {
      if (q0 === "'" && s[i + 1] === "'") i++
      else return true
    }
  }
  return false
}

function flowClosed(s: string): boolean {
  let depth = 0
  let quote = ''
  for (let i = 0; i < s.length; i++) {
    const c = s[i]
    if (quote) {
      if (quote === '"' && c === '\\') i++
      else if (c === quote) quote = ''
    } else if (c === '"' || c === "'") quote = c
    else if (c === '[' || c === '{') depth++
    else if (c === ']' || c === '}') depth--
  }
  return depth <= 0 && !quote
}

function plain(s: string): Y {
  const v = s.trim()
  return v === '' || v === '~' || v === 'null' || v === 'Null' || v === 'NULL' ? null : v
}

// Liest Flow-Stil ([a, b], {k: v}) und Zeichenketten in Anführungszeichen.
class Flow {
  private i = 0
  private s: string
  private fail: (de: string, en: string) => Error
  constructor(s: string, fail: (de: string, en: string) => Error) {
    this.s = s
    this.fail = fail
  }

  at = () => this.i
  done = () => this.s.slice(this.i).trim() === ''
  private ws() {
    while (this.i < this.s.length && /\s/.test(this.s[this.i])) this.i++
  }

  all(): Y {
    const v = this.any()
    this.ws()
    if (this.i < this.s.length) throw this.fail('Nach der Klammer folgt noch Text.', 'There is text after the closing bracket.')
    return v
  }

  private any(): Y {
    this.ws()
    const c = this.s[this.i]
    if (c === '[') return this.list()
    if (c === '{') return this.obj()
    if (c === '"' || c === "'") return this.quoted()
    if (c === '&' || c === '*') throw this.fail('Anker und Verweise (& und *) kann das Formular nicht lesen – bitte YAML nutzen.', 'Anchors and aliases (& and *) cannot be read by the form – please use YAML.')
    const start = this.i
    while (this.i < this.s.length && !',]}'.includes(this.s[this.i])) this.i++
    return plain(this.s.slice(start, this.i))
  }

  private list(): Y {
    const out: Y[] = []
    this.i++
    for (;;) {
      this.ws()
      if (this.s[this.i] === ']') {
        this.i++
        return out
      }
      if (this.i >= this.s.length) throw this.fail('Eine Klammer wird nicht geschlossen.', 'A bracket is not closed.')
      out.push(this.any())
      this.ws()
      if (this.s[this.i] === ',') this.i++
      else if (this.s[this.i] !== ']') throw this.fail('In der Liste fehlt ein Komma.', 'A comma is missing in the list.')
    }
  }

  private obj(): Y {
    const out: { [k: string]: Y } = {}
    this.i++
    for (;;) {
      this.ws()
      if (this.s[this.i] === '}') {
        this.i++
        return out
      }
      if (this.i >= this.s.length) throw this.fail('Eine Klammer wird nicht geschlossen.', 'A bracket is not closed.')
      let key: string
      const c = this.s[this.i]
      if (c === '"' || c === "'") key = this.quoted()
      else {
        const start = this.i
        while (this.i < this.s.length && !',}'.includes(this.s[this.i]) && !(this.s[this.i] === ':' && /[\s,}]/.test(this.s[this.i + 1] ?? ' '))) this.i++
        key = this.s.slice(start, this.i).trim()
      }
      this.ws()
      let val: Y = null
      if (this.s[this.i] === ':') {
        this.i++
        this.ws()
        val = this.s[this.i] === ',' || this.s[this.i] === '}' ? null : this.any()
      }
      out[key] = val
      this.ws()
      if (this.s[this.i] === ',') this.i++
      else if (this.s[this.i] !== '}') throw this.fail('In der Liste fehlt ein Komma.', 'A comma is missing in the list.')
    }
  }

  quoted(): string {
    const q0 = this.s[this.i]
    let out = ''
    this.i++
    for (;;) {
      if (this.i >= this.s.length) throw this.fail('Ein Anführungszeichen wird nicht geschlossen.', 'A quote is not closed.')
      const c = this.s[this.i]
      if (q0 === "'") {
        if (c === "'") {
          if (this.s[this.i + 1] === "'") {
            out += "'"
            this.i += 2
            continue
          }
          this.i++
          return out
        }
        out += c
        this.i++
        continue
      }
      if (c === '"') {
        this.i++
        return out
      }
      if (c === '\\') {
        const e = this.s[this.i + 1] ?? ''
        const map: Record<string, string> = { n: '\n', t: '\t', r: '\r', '0': '\0', '"': '"', '\\': '\\', '/': '/', ' ': ' ', e: '\x1b', a: '\x07', b: '\b', f: '\f', v: '\v' }
        if (e in map) {
          out += map[e]
          this.i += 2
          continue
        }
        const len = e === 'x' ? 2 : e === 'u' ? 4 : e === 'U' ? 8 : 0
        const hex = this.s.slice(this.i + 2, this.i + 2 + len)
        if (len && /^[0-9a-fA-F]+$/.test(hex) && hex.length === len) {
          out += String.fromCodePoint(parseInt(hex, 16))
          this.i += 2 + len
          continue
        }
        throw this.fail('Unbekanntes Zeichen nach \\.', 'Unknown escape after \\.')
      }
      out += c
      this.i++
    }
  }
}

export function parseYaml(text: string, t: T): Y {
  return new YamlReader(text, t).read()
}

// ---------------------------------------------------------------- Compose → Formular

const str = (v: Y | undefined): string => (typeof v === 'string' ? v : '')

// Liest den ersten Dienst einer Compose-Datei ins Formular.
export function parseCompose(text: string, t: T): Imported {
  const doc = parseYaml(text, t)
  const n: Notes = { list: [], lossy: false, t }
  if (!isMap(doc) || !isMap(doc.services) || Object.keys(doc.services).length === 0) throw new Error(t('Keine Dienste (services:) gefunden.', 'No services (services:) found.'))
  const extraTop = Object.keys(doc).filter((k) => !['name', 'version', 'services', 'volumes'].includes(k) && !(k === 'networks' && emptyMap(doc.networks)))
  if (extraTop.length) note(n, `Nicht übernommen: ${extraTop.join(', ')}.`, `Not taken over: ${extraTop.join(', ')}.`)
  const names = Object.keys(doc.services)
  if (names.length > 1) note(n, `Nur der erste Dienst „${names[0]}“ wurde übernommen – für mehrere Dienste bitte YAML nutzen.`, `Only the first service “${names[0]}” was taken over – please use YAML for several services.`)
  const svc = doc.services[names[0]]
  if (!isMap(svc)) throw new Error(t(`Der Dienst „${names[0]}“ ist leer.`, `The service “${names[0]}” is empty.`))
  const spec = blankSpec()
  const skipped: string[] = []
  for (const [k, v] of Object.entries(svc)) {
    switch (k) {
      case 'image':
        spec.image = str(v)
        break
      case 'container_name':
        break
      case 'restart': {
        const r = restartOf(str(v), n)
        if (r) spec.restart = r
        break
      }
      case 'network_mode':
        if (str(v) === 'host') spec.host = true
        else if (str(v) !== 'bridge') skipped.push(`network_mode: ${str(v)}`)
        break
      case 'hostname':
        spec.hostname = str(v)
        break
      case 'command':
        spec.command = Array.isArray(v) ? shellJoin(v.map(str)) : str(v)
        break
      case 'ports':
        for (const p of Array.isArray(v) ? v : []) {
          if (isMap(p)) {
            const target = str(p.target)
            if (p.host_ip) note(n, 'Die IP-Adresse bei den Ports wurde weggelassen – der Port gilt für alle Adressen.', 'The IP address of a port was dropped – the port applies to all addresses.', false)
            if (/^\d+$/.test(target)) spec.ports.push(port(target, str(p.published) || target, str(p.protocol)))
            else skipped.push('ports')
          } else if (typeof p === 'string') shortPort(p, spec, n)
        }
        break
      case 'volumes':
        for (const m of Array.isArray(v) ? v : []) {
          if (isMap(m)) {
            const type = str(m.type) || 'volume'
            const target = str(m.target)
            const ro = ['true', 'yes', 'True'].includes(str(m.read_only))
            if (type === 'bind') spec.folders.push(folder(str(m.source), target, ro))
            else if (type === 'volume') spec.folders.push(folder(m.source ? namedToDir(str(m.source), n) : '', target, ro))
            else skipped.push(`volumes (${type})`)
          } else if (typeof m === 'string') shortVolume(m, spec, n)
        }
        break
      case 'environment':
        if (Array.isArray(v)) {
          for (const e of v) {
            const s = str(e)
            const eq = s.indexOf('=')
            if (eq < 0) {
              spec.vars.push(variable(s, ''))
              note(n, `Für ${s} fehlt der Wert – bitte eintragen.`, `${s} has no value – please fill it in.`, false)
            } else spec.vars.push(variable(s.slice(0, eq), s.slice(eq + 1)))
          }
        } else if (isMap(v)) {
          for (const [ek, ev] of Object.entries(v)) {
            if (ev === null) note(n, `Für ${ek} fehlt der Wert – bitte eintragen.`, `${ek} has no value – please fill it in.`, false)
            spec.vars.push(variable(ek, str(ev)))
          }
        }
        break
      case 'devices':
        spec.devices = (Array.isArray(v) ? v : [])
          .map((d) => (isMap(d) ? [str(d.source), str(d.target)].filter(Boolean).join(':') : str(d)))
          .filter(Boolean)
          .join('\n')
        break
      case 'cap_add':
        spec.capAdd = (Array.isArray(v) ? v : []).map(str).filter(Boolean).join(', ')
        break
      default:
        skipped.push(k)
    }
  }
  if (skipped.length) note(n, `Nicht übernommen: ${skipped.join(', ')}.`, `Not taken over: ${skipped.join(', ')}.`)
  const name = appSlug(str(doc.name).includes('$') ? '' : str(doc.name)) || appSlug(str(svc.container_name)) || appSlug(names[0]) || imageName(spec.image)
  return { spec, name, notes: n.list, lossy: n.lossy }
}

const emptyMap = (v: Y | undefined) => v === null || v === undefined || (isMap(v) && Object.values(v).every((x) => x === null || (isMap(x) && Object.keys(x).length === 0)))
