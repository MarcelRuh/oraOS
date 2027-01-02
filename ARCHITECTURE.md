# oraOS – Architektur

Stand: 0.1 (Testversion, alle Phasen 0–5 umgesetzt) · Dieses Dokument
beschreibt, **wie** oraOS gebaut wird und **warum**. Änderungen werden hier
nachgezogen; größere Entscheidungen bekommen zusätzlich eine Datei in
`docs/adr/`.

Inhalt

1. Ziele und Grenzen
2. Überblick
3. Bausteine
4. Sicherheitsmodell (die 7 Pflichtregeln)
5. Rechte von `orad`
6. Datenhaltung
7. Aufträge, Live-Status, Ereignisse
8. Speicher: ZFS und mdadm
9. Freigaben und Benutzer
10. App-Store
11. Netzwerk, HTTPS, Erreichbarkeit
12. Benachrichtigungen
13. Updates und Installation
14. API
15. Repository-Aufbau
16. Entwicklung und Tests
17. Phasenplan und Stand
18. Offene Entscheidungen und Vorschläge

---

## 1. Ziele und Grenzen

**Ziele**

- Menschen ohne IT-Kenntnisse können einen Heimserver einrichten und betreiben –
  jede Funktion ist ohne Terminal bedienbar.
- Daten sind sicher: bewährte Technik (OpenZFS, optional mdadm), und die
  Oberfläche macht es **schwer, versehentlich etwas zu löschen**.
- Alles läuft lokal. Keine Telemetrie, kein Herstellerkonto.

**Nicht-Ziele**

- Kein eigener Kernel, kein eigenes Dateisystem, keine eigene Paketverwaltung.
  oraOS ist eine Debian-Distribution mit einem Verwaltungsdienst und einer
  Weboberfläche.
- Kein Mehrbenutzer-Rechenzentrum: ein Haushalt, ein Server, wenige Konten.
- Keine Hochverfügbarkeit / Cluster.

**Leitlinie für Entscheidungen:** Die Quelle der Wahrheit ist immer das System
selbst (ZFS, mdadm, Docker, Samba). `orad` liest den Zustand live aus und
speichert nur, was das System nicht selbst weiß (Benutzer der Weboberfläche,
Zeitpläne, App-Zuordnungen, Audit-Log).

---

## 2. Überblick

```
 Browser (Handy, PC, Mac)
   │  HTTPS :443  (HTTP :80 leitet nur weiter; beide Ports änderbar)
   ▼
┌───────────────────────────── orad (Go, ein Programm, systemd) ─────────────────────────────┐
│  Weboberfläche (eingebettet)   REST /api/v1/…   WebSocket /api/v1/ws   OpenAPI              │
│  ────────────────────────────────────────────────────────────────────────────────────────  │
│  auth (Sitzungen, CSRF, Rate-Limit, Argon2id)    audit (Audit-Log)    notify (E-Mail/ntfy/  │
│  disks (Inventar, Systemplatte, Identität)       plan  (Trockenlauf → Bestätigung)  Telegram)│
│  storage/zfs · storage/mdadm   smart   shares   users   apps   catalog   system   jobs      │
│  ────────────────────────────────────────────────────────────────────────────────────────  │
│  sysexec: Whitelist fester Befehle, Argumente als Liste, nie über eine Shell               │
│  store: SQLite (/var/lib/oraos/oraos.db)                                                    │
└───────────┬───────────────┬──────────────┬──────────────┬──────────────┬─────────────────────┘
            │               │              │              │              │
       zpool / zfs      mdadm / mkfs    smartctl      smbpasswd …    docker compose
            │                                                             │
     ZFS-Kernelmodul (zfs-dkms) ── ZED ──► Zedlet ──► /run/oraos/events.sock (zurück an orad)
```

Weitere Systemdienste, die oraOS einrichtet, aber nicht selbst ersetzt:
`zfs-zed`, `smbd`/`nmbd`, `avahi-daemon`, `docker`, optional `nfs-server`,
`tailscaled`/`wg-quick`.

---

## 3. Bausteine

### 3.1 `orad` (Backend)

Ein statisch gebautes Go-Programm (`CGO_ENABLED=0`), das als systemd-Dienst
läuft. Es liefert Oberfläche und API aus und ist das **einzige** Programm, das
im Auftrag der Weboberfläche etwas am System ändert.

Pakete unter `backend/internal/` (Auswahl):

| Paket        | Aufgabe |
|--------------|---------|
| `api`        | HTTP-Routen, Middleware (Sicherheits-Header, Logging, Panics), JSON-Fehlerformat |
| `auth`       | Anmeldung, Sitzungen, CSRF, Rate-Limit, Argon2id, Einrichtungs-Code |
| `store`      | SQLite, Migrationen (eingebettete SQL-Dateien) |
| `sysexec`    | **Einziger** Weg zu Systembefehlen: Whitelist, Validierung, Zeitlimits |
| `disks`      | Platten-Inventar (`lsblk --json`), `/dev/disk/by-id`, Systemplatte, „enthält Daten“, Identitätsprüfung |
| `smart`      | `smartctl --json`, Kurztests, Bewertung „in Ordnung / beobachten / tauschen“ |
| `storage/zfs`| Pools, vdevs, Datasets, Snapshots, Scrub, Ersetzen, Erweitern |
| `mdraid` | Linux-RAID 1/5/6/10 mit ext4 |
| `layout`     | Reine Logik: Empfehlung, nutzbarer Platz, Paarbildung (ohne Systemzugriff, voll unit-getestet) |
| `plan`       | Trockenlauf-Pläne, Bestätigung, Ausführung, Audit-Eintrag |
| `jobs`       | Lang laufende Aufträge mit Fortschritt, Zeitpläne (Scrub, SMART, Snapshots) |
| `events`     | WebSocket-Verteiler, ZED-Empfänger |
| `shares`     | Samba-Konfiguration (eigene Include-Datei), Time Machine, optional NFS |
| `users`      | Konten und Gruppen = Linux-Konten + Samba-Konten |
| `apps`, `catalog` | App-Katalog laden, Apps installieren/aktualisieren/entfernen über Docker Compose |
| `notify`     | E-Mail (SMTP), ntfy, Telegram; Entprellung |
| `system`     | Hostname, Zeitzone, Sprache, Dashboard-Werte, Updates, Konfig-Backup |
| `audit`      | Audit-Log schreiben und lesen |
| `webport`    | Ports der Weboberfläche (HTTPS, HTTP-Umleitung): zur Laufzeit änderbar unter Netzwerk → Weboberfläche, alte Ports bleiben kurz offen; `ORAD_LISTEN`/`ORAD_REDIRECT` in `/etc/default/orad` haben Vorrang und sperren die Einstellung |

Abhängigkeiten werden bewusst klein gehalten. Geplant sind nur:
`modernc.org/sqlite` (SQLite ohne cgo), `golang.org/x/crypto` (Argon2id) und
eine WebSocket-Bibliothek (`github.com/coder/websocket`). Alles andere kommt
aus der Go-Standardbibliothek.

### 3.2 Weboberfläche (`web/`)

React + TypeScript + Vite + Tailwind. Wird mit `make web` gebaut und per
`embed` in `orad` eingebettet – ein Programm, keine zweite Installation.
Hell/dunkel, große Kacheln, deutsche Texte ohne Fachbegriffe (Fachbegriff
höchstens klein darunter, z. B. „Eine Platte darf ausfallen · RAIDZ1“).
API-Typen werden aus der OpenAPI-Datei erzeugt (`npm run gen:api` mit
`openapi-typescript`), damit Frontend und Backend nicht auseinanderlaufen.
Technische Einzelheiten zu Fehlern stehen nur im Protokoll (Journal), die
Oberfläche zeigt verständliche Meldungen.

Die Oberfläche ist wie ein kleines Betriebssystem im Browser aufgebaut
(`components/Shell.tsx`): oben eine Leiste mit Startknopf, Mitteilungen,
Kontrollzentrum (Hell/Dunkel, Sprache, Hintergrund, Abmelden) und Uhr; unten
ein Dock mit allen Programmen; jeder Bereich öffnet sich als Fenster
(minimieren, maximieren, schließen – Adresse bleibt die URL, Zurück im
Browser funktioniert). `Strg+K` öffnet das Startmenü mit Suche. Auf dem Handy
füllen Fenster den Bildschirm und der Schreibtisch zeigt ein App-Raster statt
des Docks. Hintergründe und Glas-Effekte sind reines CSS (keine Bilder, keine
Inline-Styles – die strenge CSP bleibt). Schrift: Manrope (SIL OFL 1.1),
lokal mitgeliefert, nichts wird von fremden Servern geladen.

### 3.3 App-Katalog (`backend/internal/apps/catalog/`)

In `orad` eingebettet (`go:embed`), damit Programm und Katalog bei Updates
immer zusammenpassen. Pro App ein Ordner mit `app.yaml` (Metadaten),
`compose.yaml` (gewöhnliche Compose-Datei) und `icon.svg`; das Schema liegt in
`catalog/schema/app.schema.json`. Details in Abschnitt 10.

---

## 4. Sicherheitsmodell – die 7 Pflichtregeln

Jede Regel wird **im Backend** durchgesetzt. Die Oberfläche zeigt sie nur an –
eine manipulierte Anfrage an die API kommt an den Prüfungen nicht vorbei.

### Regel 1 – Die Systemplatte ist gesperrt

- `disks` ermittelt beim Start und bei jeder Inventur alle Geräte, auf denen
  `/`, `/boot`, `/boot/efi`, `/var` sowie aktiver Swap liegen. Dazu wird der
  Gerätebaum von `lsblk` **nach oben** verfolgt (Partition → Platte, auch über
  LVM, LUKS und mdadm hinweg). Liegt `/` auf ZFS (`findmnt -no SOURCE,FSTYPE /`
  liefert `zfs`), wird der Root-Pool über `zpool status -j` bis zu seinen
  physischen Geräten aufgelöst. Jede so gefundene Platte bekommt
  `role = "system"`.
- **Im Zweifel gesperrt (fail closed):** Lässt sich für ein Gerät nicht
  eindeutig klären, ob es zum System gehört (unbekannter Gerätetyp,
  Befehl schlägt fehl, Ausgabe nicht lesbar), gilt es als gesperrt – nie
  umgekehrt.
- Zusätzlich gesperrt (`role = "in_use"`): Platten mit eingehängten
  Dateisystemen, Mitglieder eines aktiven md-Arrays und Platten in **irgendeinem**
  importierten Pool – auch im gerade bearbeiteten. Solche Platten sind nie Ziel
  von Formatieren, Pool anlegen oder als *neue* Platte beim Ersetzen/Erweitern.
  Einzige Ausnahme: Beim Ersetzen bzw. `zpool attach` darf ein vorhandenes
  Mitglied ausdrücklich als *alte* Platte (Quelle) angegeben werden.
- Die Prüfung sitzt **im Plan-Baustein**: Ein Plan, der eine gesperrte Platte
  enthält, wird gar nicht erst erzeugt. Zusätzlich prüft `sysexec` vor jedem
  zerstörerischen Befehl erneut (zweite Sicherung).
- Unit-Test-Pflicht: Fixtures (aufgezeichnete `lsblk`-, `findmnt`- und
  `zpool status -j`-Ausgaben) für einfache Installation, LVM, LUKS,
  mdadm-Systemplatte, NVMe, Root-auf-ZFS und „Ausgabe kaputt“ (→ alles gesperrt).

### Regel 2 – Zerstörerische Aktionen: Trockenlauf → Bestätigung → Audit

Zerstörerisch sind u. a.: Pool anlegen / löschen / erweitern, Platte
formatieren oder ersetzen, Snapshot zurückrollen, Dataset löschen, md-Array
anlegen / auflösen.

Ablauf (identisch für alle):

```
1. POST /api/v1/plans            { "action": "pool.create", "params": {…} }
   → orad prüft alles, baut die exakten Befehle, speichert den Plan
   ← { "id", "summary" (Alltagssprache), "commands": [["/usr/sbin/zpool","create",…]],
       "confirmText": "tank", "disks": [ {byId, serial, sizeBytes} ], "expiresAt" }
2. Oberfläche zeigt Vorschau + exakte Befehle; Nutzer tippt "tank" (bzw. Seriennummer)
3. POST /api/v1/plans/{id}/execute { "confirm": "tank" }
   → orad prüft: Admin-Rolle (wie schon bei 1.), gehört zu dieser Sitzung,
     Bestätigungstext stimmt exakt
   → Plan atomar übernehmen (nur einmal ausführbar, auch bei zwei
     gleichzeitigen Klicks; Zeit aus SQLite selbst, expires_at in
     Unix-Sekunden):
       UPDATE plans SET state='running'
        WHERE id=? AND state='ready' AND expires_at > unixepoch()
     genau 1 geänderte Zeile, sonst Abbruch (abgelaufen, schon gestartet)
   → Sperre je betroffener Platte/Pool holen (kein zweiter Plan parallel daran)
   → ERST UNTER DIESER SPERRE erneut prüfen: Platten noch dieselben
     (Regel 4), Systemplatte nicht dabei (Regel 1), Pool-/Dataset-Zustand wie
     bei der Vorschau (z. B. Name noch frei, Pool noch vorhanden). Sonst
     Abbruch, Plan → "failed", Audit-Eintrag
   → Audit-Eintrag "gestartet" → Befehle ausführen → Audit-Eintrag "Ergebnis"
```

- Ausgeführt werden **genau die Befehle aus der Vorschau** – der Plan wird
  beim Ausführen nicht neu berechnet, sondern nur erneut geprüft. Ändert sich
  etwas (Platte getauscht, Pool-Name inzwischen vergeben), wird abgebrochen und
  ein neuer Plan verlangt.
- Bestätigungstext: **Pool-Name** bei allen Pool-Aktionen (anlegen, löschen,
  erweitern, Platte im Pool ersetzen), **Seriennummer** bei Aktionen an einer
  einzelnen Platte außerhalb eines Pools (formatieren). Auch bei Dataset- und
  Snapshot-Aktionen (Rücksetzen/Löschen) wird der **Pool-Name** eingetippt
  (wie in der Vorgabe); Dataset bzw. Snapshot stehen dabei groß und
  unverwechselbar in der Vorschau („Ordner ‚Fotos‘ auf den Stand vom
  14.12., 03:00 zurücksetzen – alles danach geht verloren“).
- Audit-Log: eigene Tabelle, nur Anhängen (kein Update/Delete über die API),
  mit Zeit, Benutzer, IP, Aktion, Plan-ID, Befehlen, Exit-Codes, gekürzter
  Ausgabe. Jeder Eintrag enthält den Hash des vorherigen (Hash-Kette), damit
  nachträgliches Ändern auffällt. Zusätzlich geht jeder Eintrag ins Journal.

### Regel 3 – Platten nur über `/dev/disk/by-id/`

- Für jede Platte wählt `disks` **einen** stabilen by-id-Namen nach fester
  Reihenfolge: `ata-…`/`nvme-…`/`scsi-…`/`virtio-…` mit Seriennummer im Namen,
  danach `wwn-…`, danach `nvme-eui.…`. Partitionen (`-partN`) werden nie
  gewählt.
- Platten **ohne** by-id-Namen oder **ohne Hersteller-Seriennummer** (manche
  USB-Gehäuse, Hypervisor) werden angezeigt, sind aber gesperrt – mit
  Erklärung. Regel 2 und 4 verlangen die Seriennummer.
- Ausnahme nur im **Entwicklungsmodus** (`dev_mode` in `orad.toml`, nie im
  ISO aktiv): Hyper-V meldet für virtuelle Platten oft keine Seriennummer,
  aber eine WWN (`wwn-0x…`). Dort dient die WWN als Ersatz für Identität
  (Regel 4) und Bestätigungstext; die Oberfläche zeigt dabei einen
  Entwicklungsmodus-Hinweis. Siehe Abschnitt 18.
- Validierung in `sysexec`: Gerätepfade müssen auf
  `^/dev/disk/by-id/[A-Za-z0-9._:+-]+$` passen und ein existierender Symlink auf
  ein ganzes Blockgerät sein. `/dev/sdX`, `/dev/nvme…` direkt werden abgelehnt.
- ZFS speichert die by-id-Pfade im Pool; beim Import wird `-d /dev/disk/by-id`
  verwendet.

### Regel 4 – Ist es noch dieselbe Platte?

- Jede Platte im Plan trägt ihren Fingerabdruck:
  `{byId, serial, sizeBytes, wwn?}`.
- Direkt vor dem ersten Befehl (und vor jedem weiteren Befehl, der eine Platte
  betrifft) liest `disks` die Werte frisch (`lsblk -b --json` + udev) und
  vergleicht. Abweichung → sofortiger Abbruch, Audit-Eintrag, Meldung
  „Die Platte wurde in der Zwischenzeit getauscht oder abgezogen.“

### Regel 5 – „enthält Daten“ deutlich markieren

Eine Platte gilt als „enthält Daten“, wenn eines davon zutrifft:
Partitionstabelle vorhanden, Kinder-Geräte, Dateisystem- oder RAID-Signatur
(`lsblk` FSTYPE, `wipefs --no-act`), ZFS-Label (`zpool import` listet einen
Pool darauf). Die Oberfläche zeigt dann ein rotes Schild „enthält Daten“ mit
Details (z. B. „NTFS, 1,8 TB, Bezeichnung ‚Fotos‘“ oder „gehörte zum Pool
‚alt‘ – kann importiert werden“). Solche Platten sind auswählbar, aber die
Vorschau listet sie unter „**Diese Platten werden gelöscht**“ und der Plan
enthält ausdrücklich den Löschschritt.

### Regel 6 – Systembefehle nur über eine Whitelist

`sysexec` ist das einzige Paket, das Prozesse starten darf, und kein Code ruft
eine Shell auf. Zwei Schutzschichten:

1. **Maßgeblich – Laufzeit-Whitelist in `sysexec` (Phase 1):** eine feste
   Tabelle Programm-ID → absoluter Pfad (`/usr/sbin/zpool` …). `Run` nimmt nur
   einen Programm-ID-Typ an, keinen freien Pfad-Text; andere Programme lassen
   sich gar nicht starten. Ein Unit-Test prüft, dass kein Tabelleneintrag eine
   Shell ist.
2. **Sicherheitsnetz – Prüfung im Syntaxbaum** (`backend/internal/rules`, bei
   jedem `make test`, nicht per grep): `os/exec`, `os.StartProcess`,
   `syscall.Exec`/`ForkExec`, execve-Syscalls und cgo außerhalb des
   Paketordners `internal/sysexec` (Unterpakete zählen nicht dazu) sowie
   Shell-Namen als Zeichenkette – auch zusammengesetzt wie `"ba" + "sh"` –
   irgendwo im Code sind Fehler. Werte, die erst zur Laufzeit entstehen,
   kann diese Prüfung nicht sehen; dafür ist Schicht 1 da.
   Einzige Ausnahme von der Paketgrenze: VM-Integrationstests
   (`internal/itest/*_test.go`, die nur mit Build-Tag `integration` bauen).
   Sie rufen `zpool`/`mkfs.ext4` als unabhängige Gegenprobe auf und landen nie
   im `orad`-Binary. Das Shell-Verbot gilt auch für sie.

```go
// Skizze – jeder erlaubte Befehl ist fest beschrieben.
type Spec struct {
    Name        string        // z. B. "zpool.create"
    Path        string        // absoluter Pfad, z. B. "/usr/sbin/zpool"
    Destructive bool          // nur über einen bestätigten Plan ausführbar
    Timeout     time.Duration
}
// Argumente werden NICHT als freier Text übergeben, sondern aus geprüften,
// typisierten Werten gebaut:
func ZpoolCreate(p PoolName, layout Layout, opts PoolOptions) (Cmd, error)
```

- Typisierte Werte (`PoolName`, `DatasetName`, `ByIDPath`, `SnapshotName`,
  `Username`, `ShareName`, `AppID`, …) lassen sich nur über Prüf-Funktionen
  erzeugen. Beispiel Pool-Name: `^[a-z][a-z0-9_-]{0,31}$`, nicht `mirror`,
  `raidz*`, `draid*`, `spare`, `log`, `cache`, `special`, `dedup` und nicht
  wie ein vorhandener Ordner unter `/` (z. B. `home`, `srv`).
- Ausführung mit `exec.CommandContext(path, args...)`, leerer Umgebung bis auf
  `PATH` und `LC_ALL=C`, Zeitlimit, Begrenzung der gespeicherten Ausgabe.
- Lesende Befehle (`zpool status -j`, `lsblk`, `smartctl -a`) laufen ohne Plan,
  aber ebenfalls nur über die Whitelist.

### Regel 7 – Anmeldung, Sitzungen, CSRF, Rate-Limit, Argon2id

- **Passwörter:** Argon2id, Format PHC-String
  (`$argon2id$v=19$m=65536,t=3,p=2$…`). Parameter stehen im Hash und können
  später erhöht werden (Neuberechnung beim nächsten Login). Mindestlänge
  10 Zeichen, keine Zusammensetzungsregeln.
- **Passkeys** ergänzen die Anmeldung per Passwort. WebAuthn verlangt
  Benutzerverifizierung und einen auffindbaren Schlüssel. Die RP-ID ist der
  genaue Hostname, der Origin muss inklusive Port übereinstimmen. HTTP ist
  nur für localhost erlaubt. Einmalige Challenges sind zwei Minuten gültig
  und an CSRF-Token, Origin sowie bei Registrierung an Konto und Sitzung
  gebunden. Zum Anlegen und Entfernen ist das Passwort nötig. Beim Entfernen
  enden die anderen mit diesem Schlüssel geöffneten Sitzungen. Ein
  Passwortwechsel widerruft zugleich alle Passkeys und beendet die übrigen
  Sitzungen des Kontos. Eine Wiederherstellung
  übernimmt weder Sitzungen noch Passkeys aus der Sicherung.
- **Sitzungen:** 256-Bit-Zufallstoken im Cookie `__Host-oraos_session`
  (`HttpOnly`, `Secure`, `SameSite=Strict`, `Path=/`). In der Datenbank liegt
  nur der SHA-256 des Tokens. Eine normale Anmeldung endet nach 12 Stunden
  Inaktivität, spätestens nach 7 Tagen. „Angemeldet bleiben“ gilt 30 Tage.
  Der Browser kennzeichnet automatische Lesezugriffe mit `X-OraOS-Background: 1`.
  Sie und die periodischen WebSocket-Prüfungen verlängern die Sitzung nicht.
  Bei Eingaben im sichtbaren Fenster aktualisiert der Browser die Sitzung
  auch während der Konsolennutzung. Die Abmeldung prüft neben der Datenbank-ID
  das Konto und das sitzungsgebundene CSRF-Token. Eine spätere Sitzung kann
  dieselbe ID erhalten.
- **CSRF:** Für jede ändernde Anfrage (POST/PUT/PATCH/DELETE) Pflicht-Header
  `X-CSRF-Token` (pro Sitzung, beim Login ausgegeben) **und** Prüfung von
  `Origin` bzw. `Sec-Fetch-Site`. Der WebSocket prüft `Origin` beim Aufbau.
  Auch Login und Einrichtungs-Assistent (noch ohne Sitzung) sind geschützt:
  `GET /api/v1/auth/csrf` setzt ein kurzlebiges Vor-Login-Token als Cookie und
  liefert es zurück; die POST-Anfrage muss es als Header mitschicken
  (Double-Submit) – zusätzlich zur `Origin`-Prüfung.
- **Rate-Limit:** Login pro IP und pro Benutzername (z. B. 5 Fehlversuche →
  wachsende Wartezeit bis 15 min), allgemeines Limit pro Sitzung/IP für die
  API, eigenes Limit für Plan-Ausführung.
- **Einrichtung:** Die PC-ISO legt den ersten Web-Admin schon während der
  Installation in der neuen Datenbank auf der Zielplatte an. Es gibt keine
  vorab angemeldete Sitzung. Solange kein Admin existiert, ist nur der Assistent
  erreichbar. Vorschlag (siehe Abschnitt 18): ein **Einrichtungs-Code**
  (8 Zeichen aus einem verwechslungsarmen Alphabet, ≈ 40 Bit), der auf dem
  Bildschirm des Servers und im Journal steht, damit nicht jemand anderes im
  Heimnetz zuerst den Admin anlegt. Der Code läuft nach 60 Minuten ab (dann
  steht ein neuer auf dem Bildschirm), Fehlversuche fallen unter das
  Login-Rate-Limit, nach 10 Fehlversuchen wird ein neuer Code erzeugt. Code
  verbrauchen und ersten Admin anlegen geschehen in **derselben
  Datenbank-Transaktion** – zwei gleichzeitige Versuche können nicht beide
  einen Admin anlegen.

---

## 5. Rechte von `orad`

`orad` muss Pools anlegen, Platten prüfen, Samba-Konten pflegen und Docker
steuern – das geht nur als **root**. Absicherung:

- **Keine frei wählbaren Serverbefehle** in der Verwaltungs-API (Regel 6).
  Das separate Webterminal erfordert eine Linux-Anmeldung, siehe §9.
- **systemd-Härtung** in `packaging/systemd/orad.service`: nur Optionen, die
  **keinen eigenen Mount-Namensraum** erzeugen – `NoNewPrivileges`,
  `RestrictSUIDSGID`, `RestrictRealtime`, `LockPersonality`,
  `MemoryDenyWriteExecute`, `SystemCallArchitectures=native`,
  `RestrictAddressFamilies`. Bewusst **nicht** gesetzt: `PrivateTmp`,
  `PrivateMounts`, `ProtectHome`, `ProtectSystem`, `ProtectKernel*`,
  `ProtectControlGroups`, `ReadOnlyPaths`/`InaccessiblePaths` u. Ä. – jede davon
  gibt `orad` einen eigenen Mount-Namensraum. ZFS-Datasets, die `orad` dann
  einhängt, wären für Samba, NFS und Docker unsichtbar, und Daten landeten
  unbemerkt auf der Systemplatte. Ebenso nicht `ProtectClock`/`PrivateDevices`
  (sperren `/dev/zfs` und Blockgeräte). `CapabilityBoundingSet` folgt in
  Phase 1 nach Tests in der VM.
- **Einhänge-Prüfung:** Bevor eine Freigabe aktiviert oder eine App gestartet
  wird, prüft `orad`, dass das Dataset wirklich eingehängt ist
  (`zfs get -H -o value mounted,mountpoint` und `findmnt` im Namensraum des
  Hosts). Ist es nicht eingehängt, bricht die Aktion mit einer klaren Meldung
  ab, statt ins leere Verzeichnis auf der Systemplatte zu schreiben.
  Die Dateiverwaltung hält sich an dieselbe Regel: Ordner nicht eingehängter
  Datasets zeigt und beschreibt sie nicht (`folder_offline`).
- **System-Updates** laufen nicht im Prozess von `orad`, sondern als eigener
  systemd-Dienst (`oraos-update.service`), den `orad` nur startet. So kann ein
  Update `orad` selbst neu starten, ohne sich den Ast abzusägen.
- **Später möglich:** Aufteilung in einen unprivilegierten Web-Prozess und einen
  kleinen privilegierten Helfer (über Unix-Socket). `sysexec` ist so
  geschnitten, dass er ohne Umbau der übrigen Pakete in so einen Helfer
  wandern kann. Für Phase 1 nicht nötig – erst wenn der Funktionsumfang steht.

---

## 6. Datenhaltung

- **Ort:** `/var/lib/oraos/oraos.db` (SQLite, WAL-Modus, `foreign_keys=on`).
  Liegt auf der Systemplatte, damit `orad` auch ohne importierten Pool startet.
- **Treiber:** `modernc.org/sqlite` – reines Go, damit `orad` ohne cgo statisch
  gebaut werden kann (Vorschlag, siehe Abschnitt 18).
- **Migrationen:** nummerierte SQL-Dateien, per `embed` eingebaut, beim Start
  automatisch angewendet, Versionsnummer in `schema_migrations`.

Tabellen (Entwurf):

| Tabelle | Inhalt |
|---|---|
| `settings` | Schlüssel/Wert: Hostname, Sprache, Zeitzone, Einrichtung abgeschlossen, Scrub-/SMART-Plan … |
| `users`, `groups`, `group_members` | Konten (Rolle `admin` / `user`), Argon2id-Hash, Sprache. Linux-/Samba-Konto wird daraus erzeugt |
| `sessions` | Token-Hash, Benutzer, CSRF-Token, IP, User-Agent, Ablauf |
| `login_attempts` | für Rate-Limit |
| `plans` | Trockenlauf-Pläne (Befehle, Fingerabdrücke, Bestätigungstext, Ablauf, Status) |
| `jobs` | Aufträge: Typ, Status, Fortschritt, Start/Ende, Ergebnis |
| `audit_log` | nur Anhängen, Hash-Kette |
| `disks_seen` | bekannte Platten (Serien-Nr., Modell, erste/letzte Sichtung) – für „neue Platte erkannt“ und Verlauf |
| `smart_results` | Ergebnisse der Kurztests und wichtige Werte im Zeitverlauf |
| `snapshot_policies` | Dataset, Intervall, Aufbewahrung |
| `shares`, `share_access` | Freigaben und Rechte pro Benutzer/Gruppe (lesen/schreiben) |
| `apps` | installierte Apps: Katalog-ID, Version, Dataset, Ports, Status |
| `notify_channels`, `notify_log` | Kanäle (Zugangsdaten verschlüsselt) und gesendete Meldungen |

ZFS-eigene Informationen werden **nicht** in SQLite gespiegelt. Wo oraOS sich
etwas an einem Dataset merken muss, nutzt es ZFS-Benutzereigenschaften, z. B.
`org.oraos:managed=yes`, `org.oraos:app=jellyfin`. So bleibt die Zuordnung
erhalten, auch wenn der Pool in ein neues oraOS umzieht.

**Konfig-Backup:** Export als eine Datei (`oraos-backup-<datum>.tar.gz`, mit
Passwort verschlüsselt): Datenbank-Abzug, Samba-Konfiguration, App-Compose-
und `.env`-Dateien. Import im Einrichtungsassistenten („Ich habe ein Backup“).

---

## 7. Aufträge, Live-Status, Ereignisse

### Energie und Überwachung

- Die [Energieautomatik](docs/energie-diagnose.md) bleibt ohne Einrichtung aus.
  oraOS liest den lokalen NUT-Status über Loopback. Abschaltzeit und kritischer
  Akkustand nutzen die Abschaltprüfung für Aufträge und VMs. Eine Wiederherstellung
  löscht die gerätegebundenen Optionen aus der übernommenen Konfiguration.
  Die Freigaben für `hdparm` und `ethtool` sind auf ATA-Timer bzw. Wake-on-LAN
  beschränkt. Vor jedem ATA-Befehl wird die Platte unter Sperre neu geprüft.
- `usage.sqlite` enthält höchstens 30 Tage Messwerte für Gerät, Apps und VMs
  in fünfminütigen Abständen und bleibt außerhalb der Systemsicherung.
  Die Abfrage nutzt je nach Zeitraum Mittelwerte in 15-, 60- oder 360-Minuten-Intervallen.
- `WatchServices` meldet ausgefallene Dienste, sobald zwei aufeinanderfolgende
  Prüfungen einen zuvor aktiven Dienst als inaktiv erkennen. Die Reparatur
  prüft den Zustand erneut und startet nur einen bestätigten Dienst aus der
  festen Liste. Die Aktion wird im Audit protokolliert.

### Aufträge und Ereignisse

- **Aufträge (`jobs`)**: Alles, was länger als ~1 s dauert (Pool anlegen,
  Scrub, Resilver beobachten, App installieren, Images laden, Update), ist ein
  Auftrag mit ID, Status und Fortschritt. Die API antwortet sofort mit der
  Auftrags-ID (`202 Accepted`).
- **WebSocket `/api/v1/ws`**: ein Kanal pro Browser-Tab; Nachrichten
  `{"type":"job.progress","data":{…}}`, `pool.changed`, `disk.added`,
  `disk.removed`, `smart.warning`, `notification`, `log.line` (App-Logs, nur
  wenn abonniert). Nach Verbindungsabbruch lädt die Oberfläche den Stand per
  REST neu – der WebSocket ist nur Beschleuniger, nie die einzige Quelle.
- **ZED**: Ein Zedlet (`/etc/zfs/zed.d/all-oraos.sh`) ruft
  `orad zed-hook` auf; das schickt die `ZEVENT_*`-Werte über
  `/run/oraos/events.sock` an den laufenden Dienst (Pool degradiert, Platte
  fehlerhaft, Scrub/Resilver fertig). Läuft `orad` gerade nicht, landet das
  Ereignis trotzdem im Journal und wird beim nächsten Start über `zpool status`
  erkannt.
- **Fortschritt Scrub/Resilver**: Solange einer läuft, liest `orad` alle 2 s
  `zpool status -j`, sonst alle 60 s.
- **Platten an/ab**: Abfrage `lsblk` alle 5 s (einfach und robust); bei Bedarf
  später udev-Netlink.
- **Zeitpläne** (eigener Planer in `jobs`, mit Nachholen nach Ausfallzeit):
  Scrub monatlich (Standard: erster Sonntag, 02:00), SMART-Kurztest wöchentlich,
  Snapshots nach Richtlinie mit Aufbewahrung. Debian bringt in
  `zfsutils-linux` eigene Cron-Jobs für Scrub und Trim mit; oraOS übernimmt die
  Planung selbst und schaltet den Debian-Scrub ab, damit nicht doppelt
  gescrubbt wird (genauer Mechanismus wird in Phase 1 in der VM geprüft).

---

## 8. Speicher: ZFS und mdadm

### 8.1 Pools anlegen

Begriffe in der Oberfläche → Technik:

| Oberfläche | ZFS | Mindestanzahl | Nutzbarer Platz (k = kleinste Platte) | Darf ausfallen |
|---|---|---|---|---|
| Spiegeln | `mirror` (alle Platten in einem Spiegel) | 2 | k | alle bis auf eine |
| Eine Platte darf ausfallen | `raidz1` | 3 | (n − 1) · k | 1 |
| Zwei Platten dürfen ausfallen | `raidz2` | 4 | (n − 2) · k | 2 |
| Paare | mehrere `mirror` à 2 (RAID 10) | 4, gerade | Summe der kleineren Platte je Paar | 1 je Paar |
| Einzelne Platte (nur mit Warnung) | ohne Redundanz | 1 | k bzw. Summe | 0 |

- Angezeigt wird der Platz „**ca.**“ in TB (so wie auf der Packung), mit
  Abzug für ZFS-Verwaltungsdaten und Reserve. Die Größenordnung (~3–5 %) ist
  vorerst eine **Schätzung**; bei RAIDZ hängt der echte Wert zusätzlich von
  Plattenzahl, `ashift` und Blockgrößen ab (Padding). Die Formel im Paket
  `layout` wird in Phase 1 gegen echte `zpool list`/`zfs list`-Werte aus der
  Test-VM abgeglichen und ist unit-getestet. Die Oberfläche rundet eher ab.
- **Paarbildung**: Platten nach Größe sortieren und Nachbarn paaren – so geht
  am wenigsten Platz verloren. Die Vorschau zeigt die Paare.
- **Pool-Optionen (fest)**: `ashift=12`, `autotrim=on` bei SSDs,
  `compression=lz4`, `xattr=sa`, `acltype=posixacl`, `atime=off` (bzw.
  `relatime=on`), Einhängepunkt `/mnt/<pool>`.

### 8.2 Empfehlung (Startwert, in `layout` unit-getestet)

„Gleich groß“ heißt: größte ≤ 1,05 × kleinste Platte.

| Platten | gleich groß, je ≤ 8 TB | gleich groß, je > 8 TB | verschieden groß |
|---|---|---|---|
| 1 | Einzelne Platte + Warnung | Einzelne Platte + Warnung | – |
| 2 | Spiegeln | Spiegeln | Spiegeln (Hinweis: Platz der kleineren) |
| 3 | Eine Platte darf ausfallen | Eine Platte darf ausfallen + Hinweis „lange Wiederherstellung“ | Spiegeln mit 2 Platten, 1 bleibt frei – oder Hinweis |
| 4–5 | Eine Platte darf ausfallen | Zwei Platten dürfen ausfallen | Paare (bei ungerader Zahl bleibt eine frei) |
| ≥ 6 | Zwei Platten dürfen ausfallen | Zwei Platten dürfen ausfallen | Paare (bei ungerader Zahl bleibt eine frei) |

Begründung für > 8 TB → RAIDZ2: Das Wiederherstellen (Resilver) großer Platten
dauert lange; währenddessen darf bei RAIDZ1 keine weitere Platte ausfallen.

### 8.3 Laufender Betrieb

- **Status** aus `zpool status -j` / `zpool list -j` / `zfs list -j`
  (JSON-Ausgabe, OpenZFS ≥ 2.3 – Debian 13 liefert 2.3.x). Kein Parsen von
  Text-Tabellen.
- **Platte tauschen (geführt)**: defekte Platte erkennen → Seriennummer und
  Modell groß anzeigen („Bitte die Platte mit der Seriennummer … ausbauen“) →
  neue Platte erkannt (nicht in irgendeinem Pool, nicht Systemplatte) → Plan
  `zpool replace <pool> <alt> <neu>` mit Bestätigung (Pool-Name) →
  Resilver-Fortschritt live.
  - **Vorher prüft der Assistent** zwei Dinge: Gibt es einen freien Anschluss
    (dann der erste Weg unten)? Und wie viel Redundanz bleibt, wenn die alte
    Platte herausgenommen wird? Er nimmt **nie die letzte lesbare Kopie**
    offline und gibt sie nie zum Ausbau frei – in dem Fall bleibt nur der
    Weg mit freiem Anschluss, sonst erklärt er, warum es gerade nicht geht.
  - **Freier Anschluss vorhanden** (empfohlen, wenn die alte Platte noch läuft):
    neue Platte zusätzlich einbauen und direkt `zpool replace` ausführen. Die
    alte Platte bleibt bis zum Ende des Resilvers im Pool und liefert weiter
    Daten – die Redundanz sinkt währenddessen nicht. Erst danach wird sie
    ausgebaut.
  - **Kein freier Anschluss** (nur wenn danach noch Redundanz bleibt): alte
    Platte `offline` nehmen, tauschen, dann `zpool replace`.
  - **Alte Platte fehlt schon**: Sie hat keinen Gerätepfad mehr und wird über
    ihre **vdev-GUID** aus `zpool status -j` angesprochen; die neue Platte
    wie immer über by-id-Pfad mit Seriennummer und Größe (Regel 3/4).
- **Erweitern**: RAIDZ um eine einzelne Platte mit
  `zpool attach <pool> raidz1-0 <neu>` (bzw. `raidz2-0`; Feature
  `raidz_expansion`, OpenZFS ≥ 2.3 – vorher prüfen, ob es aktiv bzw.
  aktivierbar ist). Spiegel/Paare um ein weiteres Paar
  (`zpool add <pool> mirror <a> <b>`). Hinweise in der Oberfläche:
  - Bereits gespeicherte Daten behalten ihr altes Verhältnis von Daten zu
    Parität; deshalb wird **weniger freier Platz angezeigt**, als die
    Rechnung „(n − 1) · k“ erwarten lässt. Neu geschriebene Daten nutzen das
    neue Verhältnis; die Anzeige kann aber auch danach unter dem
    Rechenwert bleiben (ZFS rechnet den freien Platz weiter mit dem alten
    Verhältnis). Die Oberfläche sagt das, statt einen Fehler zu vermuten.
  - Die Erweiterung läuft im Hintergrund (Fortschritt live) und **pausiert**,
    wenn währenddessen eine Platte ausfällt; sie setzt fort, sobald der
    vdev wieder vollständig ist (also nach Tausch **und** Resilver).
  - Es kann immer nur eine Platte gleichzeitig hinzugefügt werden.
- **„Ordner“ (Datasets)**: `zfs create -o compression=lz4 <pool>/<name>`;
  Quota optional.
- **Snapshots**: manuell und nach Zeitplan (stündlich/täglich/wöchentlich mit
  Aufbewahrung), Namen `oraos-<plan>-<UTC-Zeit>`. Wiederherstellen:
  einzelne Dateien über `.zfs/snapshot` (ungefährlich) oder ganzes Dataset per
  `zfs rollback` (zerstörerisch → Regel 2).
- **SMART**: `smartctl --json -a` (mit `-n standby`, damit schlafende Platten
  nicht geweckt werden), Kurztest wöchentlich, Ampel pro Platte.

### 8.4 mdadm (Alternative ohne ZFS)

Der Admin-Plan `raid.create` akzeptiert ausschließlich freie Laufwerke ohne
erkannte Daten. Vor der Erstellung prüft oraOS die Plattenidentität erneut.
Vor dem Anlegen von ext4 müssen UUID, Level und alle Geräte im Kernel zum
bestätigten Verbund passen. Die Zuordnung von RAID-UUID, ext4-UUID, Namen und
Laufwerken liegt unter `/var/lib/oraos-raid/`.

Debians mdadm-Regeln setzen den Verbund beim Booten zusammen. Der Dienst
hängt nur bekannte Verbünde unter `/srv/oraos-raid/<UUID>` ein. Er formatiert
beim Start nie und bietet ein nicht eingehängtes Ziel in „Dateien“ nicht an.
`GET /storage/raid` meldet Status und Fortschritt über sysfs. Plattentausch
und Auflösen eines Verbunds sind bislang Aufgaben für die Linux-Konsole.

---

## 9. Freigaben und Benutzer

- **Konten**: Ein in der Oberfläche neu angelegtes Konto ist ein Linux-Konto (ohne Login-Shell,
  `/usr/sbin/nologin`) plus Samba-Konto (`smbpasswd`/`pdbedit`). Das
  Web-Passwort wird mit Argon2id gespeichert; das Samba-Passwort setzt `orad`
  beim Anlegen/Ändern (Samba braucht seinen eigenen NT-Hash – das ist eine
  Eigenschaft von SMB, kein oraOS-Entscheid).
- **Admin** ist eine Webrolle. Nur der PC-Installer legt zusätzlich ein
  gleichnamiges lokales Konto mit `sudo` und demselben Anfangspasswort an.
  Der erste erfolgreiche Web-Login richtet Samba ein. Spätere Änderungen
  oder das Löschen des Webkontos lassen das lokale Konsolenkonto unberührt.
- **Freigaben**: `orad` schreibt nur `/etc/samba/oraos-shares.conf`, eingebunden
  per `include` in `smb.conf`; danach `smbcontrol smbd reload-config`. Samba
  prüft Rechte nur beim Verbinden: Fällt bei einer Freigabe ein Recht weg,
  trennt `orad` ihre bestehenden Verbindungen (`close-share <Name>`, nie `*`;
  auch weiter Berechtigte verbinden sich dabei kurz neu). Was scheitert, wird
  jede Minute nachgeholt, auch nach einem Neustart. Sind die Ordner gerade
  nicht lesbar, gelten die zuletzt bekannten Pfade weiter; ohne ZFS ist nichts
  freigegeben, weil unter den Pfaden dann die Systemplatte läge. Rechte
  „lesen“ / „lesen und schreiben“ pro Benutzer/Gruppe → `read list` /
  `write list` / `valid users` + passende POSIX-ACLs auf dem Dataset.
- **Time Machine**: Freigabe mit `vfs objects = catia fruit streams_xattr`,
  `fruit:time machine = yes`, optional Größenlimit; Avahi meldet `_adisk._tcp`.
- **NFS** (optional, später): `/etc/exports.d/oraos.exports`.

### Webterminal

Nur Verwalter über HTTPS dürfen die Linux-Konsole öffnen. Der WebSocket
`/api/v1/terminal` prüft Origin und Sitzung. Die Sitzung wird alle zehn
Sekunden erneut geprüft. Nach 15 Minuten ohne Eingabe wird getrennt.
Der Browser bestätigt jeden verarbeiteten Ausgabeblock. Bei 16 offenen
Blöcken (höchstens 512 KiB) pausiert das Lesen am Terminal. Weder diese
Bestätigungen noch Größenänderungen verlängern die Leerlauffrist.
Das Audit erfasst Öffnen und Schließen der Verbindung. Die Anmeldung und
die Rechte im Terminal regelt Linux unabhängig von der Webrolle.

`oraos-terminal.socket` ist ein lokaler Unix-Socket mit Modus 0600 und
höchstens acht gleichzeitigen Anmeldungen. systemd startet pro Verbindung
einen separaten `orad terminal-login` außerhalb der Dienstumgebung von orad.
`sysexec.TerminalLogin` prüft die Gegenstelle und startet ausschließlich
`/usr/bin/login` ohne Argumente an einem neuen Pseudoterminal. Die
Masterseite geht per `SCM_RIGHTS` an orad. Das Schließen der Verbindung
schließt den Master und löst den Terminal-Hangup aus. Es werden weder
Anmeldedaten noch Konsoleninhalte im oraOS-Audit gespeichert. Die
Linux-Protokollierung und der Befehlsverlauf des Kontos bleiben unabhängig.
Im Entwicklungsmodus wird kein Socket konfiguriert.

---

## 10. App-Store

### 10.1 Katalog-Format

`internal/apps/platforms.json` enthält die Linux-Architekturen je Image,
den geprüften Digest und das Prüfdatum. Die native Freigabe ergibt sich aus
der Schnittmenge aller Dienste und der Deklaration der App. Fehlende
Nachweise sperren die Neuinstallation. Die zusätzliche Option `emulation`
setzt eine vollständige AMD64-Freigabe voraus. Erst nach Einwilligung
(`emulate` in `AppInstall`, gespeichert im lokalen Override) setzt oraOS
auf ARM64 für Dienste ohne natives Image `platform: linux/amd64`.
Die Prüfung des globalen binfmt-Status und des QEMU-Handlers mit Flag F
erfolgt auch vor einem Update. Details stehen in der [ARM-Anleitung](docs/arm64.md).


```
catalog/schema/app.schema.json          JSON-Schema für app.yaml (make lint-catalog)
backend/internal/apps/catalog/jellyfin/
  app.yaml                              Metadaten
  compose.yaml                          gewöhnliche Compose-Datei mit ${ORAOS_…}-Variablen
  icon.svg
```

Enthalten sind 31 Apps (Liste, Variablen und Platzhalter:
`catalog/README.md`).

`app.yaml` (Auszug):

```yaml
id: jellyfin
name: Jellyfin
version: "latest-1"            # Image-Tag + eigene Revision
category: [media]
description: { de: "Filme, Serien und Musik streamen", en: "Stream movies, shows and music" }
web: { port: web, path: "/" }   # Link „Öffnen“ in der Oberfläche
ports:
  - { name: web, container: 8096, default: 8096, protocol: tcp }
volumes:                        # werden zu Ordnern im App-Dataset
  - { name: config, description: { de: "Einstellungen", en: "Settings" } }
  - { name: media, shared: true, description: { de: "Medien (bestehende Freigabe wählbar)", en: "Media (pick an existing share)" } }
env:
  - { name: TZ, value: "{{system.timezone}}" }
requirements: { memoryMB: 1024 }
```

- `compose.yaml` bleibt eine **normale** Compose-Datei; Werte kommen über eine
  `.env`-Datei, die `orad` schreibt (`ORAOS_PORT_WEB=8096`,
  `ORAOS_VOL_CONFIG=/mnt/tank/apps/jellyfin/config`, generierte Passwörter …).
  Kein eigener Template-Mechanismus nötig, Compose übernimmt die Ersetzung.
- Katalog-Apps laufen auf `latest` bzw. dem Tag, den der Hersteller empfiehlt
  (z. B. `stable`, `release`, bei Nextcloud die Hauptversion `35-apache`).
  Datenbanken bleiben auf ihrer Hauptversion (`postgres:17-alpine`,
  `valkey:9-alpine`), weil ein Sprung dort eine Migration braucht. Ein Tag ist
  Pflicht, Variablen im Tag und feste Digests lehnt `make lint-catalog` ab.
- `version` ist der Tag plus eigene Revision (`latest-1`, `35-1`). Eine neue
  Revision (geänderte Compose-Datei, neue Hauptversion) zeigt bei installierten
  Apps ein Update an.

### 10.3 Update-Prüfung (`apps/registry.go`, `apps/updates.go`)

- Täglich um 05:00 Uhr (Ortszeit) fragt `orad` bei der Registry des
  Herstellers (Docker Hub, GHCR, Quay, lscr.io …) nach, auf welchen Digest der
  Tag jeder laufenden App gerade zeigt – per `HEAD` auf das Manifest, anonym
  mit Bearer-Token, ohne Image-Schichten zu laden (bei Docker Hub kein Pull).
  Verglichen wird mit `RepoDigests` des lokalen Images (`docker image inspect`).
- Nur bei einem neuen Digest wird die echte Versionsnummer nachgeschlagen:
  bei Docker Hub über einen Tag mit Nummer, der auf denselben Digest zeigt,
  sonst über das Label `org.opencontainers.image.version` der
  Image-Konfiguration (Plattform des Geräts aus dem Index).
- Der HTTP-Client erreicht nur öffentliche Adressen und folgt Weiterleitungen
  nur auf https. Fehler der Registry stehen im Status, die Apps laufen weiter.
- Ergebnis: `imageVersion`, `newVersion`, `imageUpdate` je App; ein Update
  wird nur einmal gemeldet (Benachrichtigung „Update verfügbar“). Apps mit
  „Automatisch aktualisieren“ werden direkt aktualisiert (`compose pull` +
  `up -d`, danach `image prune`). Läuft gerade eine Sicherung, wartet die
  Prüfung. Mit `ORAD_UPDATE_CHECK=off` (bzw. im Entwicklungsmodus) ist die
  tägliche Prüfung aus; „Jetzt prüfen“ geht trotzdem.
- API: `GET /apps` liefert zusätzlich `updates` (letzte/nächste Prüfung,
  Fehler, Anzahl), `POST /apps/updates/check` startet eine Prüfung (Ereignis
  `apps.updates`), `PUT /apps/{id}/autoupdate` schaltet das automatische
  Update je App (nur Admins).

**App- und VM-Sicherungen auf externen Zielen.** `GET /backup-targets`
listet für Administratoren unterstützte Einhängungen unter `/mnt/` und
`/media/` auf. `internal/backupdest` bindet die Zielkennung in `folder` an
Pfad, Dateisystemtyp und UUID bzw. Quelle. Bei jedem Öffnen prüft es am
Deskriptor die Mount-ID und öffnet `oraos-backups` ohne Links oder Wechsel
des Dateisystems. Ein fehlendes Ziel hat keinen lokalen Ersatz.

**Verschlüsselung und Prüfung.** `internal/backupcrypt` verwaltet die
Schlüssel für App- und VM-Archive. Bei aktivierter Verschlüsselung läuft der
Archivstrom durch age. Fehlt der Schlüssel, bricht die Sicherung ab.
Die verschlüsselte Sicherung der Einstellungen nimmt das Schlüsselmaterial
mit auf. `internal/backup` koordiniert geplante und manuelle Prüfungen
und den Probelauf in temporären Ordnern.

**Externe Speicher.** `/storage/external` verwaltet als Admin USB, SMB 3,
NFS 4 und WebDAV. `internal/external` trennt die Zugangsdaten unter
`/var/lib/oraos/external/` von den Einhängungen unter `/mnt/oraos/`.
USB-Geräte werden unter der Plattensperre erneut geprüft. Die Befehle
laufen über `sysexec`, WebDAV zusätzlich über `oraos-cloud@.service`.
FUSE-Dateien werden zum Prüfen nach dem Hochladen erneut geöffnet.

**Domain-Proxy.** `/system/domains` verwaltet Hostnamen, Zertifikate und
Ziel-Apps. `internal/gateway` startet erst mit der ersten Domain einen
separaten TLS-Listener. SNI und HTTP-Host müssen übereinstimmen.
Als Ziel sind die ausdrücklich bestätigte oraOS-Verwaltung oder der
lokale Web-Port einer installierten HTTP-App möglich. Eigene Domains
und Schlüssel liegen in `gateway/` unter dem Datenverzeichnis, getrennt
von der Sicherung der Einstellungen. ACME nutzt TLS-ALPN-01.

**Update-Schutz.** `protectUpdates` im App-Sicherungsplan ist optional
und unabhängig vom Zeitplan. Vor dem Update ermittelt `internal/apps`
unter der App-Sperre die Image-Digests der tatsächlich installierten
Container. Fehlt ein Digest oder schlägt die Sicherung fehl, entfällt
das Update. Für `*.update.tar.gz` gilt eine getrennte Aufbewahrung von
drei Archiven je App und Ziel. Erst nach Erfolg wird gekürzt, wobei
der jüngste abweichende Image-Stand erhalten bleibt. Ein lokal gespeicherter
Prüfwert bindet die frühere Katalogvorlage an die App, ihre Einstellungen
und ihren Speicherort. Auch bei einer Übereinstimmung gelten die aktuellen
Freigaben für Geräte, Mounts und Netzwerk. Bei der Wiederherstellung setzt eine
temporäre zweite Compose-Datei die gespeicherten Digests ausschließlich
für die geprüften Dienste und Repositorys. Der Tag bleibt für spätere
Updates erhalten. Automatische Updates der App werden deaktiviert.

### 10.2 Installation

1. Prüfen: Pool vorhanden, genug RAM, Ports frei (eigene Apps aus der
   Datenbank + tatsächlich belegte Ports des Systems) – bei Konflikt wird ein
   freier Port vorgeschlagen.
2. Dataset `<pool>/apps/<id>` anlegen (mit `org.oraos:app=<id>`), Unterordner
   für die Volumes.
3. `compose.yaml` und `.env` nach `/var/lib/oraos/apps/<id>/` schreiben.
4. `docker compose -p oraos-<id> up -d`, Fortschritt (Image-Download) als
   Auftrag.
5. Starten/Stoppen/Aktualisieren/Entfernen ebenso über `docker compose`;
   Entfernen fragt, ob das Dataset bleiben soll (Löschen = Regel 2).

**Prüfung jeder Compose-Datei** (Katalog-Apps beim Katalog-Update, eigene
Compose-Dateien beim Hochladen): `orad` lässt `docker compose config` die
endgültige Form erzeugen (Variablen ersetzt, `extends`/`include` aufgelöst)
und prüft **diese** – und zwar noch einmal **unmittelbar vor jedem
`docker compose up`** (Installation, Update, Neustart nach Änderung), damit
eine zwischendurch geänderte `.env` nichts durchschmuggelt. Folgendes wird **hart abgelehnt** – keine Warnung, die
man wegklicken kann:

- `privileged: true`, `pid: host`, `ipc: host`, `userns_mode: host`,
  `cgroup: host`, `security_opt` mit `unconfined`;
- `devices`, die auf Blockgeräte zeigen (`/dev/sd*`, `/dev/nvme*`, `/dev/zd*`,
  `/dev/disk/*`, `/dev/md*`, `/dev/mapper/*`, `/dev/zfs`);
- Einhängen des Docker-Sockets (`/var/run/docker.sock`, `/run/docker.sock`)
  oder von Systempfaden (`/`, `/etc`, `/boot`, `/dev`, `/proc`, `/sys`, `/root`,
  `/var/lib/oraos`, `/var/lib/docker` …);
- Host-Einhängungen außerhalb des eigenen App-Datasets bzw. der Freigaben,
  die der Nutzer der App ausdrücklich zugewiesen hat – das gilt auch für
  benannte Volumes, die per `driver_opts` (`type: none`, `o: bind`,
  `device: <Host-Pfad>`) einen Host-Ordner einhängen, und für andere
  Volume-Treiber als `local`;
- gefährliche `cap_add` (u. a. `SYS_ADMIN`, `SYS_MODULE`, `SYS_RAWIO`,
  `SYS_PTRACE`, `NET_ADMIN`, `DAC_READ_SEARCH`, `ALL`).

`network_mode: host` ist nur für Apps auf einer festen Erlaubnisliste im
Katalog zulässig (derzeit Home Assistant – Geräteerkennung per mDNS/SSDP –
sowie frps/frpc, deren Tunnel-Ports erst zur Laufzeit feststehen),
sonst ebenfalls abgelehnt. Eigene Compose-Dateien bleiben im Bereich
„Erweitert“ und brauchen zusätzlich eine ausdrückliche Bestätigung.

**Docker-Daten**: Images und Container liegen unter `/var/lib/docker` auf der
Systemplatte, **App-Daten** im App-Dataset auf dem Pool. So hängt der Start von
Docker nicht davon ab, dass der Pool importiert ist, und App-Daten lassen sich
pro App snapshotten.

---

### LXC-Systemcontainer

`internal/lxc` verwaltet ausschließlich unprivilegierte Container im lokalen
Incus-Projekt `oraos`. Die REST- und WebSocket-Verbindungen zu Incus laufen
über `/var/lib/incus/unix.socket`. Keine Netzwerk-API, keine zusätzlichen
Gruppenrechte für Konten. Ein bestehendes fremdes Projekt, ein fremdes
Netz oder ein fremder Storage-Pool werden nicht übernommen. Die vier
Linux-Images stammen vom Simple Streams-Server von Linux Containers.
Container laufen ohne geerbte Profile, mit getrennter UID/GID-Zuordnung
und ohne Nesting. Der Kernel wird mit dem Host geteilt.

`/api/v1/lxc` und das HTTPS-Terminal sind Verwaltern vorbehalten. Der
Server lässt ausschließlich festgelegte Aktionen und Felder zu. Verwerfende
Aktionen erfordern eine Vorschau und eine einmalige, drei Minuten gültige,
an Sitzung, Anfrage und Objekt gekoppelte Bestätigung. Mutationen laufen
seriell, mit Audit und Zeitlimit. Im Terminal startet nur `/bin/login -f root`
im ausgewählten Gast. Die Sitzung wird regelmäßig geprüft. Ein- und
Ausgaben des Terminals werden nicht aufgezeichnet.

Die Incus-Speicher liegen lokal oder in einem eigenen, zufällig benannten
ZFS-Unterbaum pro Pool. Die Speicherverwaltung blendet diese Datasets aus,
sperrt direkte Änderungen und prüft vor der Pool-Löschung auf Belegung.
Die Einrichtung von LXC-Speicher nutzt dieselbe Poolsperre wie ein Löschplan.
Das private Netz `oraosbr0` wird beim ersten Bedarf eingerichtet. Bei Docker
mit FORWARD-Policy DROP erlaubt `oraos-lxc-forward.service` den ausgehenden
IPv4-Verkehr dieses Subnetzes über den Standard-Uplink und den zugehörigen
Rückverkehr hinter den bestehenden Regeln.

Mit `lan:<Schnittstelle>` erhält der Container neben `eth0` (privates
Netz für DHCP und DNS) eine geroutete Incus-Karte `lan0` mit fester IPv4.
Incus setzt eine /32-Route und Proxy-ARP auf der gewählten Schnittstelle.
Die Host-Adresse und die Standardroute des Hosts bleiben unverändert.
oraOS prüft bei Anlage, Bearbeiten, Start und Neustart das Subnetz und
die bekannten Belegungen. Rollback prüft beim gestoppten Container nur
auf Konflikte mit anderen Containern. So lässt sich eine veraltete
Netzwerkzuordnung vor dem Start korrigieren. Incus prüft beim Start
zusätzlich auf antwortende Geräte. Klone und wiederhergestellte Kopien verlieren
die LAN-Karte, damit es keine doppelten IP-Adressen gibt.
Bei Docker mit FORWARD DROP ergänzt `oraos-lxc-lan@.service` für die
Lebensdauer des veth die Regeln für diese Adresse auf der gewählten
Schnittstelle und für andere LAN-Container am Host. Beim Docker-Start
werden die Regeln erneut geprüft. Nach ifup stellt `oraos-network` nur
solche Proxy-ARP-Einträge wieder her, die zur aktuellen Schnittstelle,
ihrem Netz und der aktiven Containerroute passen.

Der Zeitplan startet um 03 Uhr Ortszeit mit Nachholversuchen in derselben
Stunde. Die Archive in `/var/lib/oraos-lxc/backups` sind lokale, unverschlüsselte
Incus-Exporte mit SHA-256-Prüfsumme. Sie sind unabhängig von der
Systemkonfiguration und den Sicherungen der VMs. Details in [docs/lxc.md](docs/lxc.md).

### Virtuelle Maschinen

`internal/vms` verwaltet x86-64-Gäste unabhängig von Docker. KVM wird dafür nur auf amd64 verwendet. Auf ARM64 erfolgt die Emulation über QEMU TCG. Nur Verwalter
dürfen `/api/v1/vms` nutzen. In `-dev` bleibt die Funktion deaktiviert.
Pro VM liegen Konfiguration, reservierte RAW-Datei und optionale ISO-Kopie
unter `/var/lib/oraos-vms/<id>` außerhalb von Dateien und Systemsicherung.
Eine neue VM erscheint erst nach vollständiger Kopie durch atomare Umbenennung.

Beim Erstellen nimmt `iso` weiterhin einen Pfad aus „Dateien“ an. Mit
Vorlage wählt `auto` das Debian-13-Netinst-Abbild (amd64) oder die deutsche
Windows-11-ISO (x64), `auto:en` die englische Windows-ISO. Debian-Version und
SHA-256 stammen aus `SHA256SUMS`, die Windows-Daten von Microsofts
Downloadseite und Connector. Falls dieser keinen Link ausstellt, darf der
Verwalter einen befristeten x64-ISO-Link von Microsoft einfügen. Der Dienst
beschränkt Quellen und Weiterleitungen auf festgelegte HTTPS-Hosts. Er prüft
Länge, freien Platz, SHA-256 und das ISO/UDF-Format vor der Freigabe. Von
der Downloadadresse bleibt nur der Dateiname im Gastprofil.

`internal/files` sichert mit `FolderJobs` die gewählten Ordner über dieselben Ziele und Schlüssel. Der Dienst liest die temporäre Datei zur Prüfung vollständig zurück. Beim Wiederherstellen wird erst nach erfolgreicher Prüfung ein neuer Ordner sichtbar. `/files/chunk` bindet Teilsendungen an die Sitzung und reicht sie an den regulären Upload weiter. Nach 30 Minuten ohne Aktivität verwirft der Dienst den Zwischenstand.

`internal/vms` sichert laufende Gäste über QMP und ausgeschaltete direkt aus deren Verzeichnis. `POST /vms/{id}/backup`
schreibt ein komprimiertes Archiv in einen Zielordner aus „Dateien“.
`/vm-backups` verwaltet die Archive unabhängig vom aktuellen Inventar.
Die Wiederherstellung prüft das Manifest, die vorgegebenen Dateinamen,
Größen und Prüfsummen und veröffentlicht eine neue ausgeschaltete VM.
Ein Archiv enthält gegebenenfalls auch ISO, TPM und UEFI. Die Prüfsummen
erkennen Schäden. Der optionale [Schutz der Sicherungen](docs/backup-protection.md)
verschlüsselt auch VM-Archive beim Schreiben.
`internal/vmbackup` plant die täglichen Läufe und räumt je VM erst nach
einer erfolgreichen Sicherung im Zielordner auf.

`oraos-vm@.service` startet QEMU unter einer eigenen dynamischen Kennung.
systemd bindet Platte und schreibgeschützte ISO in den privaten Mount-Namensraum
ein. Die Instanzkennung besteht aus 16 zufälligen Hex-Zeichen. Die Startparameter
enthalten weder den Anzeigenamen noch den ISO-Quellpfad. Die Netzwerkkarte
nutzt standardmäßig User-Mode-NAT ohne Portweiterleitung. Für das Heimnetz
erstellt ein kurzer privilegierter Helfer ein Macvtap-Gerät an einem geprüften
Ethernet-Anschluss. Er übergibt den offenen Deskriptor über den systemd-FD-Store
an QEMU. Nach dem Stopp entfernt er nur das Gerät mit passender Instanzkennung.
VNC und QMP verwenden Unix-Sockets
im privaten Laufzeitverzeichnis. Der WebSocket für noVNC verlangt denselben
Origin und prüft während der Verbindung regelmäßig die Admin-Sitzung.

Ohne Vorlage und mit Debian 13 startet die VM mit BIOS und VirtIO.
Die Vorlage Windows 11 nutzt Q35, UEFI mit Microsoft-Schlüsseln, SATA,
e1000e und ein emuliertes TPM 2.0. Der Starter führt swtpm und QEMU im
selben Dienst aus. UEFI-Variablen und TPM-Zustand gehören zur jeweiligen VM.
Sie bleiben beim ISO-Auswurf und über den Neustart hinweg erhalten und
werden mit der VM gelöscht. Das Profil bleibt Teil der Konfiguration.

Der Autostart läuft einmal je Systemstart. Eine Markierung in /run bleibt bei
einem Neustart von orad erhalten. Die Warteschlange berücksichtigt Reihenfolge
und Verzögerung je Gast. Der reguläre Start prüft den RAM erneut. Manuelle
Änderungen an einem wartenden Gast verwerfen dessen geplanten Start.

Bearbeiten und lokale Snapshots erfordern eine ausgeschaltete VM. Vor der
Plattenvergrößerung wird die Zielkonfiguration in `grow.json` gespeichert.
Die Reservierung mit `FALLOC_FL_KEEP_SIZE` lässt die bisherige Größe zunächst
unverändert. Erst danach wird die größere Platte freigegeben. Bei einem Abbruch
zählt die tatsächliche Dateigröße. Nur die vollständige Zielgröße übernimmt
die neue Konfiguration. Eine unvollständige Erweiterung wird zurückgenommen.
Größen außerhalb dieses Bereichs sperren weitere Änderungen.
Snapshots sind komprimierte Archive ohne ISO. Die Wiederherstellung entpackt
und prüft zuerst alle Dateien, übernimmt die aktuelle ISO und die Snapshots als
Hardlinks und tauscht die Verzeichnisse atomar mit `RENAME_EXCHANGE`.
Wiederherstellen und Löschen eines Snapshots erfordern eine Vorschau, die
zusätzlich die Snapshot-Kennung bindet. Beim Import eines VM-Backups sind
Heimnetz und Autostart für die neue Instanz ausgeschaltet.

Maßgeblich ist der aktuelle systemd-Zustand. Bei unbekanntem Zustand bleibt
jede Aktion gesperrt. `shutdown` sendet ein ACPI-Signal über QMP. Vor `stop`
oder `delete` erzeugt `/preview` eine fünf Minuten gültige Vorschau, gebunden
an Sitzung, VM, Aktion und Dienstlauf. Die Ausführung erfordert zusätzlich den
exakten Namen und verbraucht die Vorschau. Nur ein bestätigter Stopp gibt
den zugehörigen systemctl-Befehl über `sysexec` frei. Der Dienst protokolliert
die Aktionen und Zugriffe auf die Konsole im Audit-Log.

Vor dem Start berücksichtigt der Dienst neben dem freien RAM auch noch
nicht belegte RAM-Zusagen an laufende Gäste. Für die Abrechnung liegt jeder
Dienst direkt in der system.slice. Ohne lesbare cgroup zählt die volle Zusage.
Der Ein/Aus-Befehl der Weboberfläche verlangt ausgeschaltete Gäste und
sperrt neue Starts während des Übergangs. Der systemd-IP-Filter für Loopback
setzt cgroup-BPF-Unterstützung auf dem Host voraus. Die lokalen DNS-Stubs
unter 127.0.0.53 und 127.0.0.54 sind ausgenommen.

## 11. Netzwerk, HTTPS, Erreichbarkeit

- **Avahi**: Hostname `oraos` → `oraos.local`; Dienste `_https._tcp`,
  `_http._tcp`, `_smb._tcp`, `_adisk._tcp` (Time Machine).
- **HTTPS**: Beim ersten Start erzeugt `orad` ein selbstsigniertes Zertifikat
  (ECDSA P-256, 10 Jahre, SAN: `oraos.local`, Hostname, aktuelle IPs) unter
  `/var/lib/oraos/tls/`. Der Fingerabdruck steht auf dem Bildschirm des Servers,
  damit man die Browser-Warnung prüfen kann.
- **HTTP :80** leitet auf HTTPS um. `http://oraos.local` funktioniert also als
  Einstieg.
- **Fernzugriff** (optional, Phase 5+): Tailscale oder WireGuard; standardmäßig
  aus. Die Oberfläche ist nie direkt aus dem Internet erreichbar, es sei denn,
  der Nutzer richtet das selbst ein.

---

## 12. Benachrichtigungen

- Kanäle: **E-Mail** (SMTP mit STARTTLS/TLS), **ntfy** (HTTP-POST an eigenen
  oder öffentlichen Server), **Telegram** (Bot-Token + Chat-ID).
- Anlässe: Pool degradiert/fehlerhaft, Platte ausgefallen, SMART-Warnung,
  Scrub mit Fehlern, Resilver fertig, Speicher > 80 % / > 90 %, App abgestürzt,
  Update verfügbar.
- Entprellung: gleiche Meldung höchstens einmal pro Stunde, Entwarnung wird
  gemeldet. „Test senden“-Knopf pro Kanal.
- Nichts wird ohne Einrichtung durch den Nutzer nach außen geschickt.

---

## 13. Updates und Installation

- **Paket**: `oraos` (enthält `orad` mit eingebetteter Oberfläche und
  App-Katalog, systemd-Units, Zedlet, Samba-/Avahi-Grundkonfiguration,
  Update-Skript). Hängt ab von `samba`, `avahi-daemon`, `smartmontools` u. a.;
  empfohlen werden `zfsutils-linux`, `zfs-zed`, `docker.io`, `docker-cli`,
  `docker-compose`, `unattended-upgrades`, `libnss-mdns` (Einzelheiten:
  `packaging/README.md`).
- **Bezugsquelle**: GitHub-Releases (`oraos_X.Y.Z_amd64.deb`, `oraos_X.Y.Z_arm64.deb`, `install.sh`, [Pi-Abbild](docs/arm64.md),
  `SHA256SUMS`, `SHA256SUMS.sig`, optional ISO mit `.sha256` und `.sha256.sig`), gebaut von `.github/workflows/release.yml`
  bei jedem Tag `vX.Y.Z`. Ein eigenes APT-Repository gibt es (noch) nicht.
- **oraOS-Updates**: `orad` fragt 10 Minuten nach dem Start und danach
  täglich die GitHub-API nach dem neuesten Release (es werden keine
  Gerätedaten gesendet) und meldet eine neue Version per Benachrichtigung; in
  der Oberfläche unter *System* auch per Knopf. Installieren (nur
  Administratoren, mit Audit-Eintrag):
  1. `orad` prüft zuerst die Ed25519-Signatur von `SHA256SUMS`, lädt
     genau ein Paket für die laufende Architektur und Version, vergleicht die
     SHA-256-Prüfsumme und legt es als
     `/var/lib/oraos/updates/pending.deb` ab.
  2. `orad` startet `oraos-update.service` (eigener Dienst, weil apt beim
     Update auch `orad` beendet).
  3. `oraos-update` prüft Name, Architektur und Version noch einmal,
     installiert mit `apt`, schreibt `result.json` und startet `orad` neu;
     die Oberfläche zeigt danach das Ergebnis.
- **Debian-Updates**: `unattended-upgrades` täglich
  (`/etc/apt/apt.conf.d/21oraos-auto-upgrades`); Kernel- und ZFS-Updates
  baut DKMS automatisch mit.
- **Sicherung der Einstellungen**: unter *System* als Datei herunterladbar,
  verschlüsselt mit einem Passwort (Argon2id + AES-256-GCM). Beim
  Wiederherstellen wird die Datei geprüft und beim nächsten Start von `orad`
  übernommen. Daten auf den Pools sind nicht enthalten (dafür Snapshots bzw.
  eine eigene Datensicherung).
- **Installation auf vorhandenem Debian 13**: `install.sh` prüft root,
  Debian 13 und die Paketarchitektur (amd64 oder arm64), lädt Paket und Prüfsummen, vergleicht die Prüfsumme,
  schaltet `contrib` frei, installiert ZFS (`zfs-dkms`), oraOS, Samba, Avahi,
  Docker und automatische Sicherheitsupdates – alles aus Debian – und zeigt
  am Ende Adresse und Einrichtungs-Code. Platten fasst es nie an. Optionen:
  `ORAOS_NO_ZFS=1`, `ORAOS_NO_DOCKER=1`, `ORAOS_BASE_URL=…` (Tests).
  Aktualisieren geht auch, indem man das Skript erneut ausführt.
- **Installations-ISO** (`installer/live-build/`): Debian 13 mit oraOS, gebaut
  mit live-build, ohne Debian-Installer. Startmenüs (GRUB für UEFI, isolinux
  für BIOS) und Startbild im ora-Stil (`config/bootloaders/`). Standard ist
  „oraOS installieren“: Kernel-Parameter `oraos.install` startet
  `orad installer` (`backend/internal/installer/`, Oberfläche
  `web/src/installer/`) – am Bildschirm in einem Kiosk-Browser (Cage + Firefox ESR,
  `http://127.0.0.1:8090`, nur Loopback), im Netzwerk über HTTPS (Port 443,
  eigenes Zertifikat) mit Zugangscode (≈ 40 Bit, Rate-Limit; `oraos.code=`
  gibt ihn vor, `oraos.noremote` schaltet den Fernzugriff ab). Gefragt werden
  Rechnername, Zeitzone, Tastatur, Konto und Zielplatte; die Zielplatte wird
  nie vorbelegt und per Seriennummer bestätigt (Regel 2). Ablauf: GPT
  (BIOS-Boot, ESP, ext4) → squashfs des Mediums kopieren → Konfiguration,
  Live-Pakete/Kiosk entfernen, Konto anlegen → DKMS, initramfs, GRUB für BIOS
  und UEFI (`--removable`). Kein Internet nötig. „Rettungssystem“ ist eine
  Live-Konsole ohne `orad`/SSH/Installer. Das ZFS-Modul wird nicht
  mitgeliefert (CDDL), sondern am Ende der Installation per DKMS auf dem
  Rechner gebaut. SSH-Schlüssel, Maschinen-ID und
  dkms-Schlüssel werden beim Bauen entfernt und auf jedem Rechner neu erzeugt.
  `.github/workflows/iso.yml` baut die ISO im Release und startet sie in QEMU
  (Gesundheitsprüfung der Weboberfläche, Prüfung des Startmenüs).
- **Echtheit ab 0.39.0.** Die Release-Pipeline signiert die unveränderten
  Bytes von `SHA256SUMS` für Paket und Installationsskript. Das Secret
  `ORAOS_RELEASE_KEY` liegt im GitHub-Environment `oraos-release` für
  Versions-Tags (`v*`). Seit v0.70.7 signiert ein zweiter Job die Datei
  `oraos-X.Y.Z-amd64.iso.sha256` nach dem QEMU-Test. Jeder Signaturschritt
  erhält den Schlüssel auf einem eigenen Runner und führt dort keine
  Programme aus dem Build aus. Der öffentliche
  Schlüssel `backend/internal/system/release.pub` ist in `orad` und
  `installer/netinstall/install.sh` hinterlegt. Bei einem Wechsel des
  Schlüssels muss zuerst ein mit dem alten Schlüssel signiertes Update den
  neuen Vertrauensanker ausliefern. Das zuerst geladene Skript muss aus
  einer vertrauenswürdigen Quelle stammen. ISO und Release-Text sind von
  der Paketsignatur ausgenommen.
- **Secure Boot**: Debian-DKMS signiert selbst gebaute Module mit einem
  eigenen Maschinen-Schlüssel (`/var/lib/dkms/mok.key`, `/var/lib/dkms/mok.pub`;
  erzeugen mit `dkms generate_mok`, falls nicht vorhanden). Damit der Kernel ihn
  akzeptiert, muss er einmalig in die UEFI-MOK-Liste: `mokutil --import
  /var/lib/dkms/mok.pub` (fragt ein Einmal-Passwort ab) → Neustart → im blauen
  MOK-Manager „Enroll MOK“ bestätigen. In 0.1 steht das als Anleitung in
  `installer/live-build/README.md`; alternativ Secure Boot ausschalten.

---

## 14. API

- REST unter `/api/v1`, JSON, Zeitangaben RFC 3339 (UTC), Größen in Bytes
  (Formatierung macht die Oberfläche).
- Einheitliches Fehlerformat:
  `{"error":{"code":"pool_name_taken","message":"Diesen Namen gibt es schon."}}`.
  `code` ist stabil (für Programme und Übersetzungen), `message` ist für
  Menschen und folgt der Sprache des Kontos.
- **OpenAPI 3.1** in `backend/api/openapi.yaml` ist die Vertragsquelle. Sie
  wird unter `/api/v1/openapi.yaml` ausgeliefert; ein Test
  (`internal/api/spec_test.go`) vergleicht die registrierten Routen mit der
  Spezifikation.
- Lang laufende Aktionen: `202 Accepted` + Auftrags-ID, Fortschritt per
  WebSocket bzw. `GET /api/v1/jobs/{id}`.
- Bereiche: Gesundheit/Version, Einrichtung (`/setup`), Anmeldung/Sitzung/CSRF
  (`/auth/*`), Platten + SMART (`/disks`), Pools und Layout-Empfehlung
  (`/pools`, `/pools/layouts`), Trockenlauf-Pläne (`/plans`,
  `/plans/{id}/execute`), Aufträge (`/jobs`), Audit-Log (`/audit`,
  `/audit/verify`), Konten, Freigaben und Snapshots, Benachrichtigungen,
  Apps sowie System (Update, Sicherung). Details in der OpenAPI-Datei.

---

## 15. Repository-Aufbau

```
oraos/
├── ARCHITECTURE.md        dieses Dokument
├── README.md
├── LICENSE                (GNU GPLv3)
├── Makefile               Build, Tests, Prüfungen, Paket, ISO, Test-VM (make help)
├── backend/
│   ├── go.mod
│   ├── api/openapi.yaml   API-Vertrag
│   ├── cmd/orad/          Einstiegspunkt
│   └── internal/          Pakete aus Abschnitt 3.1
│       └── apps/catalog/  die 8 Apps (app.yaml, compose.yaml, icon.svg)
├── web/                   React-Oberfläche (wird in orad eingebettet)
├── catalog/
│   └── schema/app.schema.json   Schema für app.yaml
├── packaging/
│   ├── deb/               Debian-Paket `oraos` (make deb)
│   ├── systemd/           orad.service, oraos-update.service
│   ├── update/            oraos-update (installiert geprüfte Updates)
│   ├── apt/               automatische Debian-Updates
│   ├── samba/ avahi/ zed/ Grundkonfiguration, oraos.local, ZFS-Ereignisse
├── installer/
│   ├── netinstall/        install.sh für vorhandenes Debian 13
│   └── live-build/        Installations-ISO (make iso)
├── .github/workflows/     ci.yml (Tests, Paket), release.yml (Tag → Release), iso.yml (ISO + QEMU-Test)
├── scripts/vm/            Test-VM (QEMU/KVM und Hyper-V) und Integrationstest-VM
├── scripts/dev/           Prüfskripte (z. B. Katalog)
├── tests/package/         Paket + Installer im Debian-13-Chroot (make test-package)
├── tests/integration/     Hinweise zu den Integrationstests (Code: backend/internal/itest)
└── docs/adr/              Architektur-Entscheidungen
```

---

## 16. Entwicklung und Tests

**Grundsatz: Nie auf echten Platten mit Daten.** Alles, was Platten anfasst,
läuft in der Test-VM (1 Systemplatte + 5 Datenplatten, siehe
`scripts/vm/README.md`).

| Ebene | Was | Wo | Befehl |
|---|---|---|---|
| Unit-Tests | Platz-Berechnung, Empfehlung, Paarbildung, Validierung, Befehlsaufbau, Parser (mit aufgezeichneten JSON-Ausgaben), Auth | überall (auch ohne ZFS) | `make test` |
| Integrationstests | echter `orad` + echtes OpenZFS in einer Wegwerf-VM (QEMU, mit KVM oder ohne per TCG): Einrichtung, Inventur, Systemplatte gesperrt, Pools anlegen über die API, Regel 3/4/5, Audit, Neustart (`backend/internal/itest`); später Ausfall, Tausch, Erweiterung | Wegwerf-VM (`scripts/vm/oraos-itest.sh`), als root, Build-Tag `integration` | `make itest-image` (einmalig), `make test-integration` |
| Ausfall-Szenarien | virtuelle Platte im laufenden Betrieb entfernen/ersetzen | VM | `make vm-fail-disk DISK=3`, `make vm-replace-disk DISK=3` |
| Oberfläche | ESLint + TypeScript-Prüfung; Ende-zu-Ende-Tests (Playwright gegen die VM) sind offen | überall | `make web-lint` |
| Paket + Installer | `oraos`-Paket und `install.sh` in einem frischen Debian-13-Chroot installieren, entfernen, erneut installieren | Linux mit sudo + mmdebstrap | `make test-package` |
| ISO | ISO bauen, in QEMU starten (Rettungssystem mit `oraos.live=1`), `/api/v1/health` und Startmenü prüfen | GitHub Actions (`iso.yml`) | `make iso` (nur bauen) |

- **Datei-vdevs** sind nur im Integrationstest erlaubt (Build-Tag
  `integration`); das normale `orad` lehnt alles außer `/dev/disk/by-id/…` ab.
- **Fake-Executor**: Für Unit-Tests ersetzt ein Fake den echten `sysexec` und
  zeichnet auf, welche Befehle gebaut wurden – so wird Regel 6 ohne
  Systemzugriff getestet.
- **Prüfungen**: `gofmt`, `go vet`, Regel-6-Prüfung, `shellcheck`, Katalog-Schema (`make lint`), `eslint`/`tsc` (`make web-lint`).
- **Hinweis Entwicklungs-Server:** Der Projekt-Server ist ein LXC-Container
  ohne KVM und ohne ZFS-Modul. Build und Unit-Tests laufen direkt; der
  Integrationstest läuft dort in einer QEMU-VM ohne KVM (TCG, langsamer). Das
  Gast-System baut `oraos-itest.sh image` mit `mmdebstrap` (Debian 13 +
  `zfs-dkms`), ganz ohne Cloud-Image. Die interaktive Test-VM
  (`oraos-testvm.sh`) braucht weiterhin KVM oder Hyper-V.

---

## 17. Phasenplan und Stand

Alle Phasen sind in **0.1 (Testversion)** umgesetzt. Offen bzw. als Nächstes:
Ende-zu-Ende-Tests der Oberfläche, Secure-Boot-Schritt im
Installer, eigenes Katalog-Repository.

| Phase | Inhalt | Ergebnis |
|---|---|---|
| **0 – Grundlage** | Repo-Struktur, dieses Dokument, Test-VM-Skripte, `orad`-Grundgerüst | `make build`, `make test`, `make vm-create` |
| **1 – Backend-Kern** | Plattenerkennung, Systemplatte, SMART, ZFS-Pools anlegen/anzeigen mit Trockenlauf + Sicherheitsregeln, `sysexec`, Auth-Grundlage, SQLite, REST-API + OpenAPI, Unit- und Integrationstests | Pool in der VM per API anlegen |
| **2 – Weboberfläche** | Login, Einrichtungsassistent, Dashboard, Speicherverwaltung | Einrichtung komplett im Browser |
| **3 – Freigaben, Benutzer, Snapshots, Benachrichtigungen** | Samba, Time Machine, Konten, Snapshot-Zeitpläne, E-Mail/ntfy/Telegram | Netzlaufwerk am PC/Mac nutzbar |
| **4 – App-Store** | Katalog-Repository, die ersten 8 Apps, eigene Compose-Datei | Jellyfin & Co. per Klick |
| **5 – Installation** | Installationsskript für vorhandenes Debian, ISO mit live-build, Update-Mechanismus | oraOS auf echter Hardware |

---

## 18. Offene Entscheidungen und Vorschläge

Diese Punkte weichen von der Vorgabe ab oder ergänzen sie. **Nichts davon wird
ohne OK des Projektinhabers umgesetzt.**

| # | Thema | Vorschlag | Begründung |
|---|---|---|---|
| 1 | Lizenz | **GNU GPLv3** (`GPL-3.0-only`) – entschieden am 15.12.2026 | Copyleft: veränderte Weitergaben müssen offen bleiben; orad ruft die ZFS-Werkzeuge nur als Programme auf, daher kein Konflikt mit der CDDL von OpenZFS |
| 2 | Schutz des Einrichtungsassistenten | Ohne vorab eingerichteten ISO-Admin 8-stelliger Einrichtungs-Code auf dem Server-Bildschirm/Journal (≈ 40 Bit, Rate-Limit) | Sonst kann jedes Gerät im Heimnetz als Erstes den Admin anlegen |
| 3 | Docker-Quelle | Debian-Pakete `docker.io` + `docker-compose` statt Docker-eigenem Repository | Sicherheitsupdates über Debian, kein Fremd-Repository, signiert; dafür etwas ältere Versionen |
| 4 | SQLite-Treiber | `modernc.org/sqlite` (reines Go) | Statisches Programm ohne cgo, einfacher Cross-Build |
| 5 | Secure Boot (ISO) | Installer prüft den MOK von DKMS (`/var/lib/dkms/mok.key`/`.pub`, sonst `dkms generate_mok`), meldet ihn per `mokutil --import` an und führt durch „Enroll MOK“ beim Neustart – **0.1:** nur Anleitung (`mokutil` von Hand, siehe `installer/live-build/README.md`) | DKMS signiert `zfs-dkms` mit diesem Schlüssel; solange er nicht in der Firmware eingetragen ist, lädt das Modul bei aktivem Secure Boot nicht |
| 10 | Platten ohne Seriennummer | Gesperrt; WWN als Ersatz nur im Entwicklungsmodus (Hyper-V-Test-VM) | Regel 2/4 verlangen die Seriennummer; Hyper-V liefert oft nur eine WWN |
| 6 | Einzelne Platte | Pool aus 1 Platte erlauben, aber mit deutlicher Warnung | Vorgabe nennt es nicht; viele fangen mit einer Platte an |
| 7 | Katalog-Ort | **0.1:** in `orad` eingebettet (`backend/internal/apps/catalog/`), später eigenes Git-Repository (signierte Tags) | Programm und Katalog passen immer zusammen; Trennung, sobald Apps unabhängig aktualisiert werden sollen |
| 8 | Go-Modulpfad | `oraos` als Platzhalter, später z. B. `github.com/<org>/oraos` | Hängt davon ab, wo das Repository öffentlich liegt |
| 9 | Privilegien-Trennung | Phase 1–4: `orad` als root mit Whitelist + systemd-Härtung; danach prüfen, ob ein separater privilegierter Helfer lohnt | Gleiches Sicherheitsziel, weniger Komplexität am Anfang |
| 11 | Frühe Veröffentlichung | Vorschau-Releases auf GitHub seit 0.0.1 (15.12.2026); **0.1 als Testversion** mit ISO (16.12.2026) | Früh installierbar und testbar; deutlich als Testversion markiert. Signierte Paketprüfsummen seit 0.39.0 |
