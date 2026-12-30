# oraOS auf ARM64 und Raspberry Pi

**Teststand für Debian 13.** Der erste Start, ZFS und USB-Speicher auf
physischen Raspberry Pi 4 und 5 stehen noch zur Prüfung aus. Teste mit
einem leeren Medium und halte wichtige Daten auf einem anderen Gerät vor.

| Gerät | Installation |
|---|---|
| PC mit Intel- oder AMD-CPU | amd64-ISO oder Debian 13 mit dem amd64-Paket |
| ARM-Server | Debian 13 arm64 mit passendem Herstellerkernel und Kernel-Headern, dann das Installationsskript |
| Raspberry Pi 4 oder 5 | Eigenes Pi-Abbild für microSD oder bootfähige USB-SSD, alternativ vorhandenes Raspberry Pi OS Lite 64-Bit auf Trixie-Basis |
| 32-Bit-Betriebssystem (armhf) | Neuinstallation mit 64 Bit erforderlich |

## Auf vorhandenem Raspberry Pi OS Lite installieren

Für einen Pi mit laufendem Raspberry Pi OS Lite brauchst du kein neues
Abbild. Sichere wichtige Daten und prüfe auf dem Pi die Systemversion.

```sh
dpkg --print-architecture
grep -E '^(ID|VERSION_CODENAME)=' /etc/os-release
```

Fahre nur bei `arm64`, `ID=debian` und `VERSION_CODENAME=trixie` fort.
Bei `armhf` brauchst du ein 64-Bit-System. Der Installer ergänzt unter
anderem Docker, Samba und ZFS. Prüfe bei einem bereits genutzten Pi, ob
vorhandene Dienste die Ports 80 und 443 benötigen.

Dieser Block lädt den Installer für **v0.81.0**, prüft vor der Ausführung
seine SHA-256-Summe und wählt für die Paketinstallation dieselbe Version.
Der Installer prüft die signierte Paketliste und die Paketprüfsumme.

```sh
(
  set -eu
  base=https://github.com/MarcelRuh/oraOS/releases/download/v0.81.0
  work=$(mktemp -d)
  cd "$work"
  curl -fSL --proto '=https' --proto-redir '=https' "$base/install.sh" -o install.sh
  echo '5cbf5b4bafa8d5e9d8b92a19fa7c239508716dd5f917319114633430badd809e  install.sh' | sha256sum -c -
  sudo ORAOS_BASE_URL="$base" bash ./install.sh
)
```

Lass den Pi beim Bau des ZFS-Moduls am Strom. Falls passende Kernel-Header
fehlen, aktualisiere das System, starte neu und wiederhole die Installation.
Prüfe anschließend `systemctl is-active orad`, `zfs version` und `hostname -I`.
Öffne die vom Installer ausgegebene HTTPS-Adresse im lokalen Netz. Den
Einrichtungscode findest du am Pi mit `sudo head -n 1 /var/lib/oraos/setup-code`.
Halte den Code geheim. Richte Datenpools nur auf separaten, gesicherten
Datenträgern ein.

## Vor dem Start mit einem neuen Abbild

Das [Pi-Abbild](../installer/raspberrypi/build-image.sh) verwendet
[Raspberry Pi OS Lite 64-Bit](https://www.raspberrypi.com/software/operating-systems/).
Kernel, Firmware und die automatische Vergrößerung der Systempartition
stammen aus dem festgelegten Basisabbild. Das ARM64-Paket liegt bereits im
Abbild. Für die Abhängigkeiten und den ZFS-Modulbau braucht der erste
Start Internet. Verbinde Ethernet, Monitor und Tastatur vor dem Einschalten.

Bei einem veröffentlichten Release benötigst du das Abbild, `SHA256SUMS`,
`SHA256SUMS.sig` und einen bereits vertrauenswürdigen `release.pub`.
Ersetze X.Y.Z durch die Version. Brich bei einem Fehler ab.

```sh
image=oraos-X.Y.Z-raspberrypi-arm64.img.xz
openssl pkeyutl -verify -pubin -inkey release.pub -rawin -in SHA256SUMS -sigfile SHA256SUMS.sig && \
  sha256sum "$image" | grep -Fx -f - SHA256SUMS
```

Lokale Testbuilds tragen keine Release-Signatur. Verwende nur ein Abbild,
dessen Herkunft du kennst.

## Hinweise auf dem Raspberry Pi

oraOS wertet die aktuellen [Firmware-Meldungen](https://www.raspberrypi.com/documentation/computers/os.html#get_throttled)
und die verfügbaren Linux-Sensoren aus. Bei Unterspannung zuerst Netzteil
und Kabel prüfen. Bei thermischer Drosselung oder ab 80 °C die Kühlung
kontrollieren. Die Anzeige trennt aktuelle Unterspannung und Drosselung von
früheren Ereignissen seit dem letzten Start. Prüfe auch das erkannte Modell,
die Temperatur und den Takt des ersten Prozessorkerns. Ein niedriger Takt
allein kann bei wenig Last normal sein. Ohne passenden Sensor bleibt der
jeweilige Wert unbekannt.

- Sind weniger als 10 % RAM verfügbar oder ist der Swap zu mindestens
  75 % belegt, hilft die Sortierung nach RAM unter **Start → App-Verbrauch**.
  Das Zeichen **≈** kennzeichnet eine Schätzung aus dem anteiligen Speicher
  der App-Prozesse, wenn die direkte Messung fehlt.
- Bei einer SD-Karte zeigt oraOS die gemessene Schreibgeschwindigkeit an.
  Ab 1 MiB/s erscheint ein Hinweis auf hohe Schreiblast. Das ist kein
  Messwert für die Restlebensdauer. Bei dauerhaft hoher Last kannst du
  die Daten schreibintensiver Apps auf eine SSD verschieben.
- Für externe Meldungen müssen die Benachrichtigungen eingerichtet sein.
  Eine Speicherwarnung muss mindestens drei Minuten anhalten, eine hohe
  Schreiblast fünf Minuten. Dieselbe Warnung wird frühestens nach einer
  Stunde erneut versandt.

## Einen Raspberry Pi einrichten

1. Schreibe die Datei `oraos-X.Y.Z-raspberrypi-arm64.img.xz` im Raspberry Pi
   Imager als eigenes Abbild auf die microSD oder SSD. **Alle Daten auf dem
   ausgewählten Ziel werden überschrieben.** Prüfe vor dem Schreiben das Ziel.
   USB-Start setzt eine passende Bootreihenfolge voraus.
2. Starte den Pi und richte das lokale Raspberry-Pi-OS-Konto ein.
   Das Abbild enthält kein gemeinsames Passwort. Der Dienst
   `oraos-firstboot.service` installiert Pakete und baut ZFS für den
   laufenden Kernel. Das kann längere Zeit dauern. Lass die Stromversorgung
   angeschlossen.
3. Prüfe an der Konsole mit `sudo journalctl -u oraos-firstboot -b -f` den
   Fortschritt. Beende die Anzeige mit Strg+C. Der erfolgreiche Abschluss
   ist an `/var/lib/oraos-firstboot/done` erkennbar. Kontrolliere auch
   `systemctl is-active orad`, `zfs version` und `hostname -I`.
4. Öffne im Heimnetz `https://<IP-Adresse>` und lies den aktuellen
   Einrichtungs-Code lokal mit `sudo cat /var/lib/oraos/setup-code` aus.
   Lege dein eigenes oraOS-Konto an. Prüfe unter **System → Gerät** die
   Architektur, den Kernel und die ZFS-Version.
5. Richte Datenpools nur auf separaten, gesicherten Datenträgern ein.
   Die Systemplatte einschließlich der Startpartition bleibt geschützt.

Bei Problemen mit der Internetverbindung versucht systemd den Start
automatisch erneut. Prüfe nach einem Fehler die Verbindung und mit
`dkms status` sowie `uname -r` den Modulbau. Für den Pi müssen die Header
zum gestarteten Kernel passen (v8 oder 2712). Nach der Korrektur helfen
`sudo systemctl reset-failed oraos-firstboot` und
`sudo systemctl start oraos-firstboot`. Das System überspringt
abgeschlossene Einrichtungen. Raspberry Pi OS verwaltet das Netzwerk über
NetworkManager. Nutze dafür auf dem Pi `nmtui`, wenn die oraOS-Netzwerkeinstellungen
für ifupdown nicht verfügbar sind.

## Betrieb und Grenzen

- Der Debian-Installer wählt anhand von `dpkg --print-architecture` das Paket.
  Der Dienst und das Reparaturprogramm prüfen die Architektur bei Updates erneut.
- Prüfe bei Docker-Apps die Kompatibilität aller verwendeten Images.
  Unterstützung für die Architektur garantiert weder ausreichenden RAM noch
  die Verfügbarkeit einer GPU oder anderer Geräte.
- Bestehende VM-Vorlagen verwenden x86-64. Auf ARM64 erfolgt die Ausführung
  über QEMU-Softwareemulation. Für einen Pi sind native Apps meist sinnvoller.
- Für den Hardwaretest sind Kaltstart mit SD und SSD, Neustart nach
  Kernel-Update, Wiederimport eines Testpools, Samba-Übertragung und
  der Betrieb unter Dauerlast mit Temperaturkontrolle offen.

### Speicher auf Pi 4 und Pi 5 prüfen

Führe die folgenden Schritte auf jedem Modell mit separaten Testmedien durch.
Halte Modell, RAM, Systemversion, Kernel, USB-Adapter und Dateisystem fest.
Verwende nur Testdaten. Nutze für das Wiederherstellen ein frisches System.

1. Richte zwei USB-Platten für den [Abgleich im Wechsel](dateisynchronisation.md)
   ein. Wirf beide nach Abschluss sicher aus. Ändere die Quelle und verbinde
   jeweils nur eine Platte. Prüfe, dass nur der zugehörige Plan startet und
   sich der Kopierzeitpunkt der anderen Platte nicht ändert.
2. Aktiviere **Nach Neustart fortsetzen** und ein Tempolimit für eine neue,
   große Testdatei. Starte den Pi während des Kopierens regulär neu. Vergleiche
   anschließend die Prüfsummen von Quelle und Ziel. Prüfe, ob oraOS bei einem
   geschützten Zielordner bereits geschriebene Blöcke wiederverwendet hat.
3. Wiederhole die Übertragung unter Last und beobachte Temperatur, verfügbaren
   Speicher und USB-Verbindungsabbrüche. Prüfe den Zugriff auf eine SMB- oder
   NFS-Testfreigabe nach einem Neustart.
4. Öffne auf der zweiten Systemkarte die [Notfallhilfe](backup-protection.md).
   Vergleiche die Pool-ID mit der Testkopie. Nach der Wiederherstellung müssen
   die Sync-Pläne pausiert bleiben, bis du sie erneut speicherst. Stelle eine
   Testdatei an einem freien Ort wieder her und vergleiche ihren Inhalt.
5. Lasse Home während eines Abgleichs mit aktivierter Dateiliste geöffnet.
   Starte den Abgleich in einem zweiten Fenster. Prüfe, dass sich der
   Schutzstatus ohne Neuladen aktualisiert. Öffne **Sicherungsdetails** und
   vergleiche Zeitpunkt und Anzahl mit der Dateiliste.
6. Installiere eine native ARM64-Test-App mit den Standardwerten und beobachte
   Fortschritt, CPU und RAM auf Home. Vergleiche die Werte unter Last mit
   Docker. Halte auch fest, ob eine Schätzung angezeigt wird.
7. Prüfe die neun Systemreiter vom Smartphone aus. Folge einer vorliegenden
   Plattenwarnung aus dem Bericht und vergleiche die Seriennummer mit dem
   Gerät. Ein abgezogenes Testlaufwerk darf nie ein anderes Laufwerk auswählen.

Protokolliere jedes Modell getrennt. Notiere bei ausgelassenen Prüfungen
den Grund, etwa wenn keine SMART-Warnung vorliegt.

## App-Store und Sparmodus

Der Store zeigt alle 335 Einträge. In diesem Teststand haben 334 Apps
auf amd64 und 291 auf arm64 eine native Freigabe. Bei 43 weiteren Apps
kannst du die AMD64-Dienste auf ARM64 mit QEMU testen. Die Prüfung umfasst die
Architekturangaben aller beteiligten Container-Images. „Portainer Tools“
bleibt bis zur Verifikation des Images für Neuinstallationen gesperrt.
Die Angaben ersetzen keinen Installationstest jeder App. Vor einer
Veröffentlichung kannst du die Daten im Verzeichnis `backend` mit
`ORAOS_REFRESH_PLATFORMS=1 go test ./internal/apps -run TestRefreshPlatforms -v -timeout 60m`
aktualisieren. Prüfe gemeldete Ausfälle und die Katalogtests.

### Vor einem App-Update

Sichere die App-Daten auf einem getrennten Medium. Bei Guacamole wechselt
das MySQL-Image von 5.7 zu 8.0. Verwende für ein Zurücksetzen die Sicherung
von vor dem Wechsel. Die neue Vorlage richtet das Schema bei einer leeren
MySQL-Datenablage ein. Vorhandene Datenbanken und Passwörter werden nicht
neu initialisiert. Bei einer älteren Installation ohne Tabellen ist eine
[manuelle Einrichtung](https://guacamole.apache.org/doc/1.6.0/gug/guacamole-docker.html)
erforderlich. Die Weboberfläche liegt unter `/guacamole/`.

Bei tududi 1.15.1 bleibt das Datenverzeichnis `tududi_db` erhalten und
wird unter `/app/db` eingebunden. Für Uploads und Sicherungen gibt es
eigene Verzeichnisse. Prüfe vor dem Wechsel, ob Daten außerhalb der alten
Einbindung liegen. Verwende die Vorlage nur für kompatible SQLite-Daten.

### AMD64-Dienste mit QEMU testen

Wenn nur AMD64-Images verfügbar sind, zeigt der Store auf ARM64 bei
geeigneten Apps „QEMU erforderlich“. Die Emulation ist experimentell.
Sie kann erheblich langsamer sein oder scheitern, etwa bei Spielen,
Hardwarebeschleunigung, besonderen CPU-Befehlen oder 16-KiB-Kernelseiten.
Teste solche Apps mit entbehrlichen Daten. Die Einrichtung ist optional
und betrifft das gesamte Betriebssystem. oraOS installiert die Emulatoren
nicht automatisch.

Auf Debian 13 kannst du die [QEMU-Registrierung](https://packages.debian.org/trixie/qemu-user-binfmt)
als Administrator einrichten und kontrollieren.

```sh
sudo apt install qemu-user qemu-user-binfmt
cat /proc/sys/fs/binfmt_misc/status /proc/sys/fs/binfmt_misc/qemu-x86_64
```

Beide Einträge müssen `enabled` melden. Für [Docker](https://docs.docker.com/build/building/multi-platform/#install-qemu-manually)
muss die Zeile `flags` ein `F` enthalten, damit der Interpreter auch
im Container zur Verfügung steht. Lade den Store neu, wähle **Mit QEMU
testen** und erlaube die Emulation für die einzelne App. Der Store zählt
sie weiterhin nur bei den nativen AMD64-Apps. Dienste mit ARM64-Image
bleiben nativ. Die Auswahl gilt auch beim Bearbeiten und Aktualisieren der
App. Wenn QEMU fehlt, wird ein Update mit AMD64-Diensten vor dem Stoppen
abgebrochen. Ein Wechsel zu AMD64 ohne Zustimmung ist ausgeschlossen.

### Sparmodus

Bei höchstens zwei Kernen oder unter 4,5 GiB RAM aktiviert der Schreibtisch
den Sparmodus automatisch. Dann fragt er den Verbrauch von Apps, Containern
und VMs alle 20 Sekunden ab. Deine Auswahl unter **Mein Konto** hat Vorrang.

### Arbeitsspeicher der Apps

Unter **App-Verbrauch** kannst du mit einem Klick auf **RAM** oder **CPU**
nach der Auslastung sortieren. Ein weiterer Klick kehrt die Reihenfolge um.

Auf manchen Systemen liefert Docker keine RAM-Werte für laufende Apps.
Dann ermittelt oraOS den Speicherbedarf anhand der Prozesse der App.
Gemeinsam genutzte Speicherseiten zählen anteilig (PSS). Ein **≈** vor
dem Wert kennzeichnet diese Schätzung. Fehlen auch die Prozessdaten,
bleibt der Wert offen. Die Starteinstellungen des Raspberry Pi bleiben
unverändert.

## Lokaler Build

Zusätzlich zu den üblichen Build-Werkzeugen brauchst du für das Pi-Abbild
apt, e2fsprogs, fdisk, mtools, Python 3 und xz-utils. Für die ARM-Tests auf
einem amd64-Rechner wird qemu-user verwendet.

```sh
make test-platforms
make test-arm64
make deb-all VERSION=0.81.0
make pi-image VERSION=0.81.0
```

Der Abbildbau läuft ohne Root-Rechte. Mit `PI_BASE_XZ` kannst du eine lokale
Kopie des Basisabbilds verwenden. Die SHA-256-Prüfung bleibt aktiv.
