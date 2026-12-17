// App-Store: installierte Apps steuern, Katalog, eigene Compose-Apps.
import { useState } from 'react'
import { api, enc, errorText, type S } from '../api/client'
import { useApi } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { appState } from '../lib/labels'
import { appIconUrl } from '../lib/appIcon'
import { Alert, Badge, Button, Card, cx, Details, Empty, ErrorText, Field, Input, Loading, Modal, PageHeader, Select, Tabs, TextArea, TextField, Toggle } from '../components/ui'
import { Icon } from '../components/icons'
import { JobProgress } from '../components/JobProgress'
import { ConfirmPlan, usePlan } from '../components/ConfirmPlan'

type Tab = 'installed' | 'store'

// Speicherort „Systemplatte“ (statt eines ZFS-Pools), siehe apps.SystemDisk im Backend.
const SYSTEM_DISK = '@system'
type Cat = S['CatalogApp']['category'][number]

const catNames: Record<Cat, [string, string]> = {
  media: ['Filme & Musik', 'Media'],
  photos: ['Fotos', 'Photos'],
  files: ['Dateien', 'Files'],
  security: ['Sicherheit', 'Security'],
  smarthome: ['Smart Home', 'Smart home'],
  network: ['Netzwerk', 'Network'],
  documents: ['Dokumente', 'Documents'],
  sync: ['Abgleich', 'Sync'],
  productivity: ['Büro', 'Productivity'],
  development: ['Entwicklung', 'Development'],
  other: ['Sonstiges', 'Other'],
}

export function AppsPage() {
  const { t } = usePrefs()
  const apps = useApi<{ apps: S['App'][] }>('/apps')
  const [tab, setTab] = useState<Tab>('installed')
  useEvents(['apps.changed', 'job'], (m) => {
    if (m.type === 'job' && (m.data as { state?: string } | undefined)?.state === 'running') return
    void apps.reload()
  })
  const list = apps.data?.apps ?? []
  const shown: Tab = apps.data && list.length === 0 && tab === 'installed' ? 'store' : tab
  return (
    <>
      <PageHeader title={t('Apps', 'Apps')} subtitle={t('Zusätzliche Programme mit einem Klick installieren – jede App läuft abgeschottet in ihrem eigenen Bereich.', 'Install extra programs with one click – every app runs isolated in its own space.')} />
      <Tabs<Tab>
        value={shown}
        onChange={setTab}
        tabs={[
          { id: 'installed', label: t('Installiert', 'Installed'), count: list.length },
          { id: 'store', label: t('App-Store', 'App store') },
        ]}
      />
      {apps.loading && <Loading />}
      {apps.error && <Alert tone="crit">{apps.error}</Alert>}
      {apps.data && shown === 'installed' && <Installed apps={list} reload={() => void apps.reload()} />}
      {apps.data && shown === 'store' && <Store onInstalled={() => {
        void apps.reload()
        setTab('installed')
      }} />}
    </>
  )
}

function AppIcon({ src, name }: { src?: string; name: string }) {
  const [broken, setBroken] = useState<string>()
  if (!src || broken === src)
    return (
      <span className="flex size-12 shrink-0 items-center justify-center rounded-lg bg-brand-100 font-display text-lg font-bold text-brand-700 ring-1 ring-brand-500/30 dark:bg-brand-500/10 dark:text-brand-300" aria-hidden="true">
        {name.slice(0, 1).toUpperCase()}
      </span>
    )
  return <img src={src} alt="" className="app-tile size-12 shrink-0 object-contain" onError={() => setBroken(src)} />
}

// ---------- Installiert ----------

function Installed({ apps, reload }: { apps: S['App'][]; reload: () => void }) {
  const { t } = usePrefs()
  const [job, setJob] = useState<{ id: string; title: string } | null>(null)
  const [logs, setLogs] = useState<S['App'] | null>(null)
  const [remove, setRemove] = useState<S['App'] | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')

  const act = async (a: S['App'], action: 'start' | 'stop' | 'restart' | 'update', title: string) => {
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

  if (apps.length === 0)
    return (
      <Empty icon="apps" title={t('Noch keine Apps installiert', 'No apps installed yet')}>
        {t('Im App-Store findest du z. B. eine Fotoverwaltung oder einen Medienserver.', 'The app store offers e.g. photo management or a media server.')}
      </Empty>
    )

  return (
    <div className="space-y-4">
      <ErrorText error={err} />
      <div className="grid gap-4 lg:grid-cols-2">
        {apps.map((a) => {
          const st = appState(a.state, t)
          const running = a.state === 'running' || a.state === 'partial'
          return (
            <Card key={a.id}>
              <div className="space-y-4">
                <div className="flex items-start gap-4">
                  <AppIcon src={appIconUrl(a)} name={a.name} />
                  <div className="min-w-0 flex-1">
                    <p className="flex flex-wrap items-center gap-2 text-lg font-semibold">
                      {a.name} <Badge tone={st.tone}>{st.text}</Badge>
                      {a.custom && <Badge>{t('Eigene App', 'Custom app')}</Badge>}
                      {a.updateAvailable && <Badge tone="info">{t('Update verfügbar', 'Update available')}</Badge>}
                    </p>
                    <p className="text-sm text-stone-500">
                      {t('Version', 'Version')} {a.version || '–'} · {t('Speicher', 'Storage')} {a.pool === SYSTEM_DISK ? t('Systemplatte', 'System disk') : a.pool}
                    </p>
                    {a.message && <p className="mt-1 text-sm text-amber-700 dark:text-amber-400">{a.message}</p>}
                  </div>
                </div>
                {(a.webUrl || a.links.length > 0) && (
                  <div className="flex flex-wrap gap-2">
                    {a.webUrl && (
                      <a href={a.webUrl} target="_blank" rel="noreferrer noopener" className="ora-press inline-flex items-center gap-2 rounded-md bg-linear-to-r from-brand-600 to-ora-purple px-4 py-2 text-sm font-semibold text-white shadow-[0_0_18px_-6px_rgb(255_0_110/0.7)] hover:brightness-110">
                        <Icon name="external" className="size-4" /> {t('Öffnen', 'Open')}
                      </a>
                    )}
                    {a.links
                      .filter((l) => l.url !== a.webUrl)
                      .map((l) => (
                        <a key={l.name} href={l.url} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-2 rounded-xl px-3 py-2 text-sm ring-1 ring-stone-300 hover:bg-stone-100 dark:ring-stone-700 dark:hover:bg-stone-800">
                          <Icon name="external" className="size-4" /> {t(l.title, l.titleEn)}
                        </a>
                      ))}
                  </div>
                )}
                <div className="flex flex-wrap gap-2">
                  {running ? (
                    <Button size="sm" icon="stop" disabled={a.busy} busy={busy === a.id + 'stop'} onClick={() => void act(a, 'stop', t(`${a.name} wird gestoppt`, `Stopping ${a.name}`))}>
                      {t('Stoppen', 'Stop')}
                    </Button>
                  ) : (
                    <Button size="sm" icon="play" disabled={a.busy} busy={busy === a.id + 'start'} onClick={() => void act(a, 'start', t(`${a.name} wird gestartet`, `Starting ${a.name}`))}>
                      {t('Starten', 'Start')}
                    </Button>
                  )}
                  <Button size="sm" icon="refresh" disabled={a.busy} busy={busy === a.id + 'restart'} onClick={() => void act(a, 'restart', t(`${a.name} wird neu gestartet`, `Restarting ${a.name}`))}>
                    {t('Neu starten', 'Restart')}
                  </Button>
                  {a.updateAvailable && (
                    <Button size="sm" variant="primary" icon="download" disabled={a.busy} busy={busy === a.id + 'update'} onClick={() => void act(a, 'update', t(`${a.name} wird aktualisiert`, `Updating ${a.name}`))}>
                      {t('Aktualisieren', 'Update')}
                    </Button>
                  )}
                  <Button size="sm" icon="log" onClick={() => setLogs(a)}>
                    {t('Protokoll', 'Log')}
                  </Button>
                  <Button size="sm" variant="danger" icon="trash" disabled={a.busy} onClick={() => setRemove(a)}>
                    {t('Entfernen', 'Remove')}
                  </Button>
                </div>
                {a.containers.length > 0 && (
                  <Details summary={t('Technische Details', 'Technical details')}>
                    <ul className="space-y-1 text-xs">
                      {a.containers.map((c) => (
                        <li key={c.name} className="flex flex-wrap gap-2">
                          <span className="font-mono">{c.name}</span>
                          <span className="text-stone-500">{c.state}{c.health ? ` · ${c.health}` : ''}</span>
                          <span className="font-mono break-all text-stone-400">{c.image}</span>
                        </li>
                      ))}
                    </ul>
                  </Details>
                )}
              </div>
            </Card>
          )
        })}
      </div>
      <Modal open={!!job} onClose={() => setJob(null)} title={job?.title ?? ''} footer={<Button onClick={() => setJob(null)}>{t('Schließen', 'Close')}</Button>}>
        {job && <JobProgress jobId={job.id} onDone={() => reload()} />}
      </Modal>
      {logs && <LogsModal app={logs} onClose={() => setLogs(null)} />}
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

// ---------- Store ----------

function Store({ onInstalled }: { onInstalled: () => void }) {
  const { t, lang } = usePrefs()
  const cat = useApi<{ apps: S['CatalogApp'][] }>('/apps/catalog')
  const pools = useApi<{ pools: S['Pool'][] }>('/pools')
  const [filter, setFilter] = useState<Cat | ''>('')
  const [install, setInstall] = useState<S['CatalogApp'] | null>(null)
  const [custom, setCustom] = useState(false)
  if (cat.loading) return <Loading />
  if (cat.error) return <Alert tone="crit">{cat.error}</Alert>
  const list = cat.data?.apps ?? []
  const cats = [...new Set(list.flatMap((a) => a.category))]
  const shown = filter ? list.filter((a) => a.category.includes(filter)) : list
  const poolNames = (pools.data?.pools ?? []).map((p) => p.name)

  return (
    <div className="space-y-4">
      {pools.data && poolNames.length === 0 && <Alert tone="info">{t('Noch kein Speicher-Pool angelegt – Apps speichern ihre Daten dann auf der Systemplatte. Für Schnappschüsse und Ausfallsicherheit lege unter „Speicher“ einen Pool an.', 'No storage pool yet – apps then keep their data on the system disk. Create a pool under “Storage” for snapshots and redundancy.')}</Alert>}
      <div className="flex flex-wrap items-center gap-2">
        <button type="button" onClick={() => setFilter('')} className={cx('ora-press rounded-sm px-3 py-1.5 font-display text-[0.7rem] tracking-[0.12em] uppercase ring-1', filter === '' ? 'ora-fill text-white ring-transparent shadow-[0_0_14px_-4px_rgb(255_0_110/0.7)]' : 'ring-stone-300 hover:bg-stone-100 dark:ring-ora-purple/30 dark:hover:bg-ora-purple/15')}>
          {t('Alle', 'All')}
        </button>
        {cats.map((c) => (
          <button key={c} type="button" onClick={() => setFilter(c)} className={cx('ora-press rounded-sm px-3 py-1.5 font-display text-[0.7rem] tracking-[0.12em] uppercase ring-1', filter === c ? 'ora-fill text-white ring-transparent shadow-[0_0_14px_-4px_rgb(255_0_110/0.7)]' : 'ring-stone-300 hover:bg-stone-100 dark:ring-ora-purple/30 dark:hover:bg-ora-purple/15')}>
            {t(catNames[c][0], catNames[c][1])}
          </button>
        ))}
        <span className="flex-1" />
        <Button size="sm" icon="plus" disabled={pools.loading} onClick={() => setCustom(true)}>
          {t('Eigene App (Compose)', 'Custom app (Compose)')}
        </Button>
      </div>
      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {shown.map((a) => (
          <Card key={a.id} className="flex flex-col">
            <div className="flex h-full flex-col gap-3">
              <div className="flex items-start gap-3">
                <AppIcon src={`/api/v1/apps/catalog/${enc(a.id)}/icon`} name={a.name} />
                <div className="min-w-0">
                  <p className="text-lg font-semibold">{a.name}</p>
                  <p className="text-xs text-stone-500">{a.category.map((c) => t(catNames[c][0], catNames[c][1])).join(' · ')}</p>
                </div>
              </div>
              <p className="flex-1 text-sm text-stone-600 dark:text-stone-400">{lang === 'en' ? a.descriptionEn : a.description}</p>
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs text-stone-500">
                  {t('braucht ca.', 'needs approx.')} {a.memoryMB >= 1024 ? `${(a.memoryMB / 1024).toLocaleString(lang)} GB` : `${a.memoryMB} MB`} RAM
                </span>
                {a.installed ? (
                  <Badge tone="ok">{t('Installiert', 'Installed')}</Badge>
                ) : !a.supported ? (
                  <Badge tone="warn">{t('Auf diesem Gerät nicht möglich', 'Not possible on this device')}</Badge>
                ) : (
                  <Button size="sm" variant="primary" icon="download" disabled={pools.loading} onClick={() => setInstall(a)}>
                    {t('Installieren', 'Install')}
                  </Button>
                )}
              </div>
            </div>
          </Card>
        ))}
      </div>
      {install && <InstallModal app={install} pools={poolNames} onClose={() => setInstall(null)} onDone={() => {
        void cat.reload()
        onInstalled()
      }} />}
      {custom && <CustomModal pools={poolNames} onClose={() => setCustom(false)} onDone={onInstalled} />}
    </div>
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

  const portOk = (v: string) => /^\d+$/.test(v) && Number(v) >= 1024 && Number(v) <= 65535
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
          <p className="text-sm text-stone-600 dark:text-stone-400">{lang === 'en' ? app.descriptionEn : app.description}</p>
          {(lang === 'en' ? app.notesEn : app.notes) && <Alert tone="info">{lang === 'en' ? app.notesEn : app.notes}</Alert>}
          <StoragePicker id="app-pool" pools={pools} value={pool} onChange={setPool} />
          {app.settings.filter((s) => !s.generate).map((s) => (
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
