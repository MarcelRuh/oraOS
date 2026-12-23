// Suche im Startmenü: Suchleiste, Reihenfolge der Treffer und der Schnellzugriff
// auf einzelne Reiter und Karten („Updates“, „Passkeys“, „Einstellungen sichern“ …).
// Alles läuft im Browser, ohne zusätzliche Anfragen an orad.
import type { KeyboardEvent, MouseEvent, RefObject } from 'react'
import { sysKey, type DockEntry } from '../lib/dock'
import { usePrefs } from '../lib/prefs'
import { Link } from '../lib/router'
import { Icon, type IconName } from './icons'
import { cx } from './ui'

type Text = [de: string, en: string]
type T = (de: string, en: string) => string

// Ein Ziel innerhalb eines Programms. tab und card sind die sichtbaren Namen von
// Reiter und Karte auf der Seite: Die Reiter haben keine eigene Adresse, deshalb
// sucht reveal() sie nach dem Öffnen über ihren Namen. Wer dort etwas umbenennt,
// ändert es auch hier (build/qa40-nav prüft jedes Ziel in beiden Sprachen).
type Target = {
  app: string
  icon: IconName
  label: Text
  words: string
  view?: string
  tab?: Text
  card?: Text
  // Karte fehlt, sobald oraOS als App installiert ist – dann auch der Treffer.
  install?: boolean
}

const targets: Target[] = [
  { app: '/system', icon: 'edit', label: ['Gerätename und Zeitzone', 'Device name and time zone'], words: 'hostname uhrzeit uhr clock', tab: ['Gerät', 'Device'], card: ['Einstellungen', 'Settings'] },
  { app: '/system', icon: 'network', label: ['Netzwerk', 'Network'], words: 'ip adresse address dns gateway router lan ethernet https zertifikat certificate weboberfläche web', tab: ['Netzwerk', 'Network'] },
  { app: '/system', icon: 'download', label: ['Updates von oraOS', 'oraOS updates'], words: 'aktualisieren aktualisierung upgrade version neu new', tab: ['Updates', 'Updates'] },
  { app: '/system', icon: 'shield', label: ['Automatische Updates', 'Automatic updates'], words: 'aktualisierung zeitplan schedule', tab: ['Updates', 'Updates'], card: ['Automatische Updates', 'Automatic updates'] },
  { app: '/system', icon: 'power', label: ['Energie', 'Energy'], words: 'strom sparen power saving zeitgesteuert zeitplan schedule wake on lan wol ruhezustand standby festplatten disks', tab: ['Energie', 'Energy'] },
  { app: '/system', icon: 'check', label: ['Diagnose', 'Diagnostics'], words: 'dienste services fehler errors prüfen check problem hilfe help support', tab: ['Diagnose', 'Diagnostics'] },
  { app: '/system', icon: 'log', label: ['Protokoll', 'Log'], words: 'audit verlauf history ereignisse events', tab: ['Protokoll', 'Log'] },
  { app: '/system', icon: 'info', label: ['Über oraOS', 'About oraOS'], words: 'version lizenz license datenschutz privacy', tab: ['Über', 'About'] },
  { app: '/me', icon: 'shield', label: ['Passkeys', 'Passkeys'], words: 'anmelden sign in login fingerabdruck fingerprint face gesicht sicherheitsschlüssel security key webauthn fido', card: ['Passkeys', 'Passkeys'] },
  { app: '/me', icon: 'key', label: ['Passwort ändern', 'Change password'], words: 'kennwort anmelden login', card: ['Passwort ändern', 'Change password'] },
  { app: '/me', icon: 'monitor', label: ['Sprache und Darstellung', 'Language and appearance'], words: 'farbschema theme design dunkel dark hell light modus mode deutsch englisch english german', card: ['Darstellung', 'Appearance'] },
  { app: '/me', icon: 'download', label: ['oraOS als App', 'oraOS as an app'], words: 'installieren install web app webapp pwa startbildschirm home bildschirm screen handy phone', card: ['oraOS als App', 'oraOS as an app'], install: true },
  { app: '/backup', icon: 'apps', label: ['Apps sichern', 'Back up apps'], words: 'sicherung backup app daten data', tab: ['App-Daten', 'App data'] },
  { app: '/backup', icon: 'vm', label: ['VMs sichern', 'Back up VMs'], words: 'sicherung backup virtuelle maschinen virtual machines', tab: ['VMs', 'VMs'] },
  { app: '/backup', icon: 'folder', label: ['Ordner sichern', 'Back up folders'], words: 'sicherung backup dateien files usb wiederherstellen restore', tab: ['Ordner', 'Folders'] },
  { app: '/backup', icon: 'refresh', label: ['Serverumzug', 'Migration'], words: 'umziehen move neuer server new neues gerät device', tab: ['Serverumzug', 'Migration'] },
  { app: '/backup', icon: 'lock', label: ['Sicherungen schützen', 'Protect backups'], words: 'schutz verschlüsselung encryption schlüssel key prüfung check', tab: ['Schutz', 'Protection'] },
  { app: '/backup', icon: 'download', label: ['Einstellungen sichern', 'Back up settings'], words: 'sicherung backup export konfiguration configuration', tab: ['Einstellungen', 'Settings'], card: ['Einstellungen sichern', 'Back up settings'] },
  { app: '/backup', icon: 'undo', label: ['Einstellungen wiederherstellen', 'Restore settings'], words: 'sicherung backup import zurückspielen konfiguration configuration', tab: ['Einstellungen', 'Settings'], card: ['Sicherung wiederherstellen', 'Restore backup'] },
  { app: '/vms', icon: 'vm', label: ['Virtuelle Maschinen', 'Virtual machines'], words: 'vm vms windows linux qemu kvm betriebssystem operating system', tab: ['VMs', 'VMs'] },
  { app: '/vms', icon: 'terminal', label: ['LXC-Container', 'LXC containers'], words: 'lxc container linux incus debian ubuntu alpine fedora vorlage template', tab: ['LXC-Container', 'LXC containers'] },
  { app: '/vms', icon: 'backup', label: ['VM- und LXC-Sicherungen', 'VM and LXC backups'], words: 'sicherung backup wiederherstellen restore container virtuelle maschinen', tab: ['Sicherungen', 'Backups'] },
  { app: '/storage', icon: 'folder', label: ['Ordner verwalten', 'Manage folders'], words: 'anlegen create folder', tab: ['Ordner', 'Folders'] },
  { app: '/storage', icon: 'backup', label: ['Sicherungspunkte', 'Restore points'], words: 'snapshots wiederherstellen zurückholen restore', tab: ['Sicherungspunkte', 'Restore points'] },
  { app: '/storage', icon: 'refresh', label: ['Automatische Prüfungen', 'Automatic checks'], words: 'automatik automation zeitplan schedule scrub smart', tab: ['Automatik', 'Automation'] },
  { app: '/storage', icon: 'info', label: ['Speicherplatz analysieren', 'Analyse disk space'], words: 'analyse analysis analyze belegt voll full used größe size große large doppelte duplicates', tab: ['Analyse', 'Analysis'] },
  { app: '/storage', icon: 'disk', label: ['Externe Speicher', 'External storage'], words: 'usb stick festplatte drive cloud netzwerk network smb nfs webdav einbinden mount', tab: ['Externe Speicher', 'External storage'] },
  { app: '/notifications', icon: 'bell', label: ['Benachrichtigungswege', 'Notification channels'], words: 'telegram e mail email smtp ntfy push wege einrichten', tab: ['Wege', 'Channels'] },
  { app: '/notifications', icon: 'list', label: ['Letzte Meldungen', 'Recent messages'], words: 'warnungen warnings verlauf history hinweise alerts', tab: ['Letzte Meldungen', 'Recent messages'] },
  { app: '/accounts', icon: 'users', label: ['Gruppen', 'Groups'], words: 'rechte berechtigungen permissions rights', tab: ['Gruppen', 'Groups'] },
  { app: '/tasks', icon: 'cpu', label: ['Prozesse', 'Processes'], words: 'auslastung usage arbeitsspeicher ram memory beenden kill pid', tab: ['Prozesse', 'Processes'] },
  { app: '/tasks', icon: 'cpu', label: ['Auslastungsverlauf', 'Usage history'], words: 'verlauf auslastung usage cpu arbeitsspeicher ram memory', tab: ['Verlauf', 'History'] },
  { app: '/apps', icon: 'check', label: ['Installierte Apps', 'Installed apps'], words: 'programme programs verwalten manage', view: 'installed' },
  { app: '/apps', icon: 'download', label: ['App-Updates', 'App updates'], words: 'aktualisieren aktualisierung', view: 'updates' },
  { app: '/files', icon: 'trash', label: ['Papierkorb', 'Trash'], words: 'gelöscht deleted wiederherstellen restore', view: 'trash' },
]

/* ------------------------------------------------------------------- Treffer */

// Klein, ohne Akzente und Satzzeichen: „Über“ → „uber“, „App-Updates“ → „app updates“.
export function fold(s: string): string {
  return s
    .toLowerCase()
    .normalize('NFD')
    .replace(/\p{Diacritic}/gu, '')
    .replace(/ß/g, 'ss')
    .replace(/[^\p{L}\p{N}]+/gu, ' ')
    .trim()
}

const starts = (text: string, word: string) => (' ' + text).includes(' ' + word)

// rank sagt, wie gut ein Eintrag passt (kleiner = besser, Infinity = gar nicht).
// strict zählt Stichwörter nur ab Wortanfang, sonst träfe „in“ fast alles.
export function rank(needle: string, label: string, extra: string, strict = false): number {
  const words = needle.split(' ')
  const l = fold(label)
  const e = fold(extra)
  if (l.startsWith(needle)) return 0
  if (starts(l, needle)) return 1
  if ((!strict || needle.length > 2) && words.every((w) => l.includes(w))) return 2
  if (words.every((w) => starts(l, w) || starts(e, w))) return 3
  if (!strict && words.every((w) => l.includes(w) || e.includes(w))) return 4
  return Infinity
}

export type QuickHit = { id: string; icon: IconName; label: string; where: string; score: number; to?: string; run: () => void }
export type QuickAction = { icon: IconName; label: Text; words: string; where: string; run: () => void }

const MAX_QUICK = 6

// Nur Ziele in Programmen, die dieses Konto auch sieht (dock.all kennt nur diese).
export function quickHits(needle: string, t: T, all: Map<string, DockEntry>, actions: QuickAction[], installed: boolean): QuickHit[] {
  if (needle.length < 2) return []
  const hits: QuickHit[] = []
  for (const x of targets) {
    const app = all.get(sysKey(x.app))?.app
    if (!app || (x.install && installed)) continue
    const name = t(app.de, app.en)
    const score = rank(needle, t(...x.label), [x.words, ...x.label, app.de, app.en].join(' '), true)
    if (score === Infinity) continue
    const inside = x.tab ?? x.card
    hits.push({
      id: x.app + x.label[1],
      icon: x.icon,
      label: t(...x.label),
      where: inside ? `${name} › ${t(...inside)}` : name,
      score,
      to: x.view ? `${x.app}?view=${x.view}` : x.app,
      run: () => {
        if (inside) reveal(x.app, x.tab && t(...x.tab), x.card && t(...x.card))
      },
    })
  }
  for (const a of actions) {
    const score = rank(needle, t(...a.label), [a.words, ...a.label].join(' '), true)
    if (score < Infinity) hits.push({ id: a.label[1], icon: a.icon, label: t(...a.label), where: a.where, score, run: a.run })
  }
  // Ein Stichwort meint genau diese Funktion, die Beschreibung eines Programms
  // nur ungefähr: „Neustart“ zeigt deshalb zuerst den Neustart, dann System.
  for (const h of hits) if (h.score === 3) h.score = 2.5
  return hits.sort((a, b) => a.score - b.score).slice(0, MAX_QUICK)
}

/* -------------------------------------------------------- Reiter/Karte zeigen */

const takeOver = ['pointerdown', 'wheel', 'keydown'] as const
let stopReveal: (() => void) | undefined

// reveal wartet, bis das Fenster offen ist, wählt dort den Reiter und rollt zur
// Karte. Seiten laden ihre Daten nach, deshalb bleibt die Karte noch kurz im
// Blick. Sobald die Person selbst etwas tut, hört es auf.
export function reveal(app: string, tab?: string, card?: string) {
  stopReveal?.()
  const started = Date.now()
  let found = 0
  let tabDone = !tab
  const stop = () => {
    clearInterval(timer)
    for (const e of takeOver) window.removeEventListener(e, stop, true)
    stopReveal = undefined
  }
  const step = () => {
    const now = Date.now()
    if (location.pathname !== app || now - started > 8000 || (found && now - found > 1200)) return stop()
    const content = document.getElementById('content')
    if (!content || content.closest<HTMLElement>('[data-app]')?.dataset.app !== app) return
    if (!tabDone) {
      const list = content.querySelector('[role="tablist"]')
      // Hinter dem Namen kann noch eine Anzahl stehen („Gruppen 3“).
      const button = [...(list?.querySelectorAll<HTMLElement>('[role="tab"]') ?? [])].find((b) => b.firstChild?.textContent === tab)
      if (!button) return
      if (button.getAttribute('aria-selected') !== 'true') button.click()
      button.focus({ preventScroll: true })
      button.scrollIntoView({ block: 'nearest', inline: 'center' })
      tabDone = true
      if (!card) return stop()
      return
    }
    const head = [...content.querySelectorAll<HTMLElement>('h2')].find((h) => h.textContent?.trim() === card)
    if (!head) return
    if (!found) {
      found = now
      head.tabIndex = -1
      head.focus({ preventScroll: true })
    }
    content.scrollTop += head.getBoundingClientRect().top - content.getBoundingClientRect().top - 32
  }
  const timer = setInterval(step, 60)
  for (const e of takeOver) window.addEventListener(e, stop, true)
  stopReveal = stop
}

/* ------------------------------------------------------------------- Anzeige */

const barBtn = 'ora-press grid shrink-0 place-items-center rounded-md text-stone-600 hover:text-stone-900 dark:text-stone-300 dark:hover:text-white'

// Suchleiste. Auf dem Handy liegt sie unten beim Daumen, daneben „Schließen“ –
// dort, wo eben noch „Mehr“ war. Am Rechner reichen Esc und ein Klick daneben.
export function LauncherBar({ input, value, onChange, onEnter, onClose }: { input: RefObject<HTMLInputElement | null>; value: string; onChange: (v: string) => void; onEnter: () => boolean; onClose: () => void }) {
  const { t } = usePrefs()
  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.nativeEvent.isComposing) return
    if (e.key === 'Escape' && value) {
      // Erst die Suche leeren, beim nächsten Mal schließt Esc das Startmenü.
      e.preventDefault()
      onChange('')
    } else if (e.key === 'Enter' && onEnter()) e.preventDefault()
  }
  return (
    <div role="search" className="relative z-10 order-last flex w-full shrink-0 animate-window-in items-center gap-2 md:order-none md:max-w-xl md:pointer-coarse:sticky md:pointer-coarse:top-2">
      <div className="glass-strong flex h-14 min-w-0 flex-1 items-center rounded-lg pr-1.5 focus-within:shadow-[0_0_0_4px_rgb(255_0_110/0.15),0_0_30px_-6px_rgb(255_0_110/0.5)] focus-within:ring-2 focus-within:ring-brand-500">
        <label className="flex h-full min-w-0 flex-1 items-center gap-3 pl-4">
          <Icon name="search" className="size-5 shrink-0 text-brand-500 dark:text-brand-400" />
          <span className="sr-only">{t('Programme und Funktionen durchsuchen', 'Search programs and features')}</span>
          <input
            ref={input}
            type="search"
            value={value}
            onChange={(e) => onChange(e.target.value)}
            onKeyDown={onKey}
            placeholder={t('Suchen … z. B. „Updates“', 'Search … e.g. “Updates”')}
            className="h-full min-w-0 flex-1 bg-transparent text-base text-ellipsis outline-none focus-visible:shadow-none placeholder:text-stone-500 md:text-lg dark:placeholder:text-stone-400 [&::-webkit-search-cancel-button]:hidden"
            autoComplete="off"
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
            enterKeyHint="go"
          />
        </label>
        {value && (
          <button
            type="button"
            onClick={() => {
              onChange('')
              input.current?.focus()
            }}
            aria-label={t('Suche leeren', 'Clear search')}
            className={cx(barBtn, 'size-11')}
          >
            <Icon name="x" className="size-5" />
          </button>
        )}
        <kbd className="mx-2.5 hidden rounded-sm bg-stone-900/5 px-1.5 py-0.5 font-mono text-xs text-stone-500 ring-1 ring-stone-900/10 md:inline pointer-coarse:hidden dark:bg-white/[0.04] dark:text-stone-400 dark:ring-ora-purple/30">Esc</kbd>
      </div>
      <button type="button" onClick={onClose} className={cx(barBtn, 'glass-strong h-14 min-w-16 content-center gap-0.5 rounded-lg px-1.5 text-[11px] font-medium md:hidden md:pointer-coarse:grid')}>
        <Icon name="x" className="size-6" />
        {t('Schließen', 'Close')}
      </button>
    </div>
  )
}

export function QuickList({ hits, best, onPick }: { hits: QuickHit[]; best?: QuickHit; onPick: () => void }) {
  const { t } = usePrefs()
  return (
    <section>
      <h2 className="ora-kicker mb-2 px-3">{t('Einstellungen und Funktionen', 'Settings and features')}</h2>
      <ul className="grid gap-1 md:grid-cols-2">
        {hits.map((h) => {
          const cls = cx(
            'ora-press flex min-h-14 w-full items-center gap-3 rounded-lg px-3 py-2 text-left ring-1 select-none hover:bg-white/50 focus-visible:bg-white/50 dark:hover:bg-ora-purple/10 dark:focus-visible:bg-ora-purple/10',
            h === best ? bestCls : 'ring-transparent dark:hover:ring-ora-purple/30',
          )
          const pick = (e: MouseEvent) => {
            onPick()
            // Mit Strg/⌘/Umschalt öffnet der Browser einen neuen Tab, hier bleibt alles.
            if (!(e.ctrlKey || e.metaKey || e.shiftKey)) h.run()
          }
          const body = (
            <>
              <span className="glass grid size-10 shrink-0 place-items-center rounded-md text-brand-600 dark:text-brand-300">
                <Icon name={h.icon} className="size-5" />
              </span>
              <span className="min-w-0 flex-1">
                <span className="block text-sm leading-tight font-semibold wrap-break-word hyphens-auto">{h.label}</span>
                <span className="mt-0.5 block text-xs wrap-break-word text-stone-600 dark:text-stone-400">{h.where}</span>
              </span>
            </>
          )
          return (
            <li key={h.id}>
              {h.to ? (
                <Link to={h.to} onClick={pick} draggable={false} className={cls}>
                  {body}
                </Link>
              ) : (
                <button type="button" onClick={pick} className={cls}>
                  {body}
                </button>
              )}
            </li>
          )
        })}
      </ul>
    </section>
  )
}

// So sieht der Treffer aus, den die Eingabetaste öffnet.
export const bestCls = 'bg-white/60 ring-inset ring-brand-500/50 dark:bg-ora-purple/15 dark:ring-brand-400/50'
