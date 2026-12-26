# installer – Installation

- `netinstall/` – Installationsskript für ein vorhandenes Debian 13 „Trixie“ (amd64 oder arm64)
  - `install.sh` – lädt `SHA256SUMS` und `SHA256SUMS.sig` aus dem neuesten
    GitHub-Release, prüft die Ed25519-Signatur mit OpenSSL und lädt
    genau das `.deb` für `dpkg --print-architecture`. Nach der SHA-256-Prüfung installiert es das Paket mit `apt`.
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
- `raspberrypi/` – [ARM64-Abbild für Raspberry Pi 4 und 5](../docs/arm64.md) mit automatischer Ersteinrichtung.
- `live-build/` – Installations-ISO für amd64 mit eigenem grafischem oraOS-Installer (siehe live-build/README.md)
  (`make iso VERSION=X.Y.Z`; im Release automatisch über `.github/workflows/iso.yml`)

Test: `make test-package VERSION=X.Y.Z` installiert Paket und Skript in einem
frischen Debian-13-Chroot (sudo, mmdebstrap).

Für einen lokalen Pi-4-Test nach dem Abbildbau brauchst du QEMU mit
dem Modell `raspi4b`, `file`, `cpio` und das statische ARM64-Programm aus
Debians Paket `busybox-static:arm64`. Mit
`BUSYBOX_ARM64=/pfad/zu/busybox make test-pi4 VERSION=X.Y.Z`
starten der Pi-Kernel und der enthaltene oraOS-Dienst im Entwicklungsmodus.
Der Test prüft die lokale Statusabfrage im Test-initramfs. Firmware, Netzwerk,
ZFS und Einrichtung auf einer echten SD-Karte müssen separat getestet werden.
