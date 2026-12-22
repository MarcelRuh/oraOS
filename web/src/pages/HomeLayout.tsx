import { Fragment, useState, type ReactNode } from 'react'
import { api, errorText, type S } from '../api/client'
import { Alert, Button, IconButton, Loading, Modal, Select, cx } from '../components/ui'
import { Icon } from '../components/icons'
import { useApi } from '../lib/useApi'
import { usePrefs } from '../lib/prefs'
import { Link } from '../lib/router'
import { useSession } from '../lib/session'

type Layout = S['HomeLayout']
type Widget = Layout['widgets'][number]
type Position = Widget['position']
type Cards = Partial<Record<Widget['id'], ReactNode>>

const defaults: Widget[] = [
  { id: 'system', position: 'full' },
  { id: 'apps', position: 'left' },
  { id: 'storage', position: 'left' },
  { id: 'network', position: 'left' },
  { id: 'launchpad', position: 'right' },
  { id: 'shares', position: 'right' },
  { id: 'vms', position: 'hidden' },
]

const positions: Position[] = ['full', 'left', 'right', 'hidden']

// Karten einer anderen Rolle bleiben gespeichert. Später hinzugefügte Karten
// bekommen auch bei einer vorhandenen Anordnung ihren Standardplatz.
function complete(saved: Widget[]) {
  return [...saved, ...defaults.filter((d) => !saved.some((w) => w.id === d.id))]
}

function Editor({ current, cards, close, saved }: { current: Widget[]; cards: Cards; close: () => void; saved: (layout: Layout) => void }) {
  const { t } = usePrefs()
  const [draft, setDraft] = useState(current)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const names = {
    system: t('Systemauslastung', 'System usage'),
    apps: t('App-Verbrauch', 'App usage'),
    vms: t('VM-Verbrauch', 'VM usage'),
    storage: t('Speicher', 'Storage'),
    network: t('Netzwerk', 'Network'),
    launchpad: t('Apps und Links', 'Apps and links'),
    shares: t('Freigaben', 'Shares'),
  }
  const labels = {
    full: t('Oben · volle Breite', 'Top · full width'),
    left: t('Links · schmal', 'Left · narrow'),
    right: t('Rechts · breit', 'Right · wide'),
    hidden: t('Ausgeblendet', 'Hidden'),
  }
  const ordered = positions.flatMap((pos) => draft.filter((w) => w.position === pos && cards[w.id]))
  function swap(a: Widget, b: Widget) {
    setDraft(draft.map((w) => (w === a ? b : w === b ? a : w)))
  }
  async function save() {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      saved(await api.put<Layout>('/home/layout', { widgets: draft === defaults ? [] : draft }))
    } catch (e) {
      setError(errorText(e))
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={close}
      closeDisabled={busy}
      title={t('Home anpassen', 'Customize Home')}
      footer={
        <>
          <Button size="sm" variant="ghost" className="mr-auto" disabled={busy} onClick={() => setDraft(defaults)}>
            {t('Standard', 'Reset')}
          </Button>
          <Button size="sm" disabled={busy} onClick={close}>
            {t('Abbrechen', 'Cancel')}
          </Button>
          <Button size="sm" variant="primary" busy={busy} onClick={() => void save()}>
            {t('Speichern', 'Save')}
          </Button>
        </>
      }
    >
      <p className="mb-3 text-sm text-stone-600 dark:text-stone-400">
        {t(
          'Wähle für jede Karte einen Platz. Mit den Pfeilen änderst du die Reihenfolge innerhalb einer Spalte.',
          'Choose a location for each card. Use the arrows to reorder cards within a column.',
        )}
      </p>
      <ol className="divide-y divide-stone-200 dark:divide-white/10">
        {ordered.map((item, index) => {
          const { id, position } = item
          const prev = ordered[index - 1]
          const next = ordered[index + 1]
          return (
            <li key={id} className="flex flex-wrap items-center gap-x-2 gap-y-1 py-2">
              <span className="min-w-32 flex-1 text-sm font-medium">{names[id]}</span>
              <div className="flex">
                <IconButton
                  icon="up"
                  label={t(names[id] + ' nach oben', 'Move ' + names[id] + ' up')}
                  disabled={busy || position === 'hidden' || prev?.position !== position}
                  onClick={() => swap(item, prev)}
                />
                <IconButton
                  icon="up"
                  className="rotate-180"
                  label={t(names[id] + ' nach unten', 'Move ' + names[id] + ' down')}
                  disabled={busy || position === 'hidden' || next?.position !== position}
                  onClick={() => swap(item, next)}
                />
              </div>
              <div className="w-full sm:w-48">
                <Select
                  aria-label={names[id]}
                  value={position}
                  disabled={busy}
                  onChange={(e) => setDraft(draft.map((w) => (w.id === id ? { id, position: e.target.value as Position } : w)))}
                >
                  {positions.map((pos) => (
                    <option key={pos} value={pos}>
                      {labels[pos]}
                    </option>
                  ))}
                </Select>
              </div>
            </li>
          )
        })}
      </ol>
      {error && (
        <Alert tone="warn" title={t('Speichern fehlgeschlagen', 'Save failed')}>
          {error}
        </Alert>
      )}
    </Modal>
  )
}

export function HomeLayout({ cards, banner }: { cards: Cards; banner?: ReactNode }) {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  const layout = useApi<Layout>('/home/layout')
  const [saved, setSaved] = useState<Layout>()
  const [editing, setEditing] = useState(false)
  const current = complete((saved ?? layout.data)?.widgets ?? [])
  const column = (pos: Position) => current.filter((w) => w.position === pos && cards[w.id]).map((w) => <Fragment key={w.id}>{cards[w.id]}</Fragment>)
  // Erst nach der persönlichen Auswahl laden, damit ausgeblendete
  // Verbrauchskarten keine Messung auslösen.
  if (layout.loading) return <Loading />
  const full = column('full')
  const left = column('left')
  const right = column('right')
  return (
    <div className="@container space-y-5">
      <div className="flex flex-wrap items-center justify-end gap-x-3 gap-y-1">
        {isAdmin && (
          <Link
            to="/tasks"
            className="inline-flex min-h-9 items-center gap-1.5 rounded text-sm font-medium text-stone-700 hover:underline pointer-coarse:min-h-11 dark:text-stone-300"
          >
            <Icon name="cpu" className="size-4" />
            {t('Aufgabenmanager', 'Task manager')}
          </Link>
        )}
        <Button size="sm" icon="edit" variant="ghost" disabled={layout.loading || !!layout.error} onClick={() => setEditing(true)}>
          {t('Home anpassen', 'Customize Home')}
        </Button>
      </div>
      {layout.error && (
        <Alert tone="warn" title={t('Anordnung nicht geladen', 'Layout unavailable')}>
          <Button size="sm" icon="refresh" onClick={() => void layout.reload()}>
            {t('Erneut versuchen', 'Try again')}
          </Button>
        </Alert>
      )}
      {full}
      {banner}
      {left.length + right.length > 0 && (
        <div
          className={cx(
            'grid items-start gap-5',
            !!left.length && !!right.length && 'md:grid-cols-[17rem_minmax(0,1fr)] lg:grid-cols-[19rem_minmax(0,1fr)] xl:grid-cols-[21rem_minmax(0,1fr)]',
          )}
        >
          {!!right.length && <div className={cx('@container min-w-0 space-y-5', !!left.length && 'md:col-start-2 md:row-start-1')}>{right}</div>}
          {!!left.length && <div className="@container min-w-0 space-y-5 md:col-start-1 md:row-start-1">{left}</div>}
        </div>
      )}
      {!full.length && !left.length && !right.length && (
        <p className="text-center text-sm">
          {t(
            'Alle Karten sind ausgeblendet. Über „Home anpassen“ kannst du sie wieder einblenden.',
            'All cards are hidden. Use “Customize Home” to show them again.',
          )}
        </p>
      )}
      {editing && (
        <Editor
          current={current}
          cards={cards}
          close={() => setEditing(false)}
          saved={(value) => {
            setSaved(value)
            setEditing(false)
          }}
        />
      )}
    </div>
  )
}
