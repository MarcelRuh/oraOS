// Dateien und Ordner im Startmenü. Als einziger Teil der Suche fragt er orad,
// deshalb erst nach einer Tipppause; eine überholte Suche wird abgebrochen.
import { useEffect, useState } from 'react'
import { api, errorText } from '../api/client'
import { usePrefs } from '../lib/prefs'
import { FILE_QUERY_MIN, hitLink, parentOf, type FileHits as Found } from '../lib/resources'
import { Link } from '../lib/router'
import { Icon } from './icons'
import { EnterHint, ResultHeading, resultClass } from './LauncherSearch'
import { ErrorText, Spinner } from './ui'

const PAUSE = 400

/** Stand der Dateisuche; undefined = hier wird nicht in Dateien gesucht. */
export type FileSearch = { found?: Found; error?: string }

export function useFileSearch(text: string, enabled: boolean): FileSearch | undefined {
  const q = text.trim()
  const on = enabled && q.length >= FILE_QUERY_MIN && q.length <= 100
  const [state, setState] = useState<FileSearch & { q: string }>({ q: '' })
  useEffect(() => {
    if (!on) return
    const stop = new AbortController()
    const timer = setTimeout(() => {
      api.get<Found>('/resources/search?q=' + encodeURIComponent(q), stop.signal).then(
        (found) => !stop.signal.aborted && setState({ q, found }),
        (e: unknown) => !stop.signal.aborted && setState({ q, error: errorText(e) }),
      )
    }, PAUSE)
    return () => {
      clearTimeout(timer)
      stop.abort()
    }
  }, [on, q])
  if (!on) return undefined
  // Treffer der vorigen Eingabe wären unter dem neuen Suchwort falsch.
  return state.q === q ? state : {}
}

export function FileHits({ search, best, onPick }: { search: FileSearch; best: boolean; onPick: () => void }) {
  const { t } = usePrefs()
  const items = search.found?.items ?? []
  if (search.found && !items.length && !search.found.truncated) return null
  return (
    <section data-files="">
      <ResultHeading title={t('Dateien und Ordner', 'Files and folders')} count={items.length} />
      {search.error ? (
        <div className="px-3">
          <ErrorText error={search.error} />
        </div>
      ) : (
        !search.found && (
          <p className="flex items-center gap-2 px-3 py-2 text-sm text-stone-600 dark:text-stone-300">
            <Spinner /> {t('Dateien werden durchsucht …', 'Searching files…')}
          </p>
        )
      )}
      <ul className="grid gap-1">
        {items.map((h, i) => (
          <li key={h.path}>
            <Link to={hitLink(h)} onClick={onPick} draggable={false} className={resultClass(best && i === 0)}>
              <span className="glass grid size-12 shrink-0 place-items-center rounded-xl text-brand-600 dark:text-brand-300">
                <Icon name={h.kind === 'dir' ? 'folder' : 'file'} className="size-5" />
              </span>
              <span className="min-w-0 flex-1">
                <span className="block text-sm leading-tight font-semibold wrap-anywhere">{h.name}</span>
                <span className="mt-0.5 block text-xs wrap-anywhere text-stone-600 dark:text-stone-400">{parentOf(h.path)}</span>
              </span>
              {best && i === 0 && <EnterHint />}
            </Link>
          </li>
        ))}
      </ul>
      {search.found?.truncated && (
        <p className="px-3 pt-2 text-xs text-stone-600 dark:text-stone-400">
          {t('Nicht alles durchsucht oder mehr Treffer als hier passen. Ein genaueres Wort hilft.', 'Not everything was searched, or there are more results than fit here. A more specific word helps.')}
        </p>
      )}
    </section>
  )
}
