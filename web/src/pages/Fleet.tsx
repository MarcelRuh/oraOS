import { useState } from 'react'
import type { S } from '../api/client'
import { Alert, Badge, Button, Card, CopyText, TextField } from '../components/ui'
import { usePrefs } from '../lib/prefs'
import { useApi } from '../lib/useApi'
import { duration } from '../lib/format'

type Props = {
  data: S['SystemReport']
  busy: boolean
  save: (v: Partial<S['ReportPreferences']>) => Promise<void>
}

// Only use addresses which the backend just verified, never an edited URL.
export function Fleet({ data, busy, save }: Props) {
  const { t, lang } = usePrefs()
  const { servers } = data.preferences
  const states = useApi<S['ServerState'][]>(servers.length ? '/system/fleet' : null)
  const [name, setName] = useState('')
  const [address, setAddress] = useState('')
  const [fingerprint, setFingerprint] = useState('')
  const [editing, setEditing] = useState(-1)
  const [checking, setChecking] = useState(false)
  const links = [
    ['/', t('Start', 'Home')], ['/apps?view=installed', 'Apps'], ['/backup', t('Sicherung', 'Backup')],
    ['/system?tab=update', 'Updates'], ['/system?tab=reports', t('Bericht', 'Report')],
  ]
  return (
    <div className="space-y-4">
      <Card title={t('Meine oraOS-Server', 'My oraOS servers')} actions={servers.length > 0 &&
        <Button size="sm" icon="refresh" busy={checking || states.loading} onClick={async () => {
          setChecking(true)
          try { await states.reload() } finally { setChecking(false) }
        }}>{t('Status prüfen', 'Check status')}</Button>}>
        <p className="text-sm">{t('Die Zentrale liest Version und Laufzeit über HTTPS. Für Änderungen öffnest du den jeweiligen Server und meldest dich dort an.', 'The hub reads versions and uptime over HTTPS. To make changes, open the relevant server and sign in there.')}</p>
        {states.error && <Alert tone="crit">{states.error}</Alert>}
        <ul className="divide-y divide-stone-500/20">
          {servers.map((v, i) => {
            const status = !states.error && !checking ? states.data?.find((x) => x.address === v.address) : undefined
            return (
              <li key={v.address} className="space-y-2 py-4">
                <div className="flex flex-wrap items-center gap-2">
                  <strong>{v.name}</strong> <span className="text-sm">{v.address}</span>
                  {status?.state === 'online' ? <Badge tone="ok">Online · {status.version} · {duration(status.uptime, lang)}</Badge> :
                    status?.state === 'certificate' ? <Badge tone="crit">{t('Zertifikat prüfen', 'Check certificate')}</Badge> :
                    status ? <Badge tone="warn">{t('Nicht erreichbar', 'Unavailable')}</Badge> : (checking || states.loading) && '…'}
                </div>
                {status?.state === 'online' && <nav aria-label={v.name} className="flex flex-wrap gap-3 text-sm">
                  {links.map(([path, label]) => (
                    <a className="font-medium text-brand-700 underline dark:text-brand-300" key={path} href={'https://' + status.address + path} target="_blank" rel="noopener noreferrer">{label} ↗</a>
                  ))}
                </nav>}
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" disabled={busy} onClick={() => {
                    setEditing(i)
                    setName(v.name)
                    setAddress(v.address)
                    setFingerprint(v.fingerprint)
                  }}>{t('Bearbeiten', 'Edit')}</Button>
                  <Button size="sm" variant="ghost" disabled={busy} onClick={() => void save({ servers: servers.filter((_, n) => n !== i) })}>
                    {t('Aus Liste entfernen', 'Remove from list')}
                  </Button>
                </div>
              </li>
            )
          })}
        </ul>
      </Card>
      <Card title={editing < 0 ? t('Server hinzufügen', 'Add server') : t('Eintrag bearbeiten', 'Edit server')}>
        <form className="space-y-4" onSubmit={(e) => {
          e.preventDefault()
          const item = { name: name.trim(), address: address.trim(), fingerprint: fingerprint.trim().toUpperCase() }
          void save({ servers: editing < 0 ? [...servers, item] : servers.map((x, i) => i === editing ? item : x) })
        }}>
          <div className="grid gap-3 sm:grid-cols-2">
            <TextField required maxLength={48} label={t('Anzeigename', 'Display name')} value={name} onChange={(e) => setName(e.target.value)} />
            <TextField required label={t('Private IP mit HTTPS-Port', 'Private IP and HTTPS port')} value={address} placeholder="192.168.1.20:443" onChange={(e) => setAddress(e.target.value)} />
          </div>
          <TextField required label={t('Bestätigter TLS-Fingerabdruck (SHA-256)', 'Verified TLS fingerprint (SHA-256)')} value={fingerprint} onChange={(e) => setFingerprint(e.target.value)}
            hint={t('Kopiere den Fingerabdruck direkt vom anderen Gerät unter System → Berichte → Server. Prüfe bei Änderungen zuerst das neue Zertifikat.', 'Copy the fingerprint directly from the other device under System → Reports → Servers. Verify any certificate change first.')} />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" busy={busy} disabled={editing < 0 && servers.length >= 12}>{t('Eintrag speichern', 'Save entry')}</Button>
            {editing >= 0 && <Button onClick={() => { setEditing(-1); setName(''); setAddress(''); setFingerprint('') }}>{t('Abbrechen', 'Cancel')}</Button>}
          </div>
        </form>
      </Card>
      <Card title={t('Fingerabdruck dieses Servers', 'This server’s fingerprint')}>
        {data.fingerprint ? <CopyText text={data.fingerprint} /> : <p>{t('Kein TLS-Zertifikat verfügbar.', 'No TLS certificate available.')}</p>}
      </Card>
    </div>
  )
}
