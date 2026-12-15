# catalog – App-Katalog (ab Phase 4)

Pro App ein Ordner `apps/<id>/` mit

| Datei          | Inhalt |
|----------------|--------|
| `app.yaml`     | Metadaten nach `schema/app.schema.json` (Name, Kategorie, Ports, Ordner, Beschreibung DE/EN) |
| `compose.yaml` | gewöhnliche Docker-Compose-Datei; Werte über `${ORAOS_…}` aus der `.env`, die orad schreibt |
| `icon.svg`     | Symbol (quadratisch) |

Startset: Jellyfin, Nextcloud, Immich, Vaultwarden, Home Assistant,
AdGuard Home bzw. Pi-hole, Paperless-ngx, Syncthing.

Regeln: Images mit fester Version, Daten nur in den deklarierten Ordnern.
**Hart verboten** (orad lehnt die App ab): `privileged`, Docker-Socket,
Blockgeräte, Host-Pfade außerhalb der App-Ordner, `pid`/`ipc: host`,
gefährliche `cap_add`; `network_mode: host` nur für Apps auf der
Erlaubnisliste (Home Assistant). Details: ARCHITECTURE.md, Abschnitt 10.2.
Der Katalog wandert später in ein eigenes Git-Repository.
