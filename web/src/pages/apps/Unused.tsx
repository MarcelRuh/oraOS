// Was offenbar niemand mehr braucht: Images, Volumes und übrig gebliebene App-Daten.
// Nur Anzeige – ob etwas davon weg kann, entscheidet der Mensch.
import { useState, type ReactNode } from 'react'
import { usePrefs } from '../../lib/prefs'
import { bytes, dateTime } from '../../lib/format'
import type { Unused } from '../../lib/resources'
import { useApi } from '../../lib/useApi'
import { Alert, Button, ErrorText, Loading } from '../../components/ui'

const muted = 'text-xs text-stone-600 dark:text-stone-400'

export function UnusedView() {
  const { t } = usePrefs()
  const [open, setOpen] = useState(false)
  const { data, error, loading, reload } = useApi<Unused>(open ? '/resources/unused' : null)
  return (
    <div className="space-y-3 border-t border-stone-200 pt-3 dark:border-white/10">
      <div className="flex flex-wrap items-center gap-3">
        <div className="min-w-0 grow basis-56">
          <h3 className="text-sm font-medium">{t('Ungenutzte Images und Daten', 'Unused images and data')}</h3>
          <p className={muted}>{t('Sucht nach Resten, die keine App mehr nutzt. Gelöscht wird dabei nichts.', 'Looks for leftovers that no app uses any more. Nothing is deleted.')}</p>
        </div>
        <Button size="sm" icon="search" disabled={open && loading} onClick={() => (open ? void reload() : setOpen(true))}>
          {open ? t('Neu suchen', 'Search again') : t('Suchen', 'Search')}
        </Button>
      </div>
      {open && loading && !data && <Loading />}
      {open && <ErrorText error={error} />}
      {data && <UnusedList data={data} />}
    </div>
  )
}

export function UnusedList({ data }: { data: Unused }) {
  const { t, lang } = usePrefs()
  const size = (n: number | null) => (n === null ? t('Größe unbekannt', 'size unknown') : bytes(n, lang))
  const since = (at: number) => (at > 0 ? dateTime(new Date(at * 1000).toISOString(), lang) : '')
  const nothing = data.images.length + data.volumes.length + data.data.length === 0
  return (
    <div className="space-y-4">
      {!data.dockerAvailable && <Alert tone="warn">{t('Docker antwortet nicht. Images und Volumes fehlen deshalb in dieser Liste.', 'Docker is not responding, so images and volumes are missing from this list.')}</Alert>}
      {data.limited && <Alert>{t('Es wurde nicht alles angesehen, die Liste ist unvollständig.', 'Not everything was examined, so the list is incomplete.')}</Alert>}
      {nothing && data.dockerAvailable && !data.limited && <p role="status" className="text-sm">{t('Nichts Ungenutztes gefunden.', 'Nothing unused found.')}</p>}
      <Group
        title={t('Images ohne Container', 'Images without a container')}
        total={data.imageBytes > 0 ? t(`höchstens ${bytes(data.imageBytes, lang)}`, `at most ${bytes(data.imageBytes, lang)}`) : ''}
        note={t('Images teilen sich oft Schichten, deshalb wird meist weniger frei als angegeben.', 'Images often share layers, so usually less space is freed than shown.')}
        items={data.images.map((i) => ({ key: i.id, name: i.name, side: size(i.bytes), detail: since(i.created) && t('erstellt ', 'created ') + since(i.created) }))}
      />
      <Group
        title={t('Volumes ohne Container', 'Volumes without a container')}
        total=""
        note={t('Volumes können Daten einer gelöschten App enthalten. Prüfe sie vor dem Löschen.', 'Volumes may contain data of a deleted app. Check them before deleting.')}
        items={data.volumes.map((v) => ({ key: v.name, name: v.name, side: '', detail: v.appName || v.project ? t('gehörte zu ', 'belonged to ') + (v.appName || v.project) : '' }))}
      />
      <Group
        title={t('Daten ohne App', 'Data without an app')}
        total={data.dataBytes > 0 ? bytes(data.dataBytes, lang) : ''}
        note={t('Diese Ordner blieben nach dem Entfernen einer App liegen. Sie können persönliche Daten enthalten.', 'These folders remained after an app was removed. They may contain personal data.')}
        items={data.data.map((d) => ({ key: d.path, name: d.path, side: size(d.bytes), detail: since(d.changed) && t('zuletzt geändert ', 'last changed ') + since(d.changed) }))}
      />
    </div>
  )
}

function Group({ title, total, note, items }: { title: string; total: string; note: ReactNode; items: { key: string; name: string; side: string; detail: string }[] }) {
  if (items.length === 0) return null
  return (
    <section>
      <h4 className="flex justify-between gap-3 text-sm font-semibold">
        <span>{title} ({items.length})</span>
        <span className="shrink-0 tabular-nums">{total}</span>
      </h4>
      <p className={muted}>{note}</p>
      <ul className="mt-1 divide-y divide-stone-200 dark:divide-white/[0.07]">
        {items.map((i) => (
          <li key={i.key} className="flex items-baseline justify-between gap-3 py-1.5 text-sm">
            <span className="min-w-0 [overflow-wrap:anywhere]">
              {i.name}
              {i.detail && <span className={'block ' + muted}>{i.detail}</span>}
            </span>
            <span className="shrink-0 tabular-nums">{i.side}</span>
          </li>
        ))}
      </ul>
    </section>
  )
}
