// LXC-Teil des Reiters „Sicherungen“: wiederherstellen als neuer Container oder löschen.
import { useState } from 'react'
import { Button, Empty } from '../../components/ui'
import { bytes, dateTime } from '../../lib/format'
import { usePrefs } from '../../lib/prefs'
import { ConfirmLxc } from './ConfirmLxc'
import { LxcIcon } from './LxcIcon'
import { LxcStatus } from './LxcPanel'
import { NameDialog } from './NameDialog'
import { PanelHead } from './PanelHead'
import { type Backup, freeName } from './types'
import type { Lxc } from './useLxc'

export function LxcBackups({ lxc }: { lxc: Lxc }) {
  const { t, lang } = usePrefs()
  const { list } = lxc
  const [asking, setAsking] = useState<{ kind: 'restore' | 'delete'; backup: Backup } | null>(null)
  const names = list?.containers.map((c) => c.name) ?? []
  const backups = [...(list?.backups ?? [])].sort((a, b) => Date.parse(b.created) - Date.parse(a.created))
  const close = () => setAsking(null)

  return (
    <section aria-label={t('LXC-Sicherungen', 'LXC backups')}>
      <PanelHead
        title={t('LXC-Container', 'LXC containers')}
        subtitle={t('Unverschlüsselt auf der Systemplatte dieses Geräts. Sie schützen nicht, wenn diese Platte ausfällt.', 'Unencrypted on this device’s system disk. They do not protect you if that disk fails.')}
      />
      <div className="space-y-4">
        <LxcStatus lxc={lxc} />
        {backups.length > 0 ? (
          <ul aria-label={t('LXC-Sicherungen', 'LXC backups')} className="ora-panel divide-y divide-stone-200 rounded-lg dark:divide-ora-purple/15">
            {backups.map((backup) => {
              const when = dateTime(backup.created, lang)
              return (
                <li key={backup.id} className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center">
                  <div className="flex min-w-0 flex-1 items-center gap-3">
                    <LxcIcon template={list?.containers.find((c) => c.name === backup.name)?.template ?? ''} />
                    <div className="min-w-0">
                      <p className="font-medium break-words">{backup.name}</p>
                      <p className="text-sm text-stone-600 tabular-nums dark:text-stone-400">
                        {when} · {bytes(backup.size, lang)}
                      </p>
                    </div>
                  </div>
                  <div role="group" aria-label={t(`Aktionen für ${backup.name}, ${when}`, `Actions for ${backup.name}, ${when}`)} className="flex flex-wrap gap-2">
                    <Button size="sm" icon="undo" disabled={lxc.busy || !list?.available} onClick={() => setAsking({ kind: 'restore', backup })}>
                      {t('Wiederherstellen', 'Restore')}
                    </Button>
                    <Button size="sm" variant="ghost" icon="trash" disabled={lxc.busy || !list?.available} onClick={() => setAsking({ kind: 'delete', backup })}>
                      {t('Löschen', 'Delete')}
                    </Button>
                  </div>
                </li>
              )
            })}
          </ul>
        ) : list ? (
          <Empty icon="backup" title={t('Noch keine LXC-Sicherungen', 'No LXC backups yet')}>
            {t('Im Reiter „LXC-Container“ sicherst du einen Container mit „Sichern“. Beim Bearbeiten lässt sich „Jede Nacht sichern“ einschalten.', 'In the “LXC containers” tab, “Back up” saves a container. When editing, you can turn on “Back up every night”.')}
          </Empty>
        ) : null}
      </div>
      {asking?.kind === 'restore' && (
        <NameDialog
          title={t(`Sicherung von „${asking.backup.name}“ wiederherstellen`, `Restore the backup of “${asking.backup.name}”`)}
          label={t('Name des neuen Containers', 'Name of the new container')}
          hint={t('Es entsteht ein neuer Container. Bestehende bleiben unverändert.', 'This creates a new container. Existing ones stay unchanged.')}
          action={t('Wiederherstellen', 'Restore')}
          initial={freeName(asking.backup.name, names)}
          taken={names}
          build={(target) => ({ action: 'restore', name: asking.backup.id, target })}
          lxc={lxc}
          onClose={close}
        >
          <p className="text-sm text-stone-600 dark:text-stone-400">{t(`Stand vom ${dateTime(asking.backup.created, lang)}`, `State from ${dateTime(asking.backup.created, lang)}`)}</p>
          <p className="text-sm text-stone-600 dark:text-stone-400">{t('Eine feste IP im Heimnetz wird nicht übernommen. Der neue Container nutzt dann das private Netz. Unter „Bearbeiten“ gibst du ihm eine freie Adresse.', 'A fixed IP on the home network is not carried over. The new container then joins the private network. Use “Edit” to give it a free address.')}</p>
        </NameDialog>
      )}
      {asking?.kind === 'delete' && (
        <ConfirmLxc body={{ action: 'delete-backup', name: asking.backup.id }} label={asking.backup.name} detail={`${dateTime(asking.backup.created, lang)} · ${bytes(asking.backup.size, lang)}`} lxc={lxc} onClose={close} />
      )}
    </section>
  )
}
