# oraOS

**Ein einfaches Betriebssystem für den Heimserver / NAS** – auf Basis von
Debian 13 „Trixie“ (amd64) mit OpenZFS, Docker-App-Store und einer
Weboberfläche, die ohne Fachwissen bedienbar ist.

> **Status: Phase 0 (Grundgerüst) – Vorschauversion.** Noch nicht für echte
> Daten geeignet. Bitte nur in einer Test-VM ausprobieren.

## Was oraOS werden soll

- **Einrichtung in wenigen Minuten** – Assistent im Browser unter
  `http://oraos.local`: Admin anlegen, Platten auswählen, fertig.
- **Speicher in Alltagssprache** – „Spiegeln“, „Eine Platte darf ausfallen“,
  „Zwei Platten dürfen ausfallen“, „Paare“ statt mirror/RAIDZ-Fachbegriffen.
- **Daten-Sicherheit zuerst** – die Systemplatte ist gesperrt, jede
  zerstörerische Aktion zeigt vorher die exakten Befehle und muss durch
  Eintippen des Pool-Namens bzw. der Seriennummer bestätigt werden.
- **Freigaben & Benutzer** – Samba (Windows/macOS/Linux), Time Machine.
- **App-Store** – Jellyfin, Nextcloud, Immich, Vaultwarden, Home Assistant,
  Pi-hole/AdGuard, Paperless-ngx, Syncthing u. a. per Docker Compose.
- **Alles lokal** – keine Telemetrie, keine Cloud-Pflicht.

Die vollständige Planung steht in [ARCHITECTURE.md](ARCHITECTURE.md).

## Installation (Vorschau)

Voraussetzung: ein frisch installiertes **Debian 13 „Trixie“ (amd64)** mit
systemd – am besten in einer VM. Die Vorschau installiert bisher nur den
Hintergrunddienst `orad` (lauscht auf `127.0.0.1:8080`); Platten werden
**nicht** angefasst, ZFS und Docker werden noch nicht installiert.

```sh
curl -fsSL https://github.com/MarcelRuh/oraOS/releases/latest/download/install.sh | sudo bash
```

Frisches Debian ohne `curl`/`sudo`? Dann als root (`su -`):

```sh
wget -qO- https://github.com/MarcelRuh/oraOS/releases/latest/download/install.sh | bash
```

Das Skript prüft System und Architektur, lädt das Paket aus dem neuesten
Release, vergleicht die SHA-256-Prüfsumme und installiert es mit `apt`.
Wer das Skript vorher lesen möchte: erst herunterladen, ansehen, dann mit
`sudo bash install.sh` starten.

**Manuell** (ohne Skript): `oraos_X.Y.Z_amd64.deb` und `SHA256SUMS` von der
[Release-Seite](https://github.com/MarcelRuh/oraOS/releases/latest) laden, dann

```sh
sha256sum -c --ignore-missing SHA256SUMS
sudo apt install ./oraos_X.Y.Z_amd64.deb
```

**Prüfen:** `orad -version`, `systemctl status orad`,
`curl http://127.0.0.1:8080/api/v1/health`
**Aktualisieren:** das Installationsskript erneut ausführen.
**Entfernen:** `sudo apt remove oraos` (bzw. `purge` inkl. `/etc/default/orad`;
`/var/lib/oraos` bleibt erhalten).

## Aufbau des Repositorys

| Ordner                 | Inhalt                                                    |
|------------------------|-----------------------------------------------------------|
| `backend/`             | Go-Backend `orad` (ein einzelnes Programm, systemd-Dienst) |
| `web/`                 | Weboberfläche (React + TypeScript + Vite + Tailwind) – ab Phase 2 |
| `catalog/`             | App-Katalog: Compose-Vorlagen + Metadaten, Schema         |
| `packaging/`           | systemd-Unit, Debian-Paket (`oraos`, `make deb`)          |
| `installer/`           | Installationsskript für Debian 13; ISO (live-build) ab Phase 5 |
| `.github/workflows/`   | CI und Release (Tag `vX.Y.Z` → GitHub-Release)            |
| `scripts/vm/`          | Test-VM: 1 Systemplatte + 5 virtuelle Datenplatten        |
| `tests/integration/`   | Integrationstests (ZFS mit Datei-vdevs, nur in der VM)    |
| `docs/adr/`            | Architektur-Entscheidungen (eine Datei pro Entscheidung)  |

## Schnellstart für Entwickler

Voraussetzungen: Go ≥ 1.24, `make`, optional `shellcheck`.

```sh
make help      # alle Befehle anzeigen
make build     # baut build/orad (statisch, linux/amd64)
make test      # Unit-Tests + Prüfungen
make run       # startet orad lokal auf http://127.0.0.1:8080
curl http://127.0.0.1:8080/api/v1/health
make deb VERSION=0.1.0                 # dist/oraos_0.1.0_amd64.deb + SHA256SUMS
make install-script REPO=konto/oraos   # dist/install.sh für ein Release
```

**Release veröffentlichen:** Tag setzen und pushen (`git tag v0.1.0 && git push
origin v0.1.0`). Der Workflow `release.yml` testet, baut Paket und
Installationsskript und legt das GitHub-Release an.

### Test-VM

Entwickelt und getestet wird **nur in einer VM** – nie auf einem Rechner mit
echten Daten. Die VM hat eine Systemplatte und fünf leere virtuelle
Datenplatten.

**Linux mit QEMU/KVM** (`scripts/vm/oraos-testvm.sh`, Debian-Cloud-Image,
eingerichtet per cloud-init, Platten mit festen Seriennummern) – über `make`:

```sh
make vm-create            # VM + Platten anlegen
make vm-start             # starten
make vm-fail-disk DISK=3  # Plattenausfall simulieren
make vm-replace-disk DISK=3
```

**Windows 11 Pro mit Hyper-V** (`scripts/vm/oraos-testvm.ps1`) – die
`make`-Ziele gelten hier nicht, stattdessen in PowerShell (als Administrator)
im Ordner `scripts\vm`:

```powershell
.\oraos-testvm.ps1 -Action create       # VM + Platten anlegen, Debian-ISO prüfen
.\oraos-testvm.ps1 -Action start        # beim ersten Mal: Debian-Installer
.\oraos-testvm.ps1 -Action fail-disk -Disk 3
.\oraos-testvm.ps1 -Action replace-disk -Disk 3
.\oraos-testvm.ps1 -Action status       # Zustand und IP-Adressen
```

Hyper-V meldet für die virtuellen Platten oft nur eine WWN statt einer
Seriennummer; `orad` akzeptiert das nur im Entwicklungsmodus (siehe
ARCHITECTURE.md, Regel 3). Alle Schritte stehen in
[scripts/vm/README.md](scripts/vm/README.md).

## Grundsätze

1. Die Systemplatte kann nie für einen Pool ausgewählt werden.
2. Zerstörerische Aktionen: Trockenlauf-Vorschau → Bestätigung durch
   Eintippen → Eintrag im Audit-Log.
3. Platten werden nur über `/dev/disk/by-id/` angesprochen.
4. Vor jeder Änderung wird geprüft, ob es noch dieselbe Platte ist
   (Seriennummer + Größe).
5. Platten mit Partitionen/Dateisystemen werden als „enthält Daten“ markiert.
6. Systembefehle nur über eine Whitelist mit geprüften Parametern – nie über
   zusammengesetzte Shell-Befehle.
7. Anmeldung mit Sitzungen, CSRF-Schutz, Rate-Limiting und Argon2id.

## Lizenz

oraOS steht unter der **GNU General Public License, Version 3**
(SPDX: `GPL-3.0-only`) – vollständiger Text in [LICENSE](LICENSE).

Copyright © 2026 die oraOS-Mitwirkenden.

Die Apps im Katalog (Jellyfin, Nextcloud usw.) sind eigenständige Programme
mit ihren eigenen Lizenzen; oraOS startet nur ihre offiziellen Container-Images.
