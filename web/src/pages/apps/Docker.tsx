// Docker im App-Bereich: Container, Images, Volumes und Netzwerke ansehen und
// einzeln verwalten. Was erlaubt ist, entscheidet der Dienst (actions); hier
// steht nur, warum etwas fehlt. Entfernt wird immer genau ein Objekt.
import { useState } from 'react'
import { api, ApiError, enc, errorText } from '../../api/client'
import { useApi, useInterval } from '../../lib/useApi'
import { useEvents } from '../../lib/events'
import { usePrefs } from '../../lib/prefs'
import { dateTime } from '../../lib/format'
import type { IconName } from '../../components/icons'
import { Alert, Badge, Button, ErrorText, IconButton, Loading, Modal, Tabs, TextField } from '../../components/ui'
import { CleanupCard } from './Cleanup'
import type { T } from './form'

type Kind = 'container' | 'image' | 'volume' | 'network'
type Action = 'start' | 'stop' | 'restart' | 'remove'
type DockerObject = { id: string; name: string; app: string; appName: string; usedBy: string[]; actions: Action[]; hint: string }
type DockerContainer = DockerObject & { image: string; state: string; health: string; project: string; ports: string; created: number }
type DockerImage = DockerObject & { tags: string[]; size: string; created: number }
type DockerVolume = DockerObject & { driver: string; project: string }
type DockerNetwork = DockerObject & { driver: string; internal: boolean; project: string }
type DockerOverview = { containers: DockerContainer[]; images: DockerImage[]; volumes: DockerVolume[]; networks: DockerNetwork[] }
type DockerPreview = { token: string; message: string; confirm: string }
type Tone = 'ok' | 'warn' | 'crit' | 'info' | 'neutral'

// Row ist die gemeinsame Darstellung aller vier Arten.
type Row = { kind: Kind; o: DockerObject; badge?: { tone: Tone; text: string }; health?: { tone: Tone; text: string }; facts: string[] }

const PATH = '/docker'
const ACTIONS: Record<Exclude<Action, 'remove'>, { icon: IconName; de: string; en: string }> = {
  start: { icon: 'play', de: 'Starten', en: 'Start' },
  stop: { icon: 'stop', de: 'Anhalten', en: 'Stop' },
  restart: { icon: 'refresh', de: 'Neu starten', en: 'Restart' },
}

function containerState(s: string, t: T): { tone: Tone; text: string } {
  switch (s) {
    case 'running':
      return { tone: 'ok', text: t('Läuft', 'Running') }
    case 'paused':
      return { tone: 'warn', text: t('Pausiert', 'Paused') }
    case 'restarting':
      return { tone: 'warn', text: t('Startet immer wieder', 'Restarting') }
    case 'exited':
      return { tone: 'neutral', text: t('Angehalten', 'Stopped') }
    case 'created':
      return { tone: 'neutral', text: t('Nie gestartet', 'Never started') }
    case 'removing':
      return { tone: 'info', text: t('Wird entfernt', 'Removing') }
    case 'dead':
      return { tone: 'crit', text: t('Defekt', 'Dead') }
    default:
      return { tone: 'neutral', text: s }
  }
}

function healthState(h: string, t: T): { tone: Tone; text: string } | undefined {
  switch (h) {
    case 'healthy':
      return { tone: 'ok', text: t('Gesund', 'Healthy') }
    case 'unhealthy':
      return { tone: 'crit', text: t('Fehlerhaft', 'Unhealthy') }
    case 'starting':
      return { tone: 'info', text: t('Wird geprüft', 'Checking') }
    default:
      return undefined
  }
}

// reason erklärt, warum sich etwas nicht entfernen lässt.
function reason({ kind, o }: Row, state: string, t: T, lang: string): string {
  if (o.app) return t(`Gehört zur App „${o.appName}“ und wird dort verwaltet.`, `Belongs to the app “${o.appName}” and is managed there.`)
  if (o.usedBy.length > 0) return t(`Benutzt von: ${o.usedBy.join(', ')}`, `Used by: ${o.usedBy.join(', ')}`)
  if (!o.hint || lang === 'de') return o.hint
  if (kind === 'network') return 'This network is built into Docker.'
  return ['running', 'paused', 'restarting'].includes(state) ? 'Stop it before removing.' : 'Docker is working on this container.'
}

// removeText ist die Vorschau; der Dienst liefert sie nur auf Deutsch.
function removeText(kind: Kind, o: DockerObject, p: DockerPreview, lang: string): string {
  if (lang === 'de') return p.message
  switch (kind) {
    case 'container':
      return `The container “${o.name}” will be removed. Everything it stored outside volumes and mounted folders is lost. Volumes and the image stay.`
    case 'image': {
      const tags = (o as DockerImage).tags
      return `The image ${tags.length > 1 ? `will be removed with all its names: ${tags.join(', ')}` : `“${o.name}” will be removed`}. If it is needed again, it has to be downloaded or built again.`
    }
    case 'volume':
      return `The volume “${o.name}” and all data in it will be deleted permanently. This cannot be undone.`
    case 'network':
      return `The network “${o.name}” will be removed.`
  }
}

function rowsOf(d: DockerOverview, kind: Kind, t: T, lang: 'de' | 'en'): Row[] {
  const created = (n: number) => (n ? t(`Erstellt ${dateTime(new Date(n * 1000).toISOString(), lang)}`, `Created ${dateTime(new Date(n * 1000).toISOString(), lang)}`) : '')
  const project = (p: string) => (p ? t(`Projekt ${p}`, `Project ${p}`) : '')
  switch (kind) {
    case 'container':
      return d.containers.map((o) => ({ kind, o, badge: containerState(o.state, t), health: healthState(o.health, t), facts: [o.image, o.ports, o.app ? '' : project(o.project), created(o.created)] }))
    case 'image':
      return d.images.map((o) => ({ kind, o, facts: [o.size, o.tags.filter((x) => x !== o.name).join(', '), created(o.created)] }))
    case 'volume':
      return d.volumes.map((o) => ({ kind, o, facts: [o.driver, o.app ? '' : project(o.project)] }))
    case 'network':
      return d.networks.map((o) => ({ kind, o, facts: [o.driver, o.internal ? t('nur intern', 'internal only') : '', o.app ? '' : project(o.project)] }))
  }
}

export function DockerView({ search }: { search: string }) {
  const { t, lang } = usePrefs()
  const docker = useApi<DockerOverview>(PATH)
  const [kind, setKind] = useState<Kind>('container')
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [remove, setRemove] = useState<Row | null>(null)
  const [logs, setLogs] = useState<DockerObject | null>(null)
  // Container ändern sich auch ohne oraOS, etwa auf der Kommandozeile.
  useInterval(() => void docker.reload(), 15_000)
  useEvents(['apps.changed'], () => void docker.reload())

  const act = async (o: DockerObject, action: Action) => {
    setBusy(o.id + action)
    setErr('')
    try {
      await api.post(`${PATH}/action`, { kind: 'container', id: o.id, action, token: '', confirm: '' })
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy('')
      void docker.reload()
    }
  }

  const d = docker.data
  const q = search.trim().toLocaleLowerCase()
  const all = d ? rowsOf(d, kind, t, lang) : []
  const rows = q ? all.filter((r) => [r.o.name, r.o.appName, ...r.facts].some((v) => v.toLocaleLowerCase().includes(q))) : all

  return (
    <div className="space-y-4">
      <p className="text-sm text-stone-600 dark:text-stone-400">
        {t(
          'Alles, was Docker auf diesem Server kennt, auch ohne oraOS angelegte Container. Installierte Apps verwaltest du weiter unter „Installiert“.',
          'Everything Docker knows on this server, including containers created outside oraOS. Installed apps are still managed under “Installed”.',
        )}
      </p>
      {docker.loading && <Loading />}
      {docker.error && (
        <Alert tone="crit" title={t('Docker konnte nicht abgefragt werden.', 'Could not query Docker.')}>
          <p>{docker.error}</p>
          <Button size="sm" icon="refresh" className="mt-3" onClick={() => void docker.reload()}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        </Alert>
      )}
      {d && (
        <>
          <Tabs<Kind>
            value={kind}
            onChange={setKind}
            tabs={[
              { id: 'container', label: t('Container', 'Containers'), count: d.containers.length },
              { id: 'image', label: 'Images', count: d.images.length },
              { id: 'volume', label: 'Volumes', count: d.volumes.length },
              { id: 'network', label: t('Netzwerke', 'Networks'), count: d.networks.length },
            ]}
          />
          <ErrorText error={err} />
          {kind === 'image' && <CleanupCard />}
          {rows.length === 0 ? (
            <p className="py-12 text-center text-sm text-stone-500">{q ? t('Nichts gefunden.', 'Nothing found.') : t('Hier gibt es noch nichts.', 'Nothing here yet.')}</p>
          ) : (
            <ul className="divide-y divide-stone-200/80 rounded-xl bg-white/80 ring-1 ring-stone-200/90 dark:divide-white/[0.07] dark:bg-white/[0.035] dark:ring-white/[0.07]">
              {rows.map((r) => (
                <DockerRow
                  key={r.o.id}
                  row={r}
                  busy={busy}
                  onAction={(a) => void act(r.o, a)}
                  onRemove={() => setRemove(r)}
                  onLogs={() => setLogs(r.o)}
                />
              ))}
            </ul>
          )}
        </>
      )}
      {remove && (
        <RemoveDialog
          kind={remove.kind}
          o={remove.o}
          onClose={() => setRemove(null)}
          onDone={() => {
            setRemove(null)
            void docker.reload()
          }}
        />
      )}
      {logs && <ContainerLogs o={logs} onClose={() => setLogs(null)} />}
    </div>
  )
}

function DockerRow({ row, busy, onAction, onRemove, onLogs }: { row: Row; busy: string; onAction: (a: Action) => void; onRemove: () => void; onLogs: () => void }) {
  const { t, lang } = usePrefs()
  const { kind, o, badge, health } = row
  const facts = row.facts.filter(Boolean)
  const why = reason(row, kind === 'container' ? (o as DockerContainer).state : '', t, lang)
  return (
    <li className="flex flex-col gap-3 p-4 @2xl:flex-row @2xl:items-center">
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex flex-wrap items-center gap-1.5">
          <h3 className="min-w-0 font-semibold break-all">{o.name}</h3>
          {badge && <Badge tone={badge.tone}>{badge.text}</Badge>}
          {health && <Badge tone={health.tone}>{health.text}</Badge>}
          {o.app && <Badge tone="info">{o.appName}</Badge>}
        </div>
        {facts.length > 0 && <p className="text-xs break-all text-stone-500 dark:text-stone-400">{facts.join(' · ')}</p>}
        {why && <p className="text-xs text-stone-600 dark:text-stone-400">{why}</p>}
      </div>
      <div role="group" aria-label={t(`Aktionen für ${o.name}`, `Actions for ${o.name}`)} className="flex shrink-0 items-center gap-1">
        {(['start', 'stop', 'restart'] as const).map((a) =>
          o.actions.includes(a) ? <IconButton key={a} icon={ACTIONS[a].icon} label={busy === o.id + a ? t('Bitte warten …', 'Please wait …') : t(ACTIONS[a].de, ACTIONS[a].en)} disabled={busy !== ''} onClick={() => onAction(a)} /> : null,
        )}
        {kind === 'container' && <IconButton icon="log" label={t('Protokoll', 'Log')} onClick={onLogs} />}
        {o.actions.includes('remove') && <IconButton icon="trash" label={t('Entfernen', 'Remove')} className="hover:text-red-600! dark:hover:text-red-400!" disabled={busy !== ''} onClick={onRemove} />}
      </div>
    </li>
  )
}

// Zwei Schritte: Die Vorschau prüft den Stand und gibt einen Beleg aus, erst
// damit wird entfernt. Hat sich etwas geändert, braucht es eine neue Vorschau.
function RemoveDialog({ kind, o, onClose, onDone }: { kind: Kind; o: DockerObject; onClose: () => void; onDone: () => void }) {
  const { t, lang } = usePrefs()
  const [preview, setPreview] = useState<DockerPreview | null>(null)
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  const check = async () => {
    setBusy(true)
    setErr('')
    try {
      setPreview(await api.post<DockerPreview>(`${PATH}/preview`, { kind, id: o.id, action: 'remove', token: '', confirm: '' }))
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  const run = async () => {
    if (!preview || busy || typed !== preview.confirm) return
    setBusy(true)
    setErr('')
    try {
      await api.post(`${PATH}/action`, { kind, id: o.id, action: 'remove', token: preview.token, confirm: typed })
      onDone()
    } catch (e) {
      // Jeder Beleg gilt nur einmal.
      setPreview(null)
      setTyped('')
      setErr(e instanceof ApiError && e.code === 'docker_preview' ? t('Der Stand hat sich geändert. Bitte prüfe noch einmal.', 'Something has changed. Please check again.') : errorText(e))
      setBusy(false)
    }
  }

  const title = {
    container: t('Container entfernen', 'Remove container'),
    image: t('Image entfernen', 'Remove image'),
    volume: t('Volume löschen', 'Delete volume'),
    network: t('Netzwerk entfernen', 'Remove network'),
  }[kind]

  return (
    <Modal
      open
      onClose={onClose}
      closeDisabled={busy}
      title={title}
      footer={
        <>
          <Button className="grow sm:grow-0" disabled={busy} onClick={onClose}>
            {t('Abbrechen', 'Cancel')}
          </Button>
          {preview ? (
            <Button variant="danger" icon="trash" className="grow sm:grow-0" busy={busy} disabled={typed !== preview.confirm} onClick={() => void run()}>
              {kind === 'volume' ? t('Endgültig löschen', 'Delete permanently') : t('Entfernen', 'Remove')}
            </Button>
          ) : (
            <Button variant="primary" className="grow sm:grow-0" busy={busy} onClick={() => void check()}>
              {t('Weiter', 'Continue')}
            </Button>
          )}
        </>
      }
    >
      <div className="space-y-4">
        {preview ? (
          <>
            <Alert tone={kind === 'volume' ? 'crit' : 'warn'}>
              <span className="break-words">{removeText(kind, o, preview, lang)}</span>
            </Alert>
            {preview.confirm && (
              <TextField
                label={t('Name zur Bestätigung eintippen', 'Type the name to confirm')}
                hint={<span className="font-mono break-all">{preview.confirm}</span>}
                autoComplete="off"
                autoCapitalize="off"
                spellCheck={false}
                value={typed}
                disabled={busy}
                onChange={(e) => setTyped(e.target.value)}
              />
            )}
          </>
        ) : (
          <p className="break-words">{t(`oraOS prüft zuerst, ob „${o.name}“ noch gebraucht wird.`, `oraOS first checks whether “${o.name}” is still needed.`)}</p>
        )}
        <ErrorText error={err} />
      </div>
    </Modal>
  )
}

function ContainerLogs({ o, onClose }: { o: DockerObject; onClose: () => void }) {
  const { t } = usePrefs()
  const logs = useApi<{ lines: string[] }>(`${PATH}/containers/${enc(o.id)}/logs?lines=300`)
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t(`Protokoll: ${o.name}`, `Log: ${o.name}`)}
      footer={
        <>
          <Button icon="refresh" onClick={() => void logs.reload()}>
            {t('Neu laden', 'Reload')}
          </Button>
          <Button onClick={onClose}>{t('Schließen', 'Close')}</Button>
        </>
      }
    >
      {logs.loading && <Loading />}
      <ErrorText error={logs.error} />
      {logs.data && (
        <pre className="max-h-[60vh] overflow-auto rounded-md bg-ink p-4 font-mono text-xs leading-relaxed text-stone-200 ring-1 ring-ora-purple/25">
          {logs.data.lines.length ? logs.data.lines.join('\n') : t('(noch keine Einträge)', '(no entries yet)')}
        </pre>
      )}
    </Modal>
  )
}
