# packaging – Debian-Paket und Systemdienste

Gebaut mit `make deb-all VERSION=X.Y.Z` (ohne debhelper, reproduzierbar über
`SOURCE_DATE_EPOCH`) → `dist/oraos_X.Y.Z_amd64.deb`, `dist/oraos_X.Y.Z_arm64.deb` und `SHA256SUMS`.
Einzelne Pakete lassen sich mit `make deb ARCH=arm64 VERSION=X.Y.Z` oder `ARCH=amd64` bauen. Der Paketbau vergleicht den ELF-Header mit dem Ziel.
Getestet mit `make test-package` (Installieren, Entfernen, erneut Installieren
in einem frischen Debian-13-Chroot).

| Ordner / Datei | Ziel im System | Zweck |
|---|---|---|
| `deb/build-deb.sh` | – | stellt das Paket zusammen (orad mit eingebetteter Oberfläche und App-Katalog) |
| `deb/postinst`, `prerm`, `postrm` | – | Dienst aktivieren/starten bzw. stoppen, Samba einbinden/austragen |
| `deb/orad.default` | `/etc/default/orad` | Einstellungen von orad (bleibt bei Updates erhalten) |
| `deb/copyright` | `/usr/share/doc/oraos/copyright` | Lizenz (GPL-3.0-only) |
| `systemd/orad.service` | `/usr/lib/systemd/system/` | Dienst für orad (mit systemd-Härtung) |
| `systemd/oraos-packages.service`, `update/oraos-packages` | `/usr/lib/systemd/system/`, `/usr/lib/oraos/` | prüft Debian- und ZFS-Pakete und installiert die bestätigte Liste unter der gemeinsamen Update-Sperre |
| `systemd/oraos-update.service`, `update/oraos-update` | `/usr/lib/systemd/system/`, `/usr/lib/oraos/` | installiert ein von orad geprüftes Update (siehe ARCHITECTURE.md, Abschnitt 13) |
| `network/ifup-dns.sh`, `network/dhcpcd-dns.sh` | `/etc/network/if-up.d/oraos-dns`, `/usr/lib/dhcpcd/dhcpcd-hooks/21-oraos-dns` | `orad restore-dns` ergänzt fehlende Nameserver in einer von dhcpcd erzeugten Datei aus den statischen Einstellungen der Karte mit der aktiven IPv4-Standardroute. Vorhandene Nameserver, Symlinks und resolvconf haben Vorrang. |
| `network/if-local.sh` | `/etc/network/if-up.d/oraos-local`, `/etc/network/if-down.d/oraos-local` | Lenkt Antworten lokaler Zusatzadressen im eigenen Subnetz über die jeweilige Karte (Regel 30500, Tabelle 100000 + Schnittstellenindex). Begrenzt ARP bei gemeinsamem Netz auf die beteiligten Karten und nimmt die Änderungen bei ifdown zurück. |
| `systemd/oraos-network@.service`, `network/oraos-network` | `/usr/lib/systemd/system/`, `/usr/lib/oraos/` | stellt die Netzwerkeinstellung um bzw. zurück (System → Netzwerk, mit Bestätigungsfrist) |
| `samba/oraos-global.conf` | `/etc/samba/` | Grundeinstellungen für Windows und macOS (inkl. Time Machine) |
| `avahi/oraos.service` | `/etc/avahi/services/` | Weboberfläche im Heimnetz bekannt machen (`https://oraos.local`) |
| `zed/all-oraos.sh` | `/etc/zfs/zed.d/` | meldet ZFS-Ereignisse (z. B. Plattenausfall) an orad |
| `apt/21oraos-auto-upgrades` | `/etc/apt/apt.conf.d/` | tägliche Sicherheitsupdates von Debian |

**Abhängigkeiten:** `Depends` systemd, passwd, udev, util-linux,
ca-certificates, samba, avahi-daemon, smartmontools, apt, python3-apt · `Recommends`
zfsutils-linux, zfs-zed, docker.io, docker-cli, docker-compose,
unattended-upgrades, libnss-mdns. ZFS kommt aus `contrib` und wird von
`install.sh` bzw. der ISO eingerichtet.

**Was die Skripte tun – und was nicht:**
- `postinst` legt den Systembenutzer `oraos-share` an (Besitzer der
  Freigaben), bindet `oraos-global.conf` und `oraos-shares.conf` in
  `/etc/samba/smb.conf` ein (eigene Einträge bleiben erhalten) und startet
  Dienste nur, wenn systemd läuft. Ein Startfehler von orad bricht die
  Installation nicht ab; die Ursache steht im Journal (`journalctl -u orad`).
- Das Paket enthält keine Geheimnisse: TLS-Zertifikat, Einrichtungs-Code und
  Schlüssel erzeugt orad beim ersten Start auf dem Gerät.
- Nie angefasst werden Pools, Platten und `/var/lib/oraos` – auch nicht bei
  `apt purge`.
