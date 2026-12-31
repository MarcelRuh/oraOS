// Linux-RAID mit ext4 unter „Speicher“: Stand der Verbünde und Einrichten auf leeren Laufwerken.
import { useId, useState } from 'react'
import type { S } from '../api/client'
import { bytes, percent } from '../lib/format'
import { usePrefs } from '../lib/prefs'
import { countProblem, freeRaidName, RAID_LEVELS, raidCapacity, raidLevelLabel, raidNameProblem, raidState, raidSync, type RaidArray, type RaidLevel } from '../lib/raidStorage'
import { diskLabel } from '../pages/Disks'
import { Icon } from './icons'
import { DiskReview } from './PoolWizard'
import { Capacity, FolderLink, SetupCard } from './StorageOverview'
import { Alert, Badge, Button, cx, Modal, TextField } from './ui'

const muted = 'text-stone-600 dark:text-stone-400'

export function RaidArrayCard({ array, root }: { array: RaidArray; root?: S['FileRoot'] }) {
  const { t, lang } = usePrefs()
  const { name, state, members, totalBytes: size, availableBytes: free, syncPercent, syncAction, syncBytesPerSecond } = array
  const badge = raidState(array, t)
  const sync = raidSync(syncAction, t)
  const speed = syncBytesPerSecond && syncBytesPerSecond > 0 ? `${bytes(syncBytesPerSecond, lang)}/s` : ''
  const initialSync = state === 'syncing' && (!syncAction || syncAction === 'resync' || syncAction === 'recover')
  const online = state !== 'offline'
  const progress = syncPercent === undefined ? '' : percent(syncPercent, lang)
  return (
    <section className="ora-panel @container space-y-3 rounded-lg px-4 py-3">
      <div className="grid grid-cols-[1fr_auto] items-center gap-x-2 gap-y-1 @lg:grid-cols-[35%_1fr_auto] @2xl:gap-x-5">
        <div className="min-w-0">
          <h3 className="flex flex-wrap items-center gap-2 text-sm font-semibold">
            <Icon name="server" className="size-5 shrink-0 text-ora-purple dark:text-[#a98bff]" />
            <span className="wrap-anywhere">{name}</span>
            <Badge tone={badge.tone}>{badge.text}</Badge>
          </h3>
          <p className={cx('mt-0.5 text-xs', muted)}>{raidLevelLabel(array.level)} · ext4 · {t(`${members.length} Laufwerke`, `${members.length} drives`)}</p>
        </div>
        {online && size > 0 && <div className="col-start-1 @lg:col-start-2 @lg:row-start-1"><Capacity space={{ size, free, used: size - free }} /></div>}
        {online && root && <div className="col-start-2 row-span-2 row-start-1 @lg:col-start-3 @lg:row-span-1"><FolderLink root={root} /></div>}
      </div>
      {online && (state === 'syncing' || syncAction || progress) && (
        <div className="space-y-1.5 text-sm">
          {/* Kein <Bar>: Der färbt hohe Werte als Warnung. */}
          {progress && <progress className="bar" value={syncPercent} max={100} aria-label={`${sync.running} · ${name}`} />}
          <p className={muted}>
            <span className="font-medium tabular-nums">{[sync.running, progress, speed].filter(Boolean).join(' · ')}.</span>
            {initialSync && t(' Der Speicher ist schon nutzbar. Bis zum Abschluss kann der Schutz eingeschränkt sein.', ' The storage is already usable. Protection may be reduced until the operation finishes.')}
          </p>
        </div>
      )}
      {state === 'degraded' && (
        <Alert tone="warn" title={t('Ein Laufwerk fehlt oder ist ausgefallen', 'A drive is missing or has failed')}>
          {t('Der Speicher läuft weiter, ist aber schlechter geschützt. Sichere jetzt deine Daten und prüfe Kabel und Laufwerke. Austauschen kann oraOS Laufwerke im Linux-RAID noch nicht.', 'The storage keeps running, but with less protection. Back up your data now and check cables and drives. oraOS cannot replace drives in Linux RAID yet.')}
        </Alert>
      )}
      {!online && (
        <Alert tone="crit" title={t('Der Speicher ist gerade nicht erreichbar', 'The storage is currently unavailable')}>
          {t('Prüfe, ob alle Laufwerke angeschlossen sind, und starte oraOS neu. Formatiere sie nicht neu, sonst gehen die Daten verloren.', 'Check that all drives are connected, then restart oraOS. Do not reformat them, or the data will be lost.')}
        </Alert>
      )}
    </section>
  )
}

/** disks: leere, freie Laufwerke. undefined, solange die Liste fehlt oder gesperrt ist, dann ohne Begründung. */
export function RaidSetupCard({ disks, onSetup }: { disks: S['Disk'][] | undefined; onSetup: () => void }) {
  const { t } = usePrefs()
  const enough = !!disks && disks.length >= 2
  return (
    <SetupCard icon="server" title={t('Linux-RAID mit ext4', 'Linux RAID with ext4')}
      action={<Button size="sm" icon="plus" onClick={onSetup} disabled={!enough}>{t('RAID anlegen', 'Create RAID')}</Button>}>
      <p>{t('Klassischer Verbund mit Ausfallschutz, als Alternative zu ZFS. Ohne Sicherungspunkte und ohne Prüfsummen gegen stille Datenfehler.', 'Classic array with redundancy, as an alternative to ZFS. No restore points and no checksums against silent data errors.')}</p>
      {disks && !enough && <p>{t('Dafür brauchst du mindestens zwei leere Laufwerke.', 'This needs at least two empty drives.')}</p>}
    </SetupCard>
  )
}

const diskKey = (disks: S['Disk'][]) => JSON.stringify(disks.map((d) => [d.byId, d.serial, d.wwn, d.sizeBytes]))

export function RaidSetupModal({ disks, taken, busy, error, onClose, onPlan }: {
  disks: S['Disk'][]
  taken: string[]
  busy: boolean
  error: string
  onClose: () => void
  onPlan: (name: string, level: RaidLevel, disks: S['Disk'][]) => Promise<void>
}) {
  const { t, lang } = usePrefs()
  const form = useId()
  const status = useId()
  const [level, setLevel] = useState<RaidLevel>('raid1')
  const [picked, setPicked] = useState<string[]>([])
  const [name, setName] = useState(() => freeRaidName(taken))
  // Geprüft werden genau diese Laufwerke. Ändert sich eines, geht es zurück zur Auswahl.
  const [review, setReview] = useState('')
  const [changed, setChanged] = useState(false)
  const chosen = disks.filter((d) => picked.includes(d.byId))
  const clean = name.trim()
  const nameError = raidNameProblem(clean, taken, t)
  const countError = countProblem(level, chosen.length, t)
  const ready = !nameError && !countError
  if (chosen.length < picked.length) {
    setPicked(chosen.map((d) => d.byId))
    setChanged(true)
  }
  if (review && (!ready || review !== diskKey(chosen))) {
    setReview('')
    setChanged(true)
  }
  const sizes = chosen.map((d) => d.sizeBytes)
  const usable = bytes(raidCapacity(level, sizes), lang)
  const title = t('Linux-RAID anlegen', 'Create Linux RAID')
  if (review && ready) return (
    <DiskReview
      key={review} title={title} disks={chosen} busy={busy} error={error}
      step={t('Schritt 2 von 2 · SMART-Zustand', 'Step 2 of 2 · SMART health')}
      summary={t(`„${clean}“ · ${raidLevelLabel(level)} mit ext4, etwa ${usable} nutzbar`, `“${clean}” · ${raidLevelLabel(level)} with ext4, about ${usable} usable`)}
      onBack={() => setReview('')} onClose={onClose} onPreview={() => void onPlan(clean, level, chosen)}
    />
  )
  const about: Record<RaidLevel, string> = {
    raid1: t('Derselbe Inhalt auf genau 2 Laufwerken. Eines darf ausfallen.', 'The same content on exactly 2 drives. One may fail.'),
    raid5: t('Ab 3 Laufwerken. Eines darf ausfallen.', '3 or more drives. One may fail.'),
    raid6: t('Ab 4 Laufwerken. Zwei dürfen ausfallen.', '4 or more drives. Two may fail.'),
    raid10: t('Gerade Zahl ab 4 Laufwerken, schnell. Eines je Spiegelpaar darf ausfallen.', 'Even number of 4 or more drives, fast. One per mirrored pair may fail.'),
  }
  const option = (on: boolean, off = false) => cx('flex min-h-11 items-center gap-3 rounded-xl px-3 py-2 ring-1',
    off ? 'cursor-not-allowed opacity-60' : 'cursor-pointer',
    on ? 'bg-brand-50 ring-brand-500 dark:bg-brand-950/40' : cx('ring-stone-200 dark:ring-stone-800', !off && 'hover:bg-stone-50 dark:hover:bg-stone-800/50'))
  const toggle = (byId: string, on: boolean) => {
    setChanged(false)
    setPicked(on ? [...picked, byId] : picked.filter((id) => id !== byId))
  }
  return (
    <Modal
      open wide title={title} onClose={onClose}
      footer={<>
        <Button onClick={onClose}>{t('Abbrechen', 'Cancel')}</Button>
        <Button type="submit" form={form} variant="primary" disabled={!ready}>{t('Weiter', 'Next')}</Button>
      </>}
    >
      <form id={form} className="space-y-4" onSubmit={(event) => { event.preventDefault(); if (ready) { setChanged(false); setReview(diskKey(chosen)) } }}>
        <div>
          <h3 tabIndex={-1} data-autofocus className="font-semibold">{t('Schritt 1 von 2 · Aufbau, Laufwerke und Name', 'Step 1 of 2 · Layout, drives and name')}</h3>
          <p className={cx('text-sm', muted)}>{t('Die Laufwerke werden mit ext4 formatiert, der Speicher erscheint danach in „Dateien“. Für die meisten bleibt ZFS die bessere Wahl: mit Sicherungspunkten, Prüfsummen, Erweitern und Laufwerkstausch in oraOS.', 'The drives are formatted with ext4 and the storage then appears in “Files”. For most people ZFS remains the better choice: with restore points, checksums, expansion and drive replacement in oraOS.')}</p>
        </div>
        {changed && <Alert tone="warn">{t('Die Laufwerke haben sich geändert. Prüfe deine Auswahl.', 'The drives have changed. Check your selection.')}</Alert>}
        <fieldset className="space-y-2">
          <legend className="mb-2 text-sm font-medium">{t('Aufbau', 'Layout')}</legend>
          {RAID_LEVELS.map(({ level: l, min }) => (
            <label key={l} className={option(l === level, disks.length < min)}>
              <input type="radio" name="raid-level" className="size-4 shrink-0 accent-brand-600" value={l} checked={l === level} disabled={disks.length < min} onChange={() => setLevel(l)} />
              <span className="min-w-0 flex-1">
                <span className="block font-medium">{raidLevelLabel(l)}</span>
                <span className={cx('block text-xs', muted)}>{about[l]}</span>
              </span>
            </label>
          ))}
        </fieldset>
        <fieldset className="space-y-2" aria-describedby={status}>
          <legend className="mb-2 text-sm font-medium">{t('Leere Laufwerke', 'Empty drives')}</legend>
          {disks.length === 0 && <Alert tone="info">{t('Kein leeres Laufwerk vorhanden.', 'No empty drive available.')}</Alert>}
          {disks.map((d) => (
            <label key={d.byId} className={option(chosen.includes(d))}>
              <input type="checkbox" className="size-4 shrink-0 accent-brand-600" value={d.byId} checked={chosen.includes(d)} onChange={(event) => toggle(d.byId, event.target.checked)} />
              <span className="min-w-0 flex-1 wrap-anywhere">
                <span className="block font-medium">{diskLabel(d, lang)}</span>
                <span className={cx('block text-xs', muted)}>{t('Seriennr.', 'Serial')} <span className="font-mono">{d.serial}</span></span>
              </span>
            </label>
          ))}
          <div id={status} role="status" className="text-sm">
            <p className={countError ? muted : 'font-medium'}>
              {t(`${chosen.length} ausgewählt. `, `${chosen.length} selected. `)}
              {countError || t(`Etwa ${usable} nutzbar.`, `About ${usable} usable.`)}
            </p>
            {!countError && Math.min(...sizes) < Math.max(...sizes) && <p className={muted}>{t('Die Laufwerke sind verschieden groß. Jedes zählt nur so viel wie das kleinste.', 'The drives differ in size. Each counts only as much as the smallest one.')}</p>}
          </div>
        </fieldset>
        <TextField label={t('Name', 'Name')} hint={t('So heißt der Speicher in „Dateien“ und auf der Startseite.', 'This is what the storage is called in “Files” and on the home page.')}
          error={nameError} value={name} maxLength={64} autoComplete="off" autoCapitalize="none" spellCheck={false} onChange={(event) => setName(event.target.value)} />
        <Alert tone="info">{t('RAID ersetzt keine Sicherung. Gelöschte oder beschädigte Dateien holt es nicht zurück.', 'RAID is not a backup. It does not bring back deleted or damaged files.')}</Alert>
      </form>
    </Modal>
  )
}
