# packaging – Debian-Paket und Systemdienste

- `systemd/orad.service` – Dienst für orad (Härtung wird in Phase 1 in der VM geprüft)
- `deb/` – Paket `oraos`, gebaut mit `make deb VERSION=X.Y.Z` (ohne debhelper,
  reproduzierbar über `SOURCE_DATE_EPOCH`) → `dist/oraos_X.Y.Z_amd64.deb` + `SHA256SUMS`
  - `build-deb.sh` – stellt das Paket zusammen
  - `postinst`, `prerm`, `postrm` – Dienst aktivieren/starten bzw. stoppen;
    fassen nie Pools, Platten oder `/var/lib/oraos` an
  - `orad.default` → `/etc/default/orad` (Konfigurationsdatei, bleibt bei Updates erhalten)
  - `copyright` – Lizenzangabe (GPL-3.0-only)

Ab Phase 5 kommen Zedlet, Samba-Grundkonfiguration und die Abhängigkeiten
(`zfs-dkms`, `samba`, `docker.io` …) dazu.
