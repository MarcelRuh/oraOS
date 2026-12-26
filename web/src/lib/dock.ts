// Das konfigurierbare Dock: welche Programme und Apps unten angeheftet sind.
// Gespeichert pro Benutzer unter /home/dock als Liste von Schlüsseln:
//   "sys:<pfad>"  – eingebautes Programm (z. B. "sys:/files")
//   "app:<id>"    – installierte App
// Solange nichts gespeichert ist (custom=false), gilt die Standardauswahl.
import { useRef, useState } from 'react'
import { api, errorText, sessionEnd, type S } from '../api/client'
import { appIconUrl } from './appIcon'
import { appsFor, type SystemApp } from './apps'
import { useHomeIcons } from './homeIcons'
import { usePrefs } from './prefs'
import { useSession } from './session'
import { useApi } from './useApi'
import type { TileMenuItem } from '../components/TileMenu'

export type DockEntry = {
  key: string
  label: string
  desc: string
  app?: SystemApp // eingebautes Programm (Fenster-Schlüssel = app.path)
  img?: string // Symbol einer installierten App
  to?: string
  href?: string // läuft in eigenem Tab
}

export const sysKey = (path: string) => `sys:${path}`
export const appKey = (id: string) => `app:${id}`

export type Dock = ReturnType<typeof useDock>

export function useDock(installed: S['App'][] | undefined) {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  const [session] = useState(sessionEnd)
  const saved = useApi<S['HomeDock']>('/home/dock')
  const [local, setLocal] = useState<S['HomeDock'] | null>(null)
  const [err, setErr] = useState('')
  // Änderungen gehen nacheinander raus, sonst kann die ältere zuletzt ankommen.
  const queue = useRef<{ chain: Promise<unknown>; last: number }>({ chain: Promise.resolve(), last: 0 })
  const ownIcons = useHomeIcons()

  const sys = appsFor(isAdmin)
  const all = new Map<string, DockEntry>()
  for (const a of sys)
    all.set(sysKey(a.path), {
      key: sysKey(a.path),
      label: t(a.de, a.en),
      desc: t(a.descDe, a.descEn),
      app: a,
      to: a.path,
    })
  for (const a of installed ?? []) {
    const web = a.state === 'running' && a.webUrl ? a.webUrl : undefined
    all.set(appKey(a.id), {
      key: appKey(a.id),
      label: a.name,
      desc: web ? t('Öffnet in neuem Tab', 'Opens in a new tab') : t('Verwalten unter „Apps“', 'Manage in “Apps”'),
      img: ownIcons[appKey(a.id)] ?? appIconUrl(a),
      href: web,
      to: web ? undefined : '/apps?view=installed',
    })
  }

  const defaults = sys.map((a) => sysKey(a.path))
  const state = local ?? saved.data ?? { custom: false, keys: [] }
  const custom = state.custom
  const keys = custom ? state.keys : defaults
  const pinned = keys.flatMap((k) => all.get(k) ?? [])

  // Beim Speichern Verwaistes (deinstallierte Apps) nur entfernen, wenn die Liste geladen ist.
  const tidy = (list: string[]) => list.filter((k, i) => list.indexOf(k) === i && (all.has(k) || (k.startsWith('app:') && isAdmin && !installed)))

  const send = (next: S['HomeDock'], write: () => Promise<unknown>) => {
    const mine = ++queue.current.last
    setLocal(next)
    queue.current.chain = queue.current.chain
      .then(async () => {
        if (session.aborted) return
        await write()
        if (!session.aborted) await saved.reload()
      })
      .catch((e: unknown) => {
        if (session.aborted) return
        // Folgt noch eine Änderung, gilt deren Stand.
        if (mine === queue.current.last) setLocal(null)
        setErr(errorText(e))
      })
  }

  const save = (next: string[]) => {
    const body = { keys: tidy(next) }
    setErr('')
    send({ custom: true, keys: body.keys }, () => api.put<S['HomeDock']>('/home/dock', body))
  }

  const isPinned = (key: string) => keys.includes(key)
  const pin = (key: string) => {
    if (!isPinned(key)) save([...keys, key])
  }
  const unpin = (key: string) => save(keys.filter((k) => k !== key))
  // Um eine Position im sichtbaren Dock verschieben (unsichtbare Einträge bleiben, wo sie sind).
  const shift = (key: string, dir: -1 | 1) => {
    const vis = pinned.map((e) => e.key)
    const i = vis.indexOf(key)
    const j = i + dir
    if (i < 0 || j < 0 || j >= vis.length) return
    const next = [...keys]
    const a = next.indexOf(vis[i])
    const b = next.indexOf(vis[j])
    ;[next[a], next[b]] = [next[b], next[a]]
    save(next)
  }
  const reset = () => {
    setErr('')
    send({ custom: false, keys: [] }, () => api.del('/home/dock'))
  }

  return {
    all,
    pinned,
    custom,
    isPinned,
    pin,
    unpin,
    shift,
    reset,
    err,
    clearErr: () => setErr(''),
  }
}

// Menüeinträge für einen Dock- bzw. Startmenü-Eintrag (reine Daten, Auswahl über die id).
export function dockMenu(t: (de: string, en: string) => string, dock: Dock, e: DockEntry, opt: { running: boolean; where: 'dock' | 'launcher' }): TileMenuItem[] {
  const out: TileMenuItem[] = [
    {
      id: 'open',
      label: t('Öffnen', 'Open'),
      icon: e.href ? 'external' : 'arrow',
    },
  ]
  if (opt.running)
    out.push({
      id: 'close',
      label: t('Fenster schließen', 'Close window'),
      icon: 'x',
    })
  const pinned = dock.isPinned(e.key)
  if (pinned && opt.where === 'dock') {
    const i = dock.pinned.findIndex((p) => p.key === e.key)
    out.push(
      {
        id: 'left',
        label: t('Nach links', 'Move left'),
        icon: 'back',
        sep: true,
        disabled: i <= 0,
      },
      {
        id: 'right',
        label: t('Nach rechts', 'Move right'),
        icon: 'arrow',
        disabled: i < 0 || i === dock.pinned.length - 1,
      },
    )
  }
  if (pinned)
    out.push({
      id: 'unpin',
      label: t('Aus Dock entfernen', 'Remove from Dock'),
      icon: 'minus',
      sep: true,
    })
  else
    out.push({
      id: 'pin',
      label: t('Im Dock anzeigen', 'Keep in Dock'),
      icon: 'plus',
      sep: true,
    })
  if (dock.custom)
    out.push({
      id: 'reset',
      label: t('Dock zurücksetzen', 'Reset Dock'),
      icon: 'undo',
    })
  return out
}
