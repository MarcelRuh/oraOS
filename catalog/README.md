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

Zu den Kern-Apps gehören ora-music, Jellyfin, Nextcloud, Immich, Vaultwarden, Home Assistant,
AdGuard Home, Paperless-ngx, Syncthing, AliasVault, Plex, Radarr, Sonarr,
Prowlarr, Seerr, Profilarr, SABnzbd, Lidarr, Bazarr, qBittorrent,
Audiobookshelf, Navidrome, Uptime Kuma, Gitea, Mealie, Stirling-PDF, FreshRSS,
Memos, Kavita, Nginx Proxy Manager, frps, frpc.

Die Rubrik **Alle** listet jeden Katalogeintrag einmal. Apps können zu mehreren
Kategorien gehören. Für **ora-music** sind das `ora` und `media` (Filme & Musik).
Die Installation fragt das Passwort für `admin` ab. Verwende getrennte Ordner
für die privaten App-Daten und die Musiksammlung.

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

Regeln: Images mit ausdrücklichem Tag – `latest` oder der Tag, den der
Hersteller empfiehlt (z. B. `stable`, `release`); Datenbanken auf ihrer
Hauptversion (z. B. `postgres:17-alpine`), weil sie Hauptversionen nicht
selbst umziehen. `version` ist dann `<tag>-<revision>` (z. B. `latest-1`).
Neue Images unter dem Tag findet die tägliche Update-Prüfung von orad.
Kein `build`, keine Variablen im Image-Namen, Daten nur
in den deklarierten Ordnern. **Hart verboten** (orad lehnt die App ab):
`privileged`, Docker-Socket, Blockgeräte, Host-Pfade außerhalb der
App-Ordner, `pid`/`ipc: host`, gefährliche `cap_add`; `network_mode: host`
nur für Apps auf der Erlaubnisliste (Home Assistant, frps, frpc). Geprüft wird die
Ausgabe von `docker compose config` – vor jedem Start und jedem Update.
Details: ARCHITECTURE.md, Abschnitt 10.2.

## Symbol (icon.svg)

Verwende das Original-Logo der App (z. B. aus dem Projekt dashboard-icons) und baue es in die Vorlage eines vorhandenen Katalogsymbols ein. Prüfe, ob das Bild bei 16 Pixeln auf hellem und dunklem Grund erkennbar bleibt.

- **Format:** gültiges SVG mit `xmlns="http://www.w3.org/2000/svg"`, `width="64"`, `height="64"` und `viewBox="0 0 64 64"`.
- **Kachel:** Übernimm den Umriss, den hellen Verlauf `oraos-bg` und die feine Randlinie unverändert aus der Vorlage (z. B. `jellyfin/icon.svg`). Das Logo kommt als verschachteltes `<svg x="9" y="9" width="46" height="46" viewBox="…">` darüber.
- **Logo mit eigenem Hintergrund:** Hat das Original schon eine farbige Fläche (z. B. Plex), wird es randlos auf den Kachelumriss geschnitten (Vorlage `plex/icon.svg`).
- **Sicherheit:** Verwende Farben und Verläufe direkt als SVG-Attribute. Zulässig sind lokale Verweise wie `url(#fg)`. Verzichte auf `href`, Webadressen außerhalb der Namensraumangabe, CSS (`style`), Skripte, Ereignisattribute (`on…`), Text, eingebettete Bilder und `foreignObject`.
