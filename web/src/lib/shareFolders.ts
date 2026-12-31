// Ziele von Netzlaufwerken: ein beliebiger Ordner aus „Dateien“ (RAID,
// Einzellaufwerk, ZFS-Pool) oder ein ganzes ZFS-Dataset.
import type { S } from '../api/client'
import { rootFor, type Root } from './fileRoots'

export type SharedFolder = S['Share']
export type ShareTarget = { mode: 'folder' | 'dataset'; folder: string; dataset: string }

const trim = (p: string) => (p.length > 1 ? p.replace(/\/+$/, '') : p)
const shareable = (r: Root) => r.kind === 'raid' || r.kind === 'single' || r.kind === 'pool'

// shareRoots: Speicher, deren Ordner sich freigeben lassen. System, USB und der
// alte App-Datenordner gehören nicht dazu.
export const shareRoots = (roots: Root[]) => roots.filter(shareable)

// shareRootFor: der Speicher zu einem Pfad, sofern dort Freigaben erlaubt sind.
export function shareRootFor(path: string, roots: Root[]): Root | undefined {
  const root = rootFor(path, roots)
  return root && shareable(root) ? root : undefined
}

// canShare: Ordner auf einem erlaubten Speicher, aber nie der ganze Speicher.
export function canShare(path: string, roots: Root[]): boolean {
  const root = shareRootFor(path, roots)
  return !!root && trim(path) !== trim(root.path) && !path.split('/').includes('lost+found')
}

// targetOf: Ziel einer Freigabe. folderPath gilt vorrangig, auch wenn der
// Speicher gerade fehlt und path deshalb leer ist.
export function targetOf(share: SharedFolder | null): ShareTarget {
  const folder = share?.folderPath ?? ''
  return { mode: folder || !share?.dataset ? 'folder' : 'dataset', folder, dataset: folder ? '' : (share?.dataset ?? '') }
}

// targetInput: Angaben zum Ziel für den Server. Das leere folderPath löst beim
// Wechsel auf ein Dataset den bisherigen Ordner ausdrücklich ab.
export function targetInput(target: ShareTarget, before: SharedFolder | null): { dataset: string; folderPath?: string } {
  if (target.mode === 'folder') return { dataset: '', folderPath: target.folder }
  return before?.folderPath ? { dataset: target.dataset, folderPath: '' } : { dataset: target.dataset }
}

const letters: Record<string, string> = { ä: 'ae', ö: 'oe', ü: 'ue', Ä: 'Ae', Ö: 'Oe', Ü: 'Ue', ß: 'ss' }

// suggestName: Ordnername als Name im Netzwerk. Dort sind nur einfache Buchstaben,
// Ziffern, Leerzeichen, - und _ erlaubt, der Ordner selbst darf anders heißen.
export function suggestName(path: string): string {
  return (trim(path).split('/').pop() ?? '')
    .normalize('NFC')
    .replace(/[äöüÄÖÜß]/g, (c) => letters[c])
    .normalize('NFD')
    .replace(/\p{M}/gu, '')
    .replace(/[^A-Za-z0-9 _-]+/g, '-')
    .replace(/^[^A-Za-z0-9]+/, '')
    .slice(0, 48)
    .replace(/[ -]+$/, '')
}
