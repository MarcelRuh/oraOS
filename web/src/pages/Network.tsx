// Netzwerk: Karten, Adressen, DHCP/statisch. Mehrere Karten werden in einem Schritt
// umgestellt. Eine Änderung muss innerhalb der Frist bestätigt werden – sonst stellt oraOS die alte Einstellung wieder her.
// NetworkConfirmPage ist die öffentliche Seite /network-confirm#<Code>, die unter
// der neuen Adresse geöffnet wird (dort gibt es noch keine Anmeldung).
import { Fragment, useEffect, useId, useRef, useState } from 'react'
import { api, errorText, type S } from '../api/client'
import { useApi, useInterval } from '../lib/useApi'
import { useEvents } from '../lib/events'
import { usePrefs } from '../lib/prefs'
import { dateTime } from '../lib/format'
import { describeChange, networkInput, pendingChanges, planNetwork, startDraft, type Draft, type DraftErrors, type Drafts } from '../lib/networkSettings'
import { Alert, Badge, Button, Card, CopyText, ErrorText, Field, KV, Loading, Modal, Select, Spinner, TextField, Toggle, cx } from '../components/ui'
import { Logo, Wallpaper } from '../components/Screen'
import { Domains } from './Domains'

type View = S['NetworkView']
type Iface = S['NetworkInterface']

// Bestätigungscode der laufenden Änderung. Bewusst außerhalb des Komponenten-
// Zustands: Wer den Reiter wechselt, soll trotzdem noch bestätigen können.
let pendingToken = ''

// Adressen geordnet: IPv4 zuerst.
const sortAddrs = (list: string[]) => [...list].sort((a, b) => Number(a.includes(':')) - Number(b.includes(':')))

// confirm schickt den Code mit dem Pre-Login-CSRF-Token (nicht dem der
// Sitzung) – so klappt es angemeldet wie auf der neuen Adresse ohne Sitzung.
export async function confirmNetwork(token: string): Promise<void> {
  let res: Response
  try {
    const r = await fetch('/api/v1/auth/csrf', { credentials: 'same-origin' })
    if (!r.ok) throw new Error(`HTTP ${r.status}`)
    const { csrfToken } = (await r.json()) as S['CSRFToken']
    res = await fetch('/api/v1/system/network/confirm', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken },
      body: JSON.stringify({ token }),
    })
  } catch {
    throw new Error('oraOS ist unter dieser Adresse gerade nicht erreichbar. Bitte kurz warten und erneut versuchen.')
  }
  if (!res.ok) {
    let msg = ''
    try {
      msg = ((await res.json()) as { error?: { message?: string } }).error?.message ?? ''
    } catch {
      // kein JSON
    }
    throw new Error(msg || `HTTP ${res.status}`)
  }
}

function useNow(active: boolean): number {
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000))
  useEffect(() => {
    if (!active) return
    const id = setInterval(() => setNow(Math.floor(Date.now() / 1000)), 1000)
    return () => clearInterval(id)
  }, [active])
  return now
}

export function NetworkTab() {
  const { t } = usePrefs()
  const net = useApi<View>('/system/network')
  const pending = !!net.data?.pending
  const reload = net.reload
  useEvents(['network', 'ws.reconnected'], () => void reload())
  // Fällt die Verbindung (neue Adresse), kommen keine Ereignisse mehr –
  // deshalb solange eine Änderung läuft zusätzlich nachfragen.
  useInterval(() => reload(), 3000, pending)
  if (net.loading && !net.data) return <Loading />
  if (!net.data) return <Alert tone="crit">{net.error}</Alert>
  const v = net.data
  return (
    <div className="grid gap-6 lg:grid-cols-2">
      {net.error && !pending && (
        <Alert className="lg:col-span-2" tone="warn" title={t('Netzwerkdaten sind möglicherweise veraltet', 'Network data may be out of date')}>
          {net.error}{' '}
          <Button size="sm" icon="refresh" onClick={() => void reload()}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>
      )}
      {v.pending ? <PendingCard view={v} lost={!!net.error} /> : <SettingsCard view={v} onApplied={() => void net.reload()} />}
      <OverviewCard view={v} />
      <WebPortsCard />
      <Domains />
    </div>
  )
}

type Ports = S['WebPortsView']

// Port, unter dem der Browser die Oberfläche gerade erreicht.
const browserPort = () => Number(location.port) || (location.protocol === 'https:' ? 443 : 80)
const portURL = (port: number, tls = true, path = location.pathname) => `${tls ? 'https' : 'http'}://${location.hostname}${port === (tls ? 443 : 80) ? '' : `:${port}`}${path}`
const validPort = (s: string) => /^\d{1,5}$/.test(s) && Number(s) >= 1 && Number(s) <= 65535

// Ports der Weboberfläche (HTTPS und Umleitung von http://). Typischer Grund:
// Ein Reverse-Proxy (z. B. Nginx Proxy Manager) soll 80/443 bekommen.
function WebPortsCard() {
  const { t } = usePrefs()
  const ports = useApi<Ports>('/system/webports')
  const reload = ports.reload
  useEvents(['webports', 'ws.reconnected'], () => void reload())
  if (ports.loading && !ports.data) return <Loading />
  if (!ports.data) return <Alert tone="crit">{ports.error}</Alert>
  return (
    <Card title={t('Weboberfläche', 'Web interface')} icon="globe">
      {ports.error && (
        <Alert tone="warn" title={t('Portangaben sind möglicherweise veraltet', 'Port settings may be out of date')}>
          {ports.error}{' '}
          <Button size="sm" icon="refresh" onClick={() => void reload()}>{t('Erneut versuchen', 'Try again')}</Button>
        </Alert>
      )}
      <WebPortsForm key={`${ports.data.https}/${ports.data.http}`} view={ports.data} onSaved={() => void reload()} />
    </Card>
  )
}

function WebPortsForm({ view, onSaved }: { view: Ports; onSaved: () => void }) {
  const { t } = usePrefs()
  const [https, setHttps] = useState(String(view.https))
  const [http, setHttp] = useState(view.http ? String(view.http) : '')
  const [ask, setAsk] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [moved, setMoved] = useState(0)
  const [movedTLS, setMovedTLS] = useState(true)
  const httpsOk = validPort(https)
  const httpOk = http === '' || http === '0' || validPort(http)
  const httpNum = http === '' ? 0 : Number(http)
  const clash = httpsOk && httpOk && httpNum === Number(https)
  const valid = httpsOk && httpOk && !clash
  const same = Number(https) === view.https && httpNum === view.http
  const save = async () => {
    setBusy(true)
    setErr('')
    const oldHttps = view.https
    try {
      const res = await api.put<Ports>('/system/webports', { https: Number(https), http: view.tls ? httpNum : 0 } satisfies S['WebPorts'])
      setAsk(false)
      if (res.https !== oldHttps && browserPort() === oldHttps) {
        // Der alte Port schließt in wenigen Sekunden – gleich umziehen.
        setMovedTLS(res.tls)
        setMoved(res.https)
        window.setTimeout(() => location.assign(portURL(res.https, res.tls)), 1500)
        return
      }
      onSaved()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  if (moved)
    return (
      <Alert tone="ok" title={t('Port geändert', 'Port changed')}>
        <p>{t('Du wirst gleich zur neuen Adresse weitergeleitet. Der Browser warnt dort einmal wegen des Zertifikats.', 'You will be redirected to the new address. The browser warns once there because of the certificate.')}</p>
        <p className="font-mono break-all">
          <a className="underline" href={portURL(moved, movedTLS)}>
            {portURL(moved, movedTLS)}
          </a>
        </p>
      </Alert>
    )
  return (
    <div className="space-y-4">
      <p className="text-sm text-stone-600 dark:text-stone-400">
        {t(
          'Unter diesen Ports ist oraOS im Browser erreichbar. Soll ein Reverse-Proxy (z. B. Nginx Proxy Manager) die Ports 80 und 443 bekommen, stelle oraOS hier zuerst auf andere Ports um, z. B. 8443 und 8080.',
          'oraOS is reachable in the browser on these ports. If a reverse proxy (e.g. Nginx Proxy Manager) should get ports 80 and 443, first move oraOS to other ports here, e.g. 8443 and 8080.',
        )}
      </p>
      {view.locked && (
        <Alert tone="info">
          {t(
            'Die Ports sind in /etc/default/orad (ORAD_LISTEN/ORAD_REDIRECT) festgelegt und lassen sich deshalb hier nicht ändern.',
            'The ports are set in /etc/default/orad (ORAD_LISTEN/ORAD_REDIRECT) and therefore cannot be changed here.',
          )}
        </Alert>
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        <TextField
          label={view.tls ? t('HTTPS-Port', 'HTTPS port') : t('Port', 'Port')}
          hint={t(`Standard: ${view.defaults.https}`, `Default: ${view.defaults.https}`)}
          error={https && !httpsOk ? t('1 bis 65535', '1 to 65535') : undefined}
          inputMode="numeric"
          autoComplete="off"
          disabled={view.locked}
          value={https}
          onChange={(e) => setHttps(e.target.value.trim())}
        />
        {view.tls && (
          <TextField
            label={t('Umleitung von http://', 'Redirect from http://')}
            hint={t(`Leer = aus. Standard: ${view.defaults.http || '–'}`, `Empty = off. Default: ${view.defaults.http || '–'}`)}
            error={!httpOk ? t('1 bis 65535 oder leer', '1 to 65535 or empty') : clash ? t('Muss sich vom HTTPS-Port unterscheiden.', 'Must differ from the HTTPS port.') : undefined}
            inputMode="numeric"
            autoComplete="off"
            disabled={view.locked}
            value={http}
            onChange={(e) => setHttp(e.target.value.trim())}
          />
        )}
      </div>
      <KV
        items={[
          [t('Adresse', 'Address'), <span className="font-mono break-all">{portURL(view.https, view.tls, '/')}</span>],
          [t('Umleitung', 'Redirect'), view.redirectActive ? t(`aktiv auf Port ${view.http}`, `active on port ${view.http}`) : t('aus', 'off')],
        ]}
      />
      <ErrorText error={err} />
      {!view.locked && (
        <div className="flex flex-wrap gap-2">
          <Button variant="primary" disabled={!valid || same} onClick={() => setAsk(true)}>
            {t('Übernehmen …', 'Apply …')}
          </Button>
          {(view.https !== view.defaults.https || view.http !== view.defaults.http) && (
            <Button
              onClick={() => {
                setHttps(String(view.defaults.https))
                setHttp(view.defaults.http ? String(view.defaults.http) : '')
              }}
            >
              {t('Standard', 'Defaults')}
            </Button>
          )}
        </div>
      )}
      <Modal
        open={ask}
        onClose={() => setAsk(false)}
        closeDisabled={busy}
        title={t('Ports jetzt ändern?', 'Change ports now?')}
        footer={
          <>
            <Button disabled={busy} onClick={() => setAsk(false)}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant="primary" busy={busy} onClick={() => void save()}>
              {t('Ändern', 'Change')}
            </Button>
          </>
        }
      >
        <p>
          {t(
            `oraOS ist danach unter Port ${https} erreichbar. Die alten Ports bleiben noch einige Sekunden offen, dann werden sie geschlossen.`,
            `oraOS will then be reachable on port ${https}. The old ports stay open for a few seconds, then they are closed.`,
          )}
        </p>
        <p className="font-mono text-sm break-all">{validPort(https) ? portURL(Number(https), view.tls, '/') : ''}</p>
        <p className="text-sm text-stone-600 dark:text-stone-400">
          {t(
            'Der Browser warnt unter der neuen Adresse einmal wegen des Zertifikats. Lesezeichen musst du anpassen. Notfalls lassen sich die Ports über ORAD_LISTEN in /etc/default/orad zurücksetzen.',
            'The browser warns once at the new address because of the certificate. Update your bookmarks. If needed, the ports can be reset via ORAD_LISTEN in /etc/default/orad.',
          )}
        </p>
        <ErrorText error={err} />
      </Modal>
    </div>
  )
}

// Eine Adresse pro Zeile. Passt eine nicht, bricht sie nach einem Doppelpunkt um – nie im Präfix (/64).
function Addr({ value }: { value: string }) {
  const cut = value.indexOf('/')
  const ip = cut < 0 ? value : value.slice(0, cut)
  const parts = ip.split(':')
  return (
    <>
      {parts.map((p, n) => (
        <Fragment key={n}>
          {p}
          {n < parts.length - 1 && (
            <>
              :<wbr />
            </>
          )}
        </Fragment>
      ))}
      {cut >= 0 && <span className="whitespace-nowrap">{value.slice(cut)}</span>}
    </>
  )
}

function AddrList({ list }: { list: string[] }) {
  if (list.length === 0) return <>–</>
  return (
    <ul className="space-y-0.5">
      {list.map((a) => (
        <li key={a} className="wrap-anywhere">
          <Addr value={a} />
        </li>
      ))}
    </ul>
  )
}

function OverviewCard({ view }: { view: View }) {
  const { t, lang } = usePrefs()
  const modeText = (m: Iface['mode']) => (m === 'dhcp' ? t('Automatisch (DHCP)', 'Automatic (DHCP)') : m === 'static' ? t('Fest eingestellt', 'Static') : t('Von Hand gepflegt', 'Managed manually'))
  return (
    <Card title={t('Netzwerkkarten', 'Network adapters')} icon="network">
      <div className="space-y-4">
        {view.interfaces.length === 0 && <p className="text-sm text-stone-600 dark:text-stone-400">{t('Keine Netzwerkkarte gefunden.', 'No network adapter found.')}</p>}
        <ul className="space-y-3">
          {view.interfaces.map((i) => (
            <li key={i.name} className="rounded-md bg-stone-50 px-3 py-3 ring-1 ring-stone-900/5 dark:bg-ink/60 dark:ring-ora-purple/15">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-mono font-medium">{i.name}</span>
                <Badge tone={i.up ? 'ok' : 'warn'}>{i.up ? (i.speedMbps ? `${t('Verbunden', 'Connected')} · ${i.speedMbps} Mbit/s` : t('Verbunden', 'Connected')) : t('Kein Kabel', 'No link')}</Badge>
              </div>
              <dl className="mt-2 grid grid-cols-1 gap-x-4 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
                <dt className="text-stone-500 dark:text-stone-400">{i.addresses.length > 1 ? t('Adressen', 'Addresses') : t('Adresse', 'Address')}</dt>
                <dd className="min-w-0 font-mono">
                  <AddrList list={sortAddrs(i.addresses)} />
                </dd>
                <dt className="text-stone-500 dark:text-stone-400">{t('Einstellung', 'Setting')}</dt>
                <dd>{modeText(i.mode)}</dd>
                <dt className="text-stone-500 dark:text-stone-400">MAC</dt>
                <dd className="font-mono break-all">{i.mac || '–'}</dd>
              </dl>
            </li>
          ))}
        </ul>
        <KV
          items={[
            [t('Gateway', 'Gateway'), view.gateway || '–'],
            ['DNS', <AddrList list={sortAddrs(view.dns)} />],
          ]}
        />
        {view.last && (
          <Alert
            tone={view.last.result === 'confirmed' ? 'ok' : view.last.result === 'rolledBack' ? 'warn' : 'crit'}
            title={`${view.last.iface} · ${dateTime(new Date(view.last.at * 1000).toISOString(), lang)}`}
          >
            {view.last.message}
          </Alert>
        )}
      </div>
    </Card>
  )
}

// Alle Änderungen in einer Anfrage. Nur dieser Browser bekommt den Code zum Bestätigen.
async function applyNetwork(changes: S['NetworkChange'][]) {
  pendingToken = (await api.put<S['NetworkApplied']>('/system/network', networkInput(changes))).token
}

function ChangeList({ changes }: { changes: S['NetworkChange'][] }) {
  const { t } = usePrefs()
  return <KV items={changes.map((c) => [c.iface, <span className="wrap-anywhere">{describeChange(c, t)}</span>])} />
}

function SettingsCard({ view, onApplied }: { view: View; onApplied: () => void }) {
  const { t } = usePrefs()
  const group = useId()
  const [name, setName] = useState('')
  // Nur angefasste Karten. Alle anderen folgen der Einstellung des Geräts.
  const [drafts, setDrafts] = useState<Drafts>({})
  const [ask, setAsk] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const plan = planNetwork(view, drafts, t)
  const cur = plan.cards.find((c) => c.iface.name === name) ?? plan.cards[0]
  const count = plan.changes.length
  const edit = (iface: Iface, patch: Partial<Draft>) => {
    setErr('')
    setDrafts((all) => ({ ...all, [iface.name]: { ...(all[iface.name] ?? startDraft(view, all, iface)), ...patch } }))
  }
  const apply = async () => {
    setBusy(true)
    setErr('')
    try {
      await applyNetwork(plan.changes)
      setAsk(false)
      onApplied()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  if (!view.supported)
    return (
      <Card title={t('Adresse einstellen', 'Configure address')} icon="settings">
        <Alert tone="info">
          {t(
            'Auf diesem Gerät wird das Netzwerk nicht über /etc/network/interfaces (ifupdown) verwaltet. oraOS zeigt die Einstellungen deshalb nur an.',
            'This device does not manage its network via /etc/network/interfaces (ifupdown), so oraOS only shows the settings.',
          )}
        </Alert>
      </Card>
    )
  if (!cur)
    return (
      <Card title={t('Adresse einstellen', 'Configure address')} icon="settings">
        <Alert tone="info">{t('Keine Netzwerkkarte kann hier geändert werden – sie sind von Hand eingerichtet.', 'No adapter can be changed here – they are configured manually.')}</Alert>
      </Card>
    )
  return (
    <Card title={t('Adresse einstellen', 'Configure address')} icon="settings">
      <div className="space-y-4">
        {plan.cards.length > 1 && (
          <fieldset className="space-y-2">
            <legend className="mb-1.5 text-sm font-medium">{t('Netzwerkkarte', 'Adapter')}</legend>
            {plan.cards.map((c) => (
              <label
                key={c.iface.name}
                className={cx(
                  'flex min-h-11 cursor-pointer items-center gap-3 rounded-md px-3 py-2 text-sm ring-1 focus-within:ring-2 focus-within:ring-brand-500',
                  c === cur ? 'bg-brand-50 ring-brand-500 dark:bg-brand-500/10' : 'ring-stone-300 dark:ring-white/15',
                )}
              >
                <input type="radio" name={group} className="size-4 shrink-0 accent-brand-600" value={c.iface.name} checked={c === cur} onChange={() => setName(c.iface.name)} />
                <span className="min-w-0 flex-1">
                  <span className="block font-mono font-medium">{c.iface.name}</span>
                  <span className="block text-xs wrap-anywhere text-stone-600 dark:text-stone-400">{describeChange(c.change, t)}</span>
                </span>
                {c.changed && (Object.keys(c.errors).length ? <Badge tone="crit">{t('Unvollständig', 'Incomplete')}</Badge> : <Badge tone="info">{t('Geändert', 'Changed')}</Badge>)}
              </label>
            ))}
          </fieldset>
        )}
        <NetForm key={cur.iface.name} iface={cur.iface} draft={cur.draft} errors={cur.errors} several={view.interfaces.length > 1} onChange={(patch) => edit(cur.iface, patch)} />
        {plan.problem && <Alert tone="crit">{plan.problem}</Alert>}
        {!ask && <ErrorText error={err} />}
        {plan.cards.length > 1 && (
          <p role="status" className="text-sm text-stone-600 dark:text-stone-400">
            {count === 0
              ? t('Noch nichts geändert. Du kannst mehrere Karten nacheinander einstellen und dann zusammen übernehmen.', 'Nothing changed yet. You can set up several adapters one after another and then apply them together.')
              : t(`${count} von ${plan.cards.length} Karten geändert`, `${count} of ${plan.cards.length} adapters changed`)}
          </p>
        )}
        <div className="flex flex-wrap gap-2">
          <Button variant="primary" disabled={!plan.ready} onClick={() => setAsk(true)}>
            {count > 1 ? t(`${count} Karten übernehmen …`, `Apply ${count} adapters …`) : t('Übernehmen …', 'Apply …')}
          </Button>
          {count > 0 && <Button onClick={() => { setDrafts({}); setErr('') }}>{t('Verwerfen', 'Discard')}</Button>}
        </div>
      </div>
      <Modal
        open={ask}
        onClose={() => setAsk(false)}
        closeDisabled={busy}
        title={t('Netzwerk jetzt ändern?', 'Change network now?')}
        footer={
          <>
            <Button disabled={busy} onClick={() => setAsk(false)}>{t('Abbrechen', 'Cancel')}</Button>
            <Button variant="primary" busy={busy} disabled={!plan.ready} onClick={() => void apply()}>
              {t('Ändern', 'Change')}
            </Button>
          </>
        }
      >
        <ChangeList changes={plan.changes} />
        {plan.offline && (
          <Alert tone="warn">{t('Danach hat keine Karte ein Gateway. Das Gerät erreicht dann das Internet nicht mehr.', 'Afterwards no adapter has a gateway. The device can then no longer reach the internet.')}</Alert>
        )}
        <p>
          {t(
            `Die Verbindung kann kurz abreißen. Bestätige die neue Einstellung innerhalb von ${view.window} Sekunden – sonst stellt oraOS automatisch die bisherige wieder her.`,
            `The connection may drop briefly. Confirm the new setting within ${view.window} seconds – otherwise oraOS automatically restores the previous one.`,
          )}
        </p>
        <p className="text-sm text-stone-600 dark:text-stone-400">
          {t(
            'Ändert sich die Adresse, zeigt oraOS dir einen Link zur neuen Adresse. Öffne ihn zum Bestätigen. Der Browser warnt dort einmal wegen des Zertifikats.',
            'If the address changes, oraOS shows you a link to the new address. Open it to confirm. The browser warns once there because of the certificate.',
          )}
        </p>
        {plan.problem && <Alert tone="crit">{plan.problem}</Alert>}
        <ErrorText error={err} />
      </Modal>
    </Card>
  )
}

function NetForm({ iface, draft, errors, several, onChange }: { iface: Iface; draft: Draft; errors: DraftErrors; several: boolean; onChange: (patch: Partial<Draft>) => void }) {
  const { t } = usePrefs()
  const id = useId()
  // Einmal sichtbar, bleibt der Schalter stehen – sonst verschwände er beim Ausschalten.
  const [canLocal] = useState(several || draft.localOnly)
  return (
    <>
      <Field label={t('Adresse beziehen', 'Get address')} htmlFor={id}>
        <Select id={id} value={draft.mode} onChange={(e) => onChange({ mode: e.target.value as Draft['mode'] })}>
          <option value="dhcp">{t('Automatisch vom Router (DHCP)', 'Automatically from the router (DHCP)')}</option>
          <option value="static">{t('Feste Adresse', 'Static address')}</option>
        </Select>
      </Field>
      {draft.mode === 'static' && (
        <>
          <TextField
            label={t('Adresse mit Präfix', 'Address with prefix')}
            hint={t('z. B. 192.168.178.20/24 – /24 entspricht 255.255.255.0', 'e.g. 192.168.178.20/24 – /24 equals 255.255.255.0')}
            error={draft.address ? errors.address : undefined}
            inputMode="decimal"
            autoComplete="off"
            spellCheck={false}
            value={draft.address}
            onChange={(e) => onChange({ address: e.target.value.trim() })}
          />
          {canLocal && (
            <Toggle
              checked={draft.localOnly}
              onChange={(localOnly) => onChange({ localOnly })}
              label={t('Nur lokales Netz', 'Local network only')}
              hint={t('Ohne Gateway und DNS. Ins Internet geht es über eine andere Karte.', 'Without gateway and DNS. Internet access goes through another adapter.')}
            />
          )}
          {!draft.localOnly && (
            <div className="grid gap-4 sm:grid-cols-2">
              <TextField
                label={t('Gateway (Router)', 'Gateway (router)')}
                error={draft.gateway ? errors.gateway : undefined}
                inputMode="decimal"
                autoComplete="off"
                spellCheck={false}
                value={draft.gateway}
                onChange={(e) => onChange({ gateway: e.target.value.trim() })}
              />
              <TextField
                label="DNS"
                hint={t('Bis zu 3, durch Komma getrennt, IPv4 oder IPv6. Leer = Gateway.', 'Up to 3, comma separated, IPv4 or IPv6. Empty = gateway.')}
                error={errors.dns}
                autoComplete="off"
                spellCheck={false}
                value={draft.dns}
                onChange={(e) => onChange({ dns: e.target.value })}
              />
            </div>
          )}
        </>
      )}
      {draft.mode === 'dhcp' && iface.mode !== 'dhcp' && (
        <Alert tone="info">
          {t(
            'Die neue Adresse vergibt der Router – oraOS kennt sie vorher nicht. Danach erreichst du das Gerät über seinen Namen (….local) oder schaust im Router nach.',
            'The router assigns the new address – oraOS does not know it in advance. Afterwards reach the device by its name (….local) or look it up in the router.',
          )}
        </Alert>
      )}
    </>
  )
}

function PendingCard({ view, lost }: { view: View; lost: boolean }) {
  const { t } = usePrefs()
  const p = view.pending!
  const info = useApi<S['SystemInfo']>('/system/info')
  const now = useNow(true)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const left = Math.max(0, p.deadline - now)
  const port = location.port ? `:${location.port}` : ''
  const changes = pendingChanges(p)
  const names = changes.map((c) => c.iface).join(', ')
  const hosts = new Set(changes.map((c) => (c.mode === 'static' && c.address ? c.address.split('/')[0] : info.data ? `${info.data.hostname}.local` : '')).filter(Boolean))
  const links = pendingToken ? [...hosts].map((host) => `${location.protocol}//${host}${port}/network-confirm#${pendingToken}`) : []
  const confirm = async () => {
    setBusy(true)
    setErr('')
    try {
      await confirmNetwork(pendingToken)
      pendingToken = ''
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card title={t('Neue Einstellung bestätigen', 'Confirm new setting')} icon="network">
      <div className="space-y-4">
        {p.state === 'applying' && (
          <div className="flex items-center gap-3" role="status">
            <Spinner /> <span>{t(`${names} ${changes.length > 1 ? 'werden' : 'wird'} umgestellt …`, `Switching ${names} …`)}</span>
          </div>
        )}
        {p.state === 'rollback' && (
          <div className="flex items-center gap-3" role="status">
            <Spinner /> <span>{t('Nicht bestätigt – die bisherige Einstellung wird wiederhergestellt …', 'Not confirmed – restoring the previous setting …')}</span>
          </div>
        )}
        {p.state === 'waiting' && (
          <>
            <p className="text-3xl font-semibold tabular-nums" role="timer" aria-live="off">
              {left} s
            </p>
            <p className="text-sm text-stone-600 dark:text-stone-400">
              {t('Ohne Bestätigung stellt oraOS danach die bisherige Einstellung wieder her.', 'Without confirmation oraOS then restores the previous setting.')}
            </p>
          </>
        )}
        <ChangeList changes={changes} />
        {lost && (
          <Alert tone="warn">{t('Die bisherige Adresse antwortet nicht mehr. Öffne den Link zur neuen Adresse.', 'The previous address no longer responds. Open the link to the new address.')}</Alert>
        )}
        {pendingToken ? (
          <>
            {links.length > 0 && (
              <div className="space-y-2">
                <p className="text-sm">
                  {links.length > 1
                    ? t('Links zu den neuen Adressen – einmal bestätigen genügt für alle Karten:', 'Links to the new addresses – confirming once covers all adapters:')
                    : t('Link zur neuen Adresse:', 'Link to the new address:')}
                </p>
                {links.map((link) => (
                  <div key={link} className="space-y-1">
                    <a href={link} target="_blank" rel="noopener noreferrer" className="block font-mono text-sm break-all text-brand-700 underline dark:text-brand-400">
                      {link}
                    </a>
                    <CopyText text={link} />
                  </div>
                ))}
              </div>
            )}
            <ErrorText error={err} />
            <Button variant="primary" icon="check" busy={busy} disabled={p.state !== 'waiting'} onClick={() => void confirm()}>
              {t('Hier bestätigen', 'Confirm here')}
            </Button>
          </>
        ) : (
          <Alert tone="info">{t('Die Änderung wurde in einem anderen Fenster gestartet. Bestätige sie dort.', 'The change was started in another window. Confirm it there.')}</Alert>
        )}
      </div>
    </Card>
  )
}

// ---------- öffentliche Seite /network-confirm#<Code> ----------

export function NetworkConfirmPage() {
  const { t } = usePrefs()
  const [token] = useState(() => {
    try {
      return decodeURIComponent(location.hash.slice(1))
    } catch {
      return ''
    }
  })
  const pending = useRef(false)
  const [state, setState] = useState<'busy' | 'ok' | 'err'>(token ? 'busy' : 'err')
  const [msg, setMsg] = useState(token ? '' : t('Der Link enthält keinen gültigen Bestätigungscode.', 'The link has no valid confirmation code.'))
  const run = async () => {
    if (pending.current) return
    pending.current = true
    setState('busy')
    try {
      await confirmNetwork(token)
      setState('ok')
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
      setState('err')
    } finally {
      pending.current = false
    }
  }
  useEffect(() => {
    // Code nicht in der Adresszeile/Chronik stehen lassen.
    history.replaceState(null, '', location.pathname)
    // eslint-disable-next-line react-hooks/set-state-in-effect
    if (token) void run()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  return (
    <Wallpaper className="flex items-center justify-center p-4">
      <main className="glass-strong w-full max-w-md animate-window-in overflow-hidden rounded-xl p-6 text-center sm:p-8">
        <Logo className="mx-auto mb-4 size-14" />
        <h1 className="mb-3 text-xl font-semibold">{t('Netzwerk bestätigen', 'Confirm network')}</h1>
        {state === 'busy' && (
          <div className="flex items-center justify-center gap-3" role="status">
            <Spinner /> <span>{t('Wird bestätigt …', 'Confirming …')}</span>
          </div>
        )}
        {state === 'ok' && (
          <div className="space-y-4">
            <Alert tone="ok">{t('Bestätigt – oraOS behält die neue Einstellung.', 'Confirmed – oraOS keeps the new setting.')}</Alert>
            <a href="/" className="inline-block font-medium text-brand-700 underline dark:text-brand-400">
              {t('Zur Anmeldung unter dieser Adresse', 'Sign in at this address')}
            </a>
          </div>
        )}
        {state === 'err' && (
          <div className="space-y-4">
            <Alert tone="crit">{msg}</Alert>
            {token && (
              <Button variant="primary" icon="refresh" onClick={() => void run()}>
                {t('Erneut versuchen', 'Try again')}
              </Button>
            )}
          </div>
        )}
      </main>
    </Wallpaper>
  )
}
