// Regeln für Plattentausch, Handy-Meldungen und Raspberry-Pi-Hinweise. Ohne Oberfläche, damit alles testbar bleibt.
import type { S } from '../api/client'
import type { PiStatus } from './piHealth'

type T = (de: string, en: string) => string
type Vdev = S['Vdev']
type Pool = Pick<S['Pool'], 'name' | 'vdevs' | 'scan'>

/* ---------------------------------------------------------------- Plattentausch */

const online = (v: Vdev) => v.state.toUpperCase() === 'ONLINE'
const members = (vs: Vdev[] | undefined): Vdev[] => (vs ?? []).flatMap((v) => (v.children?.length ? members(v.children) : [v]))

export type SwapRisk = { redundant: boolean; others: Vdev[] }

/** Ist der Verbund dieser Platte ausfallsicher, und welche anderen Platten darin sind auffällig? */
export function swapRisk(vdevs: Vdev[] | undefined, guid: string, group?: Vdev): SwapRisk | undefined {
  for (const v of vdevs ?? []) {
    if (v.children?.length) {
      const hit = swapRisk(v.children, guid, /^(mirror|raidz|draid)/.test(v.type) ? v : group)
      if (hit) return hit
    } else if (v.guid === guid) {
      return { redundant: !!group, others: group ? members([group]).filter((x) => x.guid !== guid && !online(x)) : [] }
    }
  }
  return undefined
}

/** ZFS hält alte und neue Platte während des Tauschs in einer eigenen Gruppe zusammen. */
function replacing(vs: Vdev[] | undefined): Vdev[] {
  return (vs ?? []).flatMap((v) => (!v.children?.length ? [] : v.type === 'replacing' || /^replacing(-\d+)?$/.test(v.name) ? [v] : replacing(v.children)))
}

export const isSwapping = (pool: Pick<Pool, 'vdevs'>) => replacing(pool.vdevs).length > 0

/** Ein vorbereiteter Tausch. Nach dem Ende kennt der Server die alte Platte nicht mehr. */
export type SwapMemory = { pool: string; old: string; oldName: string; oldSerial: string; next: string; nextName: string; at: number }
export type SwapState = 'running' | 'open' | 'check' | 'done'
export type SwapNews = { pool: string; state: SwapState; memory?: SwapMemory }

const samePath = (v: Vdev, byId: string) => !!v.path && (v.path === byId || v.path.startsWith(`${byId}-part`))

/** Stand jedes Tauschs, allein aus den Serverdaten. Ein nur vorbereiteter oder verworfener Tausch erscheint nicht. */
export function swapNews(pools: Pool[], memories: SwapMemory[], isDisk: (v: Vdev, byId: string) => boolean = samePath): SwapNews[] {
  return pools.flatMap((pool) => {
    const rebuilding = pool.scan?.state === 'scanning' && pool.scan.function === 'resilver'
    const own = memories.filter((m) => m.pool === pool.name)
    const all = members(pool.vdevs)
    const news: SwapNews[] = replacing(pool.vdevs).map((group) => ({
      pool: pool.name,
      state: rebuilding ? 'running' : 'open',
      memory: own.find((m) => members([group]).some((v) => v.guid === m.old)),
    }))
    for (const memory of own) {
      if (all.some((v) => v.guid === memory.old)) continue
      const next = all.find((v) => samePath(v, memory.next) || isDisk(v, memory.next))
      if (!next) continue
      const lost = pool.scan?.function === 'resilver' && pool.scan.errors > 0
      news.push({ pool: pool.name, memory, state: rebuilding ? 'running' : online(next) && !lost ? 'done' : 'check' })
    }
    return news
  })
}

const SWAPS = 'oraos.diskSwaps'
const KEEP = 60 * 86_400_000
const TEXTS = ['pool', 'old', 'oldName', 'oldSerial', 'next', 'nextName'] as const

export function parseSwaps(text: string | null, now = Date.now()): SwapMemory[] {
  try {
    const list: unknown = JSON.parse(text ?? '[]')
    if (!Array.isArray(list)) return []
    return list.filter((m): m is SwapMemory => !!m && typeof m === 'object' && TEXTS.every((k) => typeof m[k] === 'string') && !!m.old && !!m.next && typeof m.at === 'number' && Math.abs(now - m.at) < KEEP)
  } catch {
    return []
  }
}

export const forgetSwap = (list: SwapMemory[], m: SwapMemory) => list.filter((x) => x.pool !== m.pool || x.old !== m.old)
export const rememberSwap = (list: SwapMemory[], m: SwapMemory) => [m, ...forgetSwap(list, m)].slice(0, 8)

export function loadSwaps(): SwapMemory[] {
  try {
    return parseSwaps(localStorage.getItem(SWAPS))
  } catch {
    return []
  }
}

export function saveSwaps(list: SwapMemory[]): SwapMemory[] {
  try {
    if (list.length) localStorage.setItem(SWAPS, JSON.stringify(list))
    else localStorage.removeItem(SWAPS)
  } catch {
    // Ohne Speicher gilt die Merkhilfe bis zum Neuladen der Seite.
  }
  return list
}

/* ---------------------------------------------------------------- Handy-Meldungen */

export type PhoneKind = 'ntfy' | 'telegram'
export type PhoneForm = { kind: PhoneKind; successes: boolean; name: string; topic: string; server: string; token: string; chatId: string }

// 32 gut unterscheidbare Zeichen: jedes Zufallsbyte ergibt ohne Verzerrung ein Zeichen.
const LETTERS = 'abcdefghijkmnpqrstuvwxyz23456789'

/** Bei ntfy ist das Thema zugleich das Passwort, deshalb 100 Bit Zufall. */
export const randomTopic = () => 'oraos-' + Array.from(crypto.getRandomValues(new Uint8Array(20)), (b) => LETTERS[b % 32]).join('')

/** Eingabefehler nach Feld; dieselben Regeln prüft der Server noch einmal. */
export function phoneErrors(f: PhoneForm, t: T): Partial<Record<'name' | 'topic' | 'server' | 'token' | 'chatId', string>> {
  const errors: ReturnType<typeof phoneErrors> = {}
  if (!f.name.trim()) errors.name = t('Gib einen Namen ein.', 'Enter a name.')
  if (f.kind === 'ntfy') {
    if (!/^[A-Za-z0-9_-]{1,64}$/.test(f.topic.trim())) errors.topic = t('Erlaubt sind 1 bis 64 Buchstaben, Ziffern, - und _.', 'Use 1 to 64 letters, digits, - and _.')
    if (f.server.trim() && !/^https?:\/\/[^\s/]+/.test(f.server.trim())) errors.server = t('Die Adresse beginnt mit https://.', 'The address starts with https://.')
  } else {
    if (!/^[0-9]{5,15}:[A-Za-z0-9_-]{30,50}$/.test(f.token.trim())) errors.token = t('Kopiere das ganze Token von @BotFather, zum Beispiel 123456789:AA…', 'Copy the whole token from @BotFather, for example 123456789:AA…')
    if (!/^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{3,31})$/.test(f.chatId.trim())) errors.chatId = t('Eine Chat-ID besteht aus Ziffern, zum Beispiel 123456789.', 'A chat ID consists of digits, for example 123456789.')
  }
  return errors
}

export function phoneInput(f: PhoneForm): S['ChannelInput'] {
  const secret = f.kind === 'telegram' ? f.token.trim() : ''
  const server = f.server.trim()
  return {
    kind: f.kind,
    name: f.name.trim(),
    minLevel: f.successes ? 'info' : 'warning',
    enabled: true,
    config: f.kind === 'telegram' ? { chatId: f.chatId.trim() } : { topic: f.topic.trim(), ...(server ? { server } : {}) },
    ...(secret ? { secret } : {}),
  }
}

export type PhoneReach = 'none' | 'filtered' | 'critical' | 'problems' | 'all'

/** Was von den Sicherungen über die aktiven Handy-Wege ankommt; der weiteste Weg zählt. */
export function phoneReach(channels: (Pick<S['Channel'], 'kind' | 'minLevel' | 'enabled'> & { categories?: string[] })[]): PhoneReach {
  const phones = channels.filter((c) => c.enabled && c.kind !== 'email')
  // Ohne Angabe gilt kein Filter.
  const levels = phones.filter((c) => c.categories?.includes('backup') ?? true).map((c) => c.minLevel)
  if (phones.length && !levels.length) return 'filtered'
  return levels.includes('info') ? 'all' : levels.includes('warning') ? 'problems' : levels.length ? 'critical' : 'none'
}

/* ---------------------------------------------------------------- Raspberry Pi */

const HOUR = 3600
const DAY = 24 * HOUR
/** Ab so vielen Trennungen je Tag ist es kein einzelnes Abziehen mehr. */
const DROPS = 3

export type PiHint = { id: 'powerPast' | 'usb'; title: string; text: string; recent: boolean }

/** Ergänzt die Tipps des Servers um das, was seit dem Start aufgefallen ist. `recent` gehört auch auf die Startseite. */
export function piHints(p: PiStatus | undefined, t: T, now = Date.now() / 1000): PiHint[] {
  if (!p?.pi) return []
  const hints: PiHint[] = []
  const weakNow = p.undervoltage || (p.advice ?? []).includes('power')
  if (p.powerHistory && !weakNow) {
    hints.push({
      id: 'powerPast',
      recent: false,
      title: t('Der Strom war zeitweise zu schwach', 'Power was too weak at times'),
      text: t(
        'Gerade reicht er. Kommt der Hinweis nach einem Neustart wieder, nimm das offizielle Netzteil und versorge USB-Festplatten über einen Hub mit eigenem Stromanschluss.',
        'It is sufficient right now. If this returns after a restart, use the official power supply and connect USB drives to a powered hub.',
      ),
    })
  }
  const drops = p.usbDisconnects ?? 0
  const last = p.usbLast ? now - p.usbLast : Infinity
  const days = Math.max(1, (now - (p.observedSince ?? now)) / DAY)
  if (last < DAY && drops >= DROPS * days) {
    hints.push({
      id: 'usb',
      recent: last < HOUR,
      title: t('USB-Geräte trennen sich häufig', 'USB devices disconnect often'),
      text: weakNow || p.powerHistory
        ? t(
            'Hast du nichts abgezogen, prüfe zuerst das Netzteil: Der Pi hat auch zu wenig Strom gemeldet. Danach Kabel und Hub tauschen.',
            'If you did not unplug anything, check the power supply first: the Pi also reported too little power. Then try another cable and hub.',
          )
        : t(
            'Hast du nichts abgezogen, probiere ein anderes Kabel und einen anderen Anschluss. Festplatten ohne eigenes Netzteil gehören an einen Hub mit Stromanschluss.',
            'If you did not unplug anything, try another cable and port. Connect drives without their own power supply to a powered hub.',
          ),
    })
  }
  return hints
}
