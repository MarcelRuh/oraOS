// Welche Platte sichert was, und wo liegt eine gesuchte Datei? Nur Zuordnung, keine Oberfläche.
import type { S } from '../api/client'

type Inventory = S['SyncInventory']
type Route = Inventory['routes'][number]
type Match = Inventory['matches'][number]

export type Drive = { id: string; name: string; kind: Route['kind']; online: boolean; routes: Route[] }
export type Link = { source: number; drive: number; online: boolean; both: boolean }

/** Ein Ziel kann mehrere Quellen aufnehmen, eine Quelle mehrere Ziele haben. */
export function driveMap(routes: Route[]): { sources: string[]; drives: Drive[]; links: Link[] } {
  const sources = [...new Set(routes.map(r => r.source))]
  const drives: Drive[] = []
  const links: Link[] = []
  for (const r of routes) {
    let drive = drives.find(d => d.id === r.target)
    if (!drive) drives.push(drive = { id: r.target, name: r.name, kind: r.kind, online: false, routes: [] })
    drive.routes.push(r)
    drive.online ||= r.online
    const source = sources.indexOf(r.source), index = drives.indexOf(drive)
    const link = links.find(l => l.source === source && l.drive === index)
    if (link) {
      link.online ||= r.online
      link.both ||= r.mode === 'both'
    } else links.push({ source, drive: index, online: r.online, both: r.mode === 'both' })
  }
  return { sources, drives, links }
}

export type Place = { target: string; name: string; online: boolean; stamp: number; bytes: number; digest: string }
export type Located = { key: string; path: string; plan: string; places: Place[]; differs: boolean }

/** Fasst Treffer zu Dateien zusammen: eine Zeile je Datei mit allen Platten, auf denen sie liegt. */
export function locate(matches: Match[], routes: Route[]): Located[] {
  const byRoute = new Map(routes.map(r => [r.revision + ':' + r.target, r]))
  const files = new Map<string, Located>()
  for (const m of matches) {
    const r = byRoute.get(m.revision + ':' + m.target)
    if (!r) continue
    const key = m.revision + ':' + m.path
    const file = files.get(key) ?? { key, path: m.path, plan: r.plan || r.source, places: [], differs: false }
    file.places.push({ target: m.target, name: r.name, online: r.online, stamp: m.stamp, bytes: m.bytes, digest: m.digest })
    file.differs = file.places.some(p => p.digest !== file.places[0].digest)
    files.set(key, file)
  }
  return [...files.values()]
}
