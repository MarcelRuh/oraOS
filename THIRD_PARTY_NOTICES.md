# Hinweise zu fremden Inhalten

## Sicherungen und Domainverwaltung

Für die Verschlüsselung der Archive nutzt oraOS filippo.io/age und
filippo.io/hpke. Für TLS, ACME und die Verarbeitung der Domainnamen
kommen golang.org/x/crypto, golang.org/x/net und golang.org/x/text zum Einsatz.
Die [Lizenztexte](docs/licenses/backup-gateway.txt) liegen auch im Debian-Paket.

## Editor für eigene Apps

Der Compose-Editor verwendet [yaml 2.9.1](https://github.com/eemeli/yaml)
von Eemeli Aro. Die [ISC-Lizenz](packaging/deb/copyright) liegt dem Debian-Paket bei.

## Webterminal

Das Webterminal lädt [xterm.js](https://github.com/xtermjs/xterm.js) 6.0.0
und das Add-on Fit 0.11.0 lokal. Beide stehen unter der
[MIT-Lizenz](docs/licenses/xterm.txt).

## Browserkonsole

Die VM-Konsole lädt [noVNC 1.7.0](https://github.com/novnc/noVNC/tree/v1.7.0)
lokal. © 2022 The noVNC authors. Der Kern steht unter der
[Mozilla Public License 2.0](https://www.mozilla.org/MPL/2.0/).
[Weitere Lizenzhinweise](docs/licenses/noVNC.txt) betreffen unter anderem
pako und die mitgelieferte DES-Implementierung.

## Vorlagen für virtuelle Maschinen und LXC-Container

Die SVGs für [Windows 11](https://dashboardicons.com/icons/windows-11),
Ubuntu, Fedora, Alpine und
[Debian](https://dashboardicons.com/icons/debian-linux) stammen aus
[Dashboard Icons](https://github.com/homarr-labs/dashboard-icons)
([Apache License 2.0](docs/licenses/Apache-2.0.txt)). Windows ist eine Marke
von Microsoft. Beim [Debian Open Use Logo](https://www.debian.org/logos/)
von Raul Silva, © 1999 Software in the Public Interest, Inc.
([CC BY-SA 3.0](https://creativecommons.org/licenses/by-sa/3.0/)), ist die
Farbe direkt in den SVG-Pfaden hinterlegt.

## App-Logos im Katalog

Die Logos unter `backend/internal/apps/catalog/<app>/icon.svg` bzw. `icon.png`
zeigen die Original-Logos der jeweiligen Programme. oraOS hat sie verändert: Sie
sitzen auf einer einheitlichen Kachel (64 × 64 bzw. 192 × 192 Pixel), Titel
wurden entfernt und Stilangaben in SVG-Attribute umgewandelt; PNG-Logos wurden
zugeschnitten, skaliert und in der Farbtiefe reduziert.

| Logo | Quelle | Lizenz |
| --- | --- | --- |
| AdGuard Home, Audiobookshelf, Bazarr, FreshRSS, Gitea, Home Assistant, Immich, Jellyfin, Kavita, Lidarr, Mealie, Memos, Navidrome, Nextcloud, Nginx Proxy Manager, frps/frpc (frp), Paperless-ngx, Plex, Profilarr, Prowlarr, qBittorrent, Radarr, SABnzbd, Seerr, Sonarr, Stirling-PDF, Syncthing, Uptime Kuma | [homarr-labs/dashboard-icons](https://github.com/homarr-labs/dashboard-icons) | Apache License 2.0 ([Text](docs/licenses/Apache-2.0.txt)) |
| ora-music | [Original-Icon von ora-music](https://github.com/MarcelRuh/ora-music/blob/main/server/app/web/apple-touch-icon.png) | Logo des Projekts |
| Vaultwarden | [Simple Icons](https://github.com/simple-icons/simple-icons) | CC0 1.0 |
| Weitere Store-Apps: 2FAuth, Actual Budget, AdGuard Home Sync, AFFiNE, Airsonic Advanced, ArchiveBox, Audacity, Bambu Studio, Baserow, Beaver Habit Tracker, Beszel, Bitcoin Knots, Blender, BookStack, Brave, Caddy, Cairn, Cal.com, Calibre-Web, Changedetection, Chatpad, Chrome, Chromium, CyberChef, DB Browser for SQLite, DbGate, ddclient, DocuSeal, draw.io, Duck DNS, Duplicati, Erugo, Excalidraw, Ferdium, File Browser, FileBrowser Quantum, FileZilla, Flowise, Focalboard, Folding@home, FreeCAD, Ghostfolio, Gitea Mirror, GitHub Desktop, Grafana OTel LGTM, Grav, Healthchecks, Heimdall, Homelable, Homer, Immich Kiosk, IntelliJ IDEA, IT Tools, Joomla, Joplin Server, Kali Linux, KeePassXC, Kimai, KitchenOwl, Kiwix, Komga, LibreOffice, LibreSpeed, LibreTranslate, LibreWolf, LinkStack, LobeChat, Lyrion Music Server, Mailpit, MariaDB, Maybe, Microsoft Edge, Modrinth App, Monica, Mosquitto, mStream, Mumble Server, MySpeed, MySQL Workbench, Neko, netboot.xyz, Nexterm, NGINX, Nightscout, NocoDB, Node-RED, Note Mark, ntfy, Obsidian, OctoPrint, Odoo, ONLYOFFICE Docs, Open WebUI, openGym, Opera, Outline, ownCloud, Penpot, PhotoPrism, Pi-hole, Pingvin Share, Piwigo, Planka, Pocket ID, PodFetch, PrivateBin, ProjectSend, Pydio Cells, QDirStat, RackPeek, Rallly, Reactive Resume, Readeck, Redis, Remmina, Rocket.Chat, RomM, RustDesk, RustFS, Seafile, Semaphore UI, Series Troxide, Signal, Spoolman, Stalwart Mail, Tautulli, Telegram, The Lounge, Thunderbird, Tianji, Trilium Notes, UltiMaker Cura, Umami, Vikunja, Visual Studio Code, Vivaldi, wallabag, Web-Check, WeChat, WordPress, WriteFreely, XBackBone, Your Spotify, Yuvomi, Zen Browser, Zipline | [homarr-labs/dashboard-icons](https://github.com/homarr-labs/dashboard-icons) | Apache License 2.0 ([Text](docs/licenses/Apache-2.0.txt)) |
| Weitere Store-Apps: Appsmith, Ardour, Budibase, code-server, Firefox, Ghost, GIMP, Guacamole, Inkscape, Kdenlive, KiCad, Krita, LM Studio, Luanti, phpMyAdmin, Pterodactyl Panel, PyCharm, RetroArch, RetroArch Web, Steam, UISP, VLC, VSCodium, VSCodium Web, WineGUI, Wireshark, Yaak | [Simple Icons](https://github.com/simple-icons/simple-icons) | CC0 1.0 |
| Weitere Store-Apps: Baby Buddy, BOINC, HandBrake, I Hate Money, LANCache, Manyfold, OrcaSlicer, Password Pusher, Pwndrop, Statping, SyncLounge, Ubooquity, WebDAV, Wishlist | [homarr-labs/dashboard-icons](https://github.com/homarr-labs/dashboard-icons) | Apache License 2.0 ([Text](docs/licenses/Apache-2.0.txt)) |
| Weitere Store-Apps: Beets, Cloudreve, Compose Toolbox, Continuwuity, ConvertX, Dashy, Davis, digiKam, Diskover, Docmost, Documenso, DokuWiki, Domain Locker, Fail2ban, Fireshare, GameVault, GoAway, Gotify, Hermes Agent, Jellystat, jfa-go, Kometa, Linkwarden, MediaElch, MicroBin, Minecraft Server, Morphos, Nightlio, OmniRoute, PairDrop, Peppermint, Plant-it, playit.gg, PsiTransfer, Raneto, RSSHub, SFTPGo, SkySend, SmokePing, SnapOtter, SolidPing, Speedtest Tracker, tududi, VERT, Viseron, Wallos, Webtop, WGDashboard, WireGuard, ZNC | [selfh.st/icons](https://github.com/selfhst/icons) | [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) |
| Weitere Store-Apps: Altus, Anse, Apprise API, AYON, Azahar, Blade of Agony, Calligra, Cantinarr, COPS, darktable, Dogwalk, Dolphin, DOSBox Staging, Double Commander, DuckStation, Eden, EJBCA Community, farmOS, Faster Whisper, Financial Freedom, Flycast, GemDigest, GitQlient, GZDoom, HA Bridge, Helium, hiSHtory Server, HRConvert2, Indelible, Komf, LDAP Auth, Libredesk, Limnoria, Lollypop, MAME, melonDS, MIND, minisatip, ngIRCd, Nova DSO Tracker, OpenShot, OpenSSH Server, Paperclip, PCSX2, pd3f, Pelorus, Pidgin, Piper, Portainer Tools, PPSSPP, RawTherapee, RPCS3, rsnapshot, ScummVM, shadPS4, Shotcut, Spacedrive, SWAG, Tandoor Recipes, Trackie, Ungoogled Chromium, WebCord, WebGrab+Plus, Webstation, WPS Office, xemu | Logo des jeweiligen Projekts (Website bzw. Quellcode des Projekts) | Marke bzw. Logo des jeweiligen Inhabers |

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
