# catalog – App-Katalog

Der Katalog ist in orad eingebaut: **`backend/internal/apps/catalog/<id>/`**
(per `go:embed`, damit Updates von orad und Katalog immer zusammenpassen).
Hier liegt nur das Schema für `app.yaml` (`schema/app.schema.json`);
`make lint-catalog` prüft alle Apps dagegen.

Pro App ein Ordner mit

| Datei          | Inhalt |
|----------------|--------|
| `app.yaml`     | Metadaten nach `schema/app.schema.json` (Name, Kategorie, Ports, Ordner, Einstellungen, Texte DE/EN) |
| `compose.yaml` | gewöhnliche Docker-Compose-Datei; Werte über `${ORAOS_…}` aus der `.env`, die orad schreibt |
| `icon.svg`     | Symbol (quadratisch, ohne Skripte) |

Enthalten: Jellyfin, Nextcloud, Immich, Vaultwarden, Home Assistant,
AdGuard Home, Paperless-ngx, Syncthing.

Variablen in `compose.yaml` (orad schreibt sie in die `.env` des Projekts):

| Variable              | Inhalt |
|-----------------------|--------|
| `ORAOS_PORT_<NAME>`   | Port auf dem Server (vorgeschlagen oder vom Nutzer gewählt) |
| `ORAOS_VOL_<NAME>`    | Ordner im App-Dataset `<pool>/apps/<id>/<name>`; Ordner mit `shared: true` kann der Nutzer auf eine Freigabe legen (Einstellung `folder_<name>`) |
| `TZ`                  | Zeitzone des Geräts |
| eigene Namen aus `env:` | Werte mit Platzhaltern, siehe unten |

Platzhalter in `env:`-Werten:

| Platzhalter            | Wert |
|------------------------|------|
| `{{setting:<key>}}`    | Eingabe aus dem Installationsdialog (`settings:`; `generate: true` erzeugt ein Passwort, wenn leer) |
| `{{secret:<key>}}`     | zufälliges Geheimnis, bleibt bei Updates und Neuinstallation gleich |
| `{{system.timezone}}`, `{{system.hostname}}`, `{{system.addresses}}`, `{{system.shareUid}}`, `{{system.shareGid}}` | Werte des Geräts |

Weitere Felder: `ports[].link: true` zeigt den Port als Link in der
Oberfläche, `volumes[].certificate: true` legt das HTTPS-Zertifikat von
oraOS (nur lesbar) in den Ordner.

Regeln: Images mit fester Version (kein `latest`, kein `build`), Daten nur
in den deklarierten Ordnern. **Hart verboten** (orad lehnt die App ab):
`privileged`, Docker-Socket, Blockgeräte, Host-Pfade außerhalb der
App-Ordner, `pid`/`ipc: host`, gefährliche `cap_add`; `network_mode: host`
nur für Apps auf der Erlaubnisliste (Home Assistant). Geprüft wird die
Ausgabe von `docker compose config` – vor jedem Start und jedem Update.
Details: ARCHITECTURE.md, Abschnitt 10.2.
