// Bereits verschlüsselte USB-Platten öffnen und sperren. Der Schlüssel lebt nur im offenen Dialog.
import { useState } from 'react'
import { api, errorText } from '../api/client'
import { Alert, Badge, Button, Card, ErrorText, Loading, Modal, TextField } from '../components/ui'
import { usePrefs } from '../lib/prefs'
import { useApi } from '../lib/useApi'

const detail = 'text-xs text-stone-600 dark:text-stone-400'
type Disk = { id: string; name: string; open: boolean }

export function DriveKeys({ changed }: { changed: () => void }) {
  const { t } = usePrefs()
  const { data, error, loading, reload } = useApi<{ available: boolean; disks: Disk[] }>('/file-sync/luks')
  const [asking, ask] = useState<Disk>()
  const [busy, setBusy] = useState('')
  const [failed, fail] = useState('')
  const refresh = () => { void reload(); changed() }
  const lock = async (disk: Disk) => {
    setBusy(disk.id)
    fail('')
    try { await api.post('/file-sync/luks', { id: disk.id, action: 'lock' }); refresh() }
    catch (e) { fail(errorText(e)) }
    finally { setBusy('') }
  }
  return <Card title={t('Verschlüsselte Platten', 'Encrypted drives')}>
    <div className="space-y-3 text-sm wrap-anywhere">
      <p>{t('Öffnet und sperrt USB-Platten, die schon mit LUKS2 verschlüsselt sind und ext4 verwenden. oraOS formatiert keine Platte.', 'Unlocks and locks USB drives that are already encrypted with LUKS2 and use ext4. oraOS never formats a drive.')}</p>
      {loading && !data && <Loading />}
      {error && <ErrorText error={error} />}
      {failed && <ErrorText error={failed} />}
      {data && !data.available && <Alert tone="info">{t('Auf diesem Server ist die Verschlüsselung (cryptsetup) nicht verfügbar.', 'Encryption (cryptsetup) is not available on this server.')}</Alert>}
      {data?.available && !data.disks.length && <p>{t('Keine verschlüsselte USB-Platte angeschlossen.', 'No encrypted USB drive connected.')}</p>}
      {data?.available && !!data.disks.length && <ul className="divide-y divide-stone-400/30">{data.disks.map(disk => <li key={disk.id} className="flex flex-wrap items-center justify-between gap-2 py-2">
        <span className="flex min-w-0 flex-wrap items-center gap-2"><strong>{disk.name}</strong><Badge tone={disk.open ? 'ok' : 'neutral'}>{disk.open ? t('Geöffnet', 'Unlocked') : t('Gesperrt', 'Locked')}</Badge></span>
        <Button icon={disk.open ? 'lock' : 'key'} busy={busy === disk.id} disabled={!!busy} aria-label={`${disk.open ? t('Sperren', 'Lock') : t('Öffnen', 'Unlock')}: ${disk.name}`}
          onClick={() => { fail(''); if (disk.open) void lock(disk); else ask(disk) }}>{disk.open ? t('Sperren', 'Lock') : t('Öffnen', 'Unlock')}</Button>
      </li>)}</ul>}
      <p className={detail}>{t('Passwort und Wiederherstellungsschlüssel getrennt von Platte und Server aufbewahren. Ohne sie sind die Daten verloren.', 'Keep the password and recovery key apart from the drive and the server. Without them the data is lost.')}</p>
      <Button icon="refresh" onClick={() => void reload()}>{t('Platten neu suchen', 'Look for drives again')}</Button>
    </div>
    {asking && <Unlock disk={asking} close={() => ask(undefined)} opened={() => { ask(undefined); refresh() }} />}
  </Card>
}

function Unlock({ disk, close, opened }: { disk: Disk; close: () => void; opened: () => void }) {
  const { t } = usePrefs()
  const [key, setKey] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, fail] = useState('')
  const unlock = async () => {
    if (!key || busy) return
    const body = { id: disk.id, action: 'unlock', key }
    // Sofort aus dem Feld nehmen: Auch nach einem Fehler bleibt nichts stehen.
    setKey('')
    setBusy(true)
    fail('')
    try { await api.post('/file-sync/luks', body); opened() }
    catch (e) { fail(errorText(e)) }
    finally { body.key = ''; setBusy(false) }
  }
  // Kein <form>: Browser bieten sonst an, den Schlüssel zu speichern.
  return <Modal open onClose={close} title={t('Platte öffnen', 'Unlock drive')} footer={<>
    <Button disabled={busy} onClick={close}>{t('Abbrechen', 'Cancel')}</Button>
    <Button variant="primary" busy={busy} disabled={!key} onClick={() => void unlock()}>{t('Öffnen', 'Unlock')}</Button>
  </>}>
    <div className="space-y-3 text-sm wrap-anywhere">
      <p><strong>{disk.name}</strong></p>
      <TextField type="password" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={1024} autoFocus disabled={busy} value={key}
        label={t('Passwort oder Wiederherstellungsschlüssel', 'Password or recovery key')} error={error || undefined}
        hint={t('Wird nur zum Öffnen verwendet und nicht gespeichert.', 'Used only to unlock the drive and never stored.')}
        onChange={e => setKey(e.target.value)} onKeyDown={e => { if (e.key === 'Enter' && !e.nativeEvent.isComposing) { e.preventDefault(); void unlock() } }} />
    </div>
  </Modal>
}
