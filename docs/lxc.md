# Linux-Container in oraOS

Öffne als Verwalter **Virtualisierung → LXC-Container**. Ein Container
hat ein eigenes Linux-System mit Diensten und Netzwerk. Er teilt den
Linux-Kernel mit oraOS. Für einen eigenen Kernel oder Windows nimm eine VM.

## Erster Start

1. Lege einen Container an und wähle Debian 13, Ubuntu 24.04 LTS, Alpine
   oder Fedora. Beim ersten Anlegen braucht der Server Internet für das
   Abbild von [Linux Containers](https://images.linuxcontainers.org/).
2. Stelle CPU-Kerne, Arbeitsspeicher und Speicherort ein. Auf einem
   verfügbaren ZFS-Pool kannst du die Größe begrenzen und später erhöhen.
   Auf der Systemplatte und auf einer eingerichteten [Einzelfestplatte](einzellaufwerk.md)
   gibt es kein Größenlimit pro Container. Halte Platz für Updates und
   Sicherungen frei.
3. Wähle das private Netz, eine feste IP im Heimnetz oder eine vorhandene
   Linux-Brücke. Starte den Container und öffne das Terminal über HTTPS.
   Du bist als root
   **im Container** angemeldet. Gib den Zugriff nur vertrauenswürdigen
   Verwaltern. Autostart gilt für den nächsten Start des Hosts.

Die Verwaltung richtet beim ersten Anlegen ein eigenes Incus-Projekt ein.
Auf verschachtelten Hosts kann die äußere Virtualisierung benötigte
Kernel-Funktionen einschränken. Auf diesen Geräten sollte der Betreiber
die Unterstützung des Hosts prüfen.

## Ressourcenverbrauch

Unter **Aufgabenmanager → LXC** kannst du deine Container suchen und nach
CPU-Last, RAM, gelesenen oder geschriebenen Bytes sowie empfangenen oder
gesendeten Bytes sortieren. 100 % CPU entsprechen einem ausgelasteten Kern.
Für die CPU-Last sind zwei Messungen nötig.

Die Datenmengen sind Zählerstände seit dem Start. Bei fester Heimnetz-IP
zählt oraOS den Verkehr über beide Netzwerkkarten des Containers zusammen.
Fehlende Werte erscheinen als Strich. Das gilt auch für Lese- und
Schreibzugriffe, wenn der Host keine Blockzugriffe zuordnet, etwa auf ZFS.

Im **Aufgabenmanager → Verlauf** wählst du **LXC · Containername** aus.
oraOS erfasst CPU und RAM alle fünf Minuten, auch bei geschlossenem Browser.
Auf dem Schreibtisch kannst du über **Home anpassen → LXC-Verbrauch**
die aktuellen Werte einblenden.

## Netzwerk

- **Privates Netz** mit DHCP auf `10.77.70.0/24`. Du kannst eine IPv4-Adresse
  zwischen `10.77.70.2` und `10.77.70.254` reservieren. Sie wird über DHCP
  zugeteilt. Die Adresse ist vom oraOS-Host erreichbar. Für eingehenden
  Zugriff aus dem Heimnetz brauchst du eine passende Route oder einen Proxy.
- **Heimnetz · feste IP** gibt dem Container eine eigene IPv4-Adresse
  im selben Netz wie oraOS. Er ist damit auch von anderen Geräten aus
  erreichbar. Aktiviere nur Dienste, die du im Netz anbieten möchtest.
  Du brauchst dafür keine zusätzliche Netzwerkbrücke.
- **LAN-Brücke** auf einer vorhandenen Linux-Bridge. Der Container kann
  eine eigene IP vom Router bekommen. Eine feste Adresse stellst du im
  Router oder im Gast ein. oraOS ändert die Netzwerkkarte des Hosts nicht.
- Belegt dein LAN bereits das private Netz, wähle eine passende vorhandene
  Brücke. Eigene Firewall-Regeln und Sperren haben Vorrang. Bei Docker mit
  gesperrter Weiterleitung ergänzt oraOS beim Start seiner privaten Brücke
  zwei Regeln für den Standard-Uplink. Nach einem Wechsel des Uplinks
  kannst du sie mit `sudo systemctl restart oraos-lxc-forward.service` erneuern.

### So prüft oraOS die IP-Adresse

Beim Anlegen und Bearbeiten von Containern berücksichtigt oraOS feste IPs
im Incus-Projekt auch bei gestoppten Containern. Bei laufenden Containern
zählen außerdem die gemeldeten Adressen aller Netzwerkkarten. Beim Start,
Neustart und Zurücksetzen über die Oberfläche prüft oraOS die gespeicherte
Adresse erneut. Den automatischen Start beim Hochfahren übernimmt Incus.
Die zusätzliche Prüfung durch oraOS läuft dabei nicht.

- Im privaten Netz prüft oraOS zusätzlich die DHCP-Reservierungen und
  laufenden Zuteilungen von Incus. Eine Adresse kann nach dem Stoppen bis
  zum Ablauf der Zuteilung für die bisherige MAC-Adresse reserviert bleiben.
- Im Heimnetz sendet oraOS auf der gewählten Karte ARP-Anfragen für genau
  die gewählte IP. Antwortet ein anderes Gerät oder schlägt die Prüfung
  fehl, bricht oraOS den Vorgang ab. Geräte, die gerade ausgeschaltet
  sind oder nicht antworten, lassen sich so nicht erkennen. Prüfe deshalb
  auch die Reservierungen und den DHCP-Bereich deines Routers.

Für Adressen, die du selbst im Gast oder per LAN-Brücke im Router
einrichtest, verwaltest du die Vergabe dort.

### Beispiel für eine feste IP im Heimnetz

1. Erstelle einen Container oder stoppe einen vorhandenen und öffne
   **Bearbeiten**. Wähle unter **Netzwerk → Heimnetz · feste IP** die Karte,
   auf der oraOS zum Beispiel `192.168.178.254` mit Netzmaske `/24` hat.
2. Prüfe im Router, dass `192.168.178.253` frei ist und außerhalb seines
   DHCP-Bereichs liegt. Gib nur `192.168.178.253` ein. Die Adressen des
   Hosts, der bekannten Router und anderer oraOS-Container sind gesperrt.
3. Speichere und starte den Container. oraOS bleibt unter `192.168.178.254`
   erreichbar. Die Dienste im Container rufst du über `192.168.178.253`
   und ihren jeweiligen Port auf. Ist die IP beim Start bereits in Benutzung,
   kann Incus den Start verweigern. Wähle dann eine andere freie Adresse.

[Incus](https://linuxcontainers.org/incus/docs/stable-6.0/reference/devices_nic/#nictype-routed)
richtet die Adresse auf `lan0` mit `/32` und einem eigenen Gateway ein.
Lass die Netzwerkeinstellungen im Container unverändert. `eth0` behält
das private Netz für DHCP und DNS. Die LAN-Adresse wird weder auf Klone
noch auf neue Container aus Sicherungen übertragen.

Wechselst du die Netzwerkkarte oder das Subnetz des Hosts, kontrolliere
die Adresse der Container vor dem Start. Das gilt auch nach dem Zurücksetzen
auf einen älteren Schnappschuss. Ist dessen IP bereits einem anderen
Container zugewiesen, löse den Adresskonflikt vor dem Zurücksetzen.

## Sicherung und Wiederherstellung

Für einen konsistenten Stand beende Datenbanken und fahre den Container
vor der Sicherung herunter. Ein Export im laufenden Betrieb enthält das
Dateisystem und die Konfiguration. Daten im RAM, Schnappschüsse und die
Daten externer Dienste sind nicht enthalten.

- Mit täglicher Sicherung prüft oraOS zwischen 03 und 04 Uhr Ortszeit
  alle zehn Minuten, ob für den Tag noch eine Sicherung fehlt. Sieben
  automatische Stände bleiben je Container erhalten. Fehlende Archive
  und Dateien mit abweichender Größe zählen dabei weder als heutige
  Sicherung noch zu den sieben Ständen.
  Manuelle Sicherungen löschst du selbst. Bei einem Fehler erhältst du
  einmal pro Nacht eine Meldung.
- Die Archive liegen unverschlüsselt unter `/var/lib/oraos-lxc/backups`
  auf der Systemplatte. Vor dem Export prüft oraOS den Platz für zwei
  unkomprimierte Kopien samt Zuschlag und hält zusätzlich 512 MiB frei.
  Kopiere die Verzeichnisse einschließlich `info.json` für einen Ausfallschutz
  zusätzlich auf ein anderes, geschütztes Medium.
- **Virtualisierung → Sicherungen** prüft beim Wiederherstellen die Prüfsumme
  und legt einen neuen, ausgeschalteten Container auf dem ursprünglichen
  Incus-Speicher an. Dieser Speicher und das Netzwerk müssen vorhanden sein.
  Die Kopie erhält eine eigene UUID und MAC-Adresse. Eine von oraOS
  vergebene feste IP wird zurückgesetzt. Prüfe vor dem Start
  feste IPs im Gast, Zugangsdaten, SSH-Schlüssel und Dienste, die mit dem
  Original in Konflikt geraten könnten.

## Schnappschüsse, Klone und Vorlagen

Fahre den Container für diese Aktionen herunter. Beim Zurücksetzen gehen
spätere Änderungen verloren. ZFS kann das Zurücksetzen auf einen älteren
Stand blockieren, solange neuere Schnappschüsse oder abhängige Klone
bestehen. Sichere wichtige Daten zuvor separat.

Klone und eigene Vorlagen übernehmen die Dateien des Gasts einschließlich
seiner Geheimnisse. Bereinige diese vor der Weiterverwendung. Die Vorlage
bleibt privat im Incus-Projekt. Löschen eines Containers entfernt seine
Schnappschüsse. Separate Sicherungen und eigene Vorlagen bleiben erhalten.

Ein für LXC verwendeter ZFS-Pool bleibt vor dem Löschen geschützt, solange
der Incus-Speicher darauf liegt. Das kann auch nach dem letzten Gast noch
der Fall sein, etwa wegen gespeicherter Abbilder. Prüfe die Belegung in
Incus und räume den Speicher erst nach einer unabhängigen Sicherung auf.
