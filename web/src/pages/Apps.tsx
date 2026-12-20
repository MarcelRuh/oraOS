// App-Store: Apps entdecken und installieren, installierte Apps steuern,
// eigene Compose-Apps. Aufbau wie Dateien: Seitenleiste (Bereiche und
// Kategorien), Kopfzeile mit Suche, Inhalt.
import { useId, useMemo, useState } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { navigate, useQuery } from '../lib/router'
import { appState } from '../lib/labels'
import { appIconUrl } from '../lib/appIcon'
import { Alert, Badge, Button, cx, Details, Empty, ErrorText, Field, IconButton, Input, Loading, Modal, Select, Tabs, TextArea, TextField, Toggle } from '../components/ui'
import { Icon, type IconName } from '../components/icons'
import { CountChip, NavButton, NavGroup, NavItem, SplitLayout } from '../components/SideNav'
import { JobProgress } from '../components/JobProgress'
import { ConfirmPlan, usePlan } from '../components/ConfirmPlan'
import { FolderField } from '../components/FolderPicker'

type T = (de: string, en: string) => string
type App = S['App']
type CatalogApp = S['CatalogApp']
type ConfigPort = S['AppConfig']['ports'][number]
type ConfigSetting = S['AppConfig']['settings'][number]
type View = 'discover' | 'installed' | 'updates' | 'cat'

// Speicherort „Systemplatte“ (statt eines ZFS-Pools), siehe apps.SystemDisk im Backend.
const SYSTEM_DISK = '@system'
type Cat = CatalogApp['category'][number]

const catLook: Record<Cat, { de: string; en: string; icon: IconName; tone: string }> = {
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

export function AppsPage() {
  const { t, lang } = usePrefs()
  const apps = useApi<{ apps: App[] }>('/apps')
  const catalog = useApi<{ apps: CatalogApp[] }>('/apps/catalog')
  const pools = useApi<{ pools: S['Pool'][] }>('/pools')
  useEvents(['apps.changed', 'job'], (m) => {
    if (m.type === 'job' && (m.data as { state?: string } | undefined)?.state === 'running') return
    void apps.reload()
    void catalog.reload()
  })
  const viewQ = useQuery('view')
  const catQ = useQuery('cat')
  const [drawer, setDrawer] = useState(false)
  const [search, setSearch] = useState('')
  const [install, setInstall] = useState<CatalogApp | null>(null)
  const [custom, setCustom] = useState(false)

  const installed = apps.data?.apps ?? []
  const store = catalog.data?.apps ?? []
  const updates = installed.filter((a) => a.updateAvailable)
  const cats = CATS.filter((c) => store.some((a) => a.category.includes(c)))
  const view: View = viewQ === 'installed' ? 'installed' : viewQ === 'updates' ? 'updates' : isCat(catQ) ? 'cat' : 'discover'
  const cat = view === 'cat' ? (catQ as Cat) : undefined
  const poolNames = (pools.data?.pools ?? []).map((p) => p.name)
  const instFor = (c: CatalogApp) => installed.find((a) => a.catalogId === c.id)

  const q = search.trim().toLocaleLowerCase()
  const hit = (...v: (string | undefined)[]) => !q || v.some((s) => s?.toLocaleLowerCase().includes(q))
  const storeShown = store.filter((a) => (!cat || a.category.includes(cat)) && hit(a.name, a.description, a.descriptionEn))
  const appsShown = (view === 'updates' ? updates : installed).filter((a) => hit(a.name, a.catalogId))

  const title = view === 'installed' ? t('Installiert', 'Installed') : view === 'updates' ? t('Updates', 'Updates') : cat ? catName(cat, t) : t('Entdecken', 'Discover')
  const shownCount = view === 'installed' || view === 'updates' ? (apps.data ? appsShown.length : undefined) : catalog.data ? storeShown.length : undefined

  const reload = () => {
    void apps.reload()
    void catalog.reload()
  }
  const installedDone = () => {
    reload()
    navigate(INSTALLED_HREF)
  }

  const side = (close?: () => void) => (
    <StoreSidebar
      view={view}
      cat={cat}
      cats={cats}
      store={store}
      installedCount={apps.data ? installed.length : undefined}
      updateCount={updates.length}
      onCustom={() => {
        close?.()
        setCustom(true)
      }}
      onNav={close}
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
            <IconButton icon="refresh" label={t('Neu laden', 'Reload')} onClick={reload} />
            <Button variant="primary" size="sm" icon="plus" className="ml-1" disabled={pools.loading} onClick={() => setCustom(true)} aria-label={t('Eigene App installieren', 'Install custom app')}>
              <span className="hidden sm:inline">{t('Eigene App', 'Custom app')}</span>
            </Button>
          </div>
          <div className="relative order-last w-full sm:order-none sm:w-64">
            <Icon name="search" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-stone-400" />
            <Input
              type="search"
              className="min-h-10! pl-9"
              placeholder={t('Apps suchen', 'Search apps')}
              aria-label={t('Apps suchen', 'Search apps')}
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

            {(view === 'discover' || view === 'cat') && (
              <>
                {catalog.loading && <Loading />}
                {catalog.error && <Alert tone="crit">{catalog.error}</Alert>}
                {pools.data && poolNames.length === 0 && view === 'discover' && (
                  <Alert tone="info">
                    {t(
                      'Noch kein Speicher-Pool angelegt – Apps speichern ihre Daten dann auf der Systemplatte. Für Schnappschüsse und Ausfallsicherheit lege unter „Speicher“ einen Pool an.',
                      'No storage pool yet – apps then keep their data on the system disk. Create a pool under “Storage” for snapshots and redundancy.',
                    )}
                  </Alert>
                )}
                {catalog.data && view === 'discover' && !q && <Hero apps={store} instFor={instFor} onInstall={setInstall} busy={pools.loading} />}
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
                            <StoreCard app={a} inst={instFor(a)} onInstall={() => setInstall(a)} busy={pools.loading} t={t} lang={lang} />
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

      {install && <InstallModal app={install} pools={poolNames} onClose={() => setInstall(null)} onDone={installedDone} />}
      {custom && <CustomModal pools={poolNames} onClose={() => setCustom(false)} onDone={installedDone} />}
    </SplitLayout>
  )
}

/* ---------------------------------------------------------------- Seitenleiste */

function StoreSidebar({
  view,
  cat,
  cats,
  store,
  installedCount,
  updateCount,
  onCustom,
  onNav,
  t,
}: {
  view: View
  cat?: Cat
  cats: Cat[]
  store: CatalogApp[]
  installedCount?: number
  updateCount: number
  onCustom: () => void
  onNav?: () => void
  t: T
}) {
  return (
    <nav aria-label={t('App-Store', 'App store')} className="scroll-thin flex h-full flex-col gap-5 overflow-y-auto px-3 pt-4 pb-6">
      <div className="flex min-h-10 items-center justify-between gap-2 pl-2">
        <h2 className="font-display text-base font-bold tracking-wider">{t('App-Store', 'App Store')}</h2>
        {onNav && <IconButton icon="x" label={t('Schließen', 'Close')} autoFocus onClick={onNav} />}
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

      {cats.length > 0 && (
        <NavGroup title={t('Kategorien', 'Categories')}>
          {cats.map((c) => (
            <li key={c}>
              <NavItem
                to={'/apps?cat=' + c}
                icon={catLook[c].icon}
                tone={catLook[c].tone}
                label={catName(c, t)}
                badge={String(store.filter((a) => a.category.includes(c)).length)}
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
      </NavGroup>
    </nav>
  )
}

/* ---------------------------------------------------------------- Entdecken */

const iconSizes = {
  sm: { box: 'size-10', text: 'text-base' },
  md: { box: 'size-14', text: 'text-xl' },
  lg: { box: 'size-16', text: 'text-2xl' },
  xl: { box: 'size-20 @xl:size-28', text: 'text-3xl @xl:text-4xl' },
}

function AppIcon({ src, name, size = 'md' }: { src?: string; name: string; size?: keyof typeof iconSizes }) {
  const [broken, setBroken] = useState<string>()
  const s = iconSizes[size]
  if (!src || broken === src)
    return (
      <span className={cx('flex shrink-0 items-center justify-center rounded-xl bg-brand-100 font-display font-bold text-brand-700 ring-1 ring-brand-500/30 dark:bg-brand-500/10 dark:text-brand-300', s.box, s.text)} aria-hidden="true">
        {name.slice(0, 1).toUpperCase()}
      </span>
    )
  return <img src={src} alt="" className={cx('app-tile shrink-0 object-contain', s.box)} onError={() => setBroken(src)} />
}

// Aktion zu einer Katalog-App: öffnen (installiert), Hinweis oder Installieren.
function StoreAction({ app, inst, onInstall, busy, t, hero }: { app: CatalogApp; inst?: App; onInstall: () => void; busy?: boolean; t: T; hero?: boolean }) {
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
    <Button size="sm" variant="primary" icon="download" className="px-4" disabled={busy} onClick={onInstall}>
      {t('Installieren', 'Install')}
    </Button>
  )
}

// Großes Banner oben mit empfohlenen Apps (noch nicht installiert), zum Durchblättern.
function Hero({ apps, instFor, onInstall, busy }: { apps: CatalogApp[]; instFor: (a: CatalogApp) => App | undefined; onInstall: (a: CatalogApp) => void; busy?: boolean }) {
  const { t, lang } = usePrefs()
  const fresh = apps.filter((a) => a.supported && !instFor(a))
  const list = fresh.length > 0 ? fresh : apps
  const [i, setI] = useState(0)
  if (list.length === 0) return null
  const a = list[i % list.length]
  const inst = instFor(a)
  return (
    <section aria-roledescription={t('Karussell', 'carousel')} aria-label={t('Empfohlene Apps', 'Featured apps')} className="relative isolate overflow-hidden rounded-2xl bg-linear-to-br from-[#2b0a3d] via-[#150f2c] to-ink text-white shadow-[0_20px_50px_-28px_rgb(131_56_236/0.8)] ring-1 ring-ora-purple/30">
      <div aria-hidden="true" className="pointer-events-none absolute -top-28 -right-16 -z-10 size-80 rounded-full bg-brand-500/30 blur-3xl" />
      <div aria-hidden="true" className="pointer-events-none absolute -bottom-32 left-1/4 -z-10 size-80 rounded-full bg-ora-cyan/15 blur-3xl" />
      <div key={a.id} className="flex animate-fade-in flex-col-reverse gap-6 p-6 pb-12 @xl:flex-row @xl:items-center @xl:px-8 @xl:pt-8 @4xl:px-10 @4xl:pt-10">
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
            <StoreAction app={a} inst={inst} onInstall={() => onInstall(a)} busy={busy} t={t} hero />
            {a.website && (
              <a href={a.website} target="_blank" rel="noreferrer noopener" className="inline-flex min-h-9 items-center gap-1.5 rounded-full px-3 text-sm text-stone-300 hover:bg-white/10 hover:text-white">
                <Icon name="globe" className="size-4" /> {t('Webseite', 'Website')}
              </a>
            )}
          </div>
        </div>
        <div className="relative grid shrink-0 place-items-center self-start @xl:mr-4 @xl:self-auto">
          <div aria-hidden="true" className="absolute size-24 rounded-full bg-ora-purple/50 blur-2xl @xl:size-36" />
          <AppIcon src={catalogIcon(a.id)} name={a.name} size="xl" />
        </div>
      </div>
      {list.length > 1 && (
        <div className="absolute right-4 bottom-3 flex items-center gap-0.5 @xl:right-6 @xl:bottom-4">
          {list.map((x, n) => (
            <button key={x.id} type="button" aria-label={x.name} aria-current={n === i % list.length ? 'true' : undefined} onClick={() => setI(n)} className="group grid h-8 min-w-6 place-items-center px-1">
              <span className={cx('block h-1.5 rounded-full transition-[width,background-color] duration-300', n === i % list.length ? 'w-6 bg-white' : 'w-1.5 bg-white/35 group-hover:bg-white/70')} />
            </button>
          ))}
        </div>
      )}
    </section>
  )
}

const cardClass = 'flex w-full flex-col gap-3 rounded-xl bg-white/80 p-4 ring-1 ring-stone-200/90 transition-shadow dark:bg-white/[0.035] dark:ring-white/[0.07]'

function StoreCard({ app, inst, onInstall, busy, t, lang }: { app: CatalogApp; inst?: App; onInstall: () => void; busy?: boolean; t: T; lang: string }) {
  return (
    <article className={cx(cardClass, 'hover:shadow-[0_10px_30px_-18px_rgb(131_56_236/0.6)] hover:ring-ora-purple/40 dark:hover:bg-white/[0.055] dark:hover:ring-ora-purple/40')}>
      <div className="flex items-center gap-3">
        <AppIcon src={catalogIcon(app.id)} name={app.name} />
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
        <StoreAction app={app} inst={inst} onInstall={onInstall} busy={busy} t={t} />
      </div>
    </article>
  )
}

/* ---------------------------------------------------------------- Installiert */

function Installed({ apps, empty, reload }: { apps: App[]; empty: React.ReactNode; reload: () => void }) {
  const { t } = usePrefs()
  const [job, setJob] = useState<{ id: string; title: string } | null>(null)
  const [logs, setLogs] = useState<App | null>(null)
  const [remove, setRemove] = useState<App | null>(null)
  const [edit, setEdit] = useState<App | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')

  const act = async (a: App, action: 'start' | 'stop' | 'restart' | 'update', title: string) => {
    setBusy(a.id + action)
    setErr('')
    try {
      const r = await api.post<S['JobStarted']>(`/apps/${enc(a.id)}/actions`, { action })
      setJob({ id: r.jobId, title })
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy('')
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
            const off = a.busy || busy.startsWith(a.id)
            return (
              <li key={a.id} className="flex">
                <article className={cardClass}>
                  <div className="flex items-start gap-3">
                    <AppIcon src={appIconUrl(a)} name={a.name} />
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
                      <dd className="truncate font-medium" title={a.version}>
                        {a.version || '–'}
                        {a.updateAvailable && a.latestVersion ? ` → ${a.latestVersion}` : ''}
                      </dd>
                    </div>
                    <div className="min-w-0 rounded-lg bg-stone-100/80 px-2.5 py-1.5 dark:bg-white/[0.04]">
                      <dt className="text-stone-500 dark:text-stone-400">{t('Speicher', 'Storage')}</dt>
                      <dd className="truncate font-medium">{storageName(a.pool, t)}</dd>
                    </div>
                  </dl>
                  {a.message && <p className="text-sm text-amber-700 dark:text-amber-400">{a.message}</p>}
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
                      <Button size="sm" variant={a.webUrl ? 'secondary' : 'primary'} icon="download" className="mr-1" disabled={off} busy={busy === a.id + 'update'} onClick={() => void act(a, 'update', t(`${a.name} wird aktualisiert`, `Updating ${a.name}`))}>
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
      {remove && (
        <RemoveModal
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

function RemoveModal({ app, onClose, onJob, onDone }: { app: S['App']; onClose: () => void; onJob: (id: string) => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [deleteData, setDeleteData] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const plan = usePlan()
  const run = async () => {
    if (deleteData) {
      await plan.start(t(`${app.name} samt Daten entfernen`, `Remove ${app.name} including data`), { action: 'app.remove', appRemove: { id: app.id, deleteData: true } })
      return
    }
    setBusy(true)
    setErr('')
    try {
      const r = await api.del<S['JobStarted']>(`/apps/${enc(app.id)}`)
      onJob(r.jobId)
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  if (plan.preview)
    return (
      <ConfirmPlan
        preview={plan.preview}
        title={plan.title}
        onClose={() => {
          plan.clear()
          onClose()
        }}
        onDone={onDone}
      />
    )
  return (
    <Modal
      open
      onClose={onClose}
      title={t(`${app.name} entfernen?`, `Remove ${app.name}?`)}
      footer={
        <>
          <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
          <Button variant="danger" busy={busy || plan.busy} onClick={() => void run()}>
            {deleteData ? t('Weiter', 'Next') : t('Entfernen', 'Remove')}
          </Button>
        </>
      }
    >
      <p>{t('Die App wird gestoppt und entfernt.', 'The app is stopped and removed.')}</p>
      <Toggle
        checked={deleteData}
        onChange={setDeleteData}
        label={t('Auch alle Daten der App löschen', 'Also delete all app data')}
        hint={deleteData ? t('Achtung: Das kann nicht rückgängig gemacht werden. Im nächsten Schritt musst du es bestätigen.', 'Warning: this cannot be undone. You must confirm it in the next step.') : t('Ohne Haken bleiben die Daten erhalten – bei einer Neuinstallation ist alles wieder da.', 'Unchecked, the data is kept – everything is back if you reinstall.')}
      />
      <ErrorText error={err || plan.error} />
    </Modal>
  )
}

const portOk = (v: string) => /^\d+$/.test(v) && Number(v) >= 1024 && Number(v) <= 65535

type EditTab = 'settings' | 'compose'

function EditSection({ title, hint, children }: { title: string; hint?: string; children: React.ReactNode }) {
  return (
    <section className="space-y-3">
      <div>
        <h3 className="text-xs font-semibold tracking-wide text-stone-500 uppercase dark:text-stone-400">{title}</h3>
        {hint && <p className="mt-0.5 text-xs text-stone-500 dark:text-stone-400">{hint}</p>}
      </div>
      {children}
    </section>
  )
}

// Zusätzliche Ports, Ordner und Variablen im Formular. Zeilen vom Server
// bekommen feste ids (p0, f0, v0 …), neue Zeilen fortlaufende (n1, n2 …).
type XPort = { id: string; container: string; host: string; protocol: 'tcp' | 'udp' }
type XFolder = { id: string; folder: string; path: string; readOnly: boolean }
type XVar = { id: string; key: string; value: string; catalog: boolean; locked: boolean }
type Extras = { ports: XPort[]; folders: XFolder[]; vars: XVar[] }
type RowErrors = Record<string, Record<string, string>>

let rowSeq = 0
const newRowId = () => `n${++rowSeq}`
const ENV_KEY = /^[A-Za-z_][A-Za-z0-9_]{0,63}$/
const SYSTEM_PATH = /^\/(proc|sys|dev)(\/|$)|^\/(etc|bin|sbin|lib|usr|boot)$/
const numIn = (v: string) => /^\d+$/.test(v) && Number(v) >= 1 && Number(v) <= 65535
const cleanPath = (p: string) => p.trim().replace(/\/+/g, '/').replace(/(.)\/$/, '$1')
const blankVar = (v: XVar) => !v.catalog && v.key.trim() === '' && v.value === ''
const MAX_EXTRA_PORTS = 20
const MAX_EXTRA_FOLDERS = 20
const MAX_VARS = 100

function extrasFrom(c: S['AppConfig']): Extras {
  return {
    ports: (c.extraPorts ?? []).map((p, i) => ({ id: `p${i}`, container: String(p.container), host: String(p.host), protocol: p.protocol === 'udp' ? 'udp' : 'tcp' })),
    folders: (c.extraFolders ?? []).map((f, i) => ({ id: `f${i}`, folder: f.folder, path: f.path, readOnly: !!f.readOnly })),
    vars: (c.variables ?? []).map((v, i) => ({ id: `v${i}`, key: v.key, value: v.value, catalog: !!v.catalog, locked: !!v.locked })),
  }
}

// Vergleichswert ohne ids – so zählt nur, was sich wirklich geändert hat.
const extrasKey = (x: Extras) =>
  JSON.stringify([
    x.ports.map((p) => [p.container.trim(), p.host.trim(), p.protocol]),
    x.folders.map((f) => [f.folder, cleanPath(f.path), f.readOnly]),
    x.vars.filter((v) => !blankVar(v)).map((v) => [v.key.trim(), v.value]),
  ])

// Prüft die Zeilen wie der Server (der prüft danach noch belegte Pfade und
// Ports auf dem Rechner). taken = Host-Ports der festen Anschlüsse.
function extrasErrors(x: Extras, taken: string[], t: T): RowErrors {
  const out: RowErrors = {}
  const add = (id: string, field: string, msg: string) => {
    out[id] ??= {}
    out[id][field] ??= msg
  }
  const twice = t('Doppelt eingetragen.', 'Listed twice.')
  const hosts = new Set(taken)
  const conts = new Set<string>()
  for (const p of x.ports) {
    const h = p.host.trim()
    const cn = p.container.trim()
    if (!numIn(h)) add(p.id, 'host', t('Zahl von 1 bis 65535', 'Number from 1 to 65535'))
    else if (hosts.has(`${Number(h)}/${p.protocol}`)) add(p.id, 'host', t('Dieser Port ist schon vergeben.', 'This port is already in use.'))
    else hosts.add(`${Number(h)}/${p.protocol}`)
    if (!numIn(cn)) add(p.id, 'container', t('Zahl von 1 bis 65535', 'Number from 1 to 65535'))
    else if (conts.has(`${Number(cn)}/${p.protocol}`)) add(p.id, 'container', twice)
    else conts.add(`${Number(cn)}/${p.protocol}`)
  }
  const paths = new Set<string>()
  for (const f of x.folders) {
    if (!f.folder) add(f.id, 'folder', t('Bitte einen Ordner auswählen.', 'Please choose a folder.'))
    const p = cleanPath(f.path)
    if (!p.startsWith('/') || /[\s:'"$\\]/.test(p) || p.length > 200) add(f.id, 'path', t('Beginnt mit /, ohne Leerzeichen und ohne : $ \' " \\', 'Starts with /, without spaces or : $ \' " \\'))
    else if (p === '/' || SYSTEM_PATH.test(p)) add(f.id, 'path', t('Dieser Pfad ist für das System reserviert.', 'This path is reserved for the system.'))
    else if (paths.has(p)) add(f.id, 'path', twice)
    else paths.add(p)
  }
  const keys = new Set<string>()
  for (const v of x.vars) {
    if (blankVar(v)) continue
    const k = v.key.trim()
    if (!v.catalog && !ENV_KEY.test(k)) add(v.id, 'key', t('Buchstaben, Ziffern und _, nicht mit einer Ziffer am Anfang.', 'Letters, digits and _, not starting with a digit.'))
    else if (keys.has(k)) add(v.id, 'key', twice)
    else keys.add(k)
    if (v.value.length > 4096) add(v.id, 'value', t('Höchstens 4096 Zeichen.', 'At most 4096 characters.'))
  }
  return out
}

const rowCls = 'rounded-lg bg-stone-50/80 p-3 ring-1 ring-stone-200/90 dark:bg-white/[0.025] dark:ring-white/[0.07]'

function AddRow({ label, onClick, disabled }: { label: string; onClick: () => void; disabled?: boolean }) {
  return (
    <button
      type="button"
      disabled={disabled}
      onClick={onClick}
      className="ora-press flex min-h-11 w-full items-center justify-center gap-2 rounded-lg border border-dashed border-ora-purple/40 px-3 py-2.5 text-sm font-medium text-brand-700 hover:bg-ora-purple/10 disabled:opacity-50 sm:w-auto sm:justify-start dark:text-brand-400"
    >
      <Icon name="plus" className="size-4" />
      {label}
    </button>
  )
}

// Karte für eine zusätzliche Zeile: Titel links, Entfernen rechts – so bleibt
// der Knopf auch auf dem Handy oben und nimmt keine eigene Zeile ein.
function RowCard({ title, removeLabel, onRemove, children }: { title: string; removeLabel: string; onRemove: () => void; children: React.ReactNode }) {
  return (
    <div className={cx(rowCls, 'space-y-2.5')}>
      <div className="-my-1 -mr-1.5 flex items-center justify-between gap-2">
        <span className="truncate text-xs font-semibold text-stone-600 dark:text-stone-300">{title}</span>
        <IconButton icon="trash" label={removeLabel} className="shrink-0 hover:text-red-600 dark:hover:text-red-400" onClick={onRemove} />
      </div>
      {children}
    </div>
  )
}

function ExtraPortRow({ row, n, err, onChange, onRemove, t }: { row: XPort; n: number; err?: Record<string, string>; onChange: (r: XPort) => void; onRemove: () => void; t: T }) {
  const id = useId()
  return (
    <RowCard title={t(`Zusätzlicher Port ${n}`, `Additional port ${n}`)} removeLabel={t(`Zusätzlichen Port ${n} entfernen`, `Remove additional port ${n}`)} onRemove={onRemove}>
      <div className="grid grid-cols-2 items-start gap-3 sm:grid-cols-[1fr_1fr_8rem]">
        <TextField label={t('Am Rechner', 'On the host')} inputMode="numeric" placeholder="8080" value={row.host} error={err?.host} onChange={(e) => onChange({ ...row, host: e.target.value })} />
        <TextField label={t('Im Container', 'In the container')} inputMode="numeric" placeholder="80" value={row.container} error={err?.container} onChange={(e) => onChange({ ...row, container: e.target.value })} />
        <div className="col-span-2 sm:col-span-1">
          <Field label={t('Protokoll', 'Protocol')} htmlFor={id}>
            <Select id={id} value={row.protocol} onChange={(e) => onChange({ ...row, protocol: e.target.value === 'udp' ? 'udp' : 'tcp' })}>
              <option value="tcp">TCP</option>
              <option value="udp">UDP</option>
            </Select>
          </Field>
        </div>
      </div>
    </RowCard>
  )
}

function ExtraFolderRow({ row, n, err, onChange, onRemove, t }: { row: XFolder; n: number; err?: Record<string, string>; onChange: (r: XFolder) => void; onRemove: () => void; t: T }) {
  return (
    <RowCard title={t(`Zusätzlicher Ordner ${n}`, `Additional folder ${n}`)} removeLabel={t(`Zusätzlichen Ordner ${n} entfernen`, `Remove additional folder ${n}`)} onRemove={onRemove}>
      <FolderField label={t('Ordner aus „Dateien“', 'Folder from “Files”')} empty={t('Noch kein Ordner gewählt', 'No folder chosen yet')} value={row.folder} error={err?.folder} onChange={(v) => onChange({ ...row, folder: v })} />
      <div className="grid items-start gap-3 sm:grid-cols-[1fr_auto]">
        <TextField
          label={t('Pfad im Container', 'Path in the container')}
          placeholder="/media"
          autoComplete="off"
          spellCheck={false}
          className="font-mono"
          value={row.path}
          error={err?.path}
          onChange={(e) => onChange({ ...row, path: e.target.value })}
        />
        <div className="sm:pt-8">
          <Toggle checked={row.readOnly} onChange={(v) => onChange({ ...row, readOnly: v })} label={t('Nur lesen', 'Read only')} />
        </div>
      </div>
    </RowCard>
  )
}

function VarRow({ row, err, onChange, onRemove, t }: { row: XVar; err?: Record<string, string>; onChange: (r: XVar) => void; onRemove: () => void; t: T }) {
  if (row.catalog) {
    return (
      <TextField
        label={row.key}
        autoComplete="off"
        spellCheck={false}
        disabled={row.locked}
        hint={row.locked ? t('Setzt oraOS selbst – nicht änderbar.', 'Set by oraOS – cannot be changed.') : undefined}
        value={row.value}
        error={err?.value}
        onChange={(e) => onChange({ ...row, value: e.target.value })}
      />
    )
  }
  return (
    <div className="sm:col-span-2">
      <RowCard
        title={t('Eigene Variable', 'Own variable')}
        removeLabel={row.key.trim() ? t(`Variable ${row.key.trim()} entfernen`, `Remove variable ${row.key.trim()}`) : t('Variable entfernen', 'Remove variable')}
        onRemove={onRemove}
      >
        <div className="grid items-start gap-3 sm:grid-cols-[minmax(0,14rem)_1fr]">
          <TextField label={t('Name', 'Name')} placeholder="MEINE_VARIABLE" autoComplete="off" spellCheck={false} className="font-mono" value={row.key} error={err?.key} onChange={(e) => onChange({ ...row, key: e.target.value })} />
          <TextField label={t('Wert', 'Value')} autoComplete="off" spellCheck={false} value={row.value} error={err?.value} onChange={(e) => onChange({ ...row, value: e.target.value })} />
        </div>
      </RowCard>
    </div>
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
  const folders = c?.settings.filter((st) => st.type === 'folder') ?? []
  const values = c?.settings.filter((st) => st.type !== 'folder') ?? []
  const changedPorts = c?.ports.filter((p) => !p.fixed && ports[p.name] !== undefined && ports[p.name] !== String(p.value)) ?? []
  const changedSettings = c?.settings.filter((st) => settings[st.key] !== undefined && (st.type === 'password' ? settings[st.key] !== '' : settings[st.key] !== st.value)) ?? []
  const settingsOk = changedPorts.every((p) => portOk(ports[p.name])) && values.every((st) => !st.required || (st.type === 'password' ? st.set || setVal(st) !== '' : setVal(st).trim() !== ''))
  // Zusätzliche Ports, Ordner und Variablen: null = unverändert vom Server.
  const base = useMemo(() => (c ? extrasFrom(c) : null), [c])
  const [xs, setXs] = useState<Extras | null>(null)
  const ex = xs ?? base
  const editX = (f: (x: Extras) => Extras) => ex && setXs(f(ex))
  const extrasChanged = !!ex && !!base && extrasKey(ex) !== extrasKey(base)
  const xErr = ex && c ? extrasErrors(ex, c.ports.map((p) => `${Number(portVal(p))}/${p.protocol}`), t) : {}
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
          settings: Object.fromEntries(changedSettings.map((st) => [st.key, settings[st.key]])),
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
            <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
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
            <AppIcon src={appIconUrl(app)} name={app.name} />
            <div className="min-w-0">
              <p className="truncate font-semibold">{app.name}</p>
              <p className="text-xs text-stone-500 dark:text-stone-400">
                {custom ? t('Eigene App', 'Custom app') : t('Aus dem App-Store', 'From the app store')} · {t('Version', 'Version')} {app.version || '–'} · {storageName(app.pool, t)}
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
              <EditSection title={t('Ordner', 'Folders')} hint={t('Ordner aus „Dateien“, die die App sieht. Vorhandene Dateien werden nicht verschoben.', 'Folders from “Files” that the app can see. Existing files are not moved.')}>
                {folders.map((st) => (
                  <FolderField
                    key={st.key}
                    label={t(st.title, st.titleEn)}
                    empty={t('Eigener Ordner bei den App-Daten', 'Own folder in the app data')}
                    value={setVal(st)}
                    onChange={(v) => setSettings({ ...settings, [st.key]: v })}
                  />
                ))}
                {ex?.folders.map((f, i) => (
                  <ExtraFolderRow
                    key={f.id}
                    row={f}
                    n={i + 1}
                    err={xErr[f.id]}
                    t={t}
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

function InstallModal({ app, pools, onClose, onDone }: { app: S['CatalogApp']; pools: string[]; onClose: () => void; onDone: () => void }) {
  const { t, lang } = usePrefs()
  const [pool, setPool] = useState(pools[0] ?? SYSTEM_DISK)
  const [ports, setPorts] = useState<Record<string, string>>(() => Object.fromEntries(app.ports.filter((p) => !p.fixed).map((p) => [p.name, String(p.suggested || p.default)])))
  const [settings, setSettings] = useState<Record<string, string>>(() => Object.fromEntries(app.settings.filter((s) => !s.generate).map((s) => [s.key, s.default])))
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [jobId, setJobId] = useState('')
  const [done, setDone] = useState<boolean | null>(null)

  const allOk = Object.values(ports).every(portOk) && app.settings.filter((s) => s.required && !s.generate).every((s) => (settings[s.key] ?? '').trim() !== '') && pool !== ''

  const run = async () => {
    setBusy(true)
    setErr('')
    try {
      const body: S['AppInstall'] = {
        catalogId: app.id,
        pool,
        ports: Object.fromEntries(Object.entries(ports).map(([k, v]) => [k, Number(v)])),
        settings: Object.fromEntries(Object.entries(settings).filter(([, v]) => v !== '')),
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
      title={t(`${app.name} installieren`, `Install ${app.name}`)}
      footer={
        jobId ? (
          <Button variant={done ? 'primary' : 'secondary'} onClick={() => {
            if (done) onDone()
            onClose()
          }}>
            {t('Schließen', 'Close')}
          </Button>
        ) : (
          <>
            <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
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
            <AppIcon src={catalogIcon(app.id)} name={app.name} size="lg" />
            <div className="min-w-0 flex-1 space-y-1">
              <p className="truncate text-lg font-semibold">{app.name}</p>
              <p className="text-xs text-stone-500 dark:text-stone-400">
                {t('Version', 'Version')} {app.version} · {catLine(app, t)}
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
          <StoragePicker id="app-pool" pools={pools} value={pool} onChange={setPool} />
          {app.settings.filter((s) => s.type === 'folder').map((s) => (
            <FolderField
              key={s.key}
              label={t(s.title, s.titleEn)}
              empty={t('Eigener Ordner bei den App-Daten', 'Own folder in the app data')}
              hint={t('Optional: z. B. deinen Medien-Ordner aus „Dateien“ wählen, damit die App ihn nutzt.', 'Optional: e.g. choose your media folder from “Files” so the app uses it.')}
              value={settings[s.key] ?? ''}
              onChange={(v) => setSettings({ ...settings, [s.key]: v })}
            />
          ))}
          {app.settings.filter((s) => !s.generate && s.type !== 'folder').map((s) => (
            <TextField
              key={s.key}
              label={t(s.title, s.titleEn) + (s.required ? '' : t(' (optional)', ' (optional)'))}
              type={s.type === 'password' ? 'password' : s.type === 'number' ? 'number' : 'text'}
              autoComplete={s.type === 'password' ? 'new-password' : 'off'}
              value={settings[s.key] ?? ''}
              onChange={(e) => setSettings({ ...settings, [s.key]: e.target.value })}
            />
          ))}
          {app.settings.some((s) => s.generate) && <p className="text-xs text-stone-500">{t('Interne Passwörter erzeugt oraOS automatisch und sicher.', 'oraOS generates internal passwords automatically and securely.')}</p>}
          {app.ports.some((p) => !p.fixed) && (
            <Details summary={t('Erweitert: Anschlüsse (Ports)', 'Advanced: ports')}>
              <div className="grid gap-3 sm:grid-cols-2">
                {app.ports.filter((p) => !p.fixed).map((p) => (
                  <TextField
                    key={p.name}
                    label={`${t(p.title, p.titleEn)} (${p.protocol.toUpperCase()})`}
                    hint={p.takenBy ? t(`Standard ${p.default} ist belegt von ${p.takenBy}`, `Default ${p.default} is used by ${p.takenBy}`) : undefined}
                    inputMode="numeric"
                    value={ports[p.name] ?? ''}
                    onChange={(e) => setPorts({ ...ports, [p.name]: e.target.value })}
                    error={ports[p.name] && !portOk(ports[p.name]) ? t('Zahl zwischen 1024 und 65535', 'Number between 1024 and 65535') : undefined}
                  />
                ))}
              </div>
            </Details>
          )}
          <ErrorText error={err} />
        </>
      )}
    </Modal>
  )
}

// appSlug macht aus einem Projekt- oder Dateinamen einen gültigen App-Namen.
function appSlug(v: string): string {
  const s = v
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, '-')
    .replace(/^[^a-z]+/, '')
    .replace(/-+/g, '-')
    .slice(0, 31)
    .replace(/-+$/, '')
  return s.length >= 2 ? s : ''
}

// composeName liest „name:“ aus einer Compose-Datei, sonst den Dateinamen.
function composeName(text: string, file = ''): string {
  const m = /^name:\s*["']?([^"'#\s]+)/m.exec(text)
  if (m && !m[1].includes('$')) return appSlug(m[1])
  const base = file.replace(/\.(ya?ml)$/i, '')
  return /^(docker-)?compose$/i.test(base) ? '' : appSlug(base)
}

function CustomModal({ pools, onClose, onDone }: { pools: string[]; onClose: () => void; onDone: () => void }) {
  const { t } = usePrefs()
  const [name, setName] = useState('')
  const [compose, setCompose] = useState('')
  const [env, setEnv] = useState('')
  const [pool, setPool] = useState(pools[0] ?? SYSTEM_DISK)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [jobId, setJobId] = useState('')
  const [done, setDone] = useState<boolean | null>(null)
  const ok = /^[a-z][a-z0-9-]{1,30}$/.test(name) && compose.trim() !== '' && pool !== ''
  // Datei aus dem Rechner laden (Compose bis 64 KB, .env bis 32 KB).
  const load = async (f: File | undefined, max: number, set: (v: string) => void) => {
    if (!f) return
    if (f.size > max) {
      setErr(t(`Die Datei ${f.name} ist zu groß.`, `The file ${f.name} is too large.`))
      return
    }
    setErr('')
    const text = await f.text()
    set(text)
    return text
  }
  const run = async () => {
    setBusy(true)
    setErr('')
    try {
      const r = await api.post<S['JobStarted']>('/apps/custom', { name, compose, env, pool })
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
      title={t('Eigene App installieren', 'Install custom app')}
      footer={
        jobId ? (
          <Button onClick={() => {
            if (done) onDone()
            onClose()
          }}>{t('Schließen', 'Close')}</Button>
        ) : (
          <>
            <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant="primary" busy={busy} disabled={!ok} onClick={() => void run()}>
              {t('Installieren', 'Install')}
            </Button>
          </>
        )
      }
    >
      {jobId ? (
        <JobProgress jobId={jobId} onDone={(v) => setDone(v)} />
      ) : (
        <>
          <Alert tone="warn">{t('Für Fortgeschrittene: oraOS prüft die Datei auf gefährliche Einstellungen (z. B. vollen Systemzugriff) und lehnt sie dann ab.', 'For advanced users: oraOS checks the file for dangerous settings (e.g. full system access) and rejects them.')}</Alert>
          <TextField
            label={t('Name', 'Name')}
            hint={t('Kleinbuchstaben, Ziffern und -, 2–31 Zeichen.', 'Lowercase letters, digits and -, 2–31 characters.')}
            value={name}
            maxLength={31}
            onChange={(e) => setName(e.target.value.toLowerCase())}
          />
          <StoragePicker id="custom-pool" pools={pools} value={pool} onChange={setPool} />
          <Field label={t('Compose-Datei hochladen (optional)', 'Upload compose file (optional)')} htmlFor="custom-compose-file">
            <Input
              id="custom-compose-file"
              type="file"
              accept=".yml,.yaml,text/yaml,application/x-yaml"
              onChange={(e) => {
                const f = e.target.files?.[0]
                void load(f, 64 << 10, setCompose).then((text) => {
                  if (text !== undefined && name === '') setName(composeName(text, f?.name))
                })
              }}
            />
          </Field>
          <Field
            label="docker-compose.yml"
            htmlFor="custom-compose"
            hint={t(
              'Ordner wie ./config, /DATA/AppData/… oder /opt/… legt oraOS in den AppData-Ordner der App. Vorbelegt: TZ, PUID, PGID, AppID, ORAOS_DATA.',
              'Folders like ./config, /DATA/AppData/… or /opt/… are placed in the app’s AppData folder. Preset: TZ, PUID, PGID, AppID, ORAOS_DATA.',
            )}
          >
            <TextArea
              id="custom-compose"
              rows={14}
              spellCheck={false}
              className="font-mono text-xs"
              value={compose}
              onChange={(e) => setCompose(e.target.value)}
              onBlur={() => {
                if (name === '') setName(composeName(compose))
              }}
            />
          </Field>
          <Details summary={t('Variablen (.env)', 'Variables (.env)')}>
            <div className="space-y-3 pt-2">
              <Input id="custom-env-file" type="file" accept=".env,text/plain" aria-label={t('.env-Datei hochladen', 'Upload .env file')} onChange={(e) => void load(e.target.files?.[0], 32 << 10, setEnv)} />
              <TextArea
                id="custom-env"
                rows={6}
                spellCheck={false}
                className="font-mono text-xs"
                placeholder={'DB_PASSWORD=geheim\nPUID=1000'}
                aria-label={t('Inhalt der .env-Datei', 'Contents of the .env file')}
                value={env}
                onChange={(e) => setEnv(e.target.value)}
              />
              <p className="text-xs text-stone-500">{t('Eine Variable je Zeile (KEY=wert). Gilt für ${VAR} in der Datei und für env_file: .env.', 'One variable per line (KEY=value). Used for ${VAR} in the file and for env_file: .env.')}</p>
            </div>
          </Details>
          <ErrorText error={err} />
        </>
      )}
    </Modal>
  )
}

// Auswahl, wo die App ihre Daten ablegt: ein Speicher-Pool oder die Systemplatte.
function StoragePicker({ id, pools, value, onChange }: { id: string; pools: string[]; value: string; onChange: (v: string) => void }) {
  const { t } = usePrefs()
  const options = [...pools, SYSTEM_DISK]
  return (
    <>
      <Field label={t('Daten speichern auf', 'Store data on')} htmlFor={id}>
        <Select id={id} value={value} onChange={(e) => onChange(e.target.value)}>
          {options.map((p) => (
            <option key={p} value={p}>
              {p === SYSTEM_DISK ? t('Systemplatte', 'System disk') : p}
            </option>
          ))}
        </Select>
      </Field>
      {value === SYSTEM_DISK && (
        <p className="text-xs text-stone-500">
          {t('Auf der Systemplatte gibt es keine Schnappschüsse und keine Ausfallsicherheit – für wichtige Daten besser einen Speicher-Pool nutzen.', 'The system disk has no snapshots and no redundancy – better use a storage pool for important data.')}
        </p>
      )}
    </>
  )
}
