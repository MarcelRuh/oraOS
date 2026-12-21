# Hinweise zu fremden Inhalten

## App-Logos im Katalog

Die Logos unter `backend/internal/apps/catalog/<app>/icon.svg` zeigen die
Original-Logos der jeweiligen Programme. oraOS hat sie verändert: Sie sitzen auf
einer einheitlichen Kachel (64 × 64), Titel wurden entfernt und Stilangaben in
SVG-Attribute umgewandelt.

| Logo | Quelle | Lizenz |
| --- | --- | --- |
| AdGuard Home, Audiobookshelf, Bazarr, FreshRSS, Gitea, Home Assistant, Immich, Jellyfin, Kavita, Lidarr, Mealie, Memos, Navidrome, Nextcloud, Nginx Proxy Manager, frps/frpc (frp), Paperless-ngx, Plex, Profilarr, Prowlarr, qBittorrent, Radarr, SABnzbd, Seerr, Sonarr, Stirling-PDF, Syncthing, Uptime Kuma | [homarr-labs/dashboard-icons](https://github.com/homarr-labs/dashboard-icons) | Apache License 2.0 ([Text](docs/licenses/Apache-2.0.txt)) |
| Vaultwarden | [Simple Icons](https://github.com/simple-icons/simple-icons) | CC0 1.0 |
| Weitere Store-Apps: 2FAuth, Actual Budget, AdGuard Home Sync, AFFiNE, Airsonic Advanced, ArchiveBox, Audacity, Bambu Studio, Baserow, Beaver Habit Tracker, Beszel, Bitcoin Knots, Blender, BookStack, Brave, Caddy, Cairn, Cal.com, Calibre-Web, Changedetection, Chatpad, Chrome, Chromium, CyberChef, DB Browser for SQLite, DbGate, ddclient, DocuSeal, draw.io, Duck DNS, Duplicati, Erugo, Excalidraw, Ferdium, File Browser, FileBrowser Quantum, FileZilla, Flowise, Focalboard, Folding@home, FreeCAD, Ghostfolio, Gitea Mirror, GitHub Desktop, Grafana OTel LGTM, Grav, Healthchecks, Heimdall, Homelable, Homer, Immich Kiosk, IntelliJ IDEA, IT Tools, Joomla, Joplin Server, Kali Linux, KeePassXC, Kimai, KitchenOwl, Kiwix, Komga, LibreOffice, LibreSpeed, LibreTranslate, LibreWolf, LinkStack, LobeChat, Lyrion Music Server, Mailpit, MariaDB, Maybe, Microsoft Edge, Modrinth App, Monica, Mosquitto, mStream, Mumble Server, MySpeed, MySQL Workbench, Neko, netboot.xyz, Nexterm, NGINX, Nightscout, NocoDB, Node-RED, Note Mark, ntfy, Obsidian, OctoPrint, Odoo, ONLYOFFICE Docs, Open WebUI, openGym, Opera, Outline, ownCloud, Penpot, PhotoPrism, Pi-hole, Pingvin Share, Piwigo, Planka, Pocket ID, PodFetch, PrivateBin, ProjectSend, Pydio Cells, QDirStat, RackPeek, Rallly, Reactive Resume, Readeck, Redis, Remmina, Rocket.Chat, RomM, RustDesk, RustFS, Seafile, Semaphore UI, Series Troxide, Signal, Spoolman, Stalwart Mail, Tautulli, Telegram, The Lounge, Thunderbird, Tianji, Trilium Notes, UltiMaker Cura, Umami, Vikunja, Visual Studio Code, Vivaldi, wallabag, Web-Check, WeChat, WordPress, WriteFreely, XBackBone, Your Spotify, Yuvomi, Zen Browser, Zipline | [homarr-labs/dashboard-icons](https://github.com/homarr-labs/dashboard-icons) | Apache License 2.0 ([Text](docs/licenses/Apache-2.0.txt)) |
| Weitere Store-Apps: Appsmith, Ardour, Budibase, code-server, Firefox, Ghost, GIMP, Guacamole, Inkscape, Kdenlive, KiCad, Krita, LM Studio, Luanti, phpMyAdmin, Pterodactyl Panel, PyCharm, RetroArch, RetroArch Web, Steam, UISP, VLC, VSCodium, VSCodium Web, WineGUI, Wireshark, Yaak | [Simple Icons](https://github.com/simple-icons/simple-icons) | CC0 1.0 |

Apps ohne frei lizenziertes Logo zeigen eine neutrale Kachel mit einem
Symbol ihrer Kategorie; diese Kacheln hat oraOS selbst gestaltet.

Alle Produktnamen, Marken und eingetragenen Marken gehören ihren jeweiligen
Inhabern. Die Logos dienen nur dazu, die Programme zu erkennen; sie bedeuten
keine Unterstützung oder Partnerschaft.

## App-Vorlagen im Katalog

Ein Teil der Compose-Vorlagen im App-Katalog
(`backend/internal/apps/catalog/<app>/compose.yaml`) beruht auf einer unter der
MIT-Lizenz veröffentlichten Vorlagensammlung. oraOS hat die Vorlagen
umgeschrieben (eigene Einstellungen, Geheimnisse, Ports, Ordner, Sicherheitsregeln).
Für diese Teile gilt der folgende Hinweis:

```
Copyright (c) 2023 Big Bear Enterprises, LLC
```

Lizenztext: [docs/licenses/MIT-app-templates.txt](docs/licenses/MIT-app-templates.txt)

## Bilder eigener Apps

Bilder eigener Compose-Apps (`x-casaos.icon` bzw. `x-oraos.icon`) lädt oraOS
erst beim Einrichten auf dem jeweiligen Rechner; sie sind nicht Teil von oraOS.
