// Suche im Startmenü: Suchleiste, Reihenfolge der Treffer und der Schnellzugriff
// auf einzelne Reiter und Karten („Updates“, „Passkeys“, „Einstellungen sichern“ …).
// Alles läuft im Browser, ohne zusätzliche Anfragen an orad. Dateien sucht FileHits.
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
// Die Seiten der Sicherung haben eine Adresse (open = ?tab=…), dort nennt der
// Reiter nur noch den Fundort.
type Target = {
  app: string
  icon: IconName
  label: Text
  words: string
  view?: string
  open?: string
  tab?: Text
  card?: Text
  // Karte fehlt, sobald oraOS als App installiert ist – dann auch der Treffer.
  install?: boolean
}

const targets: Target[] = [
  { app: '/system', icon: 'edit', label: ['Gerätename und Zeitzone', 'Device name and time zone'], words: 'hostname uhrzeit uhr clock', tab: ['Gerät', 'Device'], card: ['Einstellungen', 'Settings'] },
  { app: '/system', icon: 'check', label: ['Berichte', 'Reports'], words: 'sicherungsübersicht sicherung backup coverage speicher prognose platz forecast seriennummer einbauposition server smart diagnose', tab: ['Berichte', 'Reports'] },
  { app: '/system', icon: 'edit', label: ['Geführte Einrichtung', 'Guided setup'], words: 'einrichten assistent nas medienserver media server jellyfin smart home assistant', tab: ['Einrichten', 'Set up'] },
  { app: '/system', icon: 'network', label: ['Netzwerk', 'Network'], words: 'ip adresse address dns gateway router lan ethernet https zertifikat certificate weboberfläche web', tab: ['Netzwerk', 'Network'] },
  { app: '/system', icon: 'download', label: ['Updates von oraOS', 'oraOS updates'], words: 'aktualisieren aktualisierung upgrade version neu new', tab: ['Updates', 'Updates'] },
  { app: '/system', icon: 'shield', label: ['Automatische Updates', 'Automatic updates'], words: 'aktualisierung zeitplan schedule', tab: ['Updates', 'Updates'], card: ['Automatische Updates', 'Automatic updates'] },
  { app: '/system', icon: 'power', label: ['Energie', 'Energy'], words: 'usv nut ups strom sparen power saving zeitgesteuert zeitplan schedule wake on lan wol ruhezustand standby festplatten disks', tab: ['Energie', 'Energy'] },
  { app: '/system', icon: 'check', label: ['Diagnose', 'Diagnostics'], words: 'dienste services fehler errors prüfen check problem hilfe help support', tab: ['Diagnose', 'Diagnostics'] },
  { app: '/system', icon: 'log', label: ['Protokoll', 'Log'], words: 'audit verlauf history ereignisse events', tab: ['Protokoll', 'Log'] },
  { app: '/system', icon: 'info', label: ['Über oraOS', 'About oraOS'], words: 'version lizenz license datenschutz privacy', tab: ['Über', 'About'] },
  { app: '/me', icon: 'shield', label: ['Passkeys', 'Passkeys'], words: 'anmelden sign in login fingerabdruck fingerprint face gesicht sicherheitsschlüssel security key webauthn fido', card: ['Passkeys', 'Passkeys'] },
  { app: '/me', icon: 'key', label: ['Passwort ändern', 'Change password'], words: 'kennwort anmelden login', card: ['Passwort ändern', 'Change password'] },
  { app: '/me', icon: 'monitor', label: ['Sprache und Darstellung', 'Language and appearance'], words: 'farbschema theme design dunkel dark hell light modus mode deutsch englisch english german', card: ['Darstellung', 'Appearance'] },
  { app: '/me', icon: 'download', label: ['oraOS als App', 'oraOS as an app'], words: 'installieren install web app webapp pwa startbildschirm home bildschirm screen handy phone', card: ['oraOS als App', 'oraOS as an app'], install: true },
  { app: '/backup', icon: 'apps', label: ['Apps sichern', 'Back up apps'], words: 'sicherung backup app daten data', open: 'apps', tab: ['App-Daten', 'App data'] },
  { app: '/backup', icon: 'vm', label: ['VMs sichern', 'Back up VMs'], words: 'sicherung backup virtuelle maschinen virtual machines', open: 'vms', tab: ['VMs', 'VMs'] },
  { app: '/backup', icon: 'folder', label: ['Ordner sichern', 'Back up folders'], words: 'sicherung backup dateien files usb wiederherstellen restore', open: 'folders', tab: ['Ordner', 'Folders'] },
  { app: '/backup', icon: 'refresh', label: ['Dateien synchronisieren', 'Sync files'], words: 'synchronisation abgleichen spiegeln kopieren ziel festplatte raid usb mirror copy disks', open: 'sync', tab: ['Synchronisation', 'Sync'] },
  { app: '/backup', icon: 'search', label: ['Datenwege und Offline-Suche', 'Data routes and offline search'], words: 'sicherung kopien usb raid nas datei katalog speicher freigabe benutzer storage catalog share usage', open: 'atlas', tab: ['Datenwege', 'Data routes'] },
  { app: '/backup', icon: 'refresh', label: ['Geräte abgleichen', 'Sync devices'], words: 'syncthing immich handy smartphone phone fotos photos geräteabgleich', open: 'devices', tab: ['Geräte', 'Devices'] },
  { app: '/backup', icon: 'refresh', label: ['Serverumzug', 'Migration'], words: 'umziehen move neuer server new neues gerät device', open: 'move', tab: ['Serverumzug', 'Migration'] },
  { app: '/backup', icon: 'lock', label: ['Sicherungen schützen', 'Protect backups'], words: 'schutz verschlüsselung encryption schlüssel key prüfung check', open: 'protection', tab: ['Schutz', 'Protection'] },
  { app: '/backup', icon: 'download', label: ['Einstellungen sichern', 'Back up settings'], words: 'sicherung backup export konfiguration configuration', open: 'settings', tab: ['Einstellungen', 'Settings'], card: ['Einstellungen sichern', 'Back up settings'] },
  { app: '/backup', icon: 'undo', label: ['Notfallhilfe', 'Recovery'], words: 'raid zfs pool sd-karte ausfall festplatte retten wiederherstellen system disk failure restore', open: 'recovery', tab: ['Notfallhilfe', 'Recovery'] },
  { app: '/backup', icon: 'undo', label: ['Einstellungen wiederherstellen', 'Restore settings'], words: 'sicherung backup import zurückspielen konfiguration configuration', open: 'settings', tab: ['Einstellungen', 'Settings'], card: ['Sicherung wiederherstellen', 'Restore backup'] },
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
  { app: '/system', icon: 'memory', label: ['Sparmodus und Kapazität', 'Saver mode and capacity'], words: 'raspberry pi ressourcen resources temperatur temperature drosseln throttle arbeitsspeicher ram sd karte card', tab: ['Gerät', 'Device'], card: ['Sparmodus und Kapazität', 'Saver mode and capacity'] },
  { app: '/apps', icon: 'check', label: ['Installierte Apps', 'Installed apps'], words: 'programme programs verwalten manage', view: 'installed' },
  { app: '/apps', icon: 'download', label: ['App-Updates', 'App updates'], words: 'aktualisieren aktualisierung', view: 'updates' },
  { app: '/apps', icon: 'clock', label: ['Startreihenfolge der Apps', 'App start order'], words: 'autostart automatisch starten reihenfolge boot hochfahren sequence', view: 'installed&open=order' },
  { app: '/apps', icon: 'storage', label: ['Speicher der Apps', 'App storage'], words: 'platz belegt daten images protokolle logs größe size disk usage', view: 'installed&open=storage' },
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
export function quickHits(needle: string, t: T, all: Map<string, DockEntry>, actions: QuickAction[], installed: boolean, catalog: { name: string; id: string; installed: boolean }[] = []): QuickHit[] {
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
      to: x.view ? `${x.app}?view=${x.view}` : x.open ? `${x.app}?tab=${x.open}` : x.app,
      run: () => {
        const tab = x.open ? undefined : x.tab
        if (tab || x.card) reveal(x.app, tab && t(...tab), x.card && t(...x.card))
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
  if (needle.length >= 3 && all.has(sysKey('/apps'))) {
    for (const app of catalog) {
      if (app.installed) continue
      const score = rank(needle, app.name, app.id, true)
      if (score === Infinity) continue
      hits.push({
        id: 'catalog/' + app.id, icon: 'apps', label: app.name, where: t('App-Store', 'App store'),
        score, to: '/apps?view=all&find=' + encodeURIComponent(app.name), run: () => {},
      })
    }
  }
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
    } else if (e.key === 'Enter' && fold(value) && onEnter()) e.preventDefault()
  }
  return (
    <div role="search" className="relative z-10 order-last flex w-full shrink-0 animate-window-in items-center gap-2 md:order-none md:max-w-xl md:pointer-coarse:sticky md:pointer-coarse:top-2">
      <div className="ora-search-field glass-strong flex h-14 min-w-0 flex-1 items-center rounded-2xl pr-1.5">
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
      <button type="button" onClick={onClose} className={cx(barBtn, 'glass-strong h-14 min-w-16 content-center gap-0.5 rounded-lg px-1.5 text-xs font-medium md:hidden md:pointer-coarse:grid')}>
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
      <ResultHeading title={t('Einstellungen und Funktionen', 'Settings and features')} count={hits.length} />
      <ul className="grid gap-1">
        {hits.map((h) => {
          const cls = resultClass(h === best)
          const pick = (e: MouseEvent) => {
            onPick()
            // Mit Strg/⌘/Umschalt öffnet der Browser einen neuen Tab, hier bleibt alles.
            if (!(e.ctrlKey || e.metaKey || e.shiftKey)) h.run()
          }
          const body = (
            <>
              <span className="glass grid size-12 shrink-0 place-items-center rounded-xl text-brand-600 dark:text-brand-300">
                <Icon name={h.icon} className="size-5" />
              </span>
              <span className="min-w-0 flex-1">
                <span className="block text-sm leading-tight font-semibold wrap-break-word hyphens-auto">{h.label}</span>
                <span className="mt-0.5 block text-xs wrap-break-word text-stone-600 dark:text-stone-400">{h.where}</span>
              </span>
              {h === best && <EnterHint />}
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

export function ResultHeading({ title, count }: { title: string; count: number }) {
  return (
    <h2 className="ora-kicker mb-2 flex items-center gap-3 px-3">
      {title}
      <span aria-hidden="true" className="h-px flex-1 bg-current opacity-20" />
      <span aria-hidden="true" className="font-mono text-xs font-medium text-stone-600 tabular-nums dark:text-stone-300">{count}</span>
    </h2>
  )
}

// Eingabe öffnet das erste Ergebnis. Tab und Klick steuern jedes Ziel einzeln an.
export function EnterHint() {
  const { t } = usePrefs()
  return (
    <span className="shrink-0">
      <span className="sr-only"> ({t('Mit Eingabetaste im Suchfeld öffnen', 'Press Enter in the search field to open')})</span>
      <kbd aria-hidden="true" className="hidden items-center gap-1 rounded-md border border-current/20 px-2 py-1 font-sans text-xs font-medium text-brand-700 md:inline-flex pointer-coarse:hidden dark:text-brand-300">
        Enter <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round"><path d="M14 3v7H2m4-4-4 4 4 4" /></svg>
      </kbd>
    </span>
  )
}

export function resultClass(first: boolean) {
  return cx(
    'ora-press group flex min-h-14 w-full items-center gap-3 rounded-xl px-3 py-2 text-left ring-1 ring-inset select-none hover:bg-white/80 dark:hover:bg-white/10',
    first ? 'bg-brand-500/10 ring-brand-600/40 dark:ring-brand-400/50' : 'ring-transparent',
  )
}
