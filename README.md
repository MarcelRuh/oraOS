# oraOS

**Ein einfaches Betriebssystem für den Heimserver / NAS** – auf Basis von
Debian 13 „Trixie“ (amd64 und arm64) mit OpenZFS, Docker-App-Store und einer
Weboberfläche, die ohne Fachwissen bedienbar ist.

> **oraOS ist eine Testversion.** Bewahre von wichtigen Daten immer eine
> unabhängige Sicherung auf. Fehler kannst du als [Issue](https://github.com/MarcelRuh/oraOS/issues) melden.

## Was oraOS kann

### Einrichtung und Bedienung

- **Einrichtung in wenigen Minuten** – im Browser unter `https://oraos.local`:
  Einrichtungs-Code eingeben, Konto anlegen, Platten auswählen, fertig. Nach
  einer Neuinstallation mit der PC-ISO meldest du dich direkt mit dem Konto
  aus dem Installer an.
- **Schreibtisch** – mit Dock,
  Fenstern, Startmenü (`Strg+K`), Mitteilungen und Kontrollzentrum direkt im
  Browser. Helles und dunkles Design, mehrere Hintergründe und große
  Kacheln stehen am PC und am Handy zur Verfügung.
- **Home anpassen** – Ordne Karten pro Konto mit Maus, Touch oder Pfeiltasten
  an. Wähle eine bis drei Spalten Breite oder blende Karten aus. Auf schmalen
  Bildschirmen passt sich das Raster an. Als Verwalter
  kannst du den VM- und den LXC-Verbrauch einblenden.
- **Aktivitätszentrum** – Über die Glocke sehen Verwalter laufende Aufträge,
  Updates, Sicherungsprüfungen und Dateiimporte aus diesem Tab. Meldungen
  sind gruppiert. Der Browser merkt sich pro Konto, was du gelesen hast.
- **Energieprofil für Home** – Sparsam, Ausgeglichen oder Echtzeit im eigenen Profil wählen.
- **Schnellsuche** – Öffne auf dem Handy **Mehr** und suche nach einem
  Programm oder einer Einstellung. Bei einem Treffer wie „Updates“ kannst
  du direkt zum passenden Reiter springen. Du siehst nur Ziele, die für
  dein Konto verfügbar sind.
- **oraOS als App** – Unter **Mein Konto** findest du die Installation für
  deinen Browser. Verwende HTTPS mit einem vertrauenswürdigen Zertifikat.
  Auf dem iPhone öffnest du oraOS in Safari und wählst **Teilen → Zu
  Home-Bildschirm hinzufügen**. Der Server muss erreichbar bleiben. Bei
  einem Netzausfall kannst du die Seite erneut laden. Der Service Worker
  speichert keine Dateien oder Kontodaten.

### Zugriff und Konten

- **Mein Konto → Sicherheit** – Prüfe deine aktiven Sitzungen und beende bei
  Bedarf eine andere Anmeldung. Vergleiche dazu Adresse, Browser und Zeitpunkt.
  Verwalter finden hier auch Hinweise zu Updates und Sicherungsprüfungen.

- **Alles lokal** – keine Telemetrie, keine Cloud-Pflicht, keine Schriften
  oder Skripte von fremden Servern.
- **Passkeys** – Melde dich auf der Weboberfläche mit deinem Gerät an.
  Unter **Mein Konto** kannst du bis zu zehn Passkeys verwalten. Verwende
  dafür denselben Hostnamen und Port über HTTPS mit einem vertrauenswürdigen
  Zertifikat. Nach einem Portwechsel richte den Passkey erneut ein.
  Bei einer IP-Adresse bleibt die Passwortanmeldung verfügbar. Ein neues
  Passwort oder eine Wiederherstellung der Einstellungen entfernt alle
  betroffenen Passkeys. Die Anmeldung an Samba nutzt weiter das Passwort.
- **Freigaben & Benutzer** – Netzlaufwerke für Windows, macOS und Linux
  (Samba), Time Machine, eigene Konten mit Rechten. Beim Anlegen und
  Bearbeiten kannst du einen vorhandenen Unterordner auf einem Linux-RAID,
  Einzellaufwerk oder ZFS-Speicher auswählen. Für `raid5/Medien/Filme`
  legst du den Ordner zum Beispiel unter „Dateien“ an und wählst ihn unter
  „Freigaben“ als Ziel aus. Damit gibst du nur `Filme` samt Inhalt frei.
  Ganze ZFS-Ordner kannst du wie bisher auswählen oder neu anlegen.

  oraOS setzt Eigentümer und Zugriffsrechte für Samba am ausgewählten
  Ordner. Elternordner und vorhandene Inhalte behalten ihre bisherigen
  Dateirechte. Diese können den Zugriff über Samba einschränken.
  Ist das Laufwerk offline oder wird der Ordner verschoben, wird das
  Netzlaufwerk beim nächsten Abgleich deaktiviert. Nach einem Umzug
  wählst du den neuen Pfad beim Bearbeiten aus.
- **[Eigene Domains und HTTPS](#eigene-domains-und-https)** – Apps über einen
  gemeinsamen HTTPS-Port mit eigenen Zertifikaten oder Let's Encrypt aufrufen.

### Speicher und Dateien

- **Linux-RAID mit ext4** – Alternativ zu ZFS kannst du unter „Speicher“ aus leeren Platten ein RAID 1, 5, 6 oder 10 anlegen. Unter „Dateien“ erscheint jeder eingehängte Verbund als eigenes Laufwerk.
- **[Einzellaufwerk ohne RAID](docs/einzellaufwerk.md)** – Eine freie SSD oder Festplatte mit ext4 einrichten. Vorhandene Partitionen lassen sich nach ausdrücklicher Bestätigung löschen. Auf Wunsch zieht `/DATA` einschließlich AppData beim nächsten Neustart um.

- **Speicher in Alltagssprache** – „Spiegeln“, „Eine Platte darf ausfallen“,
  „Zwei Platten dürfen ausfallen“, „Paare“. Der Assistent zeigt die Zuordnung
  der Platten, den nutzbaren Platz und die SMART-Werte vor dem Anlegen.
  Beim Plattentausch führt er durch die Auswahl der Ersatzplatte. Während
  einer Prüfung oder Wiederherstellung siehst du den Fortschritt und bei
  ausreichenden Messwerten die Geschwindigkeit und die geschätzte Restzeit.
  Schnappschüsse lassen sich nach Zeitplan anlegen.
- **Schutz der Systemplatte** – die Systemplatte ist gesperrt, jede
  zerstörerische Aktion zeigt vorher genau, was passiert, und muss durch
  Eintippen des Pool-Namens bzw. der Seriennummer bestätigt werden.
- **Speicher → Analyse** zeigt große Ordner, Dateien und Duplikate. In **Dateien** gibt es Reiter, zwei Ansichten und fortsetzbare Uploads.
- **Dateien auswählen** – Ein Mausklick markiert, ein Doppelklick öffnet.
  Ziehe auf einer freien Fläche einen Rahmen auf oder nutze `Strg` für
  einzelne Einträge und `Umschalt` für einen Bereich. Ein Rechtsklick öffnet
  die Aktionen. Auf dem Handy öffnest du Einträge weiter mit einem Tipp.
  Unter den Laufwerksnamen stehen der freie und der gesamte Speicher,
  sofern die Werte verfügbar sind.
- **Dateien verschieben** – Ziehe die Auswahl in einen Ordner oder die zweite
  Ansicht. Prüfe vor dem Bestätigen beide Pfade. Innerhalb desselben
  Speicherbereichs kannst du ohne Überschreiben verschieben. Mit `Strg`
  oder zwischen verschiedenen Speicherbereichen kopierst du beim Ziehen.
  Auf dem Handy wechselst du oben zwischen den Ordnern.
  Die Kachelansicht lädt Miniaturen für sichtbare Bilder bis 8 MiB.
- **Laufwerke prüfen** – Öffne unter **Speicher** den Zustand eines Laufwerks
  und die passenden Aktionen. Die Belegung bezieht sich auf den Speicherverbund.
- **Dateien sortieren** – Über **Ansicht und Sortierung** wechselst du
  zwischen Liste und Symbolen und sortierst nach Name, Änderungsdatum oder
  Größe. Ordner stehen immer oben. Die Auswahl bleibt im Browser gespeichert.
- **[Dateien und virtuelle Maschinen](docs/vm-files.md)** – Freigabelinks mit
  Ablaufdatum und Passwort, Vorschauen, Dateiversionen, VM-Klone und die
  Durchreichung geeigneter USB-Geräte und Grafikkarten.

### Apps und Virtualisierung

- **App-Store** – unter **Alle** findest du alle 335 Apps, unter **ora**
  den Musikserver **ora-music**. Weitere Apps sind z. B. Jellyfin, Plex,
  Nextcloud, Immich, Vaultwarden, Home Assistant, AdGuard Home, Paperless-ngx,
  Syncthing, die *arr-Familie, qBittorrent, Gitea, Uptime Kuma, Stirling-PDF,
  Nginx Proxy Manager, frp (Server und Client), Outline, Penpot, Vikunja und
  viele mehr. Unter **Start → App-Verbrauch** siehst du als Verwalter die
  CPU-Last und den RAM-Verbrauch insgesamt und je App mit Symbol und Namen.
  Mehrere Container derselben App werden zusammengezählt.
  Du kannst 3, 5, 10 oder alle Apps anzeigen, gestoppte Apps ausblenden
  und Favoriten anheften. oraOS speichert diese Auswahl und die Sortierung
  für dein Konto. Ein Klick auf eine App in der Tabelle öffnet die Details.
  Dort siehst du die Netzwerkgeschwindigkeit nach zwei Messungen sowie
  Mittel- und Spitzenwerte der CPU- und RAM-Messungen der letzten 24 Stunden.
  Der Speicherplatz umfasst die belegten Blöcke im eigenen Datenordner der
  App. Images und extern eingebundene Medien zählen dabei nicht mit.
  Die Messung wird für fünf Minuten zwischengespeichert. Bei sehr großen
  oder unlesbaren Ordnern kann der Wert fehlen.
  Der Store nennt die nativen Architekturen jeder App. Auf ARM64 kannst du
  für einzelne AMD64-Dienste [experimentelle QEMU-Emulation](docs/arm64.md#amd64-dienste-mit-qemu-testen) aktivieren.
- **Virtuelle Maschinen** – x86-64-Gäste von einer ISO installieren und
  im Browser bedienen. QEMU nutzt KVM, wenn es verfügbar ist.
- **[Linux-Container (LXC)](docs/lxc.md)** – Vorlagen, Terminal, feste IPs mit Adressprüfung, ZFS, Klone und tägliche Sicherungen neben deinen VMs.
- **[Docker, App-Überwachung und VM-Sicherungen](docs/docker-live.md)** – Container verwalten, Ressourcen begrenzen und laufende VMs sichern.

### Sicherung und Wiederherstellung

- **[System → Berichte](docs/berichte.md)** – offene Sicherungen, Speicherprognosen, Einbaupositionen, Wochenberichte und weitere oraOS-Server. **System → Einrichten** führt durch NAS, Medienserver und Smart Home.

- **[Dateiwerkzeuge](docs/dateiwerkzeuge.md)** – Ordnergrößen anzeigen, große Dateien und Duplikate finden, Inhalte vergleichen und mehrere Einträge mit Vorschau umbenennen.
- **[Apps, Raspberry Pi und Home](docs/ressourcen.md)** – Abhängigkeiten, Startreihenfolge und Speicherort von Apps wählen, den Verbrauch über 24 Stunden, 7 und 30 Tage vergleichen und ungenutzte Daten prüfen.
- **[Dateien synchronisieren](docs/dateisynchronisation.md)** – Pools und Ordner mit mehreren Zeitplänen kopieren, mit Papierkorb spiegeln oder in beide Richtungen abgleichen. Frühere Versionen lassen sich getrennt wiederherstellen. Bei ungewöhnlich vielen Änderungen stoppt die Automatik. Unter **Sicherung → Synchronisation → Geräte** weitere Server, PCs und Smartphone-Fotos anbinden.
- **[Ordnersicherung und Serverumzug](docs/ordner-umzug.md)** – Eigene Ordner täglich sichern, Archive getrennt wiederherstellen und den Umzug Schritt für Schritt prüfen.
- **[Externe Speicher](#externe-sicherungsziele-und-update-schutz)** – USB, SMB, NFS und WebDAV als
  Sicherungsziele für Ordner, Apps und VMs einrichten.
- **[Sicherungen schützen](docs/backup-protection.md)** – Ordner-, App- und VM-Sicherungen
  und die Systemeinstellungen lassen sich verschlüsseln.

### Überwachung und Systempflege

- **System** – Gerät, Netzwerk, Updates, Energie, Diagnose, Protokoll und Über.
  Auf Englisch findest du die Energieeinstellungen unter **Energy**.
- **Aufgabenmanager** – als Verwalter nach Apps, VMs, LXC-Containern und
  Prozessen suchen und sie nach Verbrauch sortieren. Oben siehst du die
  Auslastung des Geräts und die aktuellen Netzwerkraten. In den Listen
  entsprechen 100 % CPU einem Kern. Datenmengen für Datenträger und
  Netzwerk sind Zählerstände. Fehlende Werte erscheinen als Strich.
  Im Verlauf siehst du die Messwerte für einen Tag, eine Woche oder 30 Tage.
- **Benachrichtigungen** – E-Mail, ntfy oder Telegram, z. B. wenn eine Platte
  ausfällt oder der Speicher voll wird.
- **[Energie und Diagnose](docs/energie-diagnose.md)** – Abschaltzeit, lokale
  USV über NUT, Wake-on-LAN, Ruhezustand für Datenplatten, Diagnosebericht und
  geführter Start ausgefallener Dienste.
- **Terminal** – mit einem Linux-Konto am Server im Browser anmelden.
- **Updates & Sicherung** – oraOS-Updates per Knopf (mit Signatur und Prüfsumme),
  Debian-Sicherheitsupdates automatisch, Sicherung der Einstellungen zum
  Herunterladen. Apps laufen auf `latest` bzw. dem Tag des Herstellers.
  oraOS prüft täglich, ob es eine neue Version gibt, und aktualisiert per
  Knopf oder auf Wunsch automatisch.

Wie das alles gebaut ist, steht in [ARCHITECTURE.md](ARCHITECTURE.md).

## Serverterminal öffnen

Öffne als Verwalter über HTTPS **Terminal → Verbinden** und melde dich
mit deinem Linux-Konto an. Bei einer ISO-Installation kannst du das
Konsolenkonto aus dem Installer verwenden. Die Webrolle allein verleiht
keine Linux-Rechte. Befehle laufen direkt auf dem Server. Die Vorschau und
Bestätigung der Weboberfläche greifen bei Terminalbefehlen nicht.

Beende deine Sitzung mit `exit` oder **Trennen**. Nach 15 Minuten ohne
Eingabe trennt oraOS die Verbindung auch bei laufender Ausgabe.

## Eine virtuelle Maschine einrichten

1. Öffne als Verwalter **Virtualisierung → Virtuelle Maschinen → Neue VM**. Wähle Debian 13
   (Netinst für amd64) oder Windows 11 (x64, Deutsch oder Englisch). oraOS
   lädt die ISO beim Erstellen und prüft sie mit der SHA-256-Prüfsumme des
   Anbieters. Die Installation führst du anschließend in der VM aus.
2. Vergib einen Namen und prüfe CPU-Kerne, Arbeitsspeicher und Plattengröße.
   Wähle die Systemplatte oder eine eingerichtete
   [Einzelfestplatte](docs/einzellaufwerk.md). oraOS reserviert den Platz für
   die virtuelle Platte vollständig auf dem gewählten Laufwerk.
   Dazu kommen die ISO (bis 16 GiB) und mindestens 2 GiB freier Platz für
   oraOS. Lass den Browser-Tab bis zum Ende des Downloads geöffnet.
3. Starte die VM und öffne die Konsole. Installiere auf der virtuellen
   Platte. Standardmäßig nutzt die VM NAT ohne Portweiterleitung.
4. Fahre den Gast nach der Installation herunter. Wirf die ISO aus und starte
   von der virtuellen Platte. Eigene ISOs in **Dateien** bleiben erhalten.

Falls Microsoft keinen Link ausstellt, wähle auf der
[Downloadseite](https://www.microsoft.com/de-de/software-download/windows11)
die x64-ISO und die Sprache. Kopiere den temporären Link für den 64-Bit-Download
und wähle in der Vorlage **Microsoft-Downloadlink**. Du brauchst eine eigene
Windows-Lizenz. Du kannst bei beiden Vorlagen auch eine eigene ISO aus
**Dateien** verwenden. Bei einer freien Konfiguration ist sie erforderlich.

**Debian 13** nutzt BIOS und VirtIO wie die freie Konfiguration.
**Windows 11** nutzt UEFI mit Secure Boot, TPM 2.0, SATA und eine emulierte
Intel-Netzwerkkarte. Wähle mindestens 2 Kerne, 4096 MiB RAM und 64 GiB
Platz für die Platte. Beachte die [Anforderungen von Microsoft](https://www.microsoft.com/de-de/windows/windows-11-specifications)
an Prozessor und Geräte. Sichere bei BitLocker den Wiederherstellungsschlüssel
außerhalb der VM. Das Löschen der VM entfernt auch ihren TPM-Speicher.

Ohne KVM läuft die VM in langsamer Software-Emulation. Die VM läuft auch bei
geschlossener Browserkonsole weiter. Fahre Gäste vor einem Neustart oder dem
Ausschalten des Servers herunter. Reagiert ein Gast nicht auf das ACPI-Signal,
fahre ihn in seiner Konsole herunter. Sofortiges Ausschalten kann Daten kosten.

#### Virtuelle Maschinen verwalten

- **Autostart** schaltest du je VM ein. Beim Hochfahren des Servers starten die
  Gäste in aufsteigender Reihenfolge (0–99). Vor jedem Start wartet oraOS die
  eingestellte Zeit (0–600 Sekunden). Ein Neustart von orad löst das nicht erneut aus.
- **Heimnetz** verbindet den Gast über eine eigene MAC-Adresse mit einem
  Ethernet-Anschluss. Ist im Gast DHCP aktiviert, kann der Router ihm eine
  eigene IP geben. Der Switch muss mehrere MAC-Adressen zulassen. Dienste der
  VM sind im Heimnetz erreichbar. Mit Macvtap können Gast und Host über
  denselben Anschluss üblicherweise nicht direkt miteinander kommunizieren.
- **Bearbeiten** erlaubt bei ausgeschalteter VM einen neuen Namen, eine
  andere Kernzahl, mehr oder weniger RAM und eine größere Platte. Erweitere
  danach die Partition und das Dateisystem im Gast.
- **Snapshots** speichern bei ausgeschalteter VM die Platte, CPU, RAM-Größe
  und gegebenenfalls TPM und UEFI. Beim Zurücksetzen gehen spätere Änderungen
  auf der virtuellen Platte verloren. Name, Netzwerk, Autostart und eingelegte
  ISO bleiben erhalten. Für die Wiederherstellung muss die Platte aus dem
  Snapshot vorübergehend zusätzlich auf das Laufwerk der VM passen.

Snapshots liegen lokal bei der VM und werden mit ihr gelöscht. Sichere
wichtige Gäste zusätzlich auf einem anderen Datenträger. Beim Wiederherstellen
eines Backups erhält die neue VM NAT und startet zunächst nur von Hand.
Beim Klonen und beim Wiederherstellen eines Backups kannst du den Speicherort
der neuen VM wählen. Das Original bleibt an seinem bisherigen Ort.

Die Karte einer laufenden VM zeigt die CPU-Last und den tatsächlich belegten
Arbeitsspeicher auf dem Server einschließlich QEMU. Die Balken beziehen sich
auf die zugeteilten Kerne und den zugeteilten RAM. Wie bei den Apps entsprechen
100 % CPU einem voll ausgelasteten Kern. Der erste CPU-Wert erscheint nach
zwei Messungen.

### Virtuelle Maschinen sichern und wiederherstellen

- Wähle **Sichern** an der VM. Das geht auch bei laufenden Gästen. Verwende einen
  geschützten Ordner auf einem anderen Laufwerk. Das Archiv enthält die virtuelle Platte, die Konfiguration, eine noch eingelegte ISO
  und bei Windows auch die UEFI-Variablen und den TPM-Zustand.
- Unter **Sicherung → Sichern → VMs** legst du Ziel, Uhrzeit und Aufbewahrung je VM fest.
  Ohne Auswahl gilt der Plan für alle VMs. Bei laufenden Gästen sichert QEMU den Plattenstand ohne Arbeitsspeicher. Für einen sauber beendeten Anwendungsstand fahre die VM vor der Sicherung herunter. Auch **Jetzt sichern** führt den gespeicherten Plan aus.
  Nach erfolgreicher Sicherung räumt er ältere Archive im Zielordner auf.
  Dazu zählen auch manuelle Sicherungen derselben VM.
- Zur Wiederherstellung öffnest du dort den Sicherungsordner. Wähle ein
  vertrauenswürdiges Archiv, dann **Wiederherstellen** und einen freien Namen.
  Die Kopie erhält eine neue ID und bleibt ausgeschaltet. Bestehende VMs bleiben
  erhalten. Prüfe vor dem gleichzeitigen Betrieb die Netzwerkeinstellungen
  und Lizenzen des Gasts. Nimm die Kopie bei Bedarf in den Zeitplan auf.

Die separate oraOS-Einstellungssicherung enthält keine VM-Platten.

### App- und VM-Sicherungen schützen

1. Öffne **Sicherung → Schutz**, erstelle einen Schlüssel und bewahre die
   Schlüsseldatei getrennt vom Server und den Sicherungen auf. Wer diese
   Datei hat, kann die passenden Archive entschlüsseln.
2. Aktiviere die Verschlüsselung für neue App- und VM-Sicherungen.
   Bestehende Archive bleiben unverändert. Bewahre auch die Schlüssel für
   ältere Sicherungen auf. Eine danach erstellte, passwortgeschützte
   Sicherung der oraOS-Einstellungen enthält die Schlüssel ebenfalls.
3. Richte unter **Regelmäßige Prüfung** das Prüfintervall ein. Für einen
   Probelauf kannst du eine Sicherung in einen eigenen Testordner
   wiederherstellen lassen. Dafür muss genug Platz auf dem Zielpool sein.
   Die vorhandene App bzw. VM bleibt unverändert. Ein erfolgreicher Test
   bestätigt, dass das Archiv lesbar und entpackbar ist. Er startet keine
   Dienste und bootet kein Gastbetriebssystem.

Zugangsdaten für externe Speicher, Proxy-Domains und eigene TLS-Schlüssel
sicherst du separat. Auf einem neuen System verbindest du zuerst den
Speicher, liest unter **Schutz** die Schlüsseldatei ein und öffnest unter
**App-Daten** oder **VMs** das passende Archiv.

### Externe Sicherungsziele und Update-Schutz

Öffne **Speicher → Externe Speicher → Speicher verbinden** und vergib
einen Namen, zum Beispiel `archiv`. Wähle eine der folgenden Quellen.

| Quelle | Voraussetzungen |
| --- | --- |
| USB | Freies USB-Laufwerk mit Seriennummer, stabiler Geräte-ID und vorhandener Dateisystem-UUID. Unterstützt werden ext4, XFS, exFAT, FAT und NTFS mit dem Treiber ntfs3. |
| SMB 3 | Freigabe wie `//nas/Archiv` und ein Konto mit Schreibrechten. |
| NFS 4 | Export wie `nas:/export/archiv`, den der Server für oraOS zum Schreiben freigibt. |
| [WebDAV](https://rclone.org/webdav/) | HTTPS-Adresse inklusive Pfad, Benutzername und Passwort bzw. App-Passwort. |

oraOS formatiert keine Platte. Es hängt den Speicher unter `/mnt/oraos/`
ein und verbindet ihn beim Start erneut. Bei einem Ausfall kannst du die
Verbindung in der Übersicht erneut herstellen. **Entfernen** trennt den
Speicher und löscht die gespeicherten Zugangsdaten. Die Archive bleiben
auf dem Ziel. Warte vor dem Abziehen eines USB-Laufwerks auf die Trennung.
Die Zugangsdaten liegen lokal unter `/var/lib/oraos/external/` und sind
für root lesbar. Verwende ein eigenes Konto nur für Sicherungen.

Eingehängte USB-Laufwerke erscheinen in **Dateien** unter dem Namen,
den du beim Verbinden vergeben hast. Dort kannst du Dateien öffnen,
hochladen und herunterladen. Öffentliche Freigabelinks sind für diese
Laufwerke deaktiviert.

Zum Kopieren markierst du in **Dateien** die gewünschten Dateien und
Ordner, wählst **Kopieren**, öffnest den Zielordner und wählst **Hier einfügen**.
Das geht auch zwischen USB und internem Speicher. Sobald oraOS den Auftrag
angenommen hat, kannst du den Browser schließen. Im **Aktivitätszentrum**
und in **Dateien** siehst du nach der Anmeldung wieder den Fortschritt.
Der Server muss bis zum Abschluss laufen. Ein Neustart unterbricht die Kopie.

In **Dateien** oder im **Aktivitätszentrum** kannst du deinen laufenden
Kopierauftrag abbrechen. Bestätige den Abbruch und warte, bis oraOS ihn
als abgebrochen anzeigt. Die Quelle und fertig eingefügte Einträge bleiben
erhalten. Hast du einen ganzen Ordner markiert, verwirft oraOS die noch
unfertige Kopie dieses Ordners samt Inhalt. Das Aufräumen kann bei vielen
Dateien etwas dauern.

Bei einem Namenskonflikt wartet der Auftrag bis zu 30 Minuten auf deine
Antwort in **Dateien**. Danach bleiben ausstehende Einträge unkopiert.
Bereits abgeschlossene Kopien bleiben erhalten. Bei gleichen Namen kannst
du **Beide behalten** (z. B. `Foto (2).jpg`) oder den Eintrag **überspringen**.
**Ersetzen** verschiebt die bisherige Datei oder den gesamten bisherigen
Ordner samt Inhalt in den Papierkorb. Die Ordner werden dabei nicht
zusammengeführt. Bei geschützten Einträgen, unterschiedlichen Typen oder
beim Kopieren in denselben Ordner ist Ersetzen gesperrt. Warte vor dem
Auswerfen des Laufwerks, bis der Kopiervorgang abgeschlossen ist.

Bei WebDAV puffert rclone die Sicherung gegebenenfalls vollständig unter
`/var/cache/oraos-cloud-…`. Plane dafür lokal Platz für das komprimierte
Archiv plus 1 GiB Reserve ein. oraOS prüft den Platz während des Schreibens.

Wähle das Ziel anschließend unter **Sicherung → Sichern → App-Daten** oder
**Sicherung → Sichern → VMs**. Bereits manuell unter `/mnt/` oder `/media/`
eingehängte Ziele bleiben verfügbar. oraOS schreibt in `oraos-backups`.
Fehlt das Ziel, bricht der Auftrag ab. Schütze den Speicher vor fremdem
Zugriff. Unverschlüsselte Archive können Passwörter enthalten.

Unter **Sicherung → Sichern → App-Daten → Update-Schutz** kannst du den Schutz
einschalten und den Zielordner speichern. Er ist zunächst aus. Er gilt für
manuelle und automatische App-Updates sowie für Änderungen an den
App-Einstellungen oder der Compose-Datei, unabhängig vom Zeitplan.
oraOS hält die laufende App für die Sicherung an. Fehlt die Sicherung oder
lässt sich ein installiertes Image nicht eindeutig bestimmen, entfällt das
Update. Nach einem erfolgreichen Update bleiben je App drei Schutzsicherungen
neben den regulären Archiven. Wenn möglich, bleibt dabei ein Stand mit
anderen Image-Versionen erhalten.

Wähle unter **Vorhandene Sicherungen** eine Schutzsicherung, um App-Daten,
Konfiguration und Image-Versionen zurückzusetzen. Separat eingebundene
gemeinsame Ordner bleiben unverändert. Das Archiv enthält die Kennungen
der Images. Fehlen die Images lokal, müssen sie noch in der Registry
verfügbar sein. Automatische Updates der wiederhergestellten
App bleiben aus, bis du sie wieder einschaltest.

### App-Ordner und Schreibzugriff

Unter **Einstellungen** kannst du beim Installieren und Bearbeiten von Store-Apps
beide Seiten einer Ordnerzuordnung ändern. Links wählst du den Ordner auf dem
Rechner, rechts den absoluten Pfad in der App. Wenn du etwa in Sonarr `/tv`
in `/serien` änderst, wähle auch in Sonarr diesen Pfad. Manche Images erwarten
feste Pfade wie `/config`. Ein Pfadwechsel verschiebt keine Dateien.

Auch vorgegebene Ordner lassen sich entfernen und wieder einbinden.
Entfernst du bei SABnzbd zum Beispiel `/incomplete-downloads`, bleibt der
Ordner auf dem Rechner samt Dateien und Berechtigungen erhalten. Auch nach
App-Updates bleibt die Einbindung entfernt. Beim späteren Einbinden schlägt
oraOS den Standardordner vor. Hattest du einen anderen Ordner gewählt,
wähle ihn erneut aus.

Prüfe vor allem bei `/config`, ob die App den Ordner benötigt. Ohne die
Einbindung kann sie mit leeren Einstellungen starten oder neue Daten beim
Ersetzen des Containers verlieren.

Auch eigene Compose-Apps haben beim Bearbeiten den Reiter **Einstellungen**.
Weitere Optionen findest du wie bisher unter **Docker Compose**.

Kann eine App nicht auf einen RAID-Ordner schreiben, prüfe zuerst den
Schreibschutz der Einbindung und die Benutzer- und Gruppen-ID des Dienstes.
Bei Images mit PUID/PGID kannst du im Dienst unter `environment` die Werte
`PUID: "${PUID}"` und `PGID: "${PGID}"` verwenden. Ohne eigene Vorgabe stellt
oraOS dafür die IDs des Freigabebenutzers bereit, sofern eingerichtet.
Bei passenden IDs kann oraOS einen fehlenden, beschreibbar eingebundenen
RAID-Unterordner für diesen Benutzer anlegen. Ist der gewählte oraOS-RAID-Pfad
nicht verfügbar oder geschützt, stoppt die Compose-Prüfung.

**Automatische Ordnerrechte** gelten beim Installieren und Speichern von
Store-Apps und eigenen Compose-Apps über die Oberfläche. Bei der Installation
berücksichtigt oraOS nur vorhandene Ordner aus der aktuellen Vorprüfung.
Beim Speichern prüft es die neuen Einbindungen, auch wenn du nur einen Port
geändert hast. Die Prüfung umfasst beschreibbar eingebundene Unterordner
auf RAID, ZFS-Pool oder Einzellaufwerk mit POSIX-ACLs. Die im Dienst
angegebene Benutzer-ID muss der UID von `oraos-share` entsprechen.
oraOS prüft `user` und die im Dienst gesetzten Variablen `PUID`,
`USERMAP_UID` und `USER_UID`. Verwende nur die Variablen, die das jeweilige
Image unterstützt. Widersprechen sich die Angaben, bleibt der Ordner unverändert.

oraOS gibt diesem Benutzer Lese- und Schreibzugriff auf den Ordner, seine
vorhandenen Unterordner und reguläre Dateien. Die Ordner darf er auch
betreten. Bei `/media` erhält er damit beispielsweise auch Zugriff auf
`/media/serien`. Soll nur der Serienordner beschreibbar sein, binde ihn
einzeln ein. **Andere Dienste mit derselben UID und Zugriff auf den Pfad
erhalten dieselben Rechte.** Die Eigentümer bleiben unverändert.

- Bei bestehenden Apps wendest du die Rechte über **Bearbeiten →
  Berechtigungen → Berechtigungen aktualisieren** auf die gespeicherten
  Einbindungen an. Das geht ohne Neustart. Eine gestoppte App bleibt gestoppt.
- Bei Überschneidungen mit einer schreibgeschützten Einbindung oder einer
  anderen oder unbekannten UID überspringt oraOS den betroffenen Ordner.
  Auch symbolische Links, Dateien mit Hardlinks, Sonderdateien, geschützte
  Systemordner und weitere eingehängte Dateisysteme sind ausgenommen.
- Die Rechte bleiben auch nach Entfernen einer Einbindung bestehen. Das
  Öffnen des Editors, App-Starts und Updates lösen keine neue Rechtevergabe
  aus. Für später hinzugekommene Inhalte kannst du die Rechte erneut
  aktualisieren. Bei sehr großen Ordnern kann die Prüfung länger dauern.
- Verhindern Schreibschutz, eingeschränkte oder fehlende ACLs oder die Größe
  des Ordners die automatische Freigabe, nimmt oraOS Teiländerungen an
  diesem Ordner zurück und zeigt eine Warnung. Bei einem fehlgeschlagenen
  App-Start versucht oraOS, alle Rechteänderungen des Auftrags zurückzunehmen.

Die Hinweise in den Einstellungen eigener Apps beziehen sich auf die gespeicherten
Einbindungen. Zusätzliche Gruppen können den tatsächlichen Zugriff beeinflussen.

### Installationen und App-Pflege

Bis zum Start der Container kannst du eine Installation abbrechen.
Nach einem Fehler kann das Konto, das die Installation begonnen hat,
sie bis zu 30 Minuten lang erneut versuchen. Die dafür benötigten
Eingaben hält oraOS nur im Arbeitsspeicher. Ein Dienstneustart oder
ein neuer Vorgang für dieselbe App beendet diese Möglichkeit vorzeitig.
Falls das App-Projekt bereits erhalten blieb, nutzt oraOS seine gespeicherte
Konfiguration. Unter **Apps → Installiert** kannst du mehrere Apps auswählen
und gemeinsam starten, stoppen oder aktualisieren.

Nach einem Update prüft oraOS den Containerzustand und, soweit möglich,
die Erreichbarkeit am lokalen Port. Bleibt die Prüfung fünf Minuten lang
erfolglos, meldet oraOS das Problem. Du kannst automatische Neustarts je App
einschalten. Die App muss mindestens drei Minuten durchgehend unerreichbar
oder als fehlerhaft gemeldet sein. Alle Container müssen noch laufen.
oraOS lässt dafür höchstens zwei Versuche pro Stunde mit mindestens zehn
Minuten Abstand zu.

Richte für externe Warnungen unter **Benachrichtigungen** E-Mail oder
Telegram ein. Unter **Sicherung → Schutz** kannst du die regelmäßige
[Prüfung mit Testwiederherstellung](docs/backup-protection.md#prüfung-und-testwiederherstellung)
aktivieren. Sie arbeitet in einem getrennten Ordner.

### Belegte Ports nach einer Deinstallation

oraOS prüft beim Entfernen einer App, ob noch Container des Docker-Projekts
vorhanden sind. Ist das Projekt entfernt, kann eine andere App seine Ports
nutzen. Bei lediglich gestoppten Apps bleiben die Ports reserviert.

Wenn der lokale DNS-Dienst des Hosts oder die private LXC-Brücke Port 53
belegt, kann AdGuard Home die einzelne private IPv4-Adresse des Hosts für
DNS nutzen. Halte diese Adresse stabil. Bei mehreren privaten Host-Adressen
oder einem Dienst, der bereits im LAN auf Port 53 lauscht, bleibt der Port
gesperrt.

## Mehrere Netzwerkkarten einrichten

Unter **System → Netzwerk** kannst du für jede Karte eine eigene IPv4-Adresse
eintragen. Beim Wechsel der Karte bleiben die Eingaben bis zum Übernehmen erhalten.

Für zwei Anschlüsse im selben Netz wählst du auf beiden **Feste Adresse**.
Ein Beispiel für zwei freie Adressen außerhalb des DHCP-Bereichs deines Routers ist

| Karte | Adresse mit Präfix | Gateway und DNS |
| --- | --- | --- |
| Erste Karte | `192.168.178.254/24` | jeweils `192.168.178.1` |
| Zweite Karte | `192.168.178.253/24` | **Nur lokales Netz** einschalten |

Übernimm beide Einstellungen zusammen. Öffne innerhalb von 60 Sekunden einen
der Bestätigungslinks von einem Gerät im selben Netzwerk. Eine Bestätigung
gilt für alle geänderten Karten. Ohne Bestätigung stellt oraOS die bisherigen
Einstellungen wieder her.

## Eigene Domains und HTTPS

Unter **System → Netzwerk → Domains & Zertifikate** verbindest du eine Domain mit
einer installierten HTTP-App. Wähle bei eigenen Apps den TCP-Port
der HTTP-Oberfläche aus. Der Proxy leitet Anfragen direkt an die App weiter. Prüfe ihren
Anmeldeschutz vor der Freigabe. Die oraOS-Verwaltung benötigt eine eigene
Auswahl und Bestätigung.

1. Richte im DNS einen Namen pro Dienst ein. Trage unter **Domain hinzufügen**
   den Namen ohne Protokoll und Pfad ein. Wähle einen freien HTTPS-Port
   (Vorschlag 9443), den alle Domains gemeinsam nutzen. Der Verwaltungsport
   bleibt unverändert.
2. Für das Heimnetz kannst du ein selbstsigniertes Zertifikat erzeugen
   lassen oder deine Zertifikatskette und den passenden unverschlüsselten
   privaten Schlüssel im PEM-Format importieren. Ersetze beide bei Bedarf
   über **Bearbeiten**. Sichere eigene Schlüssel separat.
3. Für [Let's Encrypt](https://pkg.go.dev/golang.org/x/crypto/acme/autocert#Manager.HTTPHandler)
   muss der öffentliche Name auf deinen Anschluss zeigen. Leite TCP 443
   direkt zum HTTPS-Port des Proxys weiter. Prüfe auch IPv6, falls ein
   AAAA-Eintrag vorhanden ist. Die erste TLS-Verbindung löst die Ausstellung
   aus. Lass die Weiterleitung für die automatische Verlängerung bestehen.
4. Öffne z. B. `https://musik.home.arpa:9443` im Heimnetz. Zum Löschen
   der Domain nutze **Entfernen**. Nach der letzten Domain schließt oraOS
   den zusätzlichen Port.

## Installation

Das aktuelle Paket und das Installationsskript findest du im
[neuesten Release](https://github.com/MarcelRuh/oraOS/releases/latest).
Fehlt dort die ISO, nimm die letzte ISO aus der
[Release-Liste](https://github.com/MarcelRuh/oraOS/releases) und aktualisiere
oraOS nach der Installation unter **System → Updates**.

**Bei einer Viruswarnung** lass die Datei ungeöffnet und starte auch nicht von der ISO.
Notiere Dateiname, SHA-256, Scanner und Fundname. Bei einer Warnung für einen Link
ist die geprüfte URL wichtig. Eine gültige Signatur und die passende Prüfsumme
bestätigen die Herkunft der Datei. Sie schließen Schadsoftware nicht aus.

### Variante 1: Neuinstallation mit der ISO für Intel- und AMD-PCs (amd64)

1. Die ISO und die zugehörigen Dateien `.iso.sha256` und `.iso.sha256.sig`
   aus demselben Release laden. Vor dem Schreiben
   [Signatur und Prüfsumme prüfen](installer/live-build/README.md#iso-prüfen).
   Die Signatur für die ISO gibt es ab v0.70.7.
2. Auf einen USB-Stick schreiben (z. B. mit balenaEtcher).
3. Vom Stick starten – **„oraOS installieren“** ist vorausgewählt. Der
   oraOS-Installer erscheint auf dem Bildschirm (oder im Browser eines anderen
   Rechners unter `https://<IP>` mit dem angezeigten Zugangscode). Gefragt
   werden Rechnername, Benutzerkonto und Zielplatte – **die Zielplatte wird
   komplett gelöscht**, alle anderen Platten bleiben unberührt. Internet ist
   für die Installation nicht nötig.
4. Nach dem Neustart in der Weboberfläche mit dem Benutzerkonto aus dem
   Installer anmelden. Es ist das lokale Konto mit `sudo` und zugleich der
   erste Verwalter der Weboberfläche. Name und anfängliches Passwort sind
   gleich. Spätere Passwortänderungen werden nicht abgeglichen.

Secure Boot bitte ausschalten oder den Schlüssel freigeben – Einzelheiten in
[installer/live-build/README.md](installer/live-build/README.md).

### Variante 2: Auf einem vorhandenen Debian 13 „Trixie“ (amd64 oder arm64)

Für ARM benötigst du ein Release mit dem Paket `oraos_X.Y.Z_arm64.deb`. Die PC-ISO ist für amd64 bestimmt.

**Installer vor dem Start prüfen.** Kopiere [release.pub](backend/internal/system/release.pub)
aus einer bereits vertrauenswürdigen oraOS-Kopie in einen leeren Ordner.
Lade `install.sh`, `SHA256SUMS` und `SHA256SUMS.sig` aus demselben
[Release](https://github.com/MarcelRuh/oraOS/releases/latest) in diesen Ordner.
Auf einem Server kannst du dafür im Ordner diesen Befehl verwenden.

```sh
base=https://github.com/MarcelRuh/oraOS/releases/latest/download
curl -fsSL --proto '=https' --fail-early -O "$base/install.sh" \
  -O "$base/SHA256SUMS" -O "$base/SHA256SUMS.sig"
```

Prüfe nach vollständigem Download die Signatur der Liste und den Eintrag für das Skript.

```sh
openssl pkeyutl -verify -pubin -inkey release.pub -rawin \
  -in SHA256SUMS -sigfile SHA256SUMS.sig &&
  grep -E '^[0-9a-f]{64}  install\.sh$' SHA256SUMS | sha256sum --strict -c -
```

Starte `sudo bash ./install.sh` erst, wenn beide Prüfungen erfolgreich waren
und keine ungeklärte Sicherheitswarnung vorliegt. Als root genügt `bash ./install.sh`.

Das Skript prüft System und Architektur, lädt das Paket aus dem neuesten
Release, prüft die Ed25519-Signatur und die SHA-256-Prüfsumme, installiert es mit `apt` (samt
ZFS, Samba, Avahi und Docker aus Debian) und zeigt am Ende Adresse und
Einrichtungs-Code. Optionen (z. B. ohne Docker) stehen in [installer/README.md](installer/README.md).

**Signierte Updates ab 0.39.0.** Bereits installierte Versionen bis 0.38.0 prüfen
beim Umstieg nur die Prüfsumme. Ab 0.39.0 bricht oraOS auch bei fehlender
oder ungültiger Signatur ab.

**Paket direkt installieren.** Lege das Debian-Paket mit `SHA256SUMS`,
`SHA256SUMS.sig` aus demselben Release und dem vertrauenswürdigen
`release.pub` in einen leeren Ordner. Ersetze X.Y.Z durch die Version.

```sh
openssl pkeyutl -verify -pubin -inkey release.pub -rawin -in SHA256SUMS -sigfile SHA256SUMS.sig && \
  sha256sum "oraos_X.Y.Z_$(dpkg --print-architecture).deb" | grep -Fx -f - SHA256SUMS && \
  sudo apt install "./oraos_X.Y.Z_$(dpkg --print-architecture).deb"
```

### Raspberry Pi 4 und 5

Das [Pi-Abbild und die Anleitung](docs/arm64.md) verwenden Raspberry Pi OS
Lite 64-Bit. Zur Ersteinrichtung sind Internet und ein lokaler Zugang nötig.
Die Hardwareprüfung steht noch aus. Nutze ausschließlich Testdatenträger.

### In einem Container (LXC)?

oraOS lässt sich in einem LXC-Container installieren, kann dort aber **kein
ZFS** nutzen – das Kernelmodul gehört dem Host. Dann funktionieren nur
Einrichtung, Oberfläche und System-Funktionen; **Speicher, Ordner, Freigaben
und Apps nicht**. Das Installationsskript erkennt den Container und lässt ZFS
dort automatisch weg; die Platten zeigt oraOS nur an und fasst sie nie an.
Für den vollen Umfang oraOS direkt auf dem Gerät oder in einer **virtuellen
Maschine mit durchgereichten Festplatten** installieren.

### Erste Schritte

1. Im Browser **https://oraos.local** öffnen (oder `https://<IP-Adresse>`).
   Die Zertifikatswarnung einmal bestätigen – der Server nutzt ein eigenes
   Zertifikat (Fingerabdruck zum Vergleichen: *System* in der Oberfläche bzw.
   `journalctl -u orad`).
2. Anmelden:
   - **Nach einer Neuinstallation mit der PC-ISO:** Benutzername und Passwort
     aus dem Installer eingeben.
   - **Bei allen anderen Installationen:** den **Einrichtungs-Code** eingeben
     und das erste Konto anlegen. Der Code steht am Ende der Installation, auf
     dem Bildschirm des Servers und im Notfall in
     `sudo cat /var/lib/oraos/setup-code`.
3. Unter **Speicher** die Datenplatten einrichten, unter **Freigaben**
   Netzlaufwerke anlegen und unter **Apps** loslegen.

**Aktualisieren** kannst du oraOS unter *System → Updates* oder über das
Installationsskript. Warte, bis Sicherungen und Wiederherstellungen
abgeschlossen sind. Die Oberfläche blockiert Installation, Neustart und
Ausschalten, wenn oraOS noch solche Aufträge erkennt.

### Debian und ZFS aktualisieren

Unter **System → Updates** können Admins die verfügbaren Pakete für Debian 13
und OpenZFS prüfen. Die Vorschau zeigt installierte und neue Versionen,
neue Abhängigkeiten sowie die Anzahl zurückgehaltener Pakete. Die automatische
Suche folgt dem oraOS-Zeitplan. Auch bei automatischen oraOS-Updates musst
du die gemeinsame Paketliste separat bestätigen. Die Debian-Einstellungen für
automatische Sicherheitsupdates bleiben erhalten.

Sichere wichtige Daten und plane ein Wartungsfenster ein. Dienste können neu
starten und die Verbindung zur Oberfläche kann kurz abbrechen. Warte das
Ergebnis ab und starte den Server bei Bedarf selbst neu. Bei einem Fehler
beim Bau des ZFS-Moduls vor einem Neustart die Kernel-Header und das Journal
mit `sudo journalctl -u oraos-packages.service` prüfen.

oraOS prüft die Liste unmittelbar vor der Installation erneut. Geänderte
Vorschläge erfordern eine neue Bestätigung. Pakete aus fremden Quellen,
Entfernungen oder Downgrades sperren den Plan. Für ZFS muss `contrib`
verfügbar sein. Die Funktion wechselt weder die Debian-Hauptversion noch
aktiviert sie neue ZFS-Pool-Funktionen.

### Unterbrochenes Update reparieren

Prüfe zuerst die Version unter **System → Updates** und das Protokoll mit
`sudo journalctl -u oraos-update.service`. Bei einem abgebrochenen Download
kannst du die Suche und den Download wiederholen. Bei einem Fehler während
der Installation bewahrt der Update-Dienst ab v0.71.0 das Paket und die
signierten Prüfdaten unter `/var/lib/oraos/updates/` auf.

Behebe zuerst die im Protokoll genannte Ursache und sichere deine Daten.
Warte das Ende aller laufenden Aufträge ab. Führe die Befehle einzeln an der
lokalen Konsole aus. Die Weboberfläche ist währenddessen nicht erreichbar.

```sh
sudo systemctl stop orad
sudo /usr/lib/oraos/oraos-update --repair
sudo systemctl start orad
```

Die Reparatur prüft die Signatur und die Prüfsumme erneut. Sie kann dasselbe
Paket erneut installieren, aber keine ältere Version einspielen. Bei fehlenden
Prüfdaten oder fehlendem Paket verwende das signierte Installationsverfahren.
Prüfe danach die Version und den Dienststatus mit `systemctl status orad`.
Für Updates, die noch aus v0.70.8 gestartet wurden, fehlen die lokalen Prüfdaten.

**Entfernen:** `sudo apt remove oraos` (bzw. `purge` inkl. `/etc/default/orad`).
Speicherpools und `/var/lib/oraos` bleiben erhalten.

## Aufbau des Repositorys

| Ordner                 | Inhalt                                                    |
|------------------------|-----------------------------------------------------------|
| `backend/`             | Go-Backend `orad` (ein Programm mit eingebauter Oberfläche und App-Katalog) |
| `web/`                 | Weboberfläche (React + TypeScript + Vite + Tailwind)      |
| `catalog/`             | Schema für den App-Katalog (Apps: `backend/internal/apps/catalog/`) |
| `packaging/`           | Debian-Paket `oraos`, systemd-Units, Samba/Avahi/ZED/APT-Vorgaben, Update-Helfer |
| `installer/`           | Installationsskript für Debian 13 und Installations-ISO (live-build) |
| `.github/workflows/`   | CI, Release (Tag `vX.Y.Z` → GitHub-Release) und ISO-Build mit Starttest |
| `scripts/vm/`          | Test-VM: 1 Systemplatte + 5 virtuelle Datenplatten        |
| `tests/`               | Paket-Test im chroot, Hinweise zu den Integrationstests   |
| `docs/adr/`            | Architektur-Entscheidungen (eine Datei pro Entscheidung)  |

## Schnellstart für Entwickler

Voraussetzungen: Linux mit Go ≥ 1.26.0, Node.js ≥ 20 mit npm, Python 3, `make`, optional `shellcheck`.

```sh
make help      # alle Befehle anzeigen
make web       # Weboberfläche bauen und einbetten
make build     # orad zur Prüfung bauen und anschließend löschen
make binary    # Programm behalten (build/orad oder build/arm64/orad)
make check-build VERSION=0.1.0 REPO=konto/oraos  # beide Pakete und Installer prüfen und löschen
make test      # Unit-Tests + Prüfungen
make web-lint  # Oberfläche prüfen (eslint + TypeScript)
make run       # startet orad lokal auf http://127.0.0.1:8080 (Entwicklungsmodus)
curl http://127.0.0.1:8080/api/v1/health
make deb-all VERSION=0.1.0             # Pakete für amd64 und arm64 + SHA256SUMS
make pi-image VERSION=0.1.0            # optionales Pi-Abbild aus dem ARM64-Paket
make test-package VERSION=0.1.0        # Paket in einem Debian-13-chroot installieren und prüfen (sudo)
make install-script REPO=konto/oraos   # dist/install.sh für ein Release
make iso VERSION=0.1.0                 # Installations-ISO (sudo, live-build, ~8 GB frei)
make clean-list                        # Build-Dateien und Reste mit Speicherbedarf anzeigen
make clean-select ITEMS="build/alt"    # Vorschau einer Auswahl, mit YES=1 löschen
make clean                             # bekannte Build-Ergebnisse löschen
```

Prüfbuilds, Pakete, Pi-Abbilder und ISOs verwenden einen eigenen temporären Ordner je Lauf. Bei Erfolg,
Fehler oder regulärem Abbruch wird er wieder entfernt. Bei einem ausgetauschten
Ordner oder verbliebenen Einhängungen bricht die Bereinigung mit einem Hinweis
ab. `make test-package` räumt sein automatisch angelegtes Debian-Testsystem
ebenfalls auf. Ein beim direkten Aufruf von `tests/package/chroot-test.sh`
ausdrücklich angegebener Arbeitsordner bleibt nach dem Test erhalten.

Nach einem Stromausfall oder `SIGKILL` kann ein Restordner zurückbleiben.
Der nächste Build am selben Ort meldet ihn mit Größe und passendem Befehl,
löscht ihn aber nicht. Ordner laufender Builds sind gesperrt.

`make clean` löscht in `build/` und `dist/` nur, was die Make-Ziele dort ablegen:
`orad`, Pakete, Prüfsummen, `install.sh`, ISO, Pi-Abbild und Bauprotokolle.
`build/dev-data`, Testsysteme und alle anderen Dateien bleiben. Ist `BUILD_DIR`
oder `DIST_DIR` ein Link, eingehängt, versioniert oder außerhalb des Projekts,
bleibt der Ordner unberührt und der Befehl endet mit einem Fehler.

Ältere Ordner zeigt `make clean-list`, den Inhalt eines Ordners
`make clean-list ITEMS=build/alt`. `make clean-select ITEMS="build/alt dist/alt"`
prüft eine Auswahl und nennt den frei werdenden Platz. Erst `YES=1` löscht.
Sobald ein Eintrag gesperrt ist, wird nichts gelöscht. Gesperrt sind
Entwicklungsdaten, Testsysteme, Dateien anderer Benutzer, Einhängungen, geöffnete
oder in den letzten 10 Minuten geänderte Dateien und Ordner, auf die ein nicht
gewählter Eintrag verlinkt. Eigene Arbeitsordner mit Quelltext erkennt die Prüfung
nicht als schützenswert, sie weist nur auf `.git` hin.

Pfade mit Leerzeichen nimmt der direkte Aufruf an:
`python3 scripts/dev/cleanup.py select "build/alter Ordner" [--yes]`.
Ohne `sudo` sind geöffnete Dateien anderer Benutzer nicht sichtbar. Restordner
ohne gültige Kennung, etwa aus älteren Versionen, werden nur als unklar gemeldet.

`make deb` und `make deb-all` behalten die Pakete und `SHA256SUMS` für
Folgeschritte in `dist/`. Die Webdateien dafür entstehen im temporären Ordner.
`make web` aktualisiert weiterhin ausdrücklich die lokale Entwicklungsoberfläche.
`make check-build` ohne `REPO` prüft nur die Pakete.

Für mehrstufige lokale Tests kann ein Skript die Ausgaben einschließlich
Testabbildern im privaten `$TMPDIR` ablegen. Es muss auf alle gestarteten
Prozesse warten. So lässt sich zum Beispiel ein einzelnes Paket nach der
Prüfung automatisch löschen.

```sh
bash scripts/dev/build.sh -- bash -eu -c '
    make deb VERSION=0.1.0 DIST_DIR="$TMPDIR/dist"
    cd "$TMPDIR/dist"
    sha256sum -c SHA256SUMS
'
```

Die [Checkliste für den produktiven Einsatz](docs/produktionspruefung.md)
ergänzt die automatischen Tests um Update, Wiederherstellung und Prüfungen
an der Zielhardware.

### Release veröffentlichen

Schreibe in `docs/releases/vX.Y.Z.md` zuerst nur die Änderungen dieser Version.
Verwende ein bis fünf Zeilen mit je `- ` und höchstens 120 Zeichen Klartext
pro Änderung. Diese Liste erscheint auf GitHub und unter **System → Updates**.
Nach einer Leerzeile können im Dokument weitere Details folgen.

Setze den Tag und pushe ihn (`git tag v0.1.0 && git push origin v0.1.0`).
Der Workflow `release.yml` baut Pakete, Installationsskript und Pi-Abbild.
Parallel führt er über `ci.yml` die Go-Tests mit Lint sowie die ARM64- und
Webprüfungen aus. Der Signierjob wartet auf alle Prüfungen einschließlich
[Update und Wiederherstellung](docs/produktionspruefung.md#automatischer-release-test)
mit dem Vorgängerpaket. Danach baut `iso.yml` die ISO, startet sie in QEMU,
prüft die Weboberfläche und hängt sie an das Release. Mit `[ohne ISO]` in
der Commit-Nachricht entfällt dieser Schritt.

Bei Pushes auf `main` und Pull-Requests nutzt die CI getrennte Go-Caches
für die beiden Testjobs und einen npm-Cache. Sie prüft beide Pakete mit
`make check-build` und entfernt sie anschließend. Bei Versions-Tags laufen
die Jobs ohne diese Caches und prüfen die frisch gebauten Release-Pakete.

### Test-VM

Entwickelt und getestet wird **nur in einer VM** – nie auf einem Rechner mit
echten Daten. Die VM hat eine Systemplatte und fünf leere virtuelle
Datenplatten.

**Linux mit QEMU/KVM** (`scripts/vm/oraos-testvm.sh`, Debian-Cloud-Image,
eingerichtet per cloud-init, Platten mit festen Seriennummern) – über `make`:

```sh
make vm-create            # VM + Platten anlegen
make vm-start             # starten
make vm-fail-disk DISK=3  # Plattenausfall simulieren
make vm-replace-disk DISK=3
```

**Windows 11 Pro mit Hyper-V** (`scripts/vm/oraos-testvm.ps1`) – die
`make`-Ziele gelten hier nicht, stattdessen in PowerShell (als Administrator)
im Ordner `scripts\vm`:

```powershell
.\oraos-testvm.ps1 -Action create       # VM + Platten anlegen, Debian-ISO prüfen
.\oraos-testvm.ps1 -Action start        # beim ersten Mal: Debian-Installer
.\oraos-testvm.ps1 -Action fail-disk -Disk 3
.\oraos-testvm.ps1 -Action replace-disk -Disk 3
.\oraos-testvm.ps1 -Action status       # Zustand und IP-Adressen
```

Hyper-V meldet für die virtuellen Platten oft nur eine WWN statt einer
Seriennummer; `orad` akzeptiert das nur im Entwicklungsmodus (siehe
ARCHITECTURE.md, Regel 3). Alle Schritte stehen in
[scripts/vm/README.md](scripts/vm/README.md).

## Grundsätze

1. Die Systemplatte kann nie für einen Pool ausgewählt werden.
2. Zerstörerische Aktionen: Trockenlauf-Vorschau → Bestätigung durch
   Eintippen → Eintrag im Audit-Log.
3. Platten werden nur über `/dev/disk/by-id/` angesprochen.
4. Vor jeder Änderung wird geprüft, ob es noch dieselbe Platte ist
   (Seriennummer + Größe).
5. Platten mit Partitionen/Dateisystemen werden als „enthält Daten“ markiert.
6. Systembefehle nur über eine Whitelist mit geprüften Parametern – nie über
   zusammengesetzte Shell-Befehle.
7. Anmeldung mit Sitzungen, CSRF-Schutz, Rate-Limiting und Argon2id.

## Lizenz

oraOS steht unter der **GNU General Public License, Version 3**
(SPDX: `GPL-3.0-only`) – vollständiger Text in [LICENSE](LICENSE).

Copyright © 2026 die oraOS-Mitwirkenden.

Die Apps im Katalog (Jellyfin, Nextcloud usw.) sind eigenständige Programme
mit ihren eigenen Lizenzen; oraOS startet nur ihre offiziellen Container-Images.

Die Oberfläche liefert die Schrift [Manrope](https://github.com/googlefonts/manrope)
mit (SIL Open Font License 1.1, über `@fontsource-variable/manrope`).
