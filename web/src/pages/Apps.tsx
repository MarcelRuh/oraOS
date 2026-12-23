// App-Store: Apps entdecken und installieren, installierte Apps steuern,
// eigene Compose-Apps. Aufbau wie Dateien: Seitenleiste (Bereiche und
// Kategorien), Kopfzeile mit Suche, Inhalt.
import { useEffect, useMemo, useState } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { navigate, useQuery } from '../lib/router'
import { appState } from '../lib/labels'
import { appIconUrl } from '../lib/appIcon'
import { AppLogo } from '../components/AppLogo'
import { Alert, Badge, Button, cx, Details, Empty, ErrorText, Field, IconButton, Input, Loading, Modal, Tabs, TextArea, TextField, Toggle } from '../components/ui'
import { useSession } from '../lib/session'
import { dateTime } from '../lib/format'
import { Icon, type IconName } from '../components/icons'
import { CountChip, NavButton, NavGroup, NavItem, SplitLayout } from '../components/SideNav'
import { JobProgress } from '../components/JobProgress'
import { AppRemoveModal } from '../components/AppRemove'
import { type T, SYSTEM_DISK, portOk, EditSection, type Extras, extrasFrom, extrasKey, extrasErrors, RowsHint, cleanPath, blankVar, hostError, MAX_EXTRA_PORTS, MAX_EXTRA_FOLDERS, MAX_VARS, newRowId, AddRow, ExtraPortRow, ExtraMount, MountHead, MountRow, VarRow } from './apps/form'
import { CustomModal } from './apps/CustomForm'
import { DockerView } from './apps/Docker'
import { type AppLimits, AppLimitsModal } from './apps/Limits'
import { limitsLine } from './apps/limitFields'

type AppHealth = { enabled: boolean; restarts: number; lastRestart: number; gaveUp: boolean }
type App = S['App'] & { limits?: AppLimits; healthCheck?: AppHealth }
type CatalogApp = S['CatalogApp']
type ConfigPort = S['AppConfig']['ports'][number]
type ConfigSetting = S['AppConfig']['settings'][number]
type View = 'discover' | 'all' | 'installed' | 'updates' | 'cat' | 'docker'
type Cat = CatalogApp['category'][number]
type EditTab = 'settings' | 'compose'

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
const storageName = (pool: string, t: T) => (pool === SYSTEM_DISK ? t('Systemplatte', 'System disk') : pool)

const INSTALLED_HREF = '/apps?view=installed'
const ALL_HREF = '/apps?view=all'

export function AppsPage() {
  const { t, lang } = usePrefs()
  const { isAdmin } = useSession()
  const apps = useApi<{ apps: App[]; updates?: S['AppUpdates'] }>('/apps')
  const catalog = useApi<{ apps: CatalogApp[] }>('/apps/catalog')
  useEvents(['apps.changed', 'apps.updates', 'job'], (m) => {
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
  const [drawer, setDrawer] = useState(false)
  const [search, setSearch] = useState('')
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

  const q = search.trim().toLocaleLowerCase()
  const hit = (...v: (string | undefined)[]) => !q || v.some((s) => s?.toLocaleLowerCase().includes(q))
  const storeShown = store.filter((a) => (!cat || a.category.includes(cat)) && hit(a.name, a.description, a.descriptionEn))
  const appsShown = (view === 'updates' ? updates : installed).filter((a) => hit(a.name, a.catalogId))

  const title = view === 'docker' ? 'Docker' : view === 'installed' ? t('Installiert', 'Installed') : view === 'updates' ? t('Updates', 'Updates') : view === 'all' ? t('Alle', 'All') : cat ? catName(cat, t) : t('Entdecken', 'Discover')
  const shownCount = view === 'docker' ? undefined : view === 'installed' || view === 'updates' ? (apps.data ? appsShown.length : undefined) : catalog.data ? storeShown.length : undefined

  const reload = () => {
    void apps.reload()
    void catalog.reload()
  }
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
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-2 border-b border-stone-200/80 px-2 py-2 sm:px-3 dark:border-ora-purple/15">
          <IconButton icon="menu" label={t('Bereiche anzeigen', 'Show sections')} className="lg:hidden" onClick={() => setDrawer(true)} />
          <div className="flex min-w-0 flex-1 items-center gap-3 pl-1">
            <h1 className="truncate text-xl font-bold tracking-tight sm:text-2xl">{title}</h1>
            {shownCount !== undefined && <CountChip>{shownCount === 1 ? t('1 App', '1 app') : t(`${shownCount} Apps`, `${shownCount} apps`)}</CountChip>}
          </div>
          <div className="flex items-center gap-1">
            {view !== 'docker' && <IconButton icon="refresh" label={t('Neu laden', 'Reload')} onClick={reload} />}
            <Button variant="primary" size="sm" icon="plus" className="ml-1" onClick={() => setCustom(true)} aria-label={t('Eigene App installieren', 'Install custom app')}>
              <span className="hidden sm:inline">{t('Eigene App', 'Custom app')}</span>
            </Button>
          </div>
          <div className={'relative order-last w-full sm:order-none sm:w-64'}>
            <Icon name="search" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-stone-400" />
            <Input
              type="search"
              className="min-h-10! pl-9"
              placeholder={searchLabel}
              aria-label={searchLabel}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape' && search) {
                  e.preventDefault()
                  setSearch('')
                }
              }}
            />
          </div>
        </header>

        <div className="scroll-thin @container min-h-0 flex-1 overflow-y-auto">
          <div className="mx-auto max-w-6xl space-y-6 p-4 @xl:p-6">
            {(view === 'installed' || view === 'updates') && (
              <>
                {apps.loading && <Loading />}
                {apps.error && <Alert tone="crit">{apps.error}</Alert>}
                {apps.data && view === 'updates' && apps.data.updates && <UpdateCheck st={apps.data.updates} reload={reload} />}
                {apps.data && (
                  <Installed
                    apps={appsShown}
                    empty={
                      q ? (
                        <p className="py-12 text-center text-sm text-stone-500">{t('Nichts gefunden.', 'Nothing found.')}</p>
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

            {(view === 'discover' || view === 'all' || view === 'cat') && (
              <>
                {apps.error && (
                  <Alert tone="crit" title={t('Installierte Apps konnten nicht geladen werden.', 'Could not load installed apps.')}>
                    <p>{apps.error}</p>
                    <Button size="sm" onClick={() => void apps.reload()}>{t('Erneut versuchen', 'Try again')}</Button>
                  </Alert>
                )}
                {catalog.loading && <Loading />}
                {catalog.error && <Alert tone="crit">{catalog.error}</Alert>}
                {catalog.data && view === 'discover' && !q && <Hero apps={store} instFor={instFor} onInstall={setInstall} />}
                {catalog.data && (
                  <section aria-labelledby="store-all" className="space-y-3">
                    <h2 id="store-all" className="flex items-center gap-2 text-lg font-semibold">
                      {q ? t('Suchergebnisse', 'Search results') : view === 'cat' ? t('Apps in dieser Kategorie', 'Apps in this category') : t('Alle Apps', 'All apps')}
                    </h2>
                    {storeShown.length === 0 ? (
                      <p className="py-12 text-center text-sm text-stone-500">{t('Nichts gefunden.', 'Nothing found.')}</p>
                    ) : (
                      <ul className="grid gap-3 @xl:grid-cols-2 @3xl:grid-cols-3">
                        {storeShown.map((a) => (
                          <li key={a.id} className="flex">
                            <StoreCard app={a} inst={instFor(a)} onInstall={() => setInstall(a)} t={t} lang={lang} />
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
function StoreAction({ app, inst, onInstall, t, hero }: { app: CatalogApp; inst?: App | null; onInstall: () => void; t: T; hero?: boolean }) {
  if (inst === null) return <Badge>{t('Installationsstatus unbekannt', 'Installation status unknown')}</Badge>
  if (inst?.webUrl)
    return (
      <a
        href={inst.webUrl}
        target="_blank"
        rel="noreferrer noopener"
        className={cx(
          'ora-press inline-flex min-h-9 items-center gap-2 rounded-md px-4 text-sm font-semibold',
          hero ? 'bg-white text-ink hover:bg-stone-100' : 'bg-stone-900/[0.06] text-stone-800 ring-1 ring-stone-300 hover:ring-ora-purple/50 dark:bg-white/[0.06] dark:text-white dark:ring-white/15 dark:hover:ring-ora-purple/60',
        )}
      >
        <Icon name="external" className="size-4" /> {t('Öffnen', 'Open')}
      </a>
    )
  if (inst) return <Badge tone="ok">{t('Installiert', 'Installed')}</Badge>
  if (!app.supported) return <Badge tone="warn">{t('Auf diesem Gerät nicht möglich', 'Not possible on this device')}</Badge>
  return (
    <Button size="sm" variant="primary" icon="download" className="px-4" onClick={onInstall}>
      {t('Installieren', 'Install')}
    </Button>
  )
}

// Großes Banner oben mit empfohlenen Apps (noch nicht installiert), zum Durchblättern.
function Hero({ apps, instFor, onInstall }: { apps: CatalogApp[]; instFor: (a: CatalogApp) => App | null | undefined; onInstall: (a: CatalogApp) => void }) {
  const { t, lang } = usePrefs()
  const fresh = apps.filter((a) => a.supported && instFor(a) === undefined)
  const list = fresh.length > 0 ? fresh : apps
  const [i, setI] = useState(0)
  if (list.length === 0) return null
  const a = list[i % list.length]
  const inst = instFor(a)
  return (
    <section aria-roledescription={t('Karussell', 'carousel')} aria-label={t('Empfohlene Apps', 'Featured apps')} className="relative isolate overflow-hidden rounded-2xl bg-linear-to-br from-[#2b0a3d] via-[#150f2c] to-ink text-white shadow-[0_20px_50px_-28px_rgb(131_56_236/0.8)] ring-1 ring-ora-purple/30">
      <div aria-hidden="true" className="pointer-events-none absolute -top-28 -right-16 -z-10 size-80 rounded-full bg-brand-500/30 blur-3xl" />
      <div aria-hidden="true" className="pointer-events-none absolute -bottom-32 left-1/4 -z-10 size-80 rounded-full bg-ora-cyan/15 blur-3xl" />
      <div key={a.id} className="flex animate-fade-in flex-col-reverse gap-6 p-6 pb-2 @xl:flex-row @xl:items-center @xl:px-8 @xl:pt-8 @4xl:px-10 @4xl:pt-10">
        <div className="min-w-0 flex-1 space-y-3">
          <p className="text-xs font-semibold tracking-wide text-brand-200 uppercase">{fresh.length > 0 ? t('Empfohlen', 'Featured') : t('Im App-Store', 'In the app store')}</p>
          <h2 className="text-3xl font-bold tracking-tight @xl:text-4xl">{a.name}</h2>
          <p className="line-clamp-3 max-w-xl text-sm leading-relaxed text-stone-300 @xl:text-base">{describe(a, lang)}</p>
          <div className="flex flex-wrap items-center gap-2 text-xs text-stone-300">
            {a.category.map((c) => (
              <span key={c} className="rounded-full bg-white/10 px-2.5 py-1 ring-1 ring-white/10">
                {catName(c, t)}
              </span>
            ))}
            <span className="inline-flex items-center gap-1 px-1">
              <Icon name="cpu" className="size-3.5" />
              {t('ca.', 'approx.')} {ram(a.memoryMB, lang)} RAM
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-3 pt-2">
            <StoreAction app={a} inst={inst} onInstall={() => onInstall(a)} t={t} hero />
            {a.website && (
              <a href={a.website} target="_blank" rel="noreferrer noopener" className="inline-flex min-h-9 items-center gap-1.5 rounded-full px-3 text-sm text-stone-300 hover:bg-white/10 hover:text-white">
                <Icon name="globe" className="size-4" /> {t('Webseite', 'Website')}
              </a>
            )}
          </div>
        </div>
        <div className="relative grid shrink-0 place-items-center self-start @xl:mr-4 @xl:self-auto">
          <div aria-hidden="true" className="absolute size-24 rounded-full bg-ora-purple/50 blur-2xl @xl:size-36" />
          <AppLogo src={catalogIcon(a.id)} name={a.name} size="xl" />
        </div>
      </div>
      {list.length > 1 && (
        <div className="mx-4 mb-3 flex items-center justify-end gap-2 text-sm text-white">
          <button type="button" aria-label={t('Vorherige Empfehlung', 'Previous recommendation')} onClick={() => setI((n) => (n + list.length - 1) % list.length)} className="ora-press grid size-11 place-items-center rounded-md hover:bg-white/10">
            <Icon name="back" className="size-5" />
          </button>
          <span className="tabular-nums" aria-hidden="true">{i % list.length + 1} / {list.length}</span>
          <span className="sr-only" role="status">{t(`Empfehlung ${i % list.length + 1} von ${list.length}`, `Recommendation ${i % list.length + 1} of ${list.length}`)} · {a.name}</span>
          <button type="button" aria-label={t('Nächste Empfehlung', 'Next recommendation')} onClick={() => setI((n) => (n + 1) % list.length)} className="ora-press grid size-11 place-items-center rounded-md hover:bg-white/10">
            <Icon name="chevron" className="size-5" />
          </button>
        </div>
      )}
    </section>
  )
}

const cardClass = 'flex w-full flex-col gap-3 rounded-xl bg-white/80 p-4 ring-1 ring-stone-200/90 transition-shadow dark:bg-white/[0.035] dark:ring-white/[0.07]'

function StoreCard({ app, inst, onInstall, t, lang }: { app: CatalogApp; inst?: App | null; onInstall: () => void; t: T; lang: string }) {
  return (
    <article className={cx(cardClass, 'hover:shadow-[0_10px_30px_-18px_rgb(131_56_236/0.6)] hover:ring-ora-purple/40 dark:hover:bg-white/[0.055] dark:hover:ring-ora-purple/40')}>
      <div className="flex items-center gap-3">
        <AppLogo src={catalogIcon(app.id)} name={app.name} />
        <div className="min-w-0 flex-1">
          <h3 className="truncate font-semibold">{app.name}</h3>
          <p className="truncate text-xs text-stone-500 dark:text-stone-400">{catLine(app, t)}</p>
        </div>
      </div>
      <p className="line-clamp-2 flex-1 text-sm text-stone-600 dark:text-stone-400">{describe(app, lang)}</p>
      <div className="flex min-h-9 items-center justify-between gap-2">
        <span className="inline-flex items-center gap-1 text-xs text-stone-500 dark:text-stone-400">
          <Icon name="cpu" className="size-3.5" />
          {ram(app.memoryMB, lang)} RAM
        </span>
        <StoreAction app={app} inst={inst} onInstall={onInstall} t={t} />
      </div>
    </article>
  )
}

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
        <p className="text-xs text-stone-500 dark:text-stone-400">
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

function Installed({ apps, empty, reload }: { apps: App[]; empty: React.ReactNode; reload: () => void }) {
  const { t } = usePrefs()
  const { isAdmin } = useSession()
  const [job, setJob] = useState<{ id: string; title: string } | null>(null)
  const [logs, setLogs] = useState<App | null>(null)
  const [remove, setRemove] = useState<App | null>(null)
  const [edit, setEdit] = useState<App | null>(null)
  const [limits, setLimits] = useState<App | null>(null)
  const [err, setErr] = useState('')
  // Laufende Anfrage je App – das Ende der einen gibt eine andere nicht frei.
  const [busy, setBusy] = useState<Record<string, string>>({})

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
      {apps.length === 0 ? (
        empty
      ) : (
        <ul className="grid gap-3 @2xl:grid-cols-2 @6xl:grid-cols-3">
          {apps.map((a) => {
            const st = appState(a.state, t)
            const running = a.state === 'running' || a.state === 'partial'
            const off = a.busy || !!busy[a.id]
            const ver = versionText(a)
            return (
              <li key={a.id} className="flex">
                <article className={cardClass}>
                  <div className="flex items-start gap-3">
                    <AppLogo src={appIconUrl(a)} name={a.name} />
                    <div className="min-w-0 flex-1 space-y-1">
                      <h3 className="truncate font-semibold">{a.name}</h3>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge tone={st.tone}>{st.text}</Badge>
                        {a.custom && <Badge>{t('Eigene App', 'Custom app')}</Badge>}
                        {a.updateAvailable && <Badge tone="info">{t('Update verfügbar', 'Update available')}</Badge>}
                      </div>
                    </div>
                  </div>
                  <dl className="grid grid-cols-2 gap-2 text-xs">
                    <div className="min-w-0 rounded-lg bg-stone-100/80 px-2.5 py-1.5 dark:bg-white/[0.04]">
                      <dt className="text-stone-500 dark:text-stone-400">{t('Version', 'Version')}</dt>
                      <dd className="truncate font-medium" title={ver.next ? `${ver.now} → ${ver.next}` : ver.now}>
                        {ver.now}
                        {ver.next ? ` → ${ver.next}` : ''}
                      </dd>
                    </div>
                    <div className="min-w-0 rounded-lg bg-stone-100/80 px-2.5 py-1.5 dark:bg-white/[0.04]">
                      <dt className="text-stone-500 dark:text-stone-400">{t('Speicher', 'Storage')}</dt>
                      <dd className="truncate font-medium">{storageName(a.pool, t)}</dd>
                    </div>
                    {limitsLine(a.limits, t) && (
                      <div className="col-span-2 min-w-0 rounded-lg bg-stone-100/80 px-2.5 py-1.5 dark:bg-white/[0.04]">
                        <dt className="text-stone-500 dark:text-stone-400">{t('Grenzen je Container', 'Limits per container')}</dt>
                        <dd className="font-medium">{limitsLine(a.limits, t)}</dd>
                      </div>
                    )}
                  </dl>
                  {a.message && <p className="text-sm text-amber-700 dark:text-amber-400">{a.message}</p>}
                  {isAdmin && (
                    <Toggle
                      checked={!!a.autoUpdate}
                      disabled={off}
                      onChange={(v) => void setSwitch(a, 'autoupdate', v)}
                      label={t('Automatisch aktualisieren', 'Update automatically')}
                      hint={t('Neue Versionen spielt oraOS bei der täglichen Prüfung selbst ein.', 'oraOS installs new versions itself during the daily check.')}
                    />
                  )}
                  {isAdmin && (
                    <Toggle
                      checked={!!a.healthCheck?.enabled}
                      disabled={off}
                      onChange={(v) => void setSwitch(a, 'health', v)}
                      label={t('Bei Störung neu starten', 'Restart on failure')}
                      hint={t('oraOS prüft die App jede Minute und startet sie höchstens dreimal neu. Gestoppte Apps bleiben aus.', 'oraOS checks the app every minute and restarts it three times at most. Stopped apps stay off.')}
                    />
                  )}
                  {a.healthCheck?.enabled && a.healthCheck.restarts > 0 && <HealthNote h={a.healthCheck} />}
                  {a.links.some((l) => l.url !== a.webUrl) && (
                    <div className="flex flex-wrap gap-1.5">
                      {a.links
                        .filter((l) => l.url !== a.webUrl)
                        .map((l) => (
                          <a key={l.name} href={l.url} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs ring-1 ring-stone-300 hover:bg-stone-100 dark:ring-white/15 dark:hover:bg-white/[0.06]">
                            <Icon name="external" className="size-3.5" /> {t(l.title, l.titleEn)}
                          </a>
                        ))}
                    </div>
                  )}
                  <div className="mt-auto flex flex-wrap items-center gap-1 border-t border-stone-200/80 pt-3 dark:border-white/[0.07]">
                    {a.webUrl && (
                      <a href={a.webUrl} target="_blank" rel="noreferrer noopener" className="ora-press mr-1 inline-flex min-h-9 items-center gap-2 rounded-md bg-linear-to-r from-brand-600 to-ora-purple px-4 text-sm font-semibold text-white shadow-[0_0_18px_-6px_rgb(255_0_110/0.7)] hover:brightness-110">
                        <Icon name="external" className="size-4" /> {t('Öffnen', 'Open')}
                      </a>
                    )}
                    {a.updateAvailable && (
                      <Button size="sm" variant={a.webUrl ? 'secondary' : 'primary'} icon="download" className="mr-1" disabled={off} busy={busy[a.id] === 'update'} onClick={() => void act(a, 'update', t(`${a.name} wird aktualisiert`, `Updating ${a.name}`))}>
                        {t('Aktualisieren', 'Update')}
                      </Button>
                    )}
                    <span className="flex-1" />
                    {running ? (
                      <IconButton icon="stop" label={t('Stoppen', 'Stop')} disabled={off} onClick={() => void act(a, 'stop', t(`${a.name} wird gestoppt`, `Stopping ${a.name}`))} />
                    ) : (
                      <IconButton icon="play" label={t('Starten', 'Start')} disabled={off} onClick={() => void act(a, 'start', t(`${a.name} wird gestartet`, `Starting ${a.name}`))} />
                    )}
                    <IconButton icon="refresh" label={t('Neu starten', 'Restart')} disabled={off} onClick={() => void act(a, 'restart', t(`${a.name} wird neu gestartet`, `Restarting ${a.name}`))} />
                    <IconButton icon="edit" label={t('Bearbeiten', 'Edit')} disabled={off} onClick={() => setEdit(a)} />
                    {isAdmin && <IconButton icon="cpu" label={t('Grenzen', 'Limits')} disabled={off} onClick={() => setLimits(a)} />}
                    <IconButton icon="log" label={t('Protokoll', 'Log')} onClick={() => setLogs(a)} />
                    <IconButton icon="trash" label={t('Entfernen', 'Remove')} className="hover:text-red-600! dark:hover:text-red-400!" disabled={a.busy} onClick={() => setRemove(a)} />
                  </div>
                  {a.containers.length > 0 && (
                    <Details summary={t('Technische Details', 'Technical details')}>
                      <ul className="space-y-1 text-xs">
                        {a.containers.map((c) => (
                          <li key={c.name} className="flex flex-wrap gap-2">
                            <span className="font-mono">{c.name}</span>
                            <span className="text-stone-500">
                              {c.state}
                              {c.health ? ` · ${c.health}` : ''}
                            </span>
                            <span className="font-mono break-all text-stone-400">{c.image}</span>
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
      {edit && <EditModal app={edit} onClose={() => setEdit(null)} onDone={reload} />}
      {limits && (
        <AppLimitsModal
          app={limits}
          limits={limits.limits}
          running={limits.state === 'running' || limits.state === 'partial'}
          onClose={() => setLimits(null)}
          onJob={(id) => {
            setLimits(null)
            setJob({ id, title: t(`Grenzen für ${limits.name} werden gesetzt`, `Setting limits for ${limits.name}`) })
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
        `${h.restarts} Neustarts haben nicht geholfen, zuletzt ${last}. oraOS versucht es nicht weiter. Sieh ins Protokoll und starte die App danach selbst neu.`,
        `${h.restarts} restarts did not help, the last one ${last}. oraOS has stopped trying. Check the log, then restart the app yourself.`,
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
// Gespeichert wird der offene Reiter; danach startet die App neu.
function EditModal({ app, onClose, onDone }: { app: App; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const cfg = useApi<S['AppConfig']>(`/apps/${enc(app.id)}/config`)
  const c = cfg.data
  const [tab, setTab] = useState<EditTab>('settings')
  // Gemerkt werden nur Änderungen – sonst gilt der Wert vom Server.
  const [ports, setPorts] = useState<Record<string, string>>({})
  const [settings, setSettings] = useState<Record<string, string>>({})
  const [compose, setCompose] = useState<string | null>(null)
  const [env, setEnv] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [jobId, setJobId] = useState('')
  const [done, setDone] = useState<boolean | null>(null)

  const custom = c ? c.custom : app.custom
  const view: EditTab = custom ? 'compose' : tab
  const portVal = (p: ConfigPort) => ports[p.name] ?? String(p.value)
  const setVal = (st: ConfigSetting) => settings[st.key] ?? st.value
  // Ordner: angezeigt wird der echte Pfad (auch der Standardordner), gespeichert
  // nur eine Abweichung davon – leer = Standardordner bei den App-Daten.
  const hostVal = (st: ConfigSetting) => settings[st.key] ?? (st.value || st.default)
  const folderVal = (st: ConfigSetting, v: string) => (cleanPath(v) === st.default ? '' : cleanPath(v))
  const folders = c?.settings.filter((st) => st.type === 'folder') ?? []
  const values = c?.settings.filter((st) => st.type !== 'folder') ?? []
  const changedPorts = c?.ports.filter((p) => !p.fixed && ports[p.name] !== undefined && ports[p.name] !== String(p.value)) ?? []
  const changedSettings =
    c?.settings.filter((st) => {
      const v = settings[st.key]
      if (v === undefined) return false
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
  const xErr = ex && c && base ? extrasErrors(ex, c.ports.map((p) => `${Number(portVal(p))}/${p.protocol}`), t, { keep: base.folders.map((f) => f.folder) }) : {}
  const extrasOk = Object.keys(xErr).length === 0
  const catalogVars = ex?.vars.filter((v) => v.catalog) ?? []
  const ownVars = ex?.vars.filter((v) => !v.catalog) ?? []
  const settingsChanged = changedPorts.length + changedSettings.length > 0 || extrasChanged
  const composeText = compose ?? c?.compose ?? ''
  const envText = env ?? c?.env ?? ''
  const composeChanged = !!c && (composeText !== c.compose || envText !== c.env)
  const canSave = !!c && (view === 'settings' ? settingsChanged && settingsOk && (!extrasChanged || extrasOk) : composeChanged && composeText.trim() !== '')

  const save = async () => {
    setBusy(true)
    setErr('')
    try {
      let r: S['JobStarted']
      if (view === 'settings') {
        const body: S['AppSettingsEdit'] = {
          ports: Object.fromEntries(changedPorts.map((p) => [p.name, Number(ports[p.name])])),
          settings: Object.fromEntries(changedSettings.map((st) => [st.key, st.type === 'folder' ? folderVal(st, settings[st.key]) : settings[st.key]])),
        }
        if (extrasChanged && ex) {
          body.extra = {
            ports: ex.ports.map((p) => ({ container: Number(p.container.trim()), host: Number(p.host.trim()), protocol: p.protocol })),
            folders: ex.folders.map((f) => ({ folder: f.folder, path: cleanPath(f.path), readOnly: f.readOnly })),
            env: ex.vars.filter((v) => !v.locked && !blankVar(v)).map((v) => ({ key: v.key.trim(), value: v.value })),
          }
        }
        r = await api.put<S['JobStarted']>(`/apps/${enc(app.id)}/settings`, body)
      } else {
        const body: S['AppComposeEdit'] = { compose: composeText, env: envText }
        r = await api.put<S['JobStarted']>(`/apps/${enc(app.id)}/compose`, body)
      }
      setDone(null)
      setJobId(r.jobId)
    } catch (e) {
      setErr(errorText(e))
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
      title={t(`${app.name} bearbeiten`, `Edit ${app.name}`)}
      footer={
        jobId ? (
          <>
            {done === false && (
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
            <RowsHint show={view === 'settings' && extrasChanged && !extrasOk} t={t} />
            <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant="primary" icon="check" busy={busy} disabled={!canSave} onClick={() => void save()}>
              {view === 'compose' && !custom ? t('Als eigene App speichern', 'Save as custom app') : t('Speichern und neu starten', 'Save and restart')}
            </Button>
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
                {!custom && app.imageVersion && tagOf(app.version) && tagOf(app.version) !== app.imageVersion ? ` (${tagOf(app.version)})` : ''} · {storageName(app.pool, t)}
              </p>
            </div>
          </div>
          {!c && cfg.loading && <Loading />}
          <ErrorText error={cfg.error} />
          {c && !custom && (
            <Tabs<EditTab>
              tabs={[
                { id: 'settings', label: t('Einstellungen', 'Settings') },
                { id: 'compose', label: 'Docker Compose' },
              ]}
              value={tab}
              onChange={setTab}
            />
          )}
          {c && view === 'settings' && (
            <>
              <Alert tone="info">{t('Beim Speichern startet die App mit den neuen Werten neu. Ihre Daten bleiben erhalten.', 'Saving restarts the app with the new values. Its data is kept.')}</Alert>
              <EditSection
                title={t('Ordner', 'Folders')}
                hint={t(
                  'Ordner auf dem Rechner, die die App sieht. Fehlende Ordner legt oraOS an – vorhandene Dateien werden nicht verschoben.',
                  'Folders on the host that the app can see. oraOS creates missing folders – existing files are not moved.',
                )}
              >
                {(folders.length > 0 || (ex?.folders.length ?? 0) > 0) && <MountHead t={t} />}
                {folders.map((st) => (
                  <MountRow
                    key={st.key}
                    t={t}
                    label={t(st.title, st.titleEn)}
                    host={hostVal(st)}
                    placeholder={st.default || t('Eigener Ordner bei den App-Daten', 'Own folder in the app data')}
                    onHost={(v) => setSettings({ ...settings, [st.key]: v })}
                    hostErr={folderErr(st)}
                    container={st.path}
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
                        error={!p.fixed && !portOk(portVal(p)) ? t('Zahl zwischen 1024 und 65535', 'Number between 1024 and 65535') : undefined}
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
                    setXs(null)
                  }}
                >
                  {t('Änderungen verwerfen', 'Discard changes')}
                </Button>
              )}
            </>
          )}
          {c && view === 'compose' && (
            <>
              {custom ? (
                <Alert tone="info">{t('Beim Speichern prüft oraOS die Datei erneut auf gefährliche Einstellungen und startet die App damit neu. Die Daten bleiben erhalten.', 'On saving, oraOS checks the file again for dangerous settings and restarts the app with it. The data is kept.')}</Alert>
              ) : (
                <Alert tone="warn" title={t('Danach ist es eine eigene App', 'It then becomes a custom app')}>
                  {t(
                    `Speicherst du hier Änderungen, verwaltest du ${app.name} danach selbst: Es kommen keine Updates mehr aus dem App-Store und der Reiter „Einstellungen“ entfällt. Daten und Ordner bleiben erhalten.`,
                    `If you save changes here, you manage ${app.name} yourself from then on: no more updates from the app store, and the “Settings” tab goes away. Data and folders are kept.`,
                  )}
                </Alert>
              )}
              <Field
                label="docker-compose.yml"
                htmlFor="edit-compose"
                hint={t('Ordner wie ./config legt oraOS in den AppData-Ordner der App. Vorbelegt: TZ, PUID, PGID, AppID, ORAOS_DATA.', 'Folders like ./config are placed in the app’s AppData folder. Preset: TZ, PUID, PGID, AppID, ORAOS_DATA.')}
              >
                <TextArea id="edit-compose" rows={18} spellCheck={false} className="text-xs" value={composeText} onChange={(e) => setCompose(e.target.value)} />
              </Field>
              <Field label={t('Variablen (.env)', 'Variables (.env)')} htmlFor="edit-env" hint={t('Eine Variable je Zeile (KEY=wert). Gilt für ${VAR} in der Datei.', 'One variable per line (KEY=value). Used for ${VAR} in the file.')}>
                <TextArea id="edit-env" rows={6} spellCheck={false} className="text-xs" value={envText} onChange={(e) => setEnv(e.target.value)} />
              </Field>
              {composeChanged && (
                <Button
                  size="sm"
                  variant="ghost"
                  icon="undo"
                  onClick={() => {
                    setCompose(null)
                    setEnv(null)
                  }}
                >
                  {t('Änderungen verwerfen', 'Discard changes')}
                </Button>
              )}
            </>
          )}
          <ErrorText error={err} />
        </>
      )}
    </Modal>
  )
}

function InstallModal({ app, onClose, onDone }: { app: S['CatalogApp']; onClose: () => void; onDone: () => void }) {
  const { t, lang } = usePrefs()
  const [ports, setPorts] = useState<Record<string, string>>(() => Object.fromEntries(app.ports.filter((p) => !p.fixed).map((p) => [p.name, String(p.suggested || p.default)])))
  const [settings, setSettings] = useState<Record<string, string>>(() => Object.fromEntries(app.settings.filter((s) => !s.generate).map((s) => [s.key, s.default])))
  const [xs, setXs] = useState<Extras>(() => ({
    ports: [],
    folders: [],
    vars: (app.variables ?? []).map((v, i) => ({ id: `v${i}`, key: v.key, value: v.value, catalog: true, locked: !!v.locked })),
  }))
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [jobId, setJobId] = useState('')
  const [done, setDone] = useState<boolean | null>(null)

  const folders = app.settings.filter((s) => s.type === 'folder')
  const values = app.settings.filter((s) => !s.generate && s.type !== 'folder')
  const portVal = (p: CatalogApp['ports'][number]) => (p.fixed ? String(p.default) : (ports[p.name] ?? ''))
  const taken = app.ports.filter((p) => portOk(portVal(p)) || p.fixed).map((p) => `${Number(portVal(p))}/${p.protocol}`)
  const xErr = extrasErrors(xs, taken, t)
  const catalogVars = xs.vars.filter((v) => v.catalog)
  const ownVars = xs.vars.filter((v) => !v.catalog)
  const editX = (f: (x: Extras) => Extras) => setXs((x) => f(x))
  const folderErr = (s: CatalogApp['settings'][number]) => hostError(settings[s.key] ?? '', t)

  const allOk =
    folders.every((s) => !folderErr(s)) &&
    app.ports.every((p) => p.fixed || portOk(portVal(p))) &&
    values.filter((s) => s.required).every((s) => (settings[s.key] ?? '').trim() !== '') &&
    Object.keys(xErr).length === 0

  const run = async () => {
    setBusy(true)
    setErr('')
    try {
      const base = new Map((app.variables ?? []).map((v) => [v.key, v.value]))
      const env = xs.vars
        .filter((v) => !v.locked && !blankVar(v) && (!v.catalog || base.get(v.key) !== v.value))
        .map((v) => ({ key: v.key.trim(), value: v.value }))
      const body: S['AppInstall'] = {
        catalogId: app.id,
        ports: Object.fromEntries(Object.entries(ports).map(([k, v]) => [k, Number(v)])),
        // Ordner nur mitschicken, wenn sie vom Vorschlag abweichen – den legt oraOS selbst an.
        settings: Object.fromEntries(
          Object.entries(settings).flatMap(([k, v]) => {
            const f = folders.find((s) => s.key === k)
            const val = f ? cleanPath(v) : v
            return val === '' || val === f?.default ? [] : [[k, val]]
          }),
        ),
      }
      if (xs.ports.length + xs.folders.length + env.length > 0) {
        body.extra = {
          ports: xs.ports.map((p) => ({ container: Number(p.container.trim()), host: Number(p.host.trim()), protocol: p.protocol })),
          folders: xs.folders.map((f) => ({ folder: f.folder, path: cleanPath(f.path), readOnly: f.readOnly })),
          env,
        }
      }
      const r = await api.post<S['JobStarted']>('/apps', body)
      setJobId(r.jobId)
    } catch (e) {
      setErr(errorText(e))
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
            <RowsHint show={Object.keys(xErr).length > 0} t={t} />
            <Button disabled={busy} onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant="primary" icon="download" busy={busy} disabled={!allOk} onClick={() => void run()}>
              {t('Installieren', 'Install')}
            </Button>
          </>
        )
      }
    >
      {jobId ? (
        <JobProgress jobId={jobId} onDone={(ok) => setDone(ok)} />
      ) : (
        <>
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
            {folders.map((s) => (
              <MountRow
                key={s.key}
                label={t(s.title, s.titleEn)}
                host={settings[s.key] ?? ''}
                placeholder={s.default || t('Eigener Ordner bei den App-Daten', 'Own folder in the app data')}
                onHost={(v) => setSettings({ ...settings, [s.key]: v })}
                hostErr={folderErr(s)}
                container={s.path ?? ''}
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
                    error={!p.fixed && !portOk(portVal(p)) ? t('Zahl zwischen 1024 und 65535', 'Number between 1024 and 65535') : undefined}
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
          <ErrorText error={err} />
        </>
      )}
    </Modal>
  )
}
