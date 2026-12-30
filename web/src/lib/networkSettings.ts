// Mehrere Netzwerkkarten gemeinsam einstellen: Entwürfe vorbelegen, zusammen
// prüfen und als eine Anfrage senden. Die Regeln entsprechen denen des Dienstes.
import type { S } from '../api/client'

type View = S['NetworkView']
type Iface = S['NetworkInterface']
type Change = S['NetworkChange']
type T = (de: string, en: string) => string

/** Eingaben zu einer Karte. Bei localOnly und DHCP bleiben die übrigen Felder nur gemerkt. */
export type Draft = { mode: 'dhcp' | 'static'; address: string; gateway: string; dns: string; localOnly: boolean }
export type Drafts = Record<string, Draft>
export type DraftErrors = { address?: string; gateway?: string; dns?: string }

const IPV4 = /^((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)$/
const validIP = (s: string) => IPV4.test(s)
// IPv6 ohne Zone (fe80::1%eth0 kann kein DNS-Server in resolv.conf sein).
// Der URL-Parser prüft die Schreibweise vollständig.
const validIP6 = (s: string) => {
  if (!s.includes(':') || s.includes('%') || s.includes('/')) return false
  try {
    return new URL(`http://[${s}]/`).hostname !== ''
  } catch {
    return false
  }
}
const bare = (cidr: string) => cidr.split('/')[0]
const num = (ip: string) => ip.split('.').reduce((n, part) => n * 256 + Number(part), 0)

// Netz einer Adresse mit Präfix; first und last sind Netz- und Broadcast-Adresse.
function subnet(cidr: string) {
  const [ip, prefix, ...rest] = cidr.split('/')
  if (rest.length || !validIP(ip) || !/^\d{1,2}$/.test(prefix ?? '') || Number(prefix) > 32) return undefined
  const size = 2 ** (32 - Number(prefix))
  const first = num(ip) - (num(ip) % size)
  return { prefix: Number(prefix), first, last: first + size - 1 }
}
const inside = (net: { first: number; last: number }, ip: string) => num(ip) > net.first && num(ip) < net.last

// Vorbelegung für DNS: Liefert der Router IPv4-Server, nur diese – IPv6-
// Adressen aus dem Präfix des Anbieters ändern sich oft. resolv.conf nimmt
// höchstens drei Server.
const dnsDefault = (list: string[]) => {
  const v4 = list.filter(validIP)
  return (v4.length ? v4 : list).slice(0, 3)
}
const dnsList = (s: string) => [...new Set(s.split(/[\s,;]+/).filter(Boolean))]

// Über diese Karte läuft die Verbindung ins Internet: festes Gateway oder aktive Standardroute.
function isMain(view: View, drafts: Drafts, i: Iface) {
  const d = drafts[i.name]
  if ((d?.mode ?? i.mode) === 'static') return d ? !d.localOnly : !!i.gateway
  return i.name === view.gatewayIface
}

/** Vorbelegung einer Karte. Gibt es schon eine andere Hauptkarte, ist eine neue feste Adresse nur lokal. */
export function startDraft(view: View, drafts: Drafts, iface: Iface): Draft {
  const others = view.interfaces.filter((i) => i.name !== iface.name)
  // Die Standardroute kann auch über eine Bridge laufen, die hier nicht als Karte erscheint.
  const hidden = !!view.gatewayIface && !view.interfaces.some((i) => i.name === view.gatewayIface)
  const address = iface.address || iface.addresses.find((a) => validIP(bare(a))) || ''
  const net = subnet(address)
  const router = view.gateway && (!net || inside(net, view.gateway)) ? view.gateway : ''
  return {
    mode: iface.mode === 'static' ? 'static' : 'dhcp',
    address,
    gateway: iface.gateway || router,
    dns: (iface.dns.length ? iface.dns : dnsDefault(view.dns)).join(', '),
    localOnly: iface.mode === 'static' ? !iface.gateway : others.length > 0 && (hidden || others.some((i) => isMain(view, drafts, i))),
  }
}

export function toChange(iface: string, d: Draft): Change {
  if (d.mode === 'dhcp') return { iface, mode: 'dhcp' }
  if (d.localOnly) return { iface, mode: 'static', address: d.address, localOnly: true }
  return { iface, mode: 'static', address: d.address, gateway: d.gateway, dns: dnsList(d.dns) }
}

function draftErrors(d: Draft, t: T): DraftErrors {
  const e: DraftErrors = {}
  if (d.mode === 'dhcp') return e
  const net = subnet(d.address)
  const ip = bare(d.address)
  if (!net) e.address = t('Bitte als IPv4-Adresse mit Präfix angeben, z. B. 192.168.178.20/24.', 'Please enter an IPv4 address with prefix, e.g. 192.168.178.20/24.')
  else if (net.prefix < 8 || net.prefix > 30) e.address = t('Das Präfix muss zwischen /8 und /30 liegen (üblich ist /24).', 'The prefix must be between /8 and /30 (usually /24).')
  else if (/^(0|127|22[4-9]|23\d)\.|^169\.254\./.test(ip)) e.address = t('Diese Adresse kann das Gerät nicht verwenden.', 'The device cannot use this address.')
  else if (!inside(net, ip)) e.address = t('Das ist die Netz- oder Broadcast-Adresse – bitte eine dazwischen wählen.', 'This is the network or broadcast address – please pick one in between.')
  if (d.localOnly) return e
  if (!validIP(d.gateway)) e.gateway = t('Keine gültige IPv4-Adresse.', 'Not a valid IPv4 address.')
  else if (net && !inside(net, d.gateway)) e.gateway = t('Muss im selben Netz wie die Adresse liegen.', 'Must be in the same network as the address.')
  const dns = dnsList(d.dns)
  if (dns.length > 3) e.dns = t(`Höchstens 3 Server (jetzt ${dns.length}).`, `At most 3 servers (now ${dns.length}).`)
  else if (!dns.every((s) => validIP(s) || validIP6(s))) e.dns = t('Bitte nur gültige IP-Adressen eintragen.', 'Please enter valid IP addresses only.')
  return e
}

// Widersprüche im Endzustand aller Karten. Nur solche, an denen eine geänderte
// Karte beteiligt ist – alte Besonderheiten sperren andere Änderungen nicht.
function conflict(view: View, changes: Change[], t: T): string {
  const used = new Map<string, string>()
  const gateways = new Map<string, string>()
  const moved = (name: string) => changes.some((c) => c.iface === name)
  for (const i of view.interfaces.filter((x) => !moved(x.name))) {
    // Unverändert: Eingestellte und tatsächlich vergebene Adressen bleiben belegt.
    for (const ip of [i.address ?? '', ...i.addresses].map(bare).filter(validIP)) used.set(ip, i.name)
    if (i.gateway) gateways.set(i.name, i.gateway)
  }
  const router = view.gatewayIface && !moved(view.gatewayIface) ? view.gateway : ''
  for (const c of changes) {
    const ip = bare(c.address ?? '')
    if (validIP(ip)) {
      const other = used.get(ip)
      if (other) return t(`${other} und ${c.iface} hätten beide die Adresse ${ip}. Jede Karte braucht eine eigene.`, `${other} and ${c.iface} would have the same address ${ip}. Each adapter needs its own.`)
      if (ip === router) return t(`${ip} ist die Adresse des Routers. ${c.iface} braucht eine andere.`, `${ip} is the router's address. ${c.iface} needs a different one.`)
      used.set(ip, c.iface)
    }
    if (c.gateway) gateways.set(c.iface, c.gateway)
  }
  if (gateways.size > 1 && changes.some((c) => c.gateway)) {
    const names = [...gateways.keys()].join(', ')
    return t(`Nur eine Karte darf ein Gateway haben (jetzt ${names}). Schalte bei den anderen „Nur lokales Netz“ ein.`, `Only one adapter may have a gateway (now ${names}). Turn on “Local network only” for the others.`)
  }
  const own = [...gateways.values()].find((g) => used.has(g))
  return own ? t(`Das Gateway ${own} ist eine eigene Adresse dieses Geräts (${used.get(own)}). Trage hier den Router ein.`, `The gateway ${own} is this device's own address (${used.get(own)}). Enter the router here.`) : ''
}

/** Alle änderbaren Karten mit Entwurf und Fehlern, dazu die gemeinsame Änderung. */
export function planNetwork(view: View, drafts: Drafts, t: T) {
  const cards = view.interfaces
    .filter((i) => i.mode !== 'other')
    .map((iface) => {
      const start = startDraft(view, drafts, iface)
      const draft = drafts[iface.name] ?? start
      const change = toChange(iface.name, draft)
      const changed = JSON.stringify(change) !== JSON.stringify(toChange(iface.name, start))
      return { iface, draft, change, changed, errors: changed ? draftErrors(draft, t) : {} }
    })
  const changes = cards.filter((c) => c.changed).map((c) => c.change)
  const problem = changes.length ? conflict(view, changes, t) : ''
  return {
    cards,
    changes,
    problem,
    ready: changes.length > 0 && !problem && cards.every((c) => Object.keys(c.errors).length === 0),
    /** Danach hat keine Karte mehr einen Weg ins Internet. */
    offline: view.interfaces.every((i) => cards.some((c) => c.iface === i && c.change.localOnly)),
  }
}

/** Erste Karte wie bisher, weitere in additional – alles in einer Anfrage. */
export function networkInput([first, ...additional]: Change[]): S['NetworkInput'] {
  return additional.length ? { ...first, additional } : first
}

/** Alle Karten einer laufenden Umstellung; ältere Dienste melden nur eine. */
export const pendingChanges = (p: S['NetworkPending']): Change[] => (p.changes?.length ? p.changes : [{ iface: p.iface, mode: p.mode, address: p.address }])

export function describeChange(c: Change, t: T): string {
  if (c.mode === 'dhcp') return t('Automatisch (DHCP)', 'Automatic (DHCP)')
  return [c.address || '–', c.localOnly && t('Nur lokales Netz', 'Local network only'), c.gateway && `Gateway ${c.gateway}`, c.dns?.length && `DNS ${c.dns.join(', ')}`].filter(Boolean).join(' · ')
}
