# oraOS-Installations-ISO

Baut ein startfähiges Abbild (`oraos-<VERSION>-amd64.iso`) für USB-Sticks und
virtuelle Maschinen. Es enthält Debian 13 „Trixie“ mit oraOS und allem, was
oraOS braucht: Samba, Avahi, Docker und ZFS – und den **eigenen grafischen
oraOS-Installer** (kein Debian-Installer).

## Benutzen

1. ISO, Prüfsumme und Signatur aus demselben Release laden und
   [die ISO prüfen](#iso-prüfen).
2. Auf einen USB-Stick schreiben (z. B. mit balenaEtcher oder
   `sudo dd if=oraos-….iso of=/dev/sdX bs=4M status=progress conv=fsync`).
   **Achtung:** Alles auf dem Stick wird gelöscht.
3. Vom Stick starten (BIOS oder UEFI). Im Startmenü ist
   **„oraOS installieren“** vorausgewählt – mit Enter bestätigen oder kurz
   warten.
4. Der oraOS-Installer erscheint direkt auf dem Bildschirm (Maus und Tastatur
   genügen). Alternativ von einem anderen Rechner im Netzwerk:
   `https://<IP-Adresse>` öffnen und den **Zugangscode** eingeben – Adresse,
   Code und Fingerabdruck des Zertifikats stehen auf dem Bildschirm.
5. Der Installer fragt:
   - den Namen des Rechners (Vorschlag `oraos`), Zeitzone und Tastatur,
   - Name und Passwort Ihres Kontos (Vorschlag `sysadmin`, bekommt `sudo` und
     ist zugleich der erste Verwalter der Weboberfläche),
   - die Platte, auf die oraOS kommt – **diese Platte wird vollständig gelöscht**.
     Zur Bestätigung tippen Sie ihre Seriennummer ein. Nehmen Sie die
     Systemplatte (z. B. eine kleine SSD, mindestens 8 GB), nicht die
     Datenplatten – die richten Sie später in der Weboberfläche ein.
6. Am Ende **„Neu starten“** wählen und den Stick abziehen. Danach zeigt der
   Bildschirm die Adresse der Weboberfläche (`https://oraos.local` oder die
   IP-Adresse). Melden Sie sich dort direkt mit dem Konto aus Schritt 5 an.
   Ein Einrichtungscode oder ein zweites Konto ist nicht nötig.

Lokales Konto und Webkonto starten mit demselben Namen und Passwort. Spätere
Passwortänderungen werden nicht abgeglichen. Ändern Sie das Passwort bei Bedarf
an beiden Stellen.

Die Installation braucht **kein Internet**: Das System wird vom Stick kopiert.
Am Ende übersetzt der Installer das ZFS-Modul für den Rechner. Das dauert
einige Minuten – bitte nicht abbrechen.

Aufteilung der Zielplatte (GPT): 1 MiB BIOS-Boot, 512 MiB EFI-Systempartition,
Rest ext4 für das System. Eine Swap-Partition gibt es nicht. GRUB wird für
BIOS und UEFI eingerichtet; die Platte startet also in beiden Modi.

### ISO prüfen

Ab v0.70.7 ist die SHA-256-Prüfsumme der ISO mit dem oraOS-Release-Schlüssel
signiert. Kopiere [release.pub](../../backend/internal/system/release.pub)
aus einer bereits vertrauenswürdigen Kopie von oraOS in einen leeren Ordner.
Lege die ISO, die gleichnamige Datei mit der Endung `.sha256` und die
Signatur `.sha256.sig` dazu. Setze im folgenden Beispiel die gewünschte
Version ein und führe die Befehle in diesem Ordner aus.

```sh
iso=oraos-0.70.7-amd64.iso
openssl pkeyutl -verify -pubin -inkey release.pub -rawin \
  -in "$iso.sha256" -sigfile "$iso.sha256.sig" && \
  sha256sum --strict -c "$iso.sha256"
```

Schreibe die ISO erst bei gültiger Signatur und erfolgreichem Prüfsummenvergleich
auf den Stick. Die Datei `SHA256SUMS` im Release gilt für das Debian-Paket
und das Installationsskript.

### Startmenü

| Eintrag | Wirkung |
|---|---|
| **oraOS installieren** | Standard: grafischer Installer (`oraos.install`) |
| oraOS installieren (sicherer Grafikmodus) | dasselbe mit `nomodeset` u. a. für schwierige Grafikkarten |
| Rettungssystem (ohne Installation / abgesicherter Modus) | Konsole vom Stick, siehe unten |
| Werkzeuge … | UEFI: Firmware-Einstellungen, Medium prüfen · BIOS: Hardware-Erkennung · beide: Neu starten, Ausschalten |

**Wenn der Bildschirm nach der Auswahl stehen bleibt**

Wähle beim nächsten Start **„oraOS installieren (sicherer Grafikmodus)“**.
Der Parameter `nomodeset` gilt nur für diesen Start. Falls die Oberfläche
weiterhin fehlt, drücke nach etwa einer Minute **Strg + Alt + F2**.
Läuft der Installer mit Netzwerkzugang, zeigt die Konsole die HTTPS-Adresse,
den Zugangscode und den Zertifikatsfingerabdruck. Öffne die Adresse auf
einem zweiten Rechner im selben Netz und vergleiche den Fingerabdruck,
bevor du den Code eingibst. Teile den Code auch auf Fotos nicht mit.

Zusätzliche Kernel-Parameter (im Menü mit `e` bzw. `Tab` ergänzen):

- `oraos.code=ABCD-2345` – Zugangscode vorgeben (8–32 Buchstaben/Ziffern,
  Bindestriche zählen nicht). Ohne Angabe würfelt der Installer einen.
- `oraos.noremote` – Fernzugriff abschalten; der Installer ist dann nur am
  Bildschirm bedienbar.

### Virtuelle Maschinen

Der Installer erkennt Platten an ihrer Seriennummer. VirtIO-Platten haben
von sich aus keine – bitte eine setzen, sonst sind sie gesperrt:

- Proxmox: Hardware → Festplatte → Erweitert → „Seriennummer“
- QEMU: `-drive file=disk.qcow2,if=none,id=d0 -device virtio-blk-pci,drive=d0,serial=ORA0001`
- libvirt: `<serial>ORA0001</serial>` im `<disk>`-Element

SATA- und SCSI-Platten (auch virtuelle) melden meist selbst eine Seriennummer.

### Secure Boot

Der Stick und das installierte System starten mit shim und dem von Debian
signierten GRUB. Das ZFS-Modul wird aber auf dem Rechner selbst übersetzt und
ist nicht von Debian signiert – bei eingeschaltetem Secure Boot lädt der Kernel
es nicht. Entweder Secure Boot im BIOS/UEFI ausschalten oder im installierten
System den Schlüssel eintragen:
`sudo mokutil --import /var/lib/dkms/mok.pub` (nach dem Neustart im blauen
MOK-Menü bestätigen).

### Rettungssystem

Die Einträge **„Rettungssystem“** starten das System direkt vom Stick, ohne
etwas zu installieren – nur eine Konsole (Benutzer `oraos`, Passwort `live`)
für Notfälle. oraOS-Dienst, Installer und SSH laufen dort nicht. Das Live-System
startet ZFS erst auf Wunsch, da die ISO nur den Quelltext des Moduls enthält.
Die Einstellung gilt bis zum Neustart und bleibt auf der ISO. ZFS lässt
sich bei Bedarf mit `sudo dkms autoinstall && sudo modprobe zfs` nachladen
(braucht einige Minuten).

## Bauen

```sh
make deb VERSION=0.1.0     # Paket
make iso VERSION=0.1.0     # ISO (sudo, live-build, ~8 GB frei, Internet)
```

Der direkte Aufruf lautet `sudo installer/live-build/build-iso.sh dist/oraos_0.1.0_amd64.deb [AUSGABE] [ARBEITSORDNER]`.

Jeder Lauf nutzt einen eigenen Unterordner in `ARBEITSORDNER` (Standard
`/var/tmp`). Nach Erfolg, Fehler oder regulärem Abbruch entfernt das Skript
diesen Unterordner. Bei aktiven Einhängungen oder einem ausgetauschten
Ordner bleibt er mit einem Hinweis stehen. ISO und Prüfsumme liegen nach
Erfolg in `AUSGABE` (Standard ist der Ordner des Pakets). Scheitert
`lb build`, bleibt das Protokoll in `ARBEITSORDNER/build.log` oder ohne
drittes Argument in `AUSGABE/oraos-<VERSION>-amd64.build.log`. Ist dieser
Name belegt, erhält das neue Protokoll einen eindeutigen Zusatz.

Nach einem Stromausfall oder `SIGKILL` bleiben `oraos-iso-XXXXXX` in
`ARBEITSORDNER` und `.oraos-iso-XXXXXX` in `AUSGABE` stehen. Der nächste Lauf mit
denselben Ordnern meldet sie samt Größe und Befehl, löscht aber nichts (braucht
Python 3). `sudo python3 -I scripts/dev/cleanup.py select PFAD` zeigt die Vorschau,
`--yes` löscht. Läuft live-build noch oder ist im Ordner etwas eingehängt, lehnt
der Befehl ab. Einhängungen zeigt `findmnt`. Reste in einem eigenen
`ARBEITSORDNER` listet `sudo python3 -I scripts/dev/cleanup.py list --dir ORDNER`.

Mit `ORAOS_ISO_CONFIG_ONLY=1` bleibt die erstellte Konfiguration zur Prüfung
erhalten. Ist `ARBEITSORDNER` neu oder leer, liegt sie in `ARBEITSORDNER/config`.
Andernfalls nennt das Skript den eigenen Unterordner.

Im Release baut der Workflow `.github/workflows/iso.yml` die ISO in einem
Debian-13-Container und prüft Paketliste und Startmenüs. Er prüft auch, ob
die Intel-Firmware `i915/adlp_guc_70.bin` im Live-System und in jedem
Startabbild mit dem Treiber `i915` enthalten ist. In QEMU startet er
das Rettungssystem, prüft `/api/v1/health`, installiert oraOS und testet
den Start mit BIOS und UEFI. Erst danach prüft ein separater Job die
SHA-256-Datei, signiert sie mit dem Release-Schlüssel und veröffentlicht
ISO, Prüfsumme und Signatur zusammen im Release.

Für eine nachträgliche Veröffentlichung im Workflow **ISO** als Quelle und
als Eingabe denselben Release-Tag wählen. Die geschützte Umgebung
`oraos-release` gibt den Schlüssel nur bei einem Tag frei. Bleibt die
Eingabe leer, entsteht ein Testartefakt ohne Veröffentlichung.

## Aufbau

| Datei | Zweck |
|---|---|
| `build-iso.sh` | `lb config` mit festen Werten (ohne Debian-Installer), Version ins Startbild, `lb build` und Bereinigung |
| `config/package-lists/oraos.list.chroot` | Pakete des Systems und des Installers (Recommends sind aus) |
| `config/bootloaders/` | Startmenüs im ora-Stil: GRUB (UEFI), isolinux (BIOS), Startbild `splash.svg` |
| `config/hooks/normal/7000-oraos.hook.chroot` | prüft das ZFS-Modul, entfernt es und den dkms-Schlüssel, sperrt orad/SSH im Rettungssystem, richtet Installer- und Kiosk-Dienst ein |
| `config/hooks/normal/7000-oraos-menu.hook.binary` | prüft die fertigen Startmenüs (Einträge, Startbild, keine Reste des Debian-Installers) |
| `config/hooks/normal/7100-oraos-size.hook.binary` | schreibt `live/filesystem.size` (entpackte Größe des Systemabbilds) – daraus berechnet der Installer den Kopierfortschritt; live-build legt die Datei bei squashfs nicht an |

Der Installer selbst ist Teil von orad (`orad installer`, Quelltext in
`backend/internal/installer/`, Oberfläche in `web/src/installer/`). Er läuft
nur, wenn die Kernel-Kommandozeile `oraos.install` enthält. Am Bildschirm
zeigt ihn ein Kiosk-Browser (Cage + Firefox ESR) über `http://127.0.0.1:8090`.
Im installierten System entfernt der Installer Kiosk, Live-Pakete und seine
Dienste wieder.

### Sicherheit

- Keine gemeinsamen Geheimnisse im Abbild: SSH-Schlüssel, Maschinen-ID und der
  dkms-Signaturschlüssel werden beim Bauen entfernt und auf jedem Rechner neu
  erzeugt. Das TLS-Zertifikat erzeugt orad beim ersten Start.
- Der Installer erzeugt bei jedem Start ein eigenes TLS-Zertifikat und einen
  zufälligen Zugangscode (40 Bit). Anmeldeversuche über das Netzwerk sind
  begrenzt (5 pro Minute je Adresse). Am Bildschirm ist keine Anmeldung nötig –
  der Kiosk ist nur über Loopback erreichbar.
- Kein root-Passwort; das erste Konto bekommt `sudo` und wird erster Verwalter
  der Weboberfläche.
- Die Zielplatte und das Löschen bestätigt immer die Person selbst (Eingabe
  der Seriennummer) – das ist nicht vorbelegt. Die Platte, von der der
  Installer läuft, und Platten, die gerade benutzt werden, sind gesperrt.
- Das fertige ZFS-Modul wird nicht verteilt (Lizenz: ZFS steht unter CDDL,
  Linux unter GPL – wie bei Debian wird nur der Quelltext ausgeliefert).
