// App-Store: Apps entdecken und installieren, installierte Apps steuern,
// eigene Compose-Apps. Aufbau wie Dateien: Seitenleiste (Bereiche und
// Kategorien), Kopfzeile mit Suche, Inhalt.
import { memo, useDeferredValue, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { playMotion, useMarkerMotion } from '../lib/motion'
import { Link, navigate, useQuery } from '../lib/router'
import { appState } from '../lib/labels'
import { appIconUrl } from '../lib/appIcon'
import type { RootsResponse } from '../lib/fileRoots'
import { systemStorage } from '../lib/singleStorage'
import { AppLogo } from '../components/AppLogo'
import { Alert, Badge, Button, cx, Details, Empty, ErrorText, Field, IconButton, Input, Loading, Modal, Tabs, TextArea, TextField, Toggle } from '../components/ui'
import { useSession } from '../lib/session'
import { dateTime } from '../lib/format'
import { Icon, type IconName } from '../components/icons'
import { CountChip, NavButton, NavGroup, NavItem, SplitLayout } from '../components/SideNav'
import { JobProgress } from '../components/JobProgress'
import { AppRemoveModal } from '../components/AppRemove'
import { careStatus, scheduleText, thresholdText } from '../lib/appCare'
import { preflightBlocks } from '../lib/preflight'
import { type T, SYSTEM_DISK, portOk, portError, EditSection, type Extras, extrasFrom, extrasKey, extrasErrors, RowsHint, cleanPath, blankVar, hostError, MAX_EXTRA_PORTS, MAX_EXTRA_FOLDERS, MAX_VARS, newRowId, AddRow, ExtraPortRow, ExtraMount, MountHead, StoreMount, RemovedNote, PathHint, targetChanges, targetErrors, targetPaths, VarRow } from './apps/form'
import { composeErrors, readCompose, type ServiceRows, writeCompose } from './apps/composeDoc'
import { ComposeSettings } from './apps/ComposeSettings'
import { CustomModal } from './apps/CustomForm'
import { appCause, byUrgency, issueHref, needsAttention } from './apps/attention'
import { DockerView } from './apps/Docker'
import { BulkBar, BulkProgress } from './apps/Bulk'
import { CareModal } from './apps/Care'
import { AppPermissions, installLabel, InstallPermissions, PreflightNote, SavePermissions, useAppPermissions, usePreflight } from './apps/Preflight'
import { IssueModal } from './apps/Issue'
import { type AppLimits, AppLimitsModal } from './apps/Limits'
import { AutostartModal } from './apps/Autostart'
import { AppMoveModal } from './apps/Move'
import { StorageModal } from './apps/Storage'
import { limitsLine } from './apps/limitFields'
import './apps.css'

type AppHealth = { enabled: boolean; restarts: number; lastRestart: number; gaveUp: boolean }
type App = S['App'] & { limits?: AppLimits; healthCheck?: AppHealth }
type CatalogApp = S['CatalogApp']
type ConfigPort = S['AppConfig']['ports'][number]
type ConfigSetting = S['AppConfig']['settings'][number]
type View = 'discover' | 'all' | 'installed' | 'updates' | 'cat' | 'docker'
type Cat = CatalogApp['category'][number]
type EditTab = 'settings' | 'compose' | 'permissions'

const catLook: Record<Cat, { de: string; en: string; icon: IconName; tone: string }> = {
  ora: { de: 'ora', en: 'ora', icon: 'star', tone: 'text-ora-purple dark:text-[#a98bff]' },
  media: { de: 'Filme & Musik', en: 'Media', icon: 'media', tone: 'text-brand-500' },
  photos: { de: 'Fotos', en: 'Photos', icon: 'image', tone: 'text-ora-cyan' },
  files: { de: 'Dateien', en: 'Files', icon: 'folder', tone: 'text-amber-500' },
  security: { de: 'Sicherheit', en: 'Security', icon: 'shield', tone: 'text-ora-green' },
  smarthome: { de: 'Smart Home', en: 'Smart home', icon: 'home', tone: 'text-ora-orange' },
  network: { de: 'Netzwerk', en: 'Network', icon: 'network', tone: 'text-sky-500' },
  documents: { de: 'Dokumente', en: 'Documents', icon: 'file', tone: 'text-ora-purple dark:text-[#a98bff]' },
  sync: { de: 'Abgleich', en: 'Sync', icon: 'refresh', tone: 'text-ora-cyan' },
  productivity: { de: 'Büro', en: 'Productivity', icon: 'edit', tone: 'text-brand-500' },
  development: { de: 'Entwicklung', en: 'Development', icon: 'server', tone: 'text-stone-500 dark:text-stone-400' },
  other: { de: 'Sonstiges', en: 'Other', icon: 'grid', tone: 'text-stone-500 dark:text-stone-400' },
}
const CATS = Object.keys(catLook) as Cat[]
const isCat = (v: string): v is Cat => (CATS as string[]).includes(v)
const catName = (c: Cat, t: T) => t(catLook[c].de, catLook[c].en)
const catLine = (a: CatalogApp, t: T) => a.category.map((c) => catName(c, t)).join(' · ')
const catalogIcon = (id: string) => `/api/v1/apps/catalog/${enc(id)}/icon`
const describe = (a: CatalogApp, lang: string) => (lang === 'en' ? a.descriptionEn : a.description)
const ram = (mb: number, lang: string) => (mb >= 1024 ? `${(mb / 1024).toLocaleString(lang, { maximumFractionDigits: 1 })} GB` : `${mb} MB`)
// Nach dem Umzug von /DATA heißt „@system“ wie das Laufwerk.
const storageName = (pool: string, roots: RootsResponse | undefined, t: T) => (pool === SYSTEM_DISK ? systemStorage(roots?.roots, t) : pool)

const INSTALLED_HREF = '/apps?view=installed'
const ALL_HREF = '/apps?view=all'

export function AppsPage() {
  const { t, lang } = usePrefs()
  const { isAdmin } = useSession()
  const apps = useApi<{ apps: App[]; updates?: S['AppUpdates'] }>('/apps')
  const catalog = useApi<{ apps: CatalogApp[] }>('/apps/catalog')
  useEvents(['apps.changed', 'apps.updates', 'job', 'ws.reconnected'], (m) => {
    if (m.type === 'job' && (m.data as { state?: string } | undefined)?.state === 'running') return
    void apps.reload()
    void catalog.reload()
  })
  const viewQ = useQuery('view')
  // Die Sicherung war früher hier im App-Store – alte Links führen ins eigene Programm.
  // Erst nach dem ersten Durchlauf, damit die Fensterverwaltung schon zuhört.
  useEffect(() => {
    if (viewQ !== 'backups') return
    const id = setTimeout(() => navigate('/backup', true), 0)
    return () => clearTimeout(id)
  }, [viewQ])
  const catQ = useQuery('cat')
  const issueQ = useQuery('issue')
  const appQ = useQuery('app')
  const openQ = useQuery('open')
  const settingsQ = openQ === 'settings'
  const [drawer, setDrawer] = useState(false)
  const find = useQuery('find')
  const [manualSearch, setManualSearch] = useState('')
  const search = find || manualSearch
  const setSearch = (value: string) => {
    setManualSearch(value)
    if (find) navigate('/apps?view=all', true)
  }
  const searchBox = useRef<HTMLDivElement>(null)
  const scroller = useRef<HTMLDivElement>(null)
  const [install, setInstall] = useState<CatalogApp | null>(null)
  const [custom, setCustom] = useState(false)

  const installed = apps.data?.apps ?? []
  const store = catalog.data?.apps ?? []
  const updates = installed.filter((a) => a.updateAvailable)
  const categoryCounts = useMemo(() => {
    const counts = new Map<Cat, number>()
    for (const app of catalog.data?.apps ?? []) {
      for (const category of app.category) counts.set(category, (counts.get(category) ?? 0) + 1)
    }
    return counts
  }, [catalog.data])
  const view: View = viewQ === 'installed' ? 'installed' : viewQ === 'updates' ? 'updates' : viewQ === 'docker' && isAdmin ? 'docker' : viewQ === 'all' ? 'all' : isCat(catQ) ? 'cat' : 'discover'
  const cat = view === 'cat' ? (catQ as Cat) : undefined
  const byCatalogId = useMemo(() => {
    const byId = new Map<string, App>()
    for (const app of apps.data?.apps ?? []) {
      if (app.catalogId && !byId.has(app.catalogId)) byId.set(app.catalogId, app)
    }
    return byId
  }, [apps.data])
  const instFor = (c: CatalogApp) => apps.data && !apps.error ? byCatalogId.get(c.id) : null

  // Das Feld reagiert sofort, die lange Liste darf beim Tippen einen Moment später folgen.
  const needle = useDeferredValue(search).trim()
  const q = needle.toLocaleLowerCase()
  const hit = (...v: (string | undefined)[]) => !q || v.some((s) => s?.toLocaleLowerCase().includes(q))
  const found = store.filter((a) => hit(a.name, a.description, a.descriptionEn))
  const storeShown = cat ? found.filter((a) => a.category.includes(cat)) : found
  const appsShown = byUrgency((view === 'updates' ? updates : installed).filter((a) => a.id === appQ || hit(a.name, a.catalogId)))

  // Der Fehlerdialog steht in der Adresse, damit auch die Startseite ihn öffnen kann.
  const listView = view === 'installed' || view === 'updates' ? view : undefined
  const issueApp = listView && issueQ ? installed.find((a) => a.id === issueQ) : undefined
  const closeIssue = () => {
    navigate(listView === 'updates' ? '/apps?view=updates' : INSTALLED_HREF, true)
    // Über einen Link geöffnet oder inzwischen behoben gibt es keinen Knopf, zu dem der Fokus zurückkehrt.
    requestAnimationFrame(() => {
      const card = scroller.current?.querySelector(`[data-app="${CSS.escape(issueQ)}"]`)
      // Nach einem Link gibt der Dialog den Fokus nur an das Fenster zurück, das die Karte enthält.
      if (!card || !document.activeElement?.contains(card)) return
      card.querySelector<HTMLElement>('[data-issue], a[href], button:not(:disabled)')?.focus()
    })
  }

  const title = view === 'docker' ? 'Docker' : view === 'installed' ? t('Installiert', 'Installed') : view === 'updates' ? t('Updates', 'Updates') : view === 'all' ? t('Alle', 'All') : cat ? catName(cat, t) : t('Entdecken', 'Discover')
  const shownCount = view === 'docker' ? undefined : view === 'installed' || view === 'updates' ? (apps.data ? appsShown.length : undefined) : catalog.data ? storeShown.length : undefined

  const inStore = view === 'discover' || view === 'all' || view === 'cat'
  // Neue Rubrik oder neue Suche beginnt oben; Datenupdates lassen die Stelle stehen.
  useLayoutEffect(() => {
    if (scroller.current) scroller.current.scrollTop = 0
  }, [view, cat, q])

  // Von der Startseite kommend gleich zur Karte der App springen.
  const target = listView && !settingsQ && appsShown.some((a) => a.id === appQ) ? appQ : ''
  useEffect(() => {
    if (!target) return
    const card = scroller.current?.querySelector<HTMLElement>(`[data-app="${CSS.escape(target)}"]`)
    card?.scrollIntoView({ block: 'center' })
    card?.focus({ preventScroll: true })
  }, [target])

  const reload = () => {
    void apps.reload()
    void catalog.reload()
  }
  const clearSearch = () => {
    setSearch('')
    searchBox.current?.querySelector('input')?.focus()
  }
  const nothing = (
    <Empty icon="search" title={t('Nichts gefunden', 'Nothing found')}>
      <p>{t(`Kein Treffer für „${needle}“. Prüfe die Schreibweise oder suche nach einem anderen Begriff.`, `No match for “${needle}”. Check the spelling or try another term.`)}</p>
      <div className="mt-4 flex flex-wrap justify-center gap-2">
        {cat && found.length > 0 && (
          <Button variant="primary" onClick={() => navigate(ALL_HREF)}>
            {t(`In allen Apps suchen (${found.length})`, `Search all apps (${found.length})`)}
          </Button>
        )}
        <Button onClick={clearSearch}>{t('Suche zurücksetzen', 'Clear search')}</Button>
      </div>
    </Empty>
  )
  const searchLabel = view === 'docker' ? t('Docker durchsuchen', 'Search Docker') : t('Apps suchen', 'Search apps')
  const installedDone = () => {
    reload()
    navigate(INSTALLED_HREF)
  }

  const side = (close?: () => void) => (
    <StoreSidebar
      view={view}
      cat={cat}
      storeCount={store.length}
      categoryCounts={categoryCounts}
      installedCount={apps.data ? installed.length : undefined}
      updateCount={updates.length}
      onCustom={() => {
        close?.()
        setCustom(true)
      }}
      onNav={close}
      docker={isAdmin}
      t={t}
    />
  )

  return (
    <SplitLayout side={side} drawer={drawer} onDrawerClose={() => setDrawer(false)}>
      <div className="store-view flex min-w-0 flex-1 flex-col">
        <header className="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-2 border-b border-stone-200/80 px-2 py-2 sm:px-3 dark:border-ora-purple/15">
          <IconButton icon="menu" label={t('Bereiche anzeigen', 'Show sections')} className="lg:hidden" onClick={() => setDrawer(true)} />
          <div className="flex min-w-0 flex-1 items-center gap-3 pl-1">
            <h1 className="ora-title truncate text-xl sm:text-2xl">{title}</h1>
            {shownCount !== undefined && <CountChip>{shownCount === 1 ? t('1 App', '1 app') : t(`${shownCount} Apps`, `${shownCount} apps`)}</CountChip>}
          </div>
          <div className="flex items-center gap-1">
            {view !== 'docker' && <IconButton icon="refresh" label={t('Neu laden', 'Reload')} onClick={reload} />}
            <Button variant="primary" size="sm" icon="plus" className="ml-1 pointer-coarse:min-w-11" onClick={() => setCustom(true)} aria-label={t('Eigene App installieren', 'Install custom app')}>
              <span className="hidden sm:inline">{t('Eigene App', 'Custom app')}</span>
            </Button>
          </div>
          <div ref={searchBox} className="store-search relative order-last w-full sm:order-none sm:w-72">
            <Icon name="search" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-stone-500 dark:text-stone-400" />
            <Input
              type="search"
              className="min-h-11! pr-11 pl-9"
              placeholder={`${searchLabel}…`}
              aria-label={searchLabel}
              autoComplete="off"
              enterKeyHint="search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape' && search) {
                  e.preventDefault()
                  setSearch('')
                }
              }}
            />
            {search && <IconButton icon="x" label={t('Suche leeren', 'Clear search')} className="absolute inset-y-0 right-0 size-11!" onClick={clearSearch} />}
            <span className="sr-only" role="status">
              {q && shownCount !== undefined ? (shownCount === 1 ? t('1 Treffer', '1 result') : t(`${shownCount} Treffer`, `${shownCount} results`)) : ''}
            </span>
          </div>
        </header>

        <div ref={scroller} className="scroll-thin @container min-h-0 flex-1 overflow-y-auto">
          {view !== 'docker' && <StoreRail view={view} cat={cat} counts={categoryCounts} updates={updates.length} t={t} />}
          <div className="mx-auto max-w-6xl space-y-6 p-4 @xl:p-6">
            {view === 'installed' && isAdmin && openQ === 'order' && <AutostartModal onClose={() => navigate(INSTALLED_HREF, true)} />}
            {view === 'installed' && isAdmin && openQ === 'storage' && <StorageModal onClose={() => navigate(INSTALLED_HREF, true)} />}
            {(view === 'installed' || view === 'updates') && (
              <>
                {apps.loading && <Loading />}
                {apps.error && <Alert tone="crit">{apps.error}</Alert>}
                {apps.data && view === 'updates' && apps.data.updates && <UpdateCheck st={apps.data.updates} reload={reload} />}
                {apps.data && (
                  <Installed
                    apps={appsShown}
                    onIssue={(a) => navigate(issueHref(a.id, listView), true)}
                    openId={settingsQ ? appQ : ''}
                    onPanel={view === 'installed' && isAdmin ? (panel) => navigate(`${INSTALLED_HREF}&open=${panel}`) : undefined}
                    onOpened={() => navigate(`${INSTALLED_HREF}&app=${enc(appQ)}`, true)}
                    empty={
                      q ? (
                        nothing
                      ) : view === 'updates' ? (
                        <Empty icon="check" title={t('Alles auf dem neuesten Stand', 'Everything is up to date')}>
                          {t('Sobald es für eine App eine neue Version gibt, erscheint sie hier.', 'As soon as an app has a new version, it shows up here.')}
                        </Empty>
                      ) : (
                        <Empty icon="apps" title={t('Noch keine Apps installiert', 'No apps installed yet')}>
                          <p>{t('Im App-Store findest du z. B. eine Fotoverwaltung oder einen Medienserver.', 'The app store offers e.g. photo management or a media server.')}</p>
                          <Button variant="primary" icon="sparkle" className="mt-4" onClick={() => navigate('/apps')}>
                            {t('Apps entdecken', 'Discover apps')}
                          </Button>
                        </Empty>
                      )
                    }
                    reload={reload}
                  />
                )}
              </>
            )}

            {view === 'docker' && <DockerView search={search} />}

            {inStore && (
              <>
                {apps.error && (
                  <Alert tone="crit" title={t('Installierte Apps konnten nicht geladen werden.', 'Could not load installed apps.')}>
                    <p>{apps.error}</p>
                    <Button size="sm" onClick={() => void apps.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
                  </Alert>
                )}
                {catalog.loading && <Loading />}
                {catalog.error && <Alert tone="crit">{catalog.error}</Alert>}
                {catalog.data && view === 'discover' && !q && (apps.loading ? <div className="store-stage store-wait" aria-hidden="true" /> : <Hero apps={store} installed={byCatalogId} instFor={instFor} onInstall={setInstall} />)}
                {catalog.data && (
                  <section aria-labelledby="store-all" className="space-y-3">
                    <h2 id="store-all" className="ora-title text-xl">
                      {q ? t('Suchergebnisse', 'Search results') : view === 'cat' ? t('Apps in dieser Kategorie', 'Apps in this category') : t('Alle Apps', 'All apps')}
                    </h2>
                    {storeShown.length === 0 ? (
                      q ? nothing : <p className="py-12 text-center text-sm text-stone-600 dark:text-stone-400">{t('Hier gibt es noch keine Apps.', 'There are no apps here yet.')}</p>
                    ) : (
                      <ul className="store-list grid gap-3 @xl:grid-cols-2 @3xl:grid-cols-3">
                        {storeShown.map((a) => (
                          <li key={a.id}>
                            <StoreCard app={a} inst={instFor(a)} onInstall={setInstall} t={t} lang={lang} />
                          </li>
                        ))}
                      </ul>
                    )}
                  </section>
                )}
              </>
            )}
          </div>
        </div>
      </div>

      {install && <InstallModal app={install} onClose={() => setInstall(null)} onDone={installedDone} />}
      {custom && <CustomModal onClose={() => setCustom(false)} onDone={installedDone} />}
      {issueApp && <IssueModal key={issueApp.id} app={issueApp} onClose={closeIssue} onChanged={() => void apps.reload()} />}
    </SplitLayout>
  )
}

/* ---------------------------------------------------------------- Seitenleiste */

function StoreSidebar({
  view,
  cat,
  storeCount,
  categoryCounts,
  installedCount,
  updateCount,
  onCustom,
  onNav,
  docker,
  t,
}: {
  view: View
  cat?: Cat
  storeCount: number
  categoryCounts: Map<Cat, number>
  installedCount?: number
  updateCount: number
  onCustom: () => void
  onNav?: () => void
  docker: boolean
  t: T
}) {
  return (
    <nav aria-label={t('App-Store', 'App store')} className="scroll-thin flex h-full flex-col gap-5 overflow-y-auto px-3 pt-4 pb-6">
      <div className="flex min-h-10 items-center justify-between gap-2 pl-2">
        <h2 className="font-display text-base font-bold tracking-wider">{t('App-Store', 'App Store')}</h2>
        {onNav && <IconButton icon="x" label={t('Schließen', 'Close')} onClick={onNav} />}
      </div>

      <ul className="space-y-0.5">
        <li>
          <NavItem to="/apps" icon="sparkle" tone="text-brand-500" label={t('Entdecken', 'Discover')} active={view === 'discover'} onNav={onNav} />
        </li>
        <li>
          <NavItem
            to={INSTALLED_HREF}
            icon="apps"
            tone="text-ora-purple dark:text-[#a98bff]"
            label={t('Installiert', 'Installed')}
            badge={installedCount !== undefined ? String(installedCount) : undefined}
            active={view === 'installed'}
            onNav={onNav}
          />
        </li>
        <li>
          <NavItem to="/apps?view=updates" icon="download" tone="text-ora-cyan" label={t('Updates', 'Updates')} badge={updateCount > 0 ? String(updateCount) : undefined} active={view === 'updates'} onNav={onNav} />
        </li>
      </ul>

      {storeCount > 0 && (
        <NavGroup title={t('Kategorien', 'Categories')}>
          <li>
            <NavItem to={ALL_HREF} icon="list" tone="text-brand-500" label={t('Alle', 'All')} badge={String(storeCount)} active={view === 'all'} onNav={onNav} />
          </li>
          {CATS.filter((c) => categoryCounts.has(c)).map((c) => (
            <li key={c}>
              <NavItem
                to={'/apps?cat=' + c}
                icon={catLook[c].icon}
                tone={catLook[c].tone}
                label={catName(c, t)}
                badge={String(categoryCounts.get(c))}
                active={view === 'cat' && cat === c}
                onNav={onNav}
              />
            </li>
          ))}
        </NavGroup>
      )}

      <NavGroup title={t('Eigene Apps', 'Custom apps')}>
        <li>
          <NavButton icon="plus" tone="text-brand-500" label={t('Compose installieren', 'Install Compose')} sub="docker-compose.yml" onClick={onCustom} />
        </li>
        {docker && (
          <li>
            <NavItem to="/apps?view=docker" icon="server" tone="text-sky-500" label="Docker" sub={t('Container, Images, Volumes', 'Containers, images, volumes')} active={view === 'docker'} onNav={onNav} />
          </li>
        )}
      </NavGroup>
    </nav>
  )
}

/* ---------------------------------------------------------------- Entdecken */

// Aktion zu einer Katalog-App: öffnen (installiert), Hinweis oder Installieren.
// Prozessor-Architekturen, auf denen alle Images der App laufen.
const archNames: Record<string, string> = { amd64: 'Intel/AMD', arm64: 'ARM' }
const archText = (app: CatalogApp) => app.architectures.map((a) => archNames[a] ?? a).join(' · ')

// Warum es auf diesem Gerät nicht geht, steht vor dem Installieren da.
function StoreWhy({ app, lang }: { app: CatalogApp; lang: string }) {
  const why = lang === 'en' ? app.unsupportedReasonEn : app.unsupportedReason
  if (app.supported || !why) return null
  return (
    <p className="store-why">
      <Icon name="alert" className="size-4" />
      <span>
        {why}
        {app.emulation === 'setup' && (lang === 'en'
          ? ' For experimental emulation on Debian 13, set up qemu-user and qemu-user-binfmt, then reload the store.'
          : ' Für experimentelle Emulation unter Debian 13 qemu-user und qemu-user-binfmt einrichten und den Store neu laden.')}
        {app.emulation === 'available' && (lang === 'en'
          ? ' Experimental with QEMU. May run slowly or fail to start.'
          : ' Mit QEMU experimentell. Kann langsam sein oder beim Start scheitern.')}
      </span>
    </p>
  )
}

function StoreAction({ app, inst, onInstall, t }: { app: CatalogApp; inst?: App | null; onInstall: (app: CatalogApp) => void; t: T }) {
  if (inst === null) return <Badge>{t('Installationsstatus unbekannt', 'Installation status unknown')}</Badge>
  if (inst?.webUrl)
    return (
      <a
        href={inst.webUrl}
        target="_blank"
        rel="noreferrer noopener"
        aria-label={t(`Öffnen: ${app.name} (neuer Tab)`, `Open: ${app.name} (new tab)`)}
        className="ora-press inline-flex min-h-9 items-center gap-2 rounded-md bg-stone-900/[0.06] px-4 text-sm font-semibold text-stone-800 ring-1 ring-stone-300 hover:ring-ora-purple/50 pointer-coarse:min-h-11 dark:bg-white/[0.06] dark:text-white dark:ring-white/15 dark:hover:ring-ora-purple/60"
      >
        <Icon name="external" className="size-4" /> {t('Öffnen', 'Open')}
      </a>
    )
  if (inst) return <Badge tone="ok">{t('Installiert', 'Installed')}</Badge>
  if (!app.supported && app.emulation === 'available') return (
    <Button size="sm" icon="cpu" aria-label={t(`Mit QEMU testen: ${app.name}`, `Try with QEMU: ${app.name}`)} onClick={() => onInstall(app)}>
      {t('Mit QEMU testen', 'Try with QEMU')}
    </Button>
  )
  if (!app.supported && app.emulation === 'setup') return <Badge tone="warn">{t('QEMU erforderlich', 'QEMU required')}</Badge>
  if (!app.supported) return <Badge tone="warn">{t('Auf diesem Gerät nicht möglich', 'Not possible on this device')}</Badge>
  return (
    <Button size="sm" variant="primary" icon="download" className="px-4" aria-label={`${t('Installieren', 'Install')}: ${app.name}`} onClick={() => onInstall(app)}>
      {t('Installieren', 'Install')}
    </Button>
  )
}

// Bereiche und Kategorien als Leiste, solange die Seitenleiste in der Schublade steckt.
function StoreRail({ view, cat, counts, updates, t }: { view: View; cat?: Cat; counts: Map<Cat, number>; updates: number; t: T }) {
  const rail = useRef<HTMLDivElement>(null)
  const current = cat ?? view
  // Zuerst in Sicht holen, danach misst die Markierung ihren Weg.
  useLayoutEffect(() => {
    const el = rail.current
    const on = el?.querySelector<HTMLElement>('[aria-current="page"]')
    if (el && on) el.scrollLeft = on.offsetLeft - (el.clientWidth - on.offsetWidth) / 2
  }, [current])
  useMarkerMotion(rail, current)
  const items = [
    { key: 'discover', to: '/apps', label: t('Entdecken', 'Discover') },
    { key: 'installed', to: INSTALLED_HREF, label: t('Installiert', 'Installed') },
    { key: 'updates', to: '/apps?view=updates', label: updates > 0 ? `Updates ${updates}` : 'Updates' },
    { key: 'all', to: ALL_HREF, label: t('Alle', 'All') },
    ...CATS.filter((c) => counts.has(c)).map((c) => ({ key: c, to: `/apps?cat=${c}`, label: catName(c, t) })),
  ]
  return (
    <div ref={rail} role="group" aria-label={t('Schnellwahl', 'Quick selection')} className="store-rail relative lg:hidden">
      <ul>
        {items.map((i) => (
          <li key={i.key}>
            <Link to={i.to} aria-current={i.key === current ? 'page' : undefined}>
              {i.label}
              {i.key === current && <span className="store-mark" data-ora-marker="" aria-hidden="true" />}
            </Link>
          </li>
        ))}
      </ul>
    </div>
  )
}

// Beliebte Einstiege zuerst; fehlt etwas davon oder läuft es schon, rücken andere nach.
const PICKS = ['jellyfin', 'immich', 'nextcloud', 'vaultwarden', 'homeassistant', 'paperless-ngx', 'adguardhome', 'syncthing', 'navidrome', 'mealie', 'uptime-kuma']
const PICK_COUNT = 7

function picksFrom(apps: CatalogApp[], installed: Map<string, App>) {
  const fresh = apps.filter((a) => a.supported && !installed.has(a.id))
  const list = fresh.length > 0 ? fresh : apps
  const rank = (a: CatalogApp) => (PICKS.includes(a.id) ? PICKS.indexOf(a.id) : PICKS.length)
  return { fresh: fresh.length > 0, list: list.toSorted((a, b) => rank(a) - rank(b)).slice(0, PICK_COUNT) }
}

// Bühne mit wenigen empfohlenen Apps. Gemerkt wird die App, nicht ihr Platz:
// Ein Datenupdate wechselt die Auswahl nicht und löst keine Bewegung aus.
function Hero({ apps, installed, instFor, onInstall }: { apps: CatalogApp[]; installed: Map<string, App>; instFor: (a: CatalogApp) => App | null | undefined; onInstall: (a: CatalogApp) => void }) {
  const { t, lang } = usePrefs()
  const id = useId()
  const { fresh, list } = useMemo(() => picksFrom(apps, installed), [apps, installed])
  const [picked, setPicked] = useState<string>()
  const a = list.find((x) => x.id === picked) ?? list[0]
  const bar = useRef<HTMLDivElement>(null)
  const panel = useRef<HTMLDivElement>(null)
  const logo = useRef<HTMLDivElement>(null)
  const turn = useRef(0)
  useMarkerMotion(bar, a?.id)
  useLayoutEffect(() => {
    const dir = turn.current
    turn.current = 0
    if (!dir || !panel.current || !logo.current) return
    const stops = [
      playMotion(panel.current, 'store-turn', [{ opacity: 0, transform: `translateX(${dir * 14}px)` }, { opacity: 1, transform: 'none' }], 240),
      playMotion(logo.current, 'store-logo', [{ transform: `translateX(${dir * 26}px) scale(.86)` }, { transform: 'none' }], 380),
    ]
    return () => stops.forEach((stop) => stop?.())
  }, [a?.id])
  if (!a) return null

  const at = list.indexOf(a)
  const pick = (n: number) => {
    turn.current = Math.sign(n - at)
    setPicked(list[n].id)
  }
  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const to = { ArrowRight: (at + 1) % list.length, ArrowLeft: (at + list.length - 1) % list.length, Home: 0, End: list.length - 1 }[e.key]
    if (to === undefined) return
    e.preventDefault()
    pick(to)
    e.currentTarget.querySelectorAll<HTMLElement>('[role="tab"]')[to].focus()
  }
  return (
    <section aria-roledescription={t('Karussell', 'carousel')} aria-label={t('Empfohlene Apps', 'Featured apps')} className="store-stage">
      <div ref={panel} id={`${id}panel`} role={list.length > 1 ? 'tabpanel' : undefined} aria-labelledby={list.length > 1 ? `${id}${a.id}` : undefined} className="store-panel">
        <div ref={logo} className="store-logo">
          <img src={catalogIcon(a.id)} alt="" className="store-halo" />
          <AppLogo src={catalogIcon(a.id)} name={a.name} size="xl" />
        </div>
        <div className="store-head min-w-0">
          <p className="store-kicker">{fresh ? t('Empfohlen', 'Featured') : t('Im App-Store', 'In the app store')}</p>
          <h2 className="store-name ora-title" translate="no">{a.name}</h2>
          <p className="store-meta">
            <span>{catLine(a, t)}</span>
            <span>{` · ${t('ca.', 'approx.')} ${ram(a.memoryMB, lang)} RAM`}</span>
          </p>
        </div>
        <p className="store-about">{describe(a, lang)}</p>
        <div className="store-actions">
          <StoreWhy app={a} lang={lang} />
          <StoreAction app={a} inst={instFor(a)} onInstall={onInstall} t={t} />
          {a.website && (
            <a
              href={a.website}
              target="_blank"
              rel="noreferrer noopener"
              aria-label={t(`Webseite von ${a.name} (neuer Tab)`, `Website of ${a.name} (new tab)`)}
              className="ora-press inline-flex min-h-9 items-center gap-1.5 rounded-md px-2 text-sm font-semibold hover:bg-ora-purple/10 pointer-coarse:min-h-11"
            >
              <Icon name="globe" className="size-4" /> {t('Webseite', 'Website')}
            </a>
          )}
        </div>
      </div>
      {list.length > 1 && (
        <div ref={bar} role="tablist" aria-label={t('Empfehlung auswählen', 'Choose a recommendation')} className="store-picks" onKeyDown={onKey}>
          {list.map((x, n) => (
            <button key={x.id} id={`${id}${x.id}`} type="button" role="tab" aria-selected={x === a} aria-controls={`${id}panel`} tabIndex={x === a ? 0 : -1} className="store-pick" title={x.name} onClick={() => pick(n)}>
              <AppLogo src={catalogIcon(x.id)} name={x.name} size="sm" />
              <span className="store-pick-name" translate="no">{x.name}</span>
              {x === a && <span className="store-mark" data-ora-marker="" aria-hidden="true" />}
            </button>
          ))}
        </div>
      )}
    </section>
  )
}

const cardClass = 'store-card'

// Beim Tippen bleiben unveränderte Karten unberührt.
const StoreCard = memo(function StoreCard({ app, inst, onInstall, t, lang }: { app: CatalogApp; inst?: App | null; onInstall: (app: CatalogApp) => void; t: T; lang: string }) {
  return (
    <article className={cx(cardClass, 'store-tile')}>
      <div className="flex items-center gap-3">
        <span className="store-plate">
          <AppLogo src={catalogIcon(app.id)} name={app.name} size="sm" />
        </span>
        <div className="min-w-0 flex-1">
          <h3 className="truncate font-semibold" translate="no" title={app.name}>{app.name}</h3>
          <p className="truncate text-xs text-stone-600 dark:text-stone-400">{catLine(app, t)}</p>
        </div>
      </div>
      <p className="line-clamp-2 flex-1 text-sm text-stone-600 dark:text-stone-400">{describe(app, lang)}</p>
      <StoreWhy app={app} lang={lang} />
      <div className="flex min-h-9 flex-wrap items-center justify-between gap-2">
        <div className="shrink-0 text-xs whitespace-nowrap text-stone-600 dark:text-stone-400">
          <p className="flex items-center gap-1">
            <Icon name="cpu" className="size-3.5" />
            {ram(app.memoryMB, lang)} RAM
          </p>
          {app.architectures.length > 0 && (
            <p>
              <span className="sr-only">{t('Läuft auf: ', 'Runs on: ')}</span>
              {archText(app)}
            </p>
          )}
        </div>
        <StoreAction app={app} inst={inst} onInstall={onInstall} t={t} />
      </div>
    </article>
  )
})

/* ---------------------------------------------------------------- Update-Prüfung */

// tagOf macht aus der Katalog-Version (Image-Tag plus eigene Revision, z. B. latest-2) den Tag.
const tagOf = (v?: string) => (v ?? '').replace(/-\d+$/, '')

// versionText zeigt die echte Version des laufenden Images (aus dem Image-Label) und, falls es ein
// Update gibt, wohin es geht.
function versionText(a: App): { now: string; next: string } {
  const now = a.imageVersion || tagOf(a.version) || '–'
  let next = ''
  if (a.updateAvailable) {
    if (a.imageUpdate) next = a.newVersion ?? ''
    if (!next && a.latestVersion && tagOf(a.latestVersion) !== tagOf(a.version)) next = tagOf(a.latestVersion)
  }
  return { now, next: next === now ? '' : next }
}

function UpdateCheck({ st, reload }: { st: S['AppUpdates']; reload: () => void }) {
  const { t, lang } = usePrefs()
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const check = async () => {
    setBusy(true)
    setErr('')
    try {
      await api.post<S['AppUpdates']>('/apps/updates/check')
      reload()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const at = (u: number) => dateTime(new Date(u * 1000).toISOString(), lang)
  const checking = st.checking || busy
  return (
    <section className="flex flex-wrap items-center gap-3 rounded-xl border border-stone-200/80 bg-white/60 p-3 text-sm dark:border-ora-purple/15 dark:bg-white/[0.03]">
      <Icon name="download" className="size-5 shrink-0 text-ora-cyan" />
      <div className="min-w-0 flex-1 basis-48 space-y-0.5">
        <p className="font-medium">
          {checking
            ? t('Suche nach Updates …', 'Checking for updates …')
            : st.checkedAt > 0
              ? t(`Zuletzt geprüft: ${at(st.checkedAt)}`, `Last checked: ${at(st.checkedAt)}`)
              : t('Noch nicht geprüft', 'Not checked yet')}
        </p>
        <p className="text-xs text-stone-600 dark:text-stone-400">
          {st.disabled
            ? t('Die tägliche Prüfung ist aus. Von Hand prüfen geht trotzdem.', 'The daily check is off. You can still check by hand.')
            : st.nextRun > 0
              ? t(`oraOS fragt täglich beim Hersteller nach. Nächste Prüfung: ${at(st.nextRun)}`, `oraOS asks the vendor daily. Next check: ${at(st.nextRun)}`)
              : t('oraOS fragt täglich beim Hersteller nach.', 'oraOS asks the vendor daily.')}
        </p>
        {st.error && !checking && <p className="text-xs text-amber-700 dark:text-amber-400">{st.error}</p>}
        <ErrorText error={err} />
      </div>
      <Button size="sm" icon="refresh" busy={checking} disabled={checking} onClick={() => void check()}>
        {t('Jetzt prüfen', 'Check now')}
      </Button>
    </section>
  )
}

/* ---------------------------------------------------------------- Installiert */

function Installed({ apps, empty, reload, onIssue, onPanel, openId, onOpened }: { apps: App[]; empty: React.ReactNode; reload: () => void; onIssue: (a: App) => void; onPanel?: (panel: 'order' | 'storage') => void; openId: string; onOpened: () => void }) {
  const { t, lang } = usePrefs()
  const { isAdmin } = useSession()
  const roots = useApi<RootsResponse>('/files/roots')
  const [job, setJob] = useState<{ id: string; title: string } | null>(null)
  const [logs, setLogs] = useState<App | null>(null)
  const [remove, setRemove] = useState<App | null>(null)
  const [edit, setEdit] = useState<App | null>(null)
  const [limits, setLimits] = useState<{ app: App; suggest?: number } | null>(null)
  const [move, setMove] = useState<App | null>(null)
  const [careId, setCareId] = useState('')
  const care = isAdmin ? apps.find((a) => a.id === careId) : undefined
  // Die Einstellungen lassen sich auch über die Adresse öffnen, etwa von der Startseite.
  const linked = isAdmin ? apps.find((a) => a.id === openId) : undefined
  const editing = edit ?? linked
  const [err, setErr] = useState('')
  // Laufende Anfrage je App – das Ende der einen gibt eine andere nicht frei.
  const [busy, setBusy] = useState<Record<string, string>>({})
  // Mehrfachauswahl: null = aus. Es zählt nur, was gerade zu sehen ist.
  const [picked, setPicked] = useState<string[] | null>(null)
  const picking = isAdmin && !!picked && apps.length > 0
  const toggle = (id: string) => setPicked((p) => (p?.includes(id) ? p.filter((x) => x !== id) : [...(p ?? []), id]))

  const act = async (a: App, action: 'start' | 'stop' | 'restart' | 'update', title: string) => {
    setBusy((b) => ({ ...b, [a.id]: action }))
    setErr('')
    try {
      const r = await api.post<S['JobStarted']>(`/apps/${enc(a.id)}/actions`, { action })
      setJob({ id: r.jobId, title })
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy((b) => ({ ...b, [a.id]: '' }))
    }
  }

  const setSwitch = async (a: App, what: 'autoupdate' | 'health', enabled: boolean) => {
    setBusy((b) => ({ ...b, [a.id]: what }))
    setErr('')
    try {
      await api.put(`/apps/${enc(a.id)}/${what}`, { enabled })
      reload()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy((b) => ({ ...b, [a.id]: '' }))
    }
  }

  return (
    <div className="space-y-4">
      <ErrorText error={err} />
      {isAdmin && <BulkProgress />}
      {picking ? (
        <BulkBar apps={apps} selected={apps.filter((a) => picked.includes(a.id))} onSelect={setPicked} onClose={() => setPicked(null)} />
      ) : (
        isAdmin &&
        apps.length > 0 && (
          <div className="flex flex-wrap justify-end gap-2">
            {onPanel && (
              <>
                <Button size="sm" icon="clock" onClick={() => onPanel('order')}>
                  {t('Startreihenfolge', 'Start order')}
                </Button>
                <Button size="sm" icon="storage" onClick={() => onPanel('storage')}>
                  {t('Speicher', 'Storage')}
                </Button>
              </>
            )}
            {apps.length > 1 && (
              <Button size="sm" icon="check" onClick={() => setPicked([])}>
                {t('Mehrere auswählen', 'Select several')}
              </Button>
            )}
          </div>
        )
      )}
      {apps.length === 0 ? (
        empty
      ) : (
        <ul className="grid gap-3 @2xl:grid-cols-2 @6xl:grid-cols-3">
          {apps.map((a) => {
            const st = appState(a.state, t)
            const running = a.state === 'running' || a.state === 'partial'
            const off = a.busy || !!busy[a.id]
            const ver = versionText(a)
            // Versionen stehen immer ganz da: Umbruch vor dem Pfeil, in schmalen Karten über die volle Breite.
            const wide = ver.next && 'col-span-2 @xs:col-span-1'
            const bad = needsAttention(a)
            const cause = appCause(a, t)
            // Eine gestoppte App lässt sich nicht öffnen – dort ist „Starten“ der nächste Schritt.
            const stopped = a.state === 'stopped'
            const named = (de: string, en: string) => t(`${de}: ${a.name}`, `${en}: ${a.name}`)
            const health = running ? careStatus(a.care?.status, t) : undefined
            const thresholds = thresholdText(a.care, t)
            const auto = [a.autoUpdate && t('Updates', 'updates'), (a.healthCheck?.enabled || a.care?.autoRestart) && t('Neustart', 'restart')].filter(Boolean).join(', ')
            return (
              <li key={a.id} className="flex">
                <article className={cx(cardClass, 'outline-offset-2 focus:outline-2 focus:outline-brand-500')} aria-label={a.name} data-app={a.id} tabIndex={-1}>
                  <div className="flex items-start gap-3">
                    {picking && (
                      <label className="-m-2 inline-flex size-9 shrink-0 cursor-pointer items-center justify-center pointer-coarse:size-11">
                        <input type="checkbox" className="size-5 accent-brand-600" aria-label={t(`${a.name} auswählen`, `Select ${a.name}`)} checked={picked.includes(a.id)} onChange={() => toggle(a.id)} />
                      </label>
                    )}
                    <AppLogo src={appIconUrl(a)} name={a.name} />
                    <div className="min-w-0 flex-1 space-y-1">
                      <h2 className="truncate font-semibold">{a.name}</h2>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge tone={st.tone}>{st.text}</Badge>
                        {health && <Badge tone={health.tone}>{health.text}</Badge>}
                        {a.custom && <Badge>{t('Eigene App', 'Custom app')}</Badge>}
                        {a.updateAvailable && <Badge tone="info">{t('Update verfügbar', 'Update available')}</Badge>}
                      </div>
                      {health && !!a.care?.checkedAt && (
                        <p className="text-xs text-stone-600 dark:text-stone-400">
                          {t('Zuletzt geprüft', 'Last checked')}: {dateTime(new Date(a.care.checkedAt * 1000).toISOString(), lang)}
                        </p>
                      )}
                    </div>
                  </div>
                  <div className="@container">
                    <dl className="grid grid-cols-2 gap-2 text-xs">
                      <div className={cx('min-w-0 rounded-lg bg-stone-100/80 px-2.5 py-1.5 dark:bg-white/[0.04]', wide)}>
                        <dt className="text-stone-600 dark:text-stone-400">{t('Version', 'Version')}</dt>
                        <dd className="font-medium wrap-anywhere">
                          {ver.now}
                          {ver.next && (
                            <>
                              {' '}
                              <span className="inline-block max-w-full">→{'\u00a0'}{ver.next}</span>
                            </>
                          )}
                        </dd>
                      </div>
                      <div className={cx('min-w-0 rounded-lg bg-stone-100/80 px-2.5 py-1.5 dark:bg-white/[0.04]', wide)}>
                        <dt className="text-stone-600 dark:text-stone-400">{t('Speicher', 'Storage')}</dt>
                        <dd className="truncate font-medium">{storageName(a.pool, roots.data, t)}</dd>
                      </div>
                      {limitsLine(a.limits, t) && (
                        <div className="col-span-2 min-w-0 rounded-lg bg-stone-100/80 px-2.5 py-1.5 dark:bg-white/[0.04]">
                          <dt className="text-stone-600 dark:text-stone-400">{t('Grenzen je Container', 'Limits per container')}</dt>
                          <dd className="font-medium">{limitsLine(a.limits, t)}</dd>
                        </div>
                      )}
                    </dl>
                  </div>
                  {cause && (
                    <div className={cx('flex flex-wrap items-center justify-between gap-x-3 gap-y-2 text-sm', a.state === 'error' ? 'text-red-700 dark:text-red-300' : 'text-amber-800 dark:text-amber-300')}>
                      <p className="min-w-0 flex-1 basis-40 wrap-anywhere">{cause}</p>
                      {bad && (
                        <Button size="sm" icon="alert" data-issue="" aria-label={named('Fehler anzeigen', 'Show error')} onClick={() => onIssue(a)}>
                          {t('Fehler anzeigen', 'Show error')}
                        </Button>
                      )}
                    </div>
                  )}
                  {a.updateBlocked && (
                    <p className="text-sm break-words text-amber-700 dark:text-amber-400">
                      {t('Neue Version passt nicht zu diesem Gerät.', 'The new version does not fit this device.')} {t(a.updateBlocked.de, a.updateBlocked.en)}
                    </p>
                  )}
                  {a.healthCheck?.enabled && a.healthCheck.restarts > 0 && <HealthNote h={a.healthCheck} />}
                  {a.links.some((l) => l.url !== a.webUrl) && (
                    <div className="flex flex-wrap gap-1.5">
                      {a.links
                        .filter((l) => l.url !== a.webUrl)
                        .map((l) => (
                          <a key={l.name} href={l.url} target="_blank" rel="noreferrer noopener" className="inline-flex min-h-8 items-center gap-1.5 rounded-full px-3 text-xs ring-1 pointer-coarse:min-h-11 ring-stone-300 hover:bg-stone-100 dark:ring-white/15 dark:hover:bg-white/[0.06]">
                            <Icon name="external" className="size-3.5" /> {t(l.title, l.titleEn)}
                          </a>
                        ))}
                    </div>
                  )}
                  <div className="mt-auto flex flex-wrap items-center gap-2 border-t border-stone-200/80 pt-3 dark:border-white/[0.07]">
                    {stopped && (
                      <Button size="sm" variant="primary" icon="play" className="px-4" aria-label={named('Starten', 'Start')} disabled={off} busy={busy[a.id] === 'start'} onClick={() => void act(a, 'start', t(`${a.name} wird gestartet`, `Starting ${a.name}`))}>
                        {t('Starten', 'Start')}
                      </Button>
                    )}
                    {a.webUrl && !stopped && (
                      <a href={a.webUrl} target="_blank" rel="noreferrer noopener" aria-label={t(`Öffnen: ${a.name} (neuer Tab)`, `Open: ${a.name} (new tab)`)} className="ora-press inline-flex min-h-9 items-center pointer-coarse:min-h-11 gap-2 rounded-md bg-linear-to-r from-brand-600 to-ora-purple px-4 text-sm font-semibold text-white shadow-[0_0_18px_-6px_rgb(255_0_110/0.7)] hover:brightness-110">
                        <Icon name="external" className="size-4" /> {t('Öffnen', 'Open')}
                      </a>
                    )}
                    {a.updateAvailable && (
                      <Button size="sm" variant={a.webUrl || stopped ? 'secondary' : 'primary'} icon="download" aria-label={named('Aktualisieren', 'Update')} disabled={off} busy={busy[a.id] === 'update'} onClick={() => void act(a, 'update', t(`${a.name} wird aktualisiert`, `Updating ${a.name}`))}>
                        {t('Aktualisieren', 'Update')}
                      </Button>
                    )}
                    {/* Die Symbole bleiben beim Umbrechen als eine Gruppe zusammen. */}
                    <div className="ml-auto flex flex-wrap justify-end">
                      {running ? (
                        <IconButton icon="stop" label={named('Stoppen', 'Stop')} disabled={off} onClick={() => void act(a, 'stop', t(`${a.name} wird gestoppt`, `Stopping ${a.name}`))} />
                      ) : (
                        !stopped && <IconButton icon="play" label={named('Starten', 'Start')} disabled={off} onClick={() => void act(a, 'start', t(`${a.name} wird gestartet`, `Starting ${a.name}`))} />
                      )}
                      {!stopped && <IconButton icon="refresh" label={named('Neu starten', 'Restart')} disabled={off} onClick={() => void act(a, 'restart', t(`${a.name} wird neu gestartet`, `Restarting ${a.name}`))} />}
                      <IconButton icon="edit" label={named('Bearbeiten', 'Edit')} disabled={off} onClick={() => setEdit(a)} />
                      {isAdmin && <IconButton icon="cpu" label={named('Grenzen', 'Limits')} disabled={off} onClick={() => setLimits({ app: a })} />}
                      {isAdmin && <IconButton icon="disk" label={named('Auf anderen Speicher verschieben', 'Move to another storage')} disabled={off} onClick={() => setMove(a)} />}
                      {isAdmin && <IconButton icon="shield" label={named('Updates und Schutz', 'Updates and protection')} onClick={() => setCareId(a.id)} />}
                      <IconButton icon="log" label={named('Protokoll', 'Log')} onClick={() => setLogs(a)} />
                      <IconButton icon="trash" label={named('Entfernen', 'Remove')} className="hover:text-red-700! dark:hover:text-red-400!" disabled={a.busy} onClick={() => setRemove(a)} />
                    </div>
                  </div>
                  {isAdmin && (
                    <Details summary={t(`Automatik: ${auto || 'aus'}`, `Automation: ${auto || 'off'}`)}>
                      <div className="space-y-3">
                        <Toggle
                          checked={!!a.autoUpdate}
                          disabled={off}
                          onChange={(v) => void setSwitch(a, 'autoupdate', v)}
                          label={t('Automatisch aktualisieren', 'Update automatically')}
                          hint={a.care && (a.care.time || a.care.days.length) ? t(`Neue Versionen spielt oraOS selbst ein: ${scheduleText(a.care, t)}.`, `oraOS installs new versions itself: ${scheduleText(a.care, t)}.`) : t('Neue Versionen spielt oraOS bei der täglichen Prüfung selbst ein.', 'oraOS installs new versions itself during the daily check.')}
                        />
                        <Toggle
                          checked={!!a.healthCheck?.enabled}
                          disabled={off}
                          onChange={(v) => void setSwitch(a, 'health', v)}
                          label={t('Bei Störung neu starten', 'Restart on failure')}
                          hint={t('oraOS prüft die App jede Minute und startet sie höchstens dreimal neu. Gestoppte Apps bleiben aus.', 'oraOS checks the app every minute and restarts it three times at most. Stopped apps stay off.')}
                        />
                        {(thresholds || a.care?.rollback || a.care?.autoRestart) && (
                          <p className="text-xs text-stone-600 dark:text-stone-400">
                            {[thresholds && `${t('Warnung', 'Warning')}: ${thresholds}`, a.care?.rollback && t('Rückkehr bei missglücktem Update', 'Goes back after a failed update'), a.care?.autoRestart && t('Neustart, wenn nicht erreichbar', 'Restart when unreachable')].filter(Boolean).join(' · ')}
                          </p>
                        )}
                        <Button size="sm" icon="shield" aria-label={named('Zeitplan, Warnungen und Rückkehr', 'Schedule, warnings and going back')} onClick={() => setCareId(a.id)}>
                          {t('Zeitplan, Warnungen, Rückkehr', 'Schedule, warnings, going back')}
                        </Button>
                      </div>
                    </Details>
                  )}
                  {a.containers.length > 0 && (
                    <Details summary={t('Technische Details', 'Technical details')}>
                      <ul className="space-y-1 text-xs">
                        {a.containers.map((c) => (
                          <li key={c.name} className="flex flex-wrap gap-2">
                            <span className="font-mono">{c.name}</span>
                            <span className="text-stone-600 dark:text-stone-400">
                              {c.state}
                              {c.health ? ` · ${c.health}` : ''}
                            </span>
                            <span className="font-mono break-all text-stone-600 dark:text-stone-400">{c.image}</span>
                          </li>
                        ))}
                      </ul>
                    </Details>
                  )}
                </article>
              </li>
            )
          })}
        </ul>
      )}
      <Modal open={!!job} onClose={() => setJob(null)} title={job?.title ?? ''} footer={<Button onClick={() => setJob(null)}>{t('Schließen', 'Close')}</Button>}>
        {job && <JobProgress jobId={job.id} onDone={() => reload()} />}
      </Modal>
      {logs && <LogsModal app={logs} onClose={() => setLogs(null)} />}
      {editing && (
        <EditModal
          key={editing.id}
          app={editing}
          onClose={() => {
            setEdit(null)
            if (linked) onOpened()
          }}
          onDone={reload}
        />
      )}
      {care && (
        <CareModal
          key={care.id}
          app={care}
          autoBusy={busy[care.id] === 'autoupdate'}
          onAutoUpdate={() => void setSwitch(care, 'autoupdate', true)}
          onLimits={(suggest) => {
            setCareId('')
            setLimits({ app: care, suggest })
          }}
          onClose={() => setCareId('')}
          onChanged={reload}
        />
      )}
      {limits && (
        <AppLimitsModal
          app={limits.app}
          limits={limits.app.limits}
          suggest={limits.suggest}
          running={limits.app.state === 'running' || limits.app.state === 'partial'}
          onClose={() => setLimits(null)}
          onJob={(id) => {
            setLimits(null)
            setJob({ id, title: t(`Grenzen für ${limits.app.name} werden gesetzt`, `Setting limits for ${limits.app.name}`) })
          }}
        />
      )}
      {move && (
        <AppMoveModal
          app={move}
          onClose={() => setMove(null)}
          onJob={(id) => {
            setMove(null)
            setJob({ id, title: t(`${move.name} wird verschoben`, `Moving ${move.name}`) })
          }}
        />
      )}
      {remove && (
        <AppRemoveModal
          app={remove}
          onClose={() => setRemove(null)}
          onJob={(id) => {
            setRemove(null)
            setJob({ id, title: t(`${remove.name} wird entfernt`, `Removing ${remove.name}`) })
          }}
          onDone={reload}
        />
      )}
    </div>
  )
}

// Was die automatische Prüfung zuletzt getan hat.
function HealthNote({ h }: { h: AppHealth }) {
  const { t, lang } = usePrefs()
  const last = h.lastRestart ? dateTime(new Date(h.lastRestart * 1000).toISOString(), lang) : ''
  return h.gaveUp ? (
    <Alert tone="warn">
      {t(
        `${h.restarts} Neustarts haben nicht geholfen, zuletzt ${last}. oraOS versucht es nicht weiter. Behebe die Ursache und starte die App danach selbst neu.`,
        `${h.restarts} restarts did not help, the last one ${last}. oraOS has stopped trying. Fix the cause, then restart the app yourself.`,
      )}
    </Alert>
  ) : (
    <p className="text-xs text-stone-600 dark:text-stone-400">
      {t(`Von selbst neu gestartet: ${h.restarts}-mal, zuletzt ${last}.`, `Restarted automatically: ${h.restarts} time${h.restarts === 1 ? '' : 's'}, last ${last}.`)}
    </p>
  )
}

function LogsModal({ app, onClose }: { app: S['App']; onClose: () => void }) {
  const { t } = usePrefs()
  const [n, setN] = useState(0)
  const logs = useApi<{ lines: string[] }>(`/apps/${enc(app.id)}/logs?lines=300${n ? '&n=' + n : ''}`)
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t(`Protokoll: ${app.name}`, `Log: ${app.name}`)}
      footer={
        <>
          <Button icon="refresh" onClick={() => setN(n + 1)}>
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

// Eine installierte App bearbeiten: Einstellungen (Ordner, Werte, Ports und
// Variablen – auch zusätzliche) oder direkt die Compose-Datei samt .env.
// Gespeichert wird der offene Reiter; danach startet die App neu. Dabei setzt
// oraOS auch die Ordnerberechtigungen. Der Reiter „Berechtigungen“ macht nur das,
// ohne Speichern und ohne Neustart.
function EditModal({ app, onClose, onDone }: { app: App; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const cfg = useApi<S['AppConfig']>(`/apps/${enc(app.id)}/config`)
  const roots = useApi<RootsResponse>('/files/roots')
  const c = cfg.data
  const [tab, setTab] = useState<EditTab>('settings')
  // Gemerkt werden nur Änderungen – sonst gilt der Wert vom Server.
  const [ports, setPorts] = useState<Record<string, string>>({})
  const [settings, setSettings] = useState<Record<string, string>>({})
  const [targets, setTargets] = useState<Record<string, string>>({})
  const [off, setOff] = useState<Record<string, boolean>>({})
  const [compose, setCompose] = useState<string | null>(null)
  const [draft, setDraft] = useState<ServiceRows[] | null>(null)
  const [env, setEnv] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [jobId, setJobId] = useState('')
  const [done, setDone] = useState<boolean | null>(null)

  const custom = c ? c.custom : app.custom
  const portVal = (p: ConfigPort) => ports[p.name] ?? String(p.value)
  const setVal = (st: ConfigSetting) => settings[st.key] ?? st.value
  // Ordner: angezeigt wird der echte Pfad (auch der Standardordner), gespeichert
  // nur eine Abweichung davon – leer = Standardordner bei den App-Daten.
  const hostVal = (st: ConfigSetting) => settings[st.key] ?? (st.value || st.default)
  const folderVal = (st: ConfigSetting, v: string) => (cleanPath(v) === st.default ? '' : cleanPath(v))
  // Entfernte Ordner zählen nirgends mit: nicht beim Prüfen, nicht beim Senden.
  const isOff = (st: ConfigSetting) => off[st.key] ?? !!st.disabled
  const allFolders = c?.settings.filter((st) => st.type === 'folder') ?? []
  const folders = allFolders.filter((st) => !isOff(st))
  const removed = allFolders.filter(isOff)
  const switched = allFolders.filter((st) => isOff(st) !== !!st.disabled)
  const values = c?.settings.filter((st) => st.type !== 'folder') ?? []
  const changedPorts = c?.ports.filter((p) => !p.fixed && ports[p.name] !== undefined && ports[p.name] !== String(p.value)) ?? []
  const changedSettings =
    c?.settings.filter((st) => {
      const v = settings[st.key]
      if (v === undefined || isOff(st)) return false
      if (st.type === 'folder') return folderVal(st, v) !== st.value
      return st.type === 'password' ? v !== '' : v !== st.value
    }) ?? []
  const folderErr = (st: ConfigSetting) => (settings[st.key] === undefined ? undefined : hostError(settings[st.key], t, { keep: [st.value] }))
  const settingsOk =
    changedPorts.every((p) => portOk(ports[p.name])) &&
    folders.every((st) => !folderErr(st)) &&
    values.every((st) => !st.required || (st.type === 'password' ? st.set || setVal(st) !== '' : setVal(st).trim() !== ''))
  // Zusätzliche Ports, Ordner und Variablen: null = unverändert vom Server.
  const base = useMemo(() => (c ? extrasFrom(c) : null), [c])
  const [xs, setXs] = useState<Extras | null>(null)
  const ex = xs ?? base
  const editX = (f: (x: Extras) => Extras) => ex && setXs(f(ex))
  const extrasChanged = !!ex && !!base && extrasKey(ex) !== extrasKey(base)
  const xErr = ex && c && base ? extrasErrors(ex, c.ports.map((p) => `${Number(portVal(p))}/${p.protocol}`), t, { keep: base.folders.map((f) => f.folder), paths: targetPaths(folders, targets) }) : {}
  const extrasOk = Object.keys(xErr).length === 0
  const catalogVars = ex?.vars.filter((v) => v.catalog) ?? []
  const ownVars = ex?.vars.filter((v) => !v.catalog) ?? []
  // Pfade im Container: gesendet werden nur die geänderten.
  const newTargets = targetChanges(folders, targets)
  const targetErr = targetErrors(folders, targets, ex?.folders ?? [], t, switched.map((st) => st.key))
  const targetsChanged = Object.keys(newTargets).length > 0
  const sendExtra = extrasChanged || targetsChanged || switched.length > 0
  const settingsChanged = changedPorts.length + changedSettings.length > 0 || sendExtra

  // Eigene Apps: Das Formular liest die Compose-Datei (source) und schreibt
  // seine Zeilen (draft) dorthin zurück – beide Reiter zeigen denselben Stand.
  const source = compose ?? c?.compose ?? ''
  const envText = env ?? c?.env ?? ''
  const file = useMemo(() => (custom ? readCompose(source) : null), [custom, source])
  const rowErr = file && draft ? composeErrors(file, draft, envText, t) : {}
  const rowsOk = Object.keys(rowErr).length === 0
  const written = draft ? writeCompose(source, draft, new Set(Object.keys(rowErr))) : source
  const composeText = written ?? source
  const editRows = (rows: ServiceRows[]) => {
    setCompose(source)
    setDraft(rows)
  }
  const composeChanged = !!c && (composeText !== c.compose || envText !== c.env)
  const viaCompose = custom || tab === 'compose'
  const canSave = !!c && (viaCompose ? composeChanged && composeText.trim() !== '' && rowsOk && written !== null : settingsChanged && settingsOk && (!sendExtra || (extrasOk && Object.keys(targetErr).length === 0)))

  const granting = tab === 'permissions'
  const access = useAppPermissions(app.id, granting && !jobId)
  const grant = async () => {
    if (!access.body) return
    setBusy(true)
    setErr('')
    try {
      const r = await api.post<S['JobStarted']>(`/apps/${enc(app.id)}/permissions`, access.body)
      setDone(null)
      setJobId(r.jobId)
    } catch (e) {
      setErr(errorText(e))
      // Die Ordner galten für die alte Liste – nach einer Absage neu laden. Gesetzt wird erst auf Klick.
      void access.recheck()
    } finally {
      setBusy(false)
    }
  }

  const save = async () => {
    setBusy(true)
    setErr('')
    try {
      let r: S['JobStarted']
      if (!viaCompose) {
        const body: S['AppSettingsEdit'] = {
          ports: Object.fromEntries(changedPorts.map((p) => [p.name, Number(ports[p.name])])),
          settings: Object.fromEntries(changedSettings.map((st) => [st.key, st.type === 'folder' ? folderVal(st, settings[st.key]) : settings[st.key]])),
        }
        if (sendExtra && ex) {
          body.extra = {
            ports: ex.ports.map((p) => ({ container: Number(p.container.trim()), host: Number(p.host.trim()), protocol: p.protocol })),
            folders: ex.folders.map((f) => ({ folder: f.folder, path: cleanPath(f.path), readOnly: f.readOnly })),
            env: ex.vars.filter((v) => !v.locked && !blankVar(v)).map((v) => ({ key: v.key.trim(), value: v.value })),
            ...(targetsChanged ? { targets: newTargets } : {}),
            ...(switched.length > 0 ? { disabledFolders: Object.fromEntries(switched.map((st) => [st.key, isOff(st)])) } : {}),
          }
        }
        r = await api.put<S['JobStarted']>(`/apps/${enc(app.id)}/settings`, { ...body, autoPermissions: true })
      } else {
        const body: S['AppComposeEdit'] = { compose: composeText, env: envText }
        r = await api.put<S['JobStarted']>(`/apps/${enc(app.id)}/compose`, { ...body, autoPermissions: true })
      }
      setDone(null)
      setJobId(r.jobId)
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  // Beide Felder stehen bei eigenen Apps in beiden Reitern.
  const envField = (
    <Field label={t('Variablen (.env)', 'Variables (.env)')} htmlFor="edit-env" hint={t('Eine Variable je Zeile (KEY=wert). Gilt für ${VAR} in der Datei.', 'One variable per line (KEY=value). Used for ${VAR} in the file.')}>
      <TextArea id="edit-env" rows={6} spellCheck={false} className="text-xs" value={envText} onChange={(e) => setEnv(e.target.value)} />
    </Field>
  )
  const composeDiscard = (composeChanged || draft !== null) && (
    <Button
      size="sm"
      variant="ghost"
      icon="undo"
      onClick={() => {
        setCompose(null)
        setDraft(null)
        setEnv(null)
      }}
    >
      {t('Änderungen verwerfen', 'Discard changes')}
    </Button>
  )

  return (
    <Modal
      open
      wide
      onClose={onClose}
      closeDisabled={busy}
      title={t(`${app.name} bearbeiten`, `Edit ${app.name}`)}
      footer={
        jobId ? (
          <>
            {/* Nach dem Setzen der Berechtigungen können in den anderen Reitern noch ungespeicherte Änderungen liegen. */}
            {(done === false || (done && granting)) && (
              <Button
                icon="back"
                onClick={() => {
                  setJobId('')
                  void cfg.reload()
                }}
              >
                {t('Zurück zum Bearbeiten', 'Back to editing')}
              </Button>
            )}
            <Button variant={done ? 'primary' : 'secondary'} onClick={onClose}>
              {t('Schließen', 'Close')}
            </Button>
          </>
        ) : (
          <>
            <RowsHint show={!granting && (viaCompose ? !rowsOk : sendExtra && !extrasOk)} t={t} />
            <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
            {granting ? (
              <Button variant="primary" icon="check" busy={busy} disabled={!access.body} onClick={() => void grant()}>
                {t('Berechtigungen aktualisieren', 'Update permissions')}
              </Button>
            ) : (
              <Button variant="primary" icon="check" busy={busy} disabled={!canSave} onClick={() => void save()}>
                {viaCompose && !custom ? t('Als eigene App speichern', 'Save as custom app') : t('Speichern und neu starten', 'Save and restart')}
              </Button>
            )}
          </>
        )
      }
    >
      {jobId ? (
        <JobProgress
          jobId={jobId}
          onDone={(ok) => {
            setDone(ok)
            onDone()
          }}
        />
      ) : (
        <>
          <div className="flex items-center gap-3">
            <AppLogo src={appIconUrl(app)} name={app.name} />
            <div className="min-w-0">
              <p className="truncate font-semibold">{app.name}</p>
              <p className="text-xs text-stone-500 dark:text-stone-400">
                {custom ? t('Eigene App', 'Custom app') : t('Aus dem App-Store', 'From the app store')} · {t('Version', 'Version')} {versionText(app).now}
                {!custom && app.imageVersion && tagOf(app.version) && tagOf(app.version) !== app.imageVersion ? ` (${tagOf(app.version)})` : ''} · {storageName(app.pool, roots.data, t)}
              </p>
            </div>
          </div>
          {!c && cfg.loading && <Loading />}
          <ErrorText error={cfg.error} />
          {c && (
            <Tabs<EditTab>
              tabs={[
                { id: 'settings', label: t('Einstellungen', 'Settings') },
                { id: 'compose', label: 'Docker Compose' },
                { id: 'permissions', label: t('Berechtigungen', 'Permissions') },
              ]}
              value={tab}
              onChange={(v) => {
                setTab(v)
                setErr('')
              }}
            />
          )}
          {c && custom && !granting && written === null && (
            <Alert tone="warn">
              {t('Diese Änderung lässt sich nicht sicher in die Compose-Datei übernehmen. Verwirf sie und ändere die Stelle im Reiter „Docker Compose“.', 'This change cannot be written to the compose file safely. Discard it and change that part in the “Docker Compose” tab.')}
            </Alert>
          )}
          {c && file && tab === 'settings' && (
            <>
              <Alert tone="info">{t('Beim Speichern startet die App mit den neuen Werten neu. Ihre Daten bleiben erhalten.', 'Saving restarts the app with the new values. Its data is kept.')}</Alert>
              {!composeChanged && !!c.folderHints?.length && (
                <Alert tone="warn" title={t('Ordnerzugriff der gespeicherten App', 'Folder access for the saved app')}>
                  <ul className="space-y-1 break-words">
                    {c.folderHints.map((hint, i) => <li key={i}>{t(hint.de, hint.en)}</li>)}
                  </ul>
                </Alert>
              )}
              <ComposeSettings file={file} rows={draft ?? file.services} errors={rowErr} onChange={editRows} t={t} />
              {envField}
              {composeDiscard}
            </>
          )}
          {c && !custom && tab === 'settings' && (
            <>
              <Alert tone="info">
                {removed.length > 0
                  ? t('Beim Speichern startet die App mit den neuen Werten neu. Daten in eingebundenen Ordnern bleiben erhalten.', 'Saving restarts the app with the new values. Data in mounted folders is kept.')
                  : t('Beim Speichern startet die App mit den neuen Werten neu. Ihre Daten bleiben erhalten.', 'Saving restarts the app with the new values. Its data is kept.')}
              </Alert>
              <EditSection
                title={t('Ordner', 'Folders')}
                hint={t(
                  'Ordner auf dem Rechner, die die App sieht. Fehlende Ordner legt oraOS an – vorhandene Dateien werden nicht verschoben.',
                  'Folders on the host that the app can see. oraOS creates missing folders – existing files are not moved.',
                )}
              >
                {(folders.length > 0 || (ex?.folders.length ?? 0) > 0) && <MountHead t={t} />}
                {allFolders.map((st) => (
                  <StoreMount
                    key={st.key}
                    off={isOff(st)}
                    onOff={(v) => setOff({ ...off, [st.key]: v })}
                    path={st.path}
                    t={t}
                    label={t(st.title, st.titleEn)}
                    host={hostVal(st)}
                    placeholder={st.default || t('Eigener Ordner bei den App-Daten', 'Own folder in the app data')}
                    onHost={(v) => setSettings({ ...settings, [st.key]: v })}
                    hostErr={folderErr(st)}
                    container={targets[st.key] ?? st.path}
                    onContainer={st.path ? (v) => setTargets({ ...targets, [st.key]: v }) : undefined}
                    containerPlaceholder={st.path}
                    containerErr={targetErr[st.key]}
                  />
                ))}
                {ex?.folders.map((f, i) => (
                  <ExtraMount
                    key={f.id}
                    row={f}
                    n={i + 1}
                    err={xErr[f.id]}
                    t={t}
                    placeholder="/DATA/Media"
                    onChange={(r) => editX((x) => ({ ...x, folders: x.folders.map((o) => (o.id === r.id ? r : o)) }))}
                    onRemove={() => editX((x) => ({ ...x, folders: x.folders.filter((o) => o.id !== f.id) }))}
                  />
                ))}
                {removed.length > 0 && <RemovedNote saved={removed.some((st) => st.disabled)} t={t} />}
                {folders.some((st) => st.path) && <PathHint t={t} />}
                {(ex?.folders.length ?? 0) < MAX_EXTRA_FOLDERS && (
                  <AddRow label={t('Ordner hinzufügen', 'Add folder')} onClick={() => editX((x) => ({ ...x, folders: [...x.folders, { id: newRowId(), folder: '', path: '', readOnly: false }] }))} />
                )}
              </EditSection>
              {values.length > 0 && (
                <EditSection title={t('Werte', 'Values')}>
                  {values.map((st) => (
                    <TextField
                      key={st.key}
                      label={t(st.title, st.titleEn) + (st.required ? '' : t(' (optional)', ' (optional)'))}
                      type={st.type === 'password' ? 'password' : st.type === 'number' ? 'number' : 'text'}
                      autoComplete={st.type === 'password' ? 'new-password' : 'off'}
                      placeholder={st.type === 'password' && st.set ? '••••••••' : undefined}
                      hint={st.type === 'password' && st.set ? t('Leer lassen, um das bisherige Passwort zu behalten.', 'Leave empty to keep the current password.') : undefined}
                      value={setVal(st)}
                      onChange={(e) => setSettings({ ...settings, [st.key]: e.target.value })}
                    />
                  ))}
                </EditSection>
              )}
              <EditSection
                title={t('Anschlüsse (Ports)', 'Ports')}
                hint={c.hostNetwork ? undefined : t('Links der Port am Rechner, rechts der Port in der App.', 'Host port on the left, the app’s port on the right.')}
              >
                {c.ports.length > 0 && (
                  <div className="grid gap-3 sm:grid-cols-2">
                    {c.ports.map((p) => (
                      <TextField
                        key={p.name}
                        label={`${t(p.title, p.titleEn)} (${p.protocol.toUpperCase()})`}
                        hint={p.fixed ? t('Fest vorgegeben', 'Fixed') : p.web ? t('Über diesen Port öffnest du die App.', 'You open the app on this port.') : undefined}
                        inputMode="numeric"
                        disabled={p.fixed}
                        value={portVal(p)}
                        onChange={(e) => setPorts({ ...ports, [p.name]: e.target.value })}
                        error={p.fixed ? undefined : portError(portVal(p), t)}
                      />
                    ))}
                  </div>
                )}
                {ex?.ports.map((p, i) => (
                  <ExtraPortRow
                    key={p.id}
                    row={p}
                    n={i + 1}
                    err={xErr[p.id]}
                    t={t}
                    onChange={(r) => editX((x) => ({ ...x, ports: x.ports.map((o) => (o.id === r.id ? r : o)) }))}
                    onRemove={() => editX((x) => ({ ...x, ports: x.ports.filter((o) => o.id !== p.id) }))}
                  />
                ))}
                {c.hostNetwork ? (
                  <p className="text-sm text-stone-500 dark:text-stone-400">
                    {t('Diese App nutzt das Netzwerk des Rechners direkt – alle ihre Ports sind ohne Freigabe erreichbar.', 'This app uses the host network directly – all its ports are reachable without mapping.')}
                  </p>
                ) : (
                  (ex?.ports.length ?? 0) < MAX_EXTRA_PORTS && (
                    <AddRow label={t('Port hinzufügen', 'Add port')} onClick={() => editX((x) => ({ ...x, ports: [...x.ports, { id: newRowId(), container: '', host: '', protocol: 'tcp' }] }))} />
                  )
                )}
              </EditSection>
              <EditSection
                title={t('Umgebungsvariablen', 'Environment variables')}
                hint={t('Werte, die die App beim Start bekommt. Eigene Variablen kommen dazu.', 'Values the app gets at start-up. Your own variables are added.')}
              >
                {catalogVars.length + ownVars.length > 0 && (
                  <div className="grid gap-3 sm:grid-cols-2">
                    {[...catalogVars, ...ownVars].map((v) => (
                      <VarRow
                        key={v.id}
                        row={v}
                        err={xErr[v.id]}
                        t={t}
                        onChange={(r) => editX((x) => ({ ...x, vars: x.vars.map((o) => (o.id === r.id ? r : o)) }))}
                        onRemove={() => editX((x) => ({ ...x, vars: x.vars.filter((o) => o.id !== v.id) }))}
                      />
                    ))}
                  </div>
                )}
                {(ex?.vars.length ?? 0) < MAX_VARS && (
                  <AddRow label={t('Variable hinzufügen', 'Add variable')} onClick={() => editX((x) => ({ ...x, vars: [...x.vars, { id: newRowId(), key: '', value: '', catalog: false, locked: false }] }))} />
                )}
              </EditSection>
              {settingsChanged && (
                <Button
                  size="sm"
                  variant="ghost"
                  icon="undo"
                  onClick={() => {
                    setPorts({})
                    setSettings({})
                    setTargets({})
                    setOff({})
                    setXs(null)
                  }}
                >
                  {t('Änderungen verwerfen', 'Discard changes')}
                </Button>
              )}
            </>
          )}
          {c && tab === 'compose' && (
            <>
              {custom ? (
                <Alert tone="info">{t('Beim Speichern prüft oraOS die Datei erneut auf gefährliche Einstellungen und startet die App damit neu. Die Daten bleiben erhalten.', 'On saving, oraOS checks the file again for dangerous settings and restarts the app with it. The data is kept.')}</Alert>
              ) : (
                <Alert tone="warn" title={t('Danach ist es eine eigene App', 'It then becomes a custom app')}>
                  {t(
                    `Speicherst du hier Änderungen, verwaltest du ${app.name} danach selbst: Es kommen keine Updates mehr aus dem App-Store und der Reiter „Einstellungen“ ändert dann diese Datei. Daten und Ordner bleiben erhalten.`,
                    `If you save changes here, you manage ${app.name} yourself from then on: no more updates from the app store, and the “Settings” tab then edits this file. Data and folders are kept.`,
                  )}
                </Alert>
              )}
              <Field
                label="docker-compose.yml"
                htmlFor="edit-compose"
                hint={t('Ordner wie ./config legt oraOS in den AppData-Ordner der App. Vorbelegt: TZ, PUID, PGID, AppID, ORAOS_DATA.', 'Folders like ./config are placed in the app’s AppData folder. Preset: TZ, PUID, PGID, AppID, ORAOS_DATA.')}
              >
                <TextArea
                  id="edit-compose"
                  rows={18}
                  spellCheck={false}
                  className="text-xs"
                  value={composeText}
                  onChange={(e) => {
                    setCompose(e.target.value)
                    setDraft(null)
                  }}
                />
              </Field>
              {envField}
              {composeDiscard}
            </>
          )}
          {c && !granting && <SavePermissions />}
          {c && granting && <AppPermissions state={access} unsaved={settingsChanged || composeChanged || written === null} disabled={busy} />}
          <ErrorText error={err} reveal />
        </>
      )}
    </Modal>
  )
}

export function InstallModal({ app, onClose, onDone }: { app: S['CatalogApp']; onClose: () => void; onDone: () => void }) {
  const { t, lang } = usePrefs()
  const [ports, setPorts] = useState<Record<string, string>>(() => Object.fromEntries(app.ports.filter((p) => !p.fixed).map((p) => [p.name, String(p.suggested || p.default)])))
  const [settings, setSettings] = useState<Record<string, string>>(() => Object.fromEntries(app.settings.filter((s) => !s.generate).map((s) => [s.key, s.default])))
  const [xs, setXs] = useState<Extras>(() => ({
    ports: [],
    folders: [],
    vars: (app.variables ?? []).map((v, i) => ({ id: `v${i}`, key: v.key, value: v.value, catalog: true, locked: !!v.locked })),
  }))
  const [targets, setTargets] = useState<Record<string, string>>({})
  const [off, setOff] = useState<Record<string, boolean>>({})
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [jobId, setJobId] = useState('')
  const [done, setDone] = useState<boolean | null>(null)

  const [emulate, setEmulate] = useState(false)
  // Entfernte Ordner zählen nirgends mit: nicht beim Prüfen, nicht beim Senden.
  const allFolders = app.settings.filter((s) => s.type === 'folder')
  const folders = allFolders.filter((s) => !off[s.key])
  const removed = allFolders.filter((s) => off[s.key])
  const values = app.settings.filter((s) => !s.generate && s.type !== 'folder')
  const portVal = (p: CatalogApp['ports'][number]) => (p.fixed ? String(p.default) : (ports[p.name] ?? ''))
  const taken = app.ports.filter((p) => portOk(portVal(p)) || p.fixed).map((p) => `${Number(portVal(p))}/${p.protocol}`)
  const xErr = extrasErrors(xs, taken, t, { paths: targetPaths(folders, targets) })
  const newTargets = targetChanges(folders, targets)
  const targetErr = targetErrors(folders, targets, xs.folders, t)
  const catalogVars = xs.vars.filter((v) => v.catalog)
  const ownVars = xs.vars.filter((v) => !v.catalog)
  const editX = (f: (x: Extras) => Extras) => setXs((x) => f(x))
  const folderErr = (s: CatalogApp['settings'][number]) => hostError(settings[s.key] ?? '', t)

  const allOk =
    (app.supported || (app.emulation === 'available' && emulate)) &&
    folders.every((s) => !folderErr(s)) &&
    app.ports.every((p) => p.fixed || portOk(portVal(p))) &&
    values.filter((s) => s.required).every((s) => (settings[s.key] ?? '').trim() !== '') &&
    Object.keys(xErr).length + Object.keys(targetErr).length === 0

  const buildBody = () => {
    const base = new Map((app.variables ?? []).map((v) => [v.key, v.value]))
    const env = xs.vars
      .filter((v) => !v.locked && !blankVar(v) && (!v.catalog || base.get(v.key) !== v.value))
      .map((v) => ({ key: v.key.trim(), value: v.value }))
    const body: S['AppInstall'] = {
      catalogId: app.id,
      ...(!app.supported && emulate ? { emulate: true } : {}),
      ports: Object.fromEntries(Object.entries(ports).map(([k, v]) => [k, Number(v)])),
      // Ordner nur mitschicken, wenn sie vom Vorschlag abweichen – den legt oraOS selbst an.
      settings: Object.fromEntries(
        Object.entries(settings).flatMap(([k, v]) => {
          if (off[k]) return []
          const f = folders.find((s) => s.key === k)
          const val = f ? cleanPath(v) : v
          return val === '' || val === f?.default ? [] : [[k, val]]
        }),
      ),
    }
    const moved = Object.keys(newTargets).length > 0
    if (xs.ports.length + xs.folders.length + env.length > 0 || moved || removed.length > 0) {
      body.extra = {
        ports: xs.ports.map((p) => ({ container: Number(p.container.trim()), host: Number(p.host.trim()), protocol: p.protocol })),
        folders: xs.folders.map((f) => ({ folder: f.folder, path: cleanPath(f.path), readOnly: f.readOnly })),
        env,
        ...(moved ? { targets: newTargets } : {}),
        ...(removed.length > 0 ? { disabledFolders: Object.fromEntries(removed.map((s) => [s.key, true])) } : {}),
      }
    }
    return body
  }
  const { check, recheck, permissions } = usePreflight('/apps/preflight', allOk && !jobId ? JSON.stringify(buildBody()) : null)

  const run = async () => {
    setBusy(true)
    setErr('')
    try {
      const r = await api.post<S['JobStarted']>('/apps', { ...buildBody(), ...permissions.body })
      setJobId(r.jobId)
    } catch (e) {
      setErr(errorText(e))
      // Die Ordner galten für die letzte Prüfung – nach einer Absage neu prüfen. Installiert wird erst auf Klick.
      if (permissions.body.setPermissions) recheck()
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      open
      wide
      onClose={onClose}
      closeDisabled={busy}
      title={t(`${app.name} installieren`, `Install ${app.name}`)}
      footer={
        jobId ? (
          <Button
            variant={done ? 'primary' : 'secondary'}
            onClick={() => {
              if (done) onDone()
              onClose()
            }}
          >
            {t('Schließen', 'Close')}
          </Button>
        ) : (
          <>
            <PreflightNote check={check} recheck={recheck} />
            <RowsHint show={Object.keys(xErr).length > 0} t={t} />
            <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant="primary" icon="download" busy={busy} disabled={!allOk || preflightBlocks(check)} onClick={() => void run()}>
              {installLabel(check, t)}
            </Button>
          </>
        )
      }
    >
      {jobId ? (
        <JobProgress jobId={jobId} onDone={(ok) => setDone(ok)} />
      ) : (
        <>
          {!app.supported && app.emulation === 'available' && (
            <label className="flex min-h-11 cursor-pointer items-start gap-3 rounded-xl bg-amber-500/10 p-4 text-sm">
              <input type="checkbox" className="mt-1 size-5 shrink-0" checked={emulate} onChange={(e) => setEmulate(e.target.checked)} />
              <span>
                <strong className="block">{t('AMD64-Emulation für diese App erlauben', 'Allow AMD64 emulation for this app')}</strong>
                {t('QEMU übersetzt Dienste ohne ARM64-Image auch bei Updates. Das ist experimentell, kostet Rechenleistung und kann fehlschlagen.',
                  'QEMU translates services without an ARM64 image, including on updates. This is experimental, uses more CPU and may fail.')}
              </span>
            </label>
          )}
          <div className="flex items-center gap-4 rounded-xl bg-linear-to-br from-brand-500/10 via-ora-purple/10 to-transparent p-4 ring-1 ring-ora-purple/20">
            <AppLogo src={catalogIcon(app.id)} name={app.name} size="lg" />
            <div className="min-w-0 flex-1 space-y-1">
              <p className="truncate text-lg font-semibold">{app.name}</p>
              <p className="text-xs text-stone-500 dark:text-stone-400">
                {t('Version', 'Version')} {tagOf(app.version)} · {catLine(app, t)}
              </p>
              <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-stone-500 dark:text-stone-400">
                <span className="inline-flex items-center gap-1">
                  <Icon name="cpu" className="size-3.5" />
                  {t('braucht ca.', 'needs approx.')} {ram(app.memoryMB, lang)} RAM
                </span>
                <span>{t('läuft auf', 'runs on')} {archText(app)}</span>
                {app.website && (
                  <a href={app.website} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 text-brand-600 hover:underline dark:text-brand-300">
                    <Icon name="globe" className="size-3.5" /> {t('Webseite', 'Website')}
                  </a>
                )}
              </p>
            </div>
          </div>
          <p className="text-sm text-stone-600 dark:text-stone-400">{describe(app, lang)}</p>
          {(lang === 'en' ? app.notesEn : app.notes) && <Alert tone="info">{lang === 'en' ? app.notesEn : app.notes}</Alert>}
          <EditSection
            title={t('Ordner', 'Folders')}
            hint={t(
              'Ordner auf dem Rechner, die die App sieht. Pfad eintragen oder mit dem Ordner-Knopf wählen – fehlende Ordner legt oraOS an.',
              'Folders on the host that the app can see. Type a path or pick one with the folder button – oraOS creates missing folders.',
            )}
          >
            {(folders.length > 0 || xs.folders.length > 0) && <MountHead t={t} />}
            {allFolders.map((s) => (
              <StoreMount
                key={s.key}
                off={!!off[s.key]}
                onOff={(v) => setOff({ ...off, [s.key]: v })}
                path={s.path}
                label={t(s.title, s.titleEn)}
                host={settings[s.key] ?? ''}
                placeholder={s.default || t('Eigener Ordner bei den App-Daten', 'Own folder in the app data')}
                onHost={(v) => setSettings({ ...settings, [s.key]: v })}
                hostErr={folderErr(s)}
                container={targets[s.key] ?? s.path ?? ''}
                onContainer={s.path ? (v) => setTargets({ ...targets, [s.key]: v }) : undefined}
                containerPlaceholder={s.path}
                containerErr={targetErr[s.key]}
                t={t}
              />
            ))}
            {xs.folders.map((f, i) => (
              <ExtraMount
                key={f.id}
                row={f}
                n={i + 1}
                err={xErr[f.id]}
                t={t}
                placeholder="/DATA/Media"
                onChange={(r) => editX((x) => ({ ...x, folders: x.folders.map((o) => (o.id === r.id ? r : o)) }))}
                onRemove={() => editX((x) => ({ ...x, folders: x.folders.filter((o) => o.id !== f.id) }))}
              />
            ))}
            {removed.length > 0 && <RemovedNote t={t} />}
            {folders.some((s) => s.path) && <PathHint t={t} />}
            {xs.folders.length < MAX_EXTRA_FOLDERS && (
              <AddRow label={t('Ordner hinzufügen', 'Add folder')} onClick={() => editX((x) => ({ ...x, folders: [...x.folders, { id: newRowId(), folder: '', path: '', readOnly: false }] }))} />
            )}
          </EditSection>
          {(values.length > 0 || app.settings.some((s) => s.generate)) && (
            <EditSection title={t('Werte', 'Values')}>
              {values.map((s) => (
                <TextField
                  key={s.key}
                  label={t(s.title, s.titleEn) + (s.required ? '' : t(' (optional)', ' (optional)'))}
                  type={s.type === 'password' ? 'password' : s.type === 'number' ? 'number' : 'text'}
                  autoComplete={s.type === 'password' ? 'new-password' : 'off'}
                  value={settings[s.key] ?? ''}
                  onChange={(e) => setSettings({ ...settings, [s.key]: e.target.value })}
                />
              ))}
              {app.settings.some((s) => s.generate) && <p className="text-xs text-stone-500 dark:text-stone-400">{t('Interne Passwörter erzeugt oraOS automatisch und sicher.', 'oraOS generates internal passwords automatically and securely.')}</p>}
            </EditSection>
          )}
          <EditSection
            title={t('Anschlüsse (Ports)', 'Ports')}
            hint={app.hostNetwork ? undefined : t('Links der Port am Rechner, rechts der Port in der App.', 'Host port on the left, the app’s port on the right.')}
          >
            {app.ports.length > 0 && (
              <div className="grid gap-3 sm:grid-cols-2">
                {app.ports.map((p) => (
                  <TextField
                    key={p.name}
                    label={`${t(p.title, p.titleEn)} (${p.protocol.toUpperCase()})`}
                    hint={
                      p.fixed
                        ? t('Fest vorgegeben', 'Fixed')
                        : p.takenBy
                          ? t(`Standard ${p.default} ist belegt von ${p.takenBy}`, `Default ${p.default} is used by ${p.takenBy}`)
                          : p.web
                            ? t('Über diesen Port öffnest du die App.', 'You open the app on this port.')
                            : undefined
                    }
                    inputMode="numeric"
                    disabled={p.fixed}
                    value={portVal(p)}
                    onChange={(e) => setPorts({ ...ports, [p.name]: e.target.value })}
                    error={p.fixed ? undefined : portError(portVal(p), t)}
                  />
                ))}
              </div>
            )}
            {xs.ports.map((p, i) => (
              <ExtraPortRow
                key={p.id}
                row={p}
                n={i + 1}
                err={xErr[p.id]}
                t={t}
                onChange={(r) => editX((x) => ({ ...x, ports: x.ports.map((o) => (o.id === r.id ? r : o)) }))}
                onRemove={() => editX((x) => ({ ...x, ports: x.ports.filter((o) => o.id !== p.id) }))}
              />
            ))}
            {app.hostNetwork ? (
              <p className="text-sm text-stone-500 dark:text-stone-400">
                {t('Diese App nutzt das Netzwerk des Rechners direkt – alle ihre Ports sind ohne Freigabe erreichbar.', 'This app uses the host network directly – all its ports are reachable without mapping.')}
              </p>
            ) : (
              xs.ports.length < MAX_EXTRA_PORTS && (
                <AddRow label={t('Port hinzufügen', 'Add port')} onClick={() => editX((x) => ({ ...x, ports: [...x.ports, { id: newRowId(), container: '', host: '', protocol: 'tcp' }] }))} />
              )
            )}
          </EditSection>
          <EditSection
            title={t('Umgebungsvariablen', 'Environment variables')}
            hint={t('Werte, die die App beim Start bekommt. Eigene Variablen kommen dazu.', 'Values the app gets at start-up. Your own variables are added.')}
          >
            {catalogVars.length + ownVars.length > 0 && (
              <div className="grid gap-3 sm:grid-cols-2">
                {[...catalogVars, ...ownVars].map((v) => (
                  <VarRow
                    key={v.id}
                    row={v}
                    err={xErr[v.id]}
                    t={t}
                    onChange={(r) => editX((x) => ({ ...x, vars: x.vars.map((o) => (o.id === r.id ? r : o)) }))}
                    onRemove={() => editX((x) => ({ ...x, vars: x.vars.filter((o) => o.id !== v.id) }))}
                  />
                ))}
              </div>
            )}
            {xs.vars.length < MAX_VARS && (
              <AddRow label={t('Variable hinzufügen', 'Add variable')} onClick={() => editX((x) => ({ ...x, vars: [...x.vars, { id: newRowId(), key: '', value: '', catalog: false, locked: false }] }))} />
            )}
          </EditSection>
          <InstallPermissions permissions={permissions} />
          <ErrorText error={err} reveal />
        </>
      )}
    </Modal>
  )
}
