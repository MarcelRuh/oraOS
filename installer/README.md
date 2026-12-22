# installer – Installation

- `netinstall/` – Installationsskript für ein vorhandenes Debian 13 „Trixie“ (amd64)
  - `install.sh` – lädt `SHA256SUMS` und `SHA256SUMS.sig` aus dem neuesten
    GitHub-Release, prüft die Ed25519-Signatur mit OpenSSL und lädt
    `oraos_*_amd64.deb`. Nach der SHA-256-Prüfung installiert es das Paket mit `apt`.
    Der Platzhalter `@ORAOS_REPO@` wird beim Release durch `owner/name` ersetzt.
    Installiert außerdem ZFS (`contrib`, `zfs-dkms`), Samba, Avahi, Docker und
    automatische Sicherheitsupdates – alles aus Debian – und zeigt am Ende
    Adresse und Einrichtungs-Code. Platten fasst es nie an.
    Optionen (Umgebungsvariablen):
    - `ORAOS_NO_ZFS=1` – ohne ZFS (nur Freigaben auf vorhandenen Ordnern)
    - `ORAOS_NO_DOCKER=1` – ohne Docker (kein App-Store)
    - `ORAOS_BASE_URL=…` – andere Quelle, z. B. zum Testen
      `ORAOS_BASE_URL=file:///pfad/zu/dist bash install.sh`
  - `render.sh` – setzt den Repository-Namen ein und ergänzt `SHA256SUMS`
    (`make install-script REPO=owner/name`).
- `live-build/` – Installations-ISO mit eigenem grafischem oraOS-Installer (siehe live-build/README.md)
  (`make iso VERSION=X.Y.Z`; im Release automatisch über `.github/workflows/iso.yml`)

Test: `make test-package VERSION=X.Y.Z` installiert Paket und Skript in einem
frischen Debian-13-Chroot (sudo, mmdebstrap).
