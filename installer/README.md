# installer – Installation

- `netinstall/` – Installationsskript für ein vorhandenes Debian 13 „Trixie“ (amd64)
  - `install.sh` – lädt `SHA256SUMS` und `oraos_*_amd64.deb` aus dem neuesten
    GitHub-Release, prüft die Prüfsumme und installiert das Paket mit `apt`.
    Der Platzhalter `@ORAOS_REPO@` wird beim Release durch `owner/name` ersetzt.
    Zum Testen: `ORAOS_BASE_URL=file:///pfad/zu/dist bash install.sh`.
  - `render.sh` – setzt den Repository-Namen ein und ergänzt `SHA256SUMS`
    (`make install-script REPO=owner/name`).
- `live-build/` – Installations-ISO mit grafischem Debian-Installer (siehe live-build/README.md)
