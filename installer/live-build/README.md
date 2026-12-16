# oraOS-Installations-ISO

Baut ein startfähiges Abbild (`oraos-<VERSION>-amd64.iso`) für USB-Sticks und
virtuelle Maschinen. Es enthält Debian 13 „Trixie“ mit oraOS und allem, was
oraOS braucht: Samba, Avahi, Docker und ZFS.

## Benutzen

1. ISO und `.sha256` aus dem Release laden und prüfen:
   `sha256sum -c oraos-<VERSION>-amd64.iso.sha256`
2. Auf einen USB-Stick schreiben (z. B. mit balenaEtcher oder
   `sudo dd if=oraos-….iso of=/dev/sdX bs=4M status=progress conv=fsync`).
   **Achtung:** Alles auf dem Stick wird gelöscht.
3. Vom Stick starten. Im Startmenü ist **„oraOS installieren“** vorausgewählt –
   mit Enter bestätigen.
4. Der Installer fragt nur noch:
   - den Namen und das Passwort für Ihr Konto (bekommt Administratorrechte),
   - die Platte, auf die oraOS kommt – **diese Platte wird vollständig gelöscht**.
     Nehmen Sie die Systemplatte (z. B. eine kleine SSD), nicht die Datenplatten.
     Die Datenplatten richten Sie später in der Weboberfläche ein.
5. Nach dem Neustart zeigt der Bildschirm die Adresse der Weboberfläche
   (`https://oraos.local` oder die IP-Adresse) und den Einrichtungscode.

Während der Installation braucht der Rechner **Internet per Netzwerkkabel**
(Debian-Spiegel für Sicherheitsupdates). Sprache, Tastatur (deutsch) und
Zeitzone (Europe/Berlin) sind fest eingestellt.

Am Ende übersetzt der Installer das ZFS-Modul für den Rechner. Das dauert
einige Minuten – bitte nicht abbrechen.

### Secure Boot

Das ZFS-Modul wird auf dem Rechner selbst übersetzt und ist nicht von Debian
signiert. Bei eingeschaltetem Secure Boot lädt der Kernel es nicht. Entweder
Secure Boot im BIOS/UEFI ausschalten oder den Schlüssel unter
`/var/lib/dkms/mok.pub` mit `sudo mokutil --import /var/lib/dkms/mok.pub`
eintragen (nach dem Neustart im blauen MOK-Menü bestätigen).

### Rettungssystem

Die Einträge **„Rettungssystem“** starten das System direkt vom Stick, ohne
etwas zu installieren – nur eine Konsole (Benutzer `oraos`, Passwort `live`)
für Notfälle. oraOS-Dienst und SSH laufen dort nicht. ZFS lässt sich bei
Bedarf mit `sudo dkms autoinstall && sudo modprobe zfs` nachladen
(braucht einige Minuten).

## Bauen

```sh
make deb VERSION=0.1.0     # Paket
make iso VERSION=0.1.0     # ISO (sudo, live-build, ~8 GB frei, Internet)
```

Direkt: `sudo installer/live-build/build-iso.sh dist/oraos_0.1.0_amd64.deb [AUSGABE] [ARBEITSORDNER]`.
Mit `ORAOS_ISO_CONFIG_ONLY=1` entsteht nur die live-build-Konfiguration (schnelle Prüfung).

Im Release baut der Workflow `.github/workflows/iso.yml` die ISO in einem
Debian-13-Container und startet sie testweise in QEMU (Rettungssystem mit
`oraos.live=1`, Prüfung von `/api/v1/health`).

## Aufbau

| Datei | Zweck |
|---|---|
| `build-iso.sh` | `lb config` mit festen Werten, Startmenü anpassen, `lb build` |
| `config/package-lists/oraos.list.chroot` | Pakete des Systems (Recommends sind aus) |
| `config/hooks/normal/7000-oraos.hook.chroot` | prüft das ZFS-Modul, entfernt es und den dkms-Schlüssel, sperrt orad/SSH im Rettungssystem |
| `config/hooks/normal/7000-oraos-menu.hook.binary` | GRUB-Menü (UEFI) auf Deutsch |
| `config/includes.installer/preseed.cfg` | Antworten für den Debian-Installer |

### Sicherheit

- Keine gemeinsamen Geheimnisse im Abbild: SSH-Schlüssel, Maschinen-ID und der
  dkms-Signaturschlüssel werden beim Bauen entfernt und auf jedem Rechner neu
  erzeugt. TLS-Zertifikat und Einrichtungscode erzeugt orad beim ersten Start.
- Kein root-Passwort; das erste Konto bekommt `sudo`.
- Die Zielplatte und das Löschen bestätigt immer die Person selbst – das ist
  nicht vorbelegt.
- Das fertige ZFS-Modul wird nicht verteilt (Lizenz: ZFS steht unter CDDL,
  Linux unter GPL – wie bei Debian wird nur der Quelltext ausgeliefert).
