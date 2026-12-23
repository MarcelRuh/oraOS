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
   Lokal auf der Systemplatte gibt es kein Größenlimit. Halte Platz für
   Updates und Sicherungen frei.
3. Wähle das private Netzwerk oder eine vorhandene Linux-Brücke. Starte
   den Container und öffne das Terminal über HTTPS. Du bist als root
   **im Container** angemeldet. Gib den Zugriff nur vertrauenswürdigen
   Verwaltern. Autostart gilt für den nächsten Start des Hosts.

Die Verwaltung richtet beim ersten Anlegen ein eigenes Incus-Projekt ein.
Auf verschachtelten Hosts kann die äußere Virtualisierung benötigte
Kernel-Funktionen einschränken. Auf diesen Geräten sollte der Betreiber
die Unterstützung des Hosts prüfen.

## Netzwerk

- **Privates Netz** mit DHCP auf `10.77.70.0/24`. Du kannst eine IPv4-Adresse
  zwischen `10.77.70.2` und `10.77.70.254` reservieren. Sie wird über DHCP
  zugeteilt. Die Adresse ist vom oraOS-Host erreichbar. Für eingehenden
  Zugriff aus dem Heimnetz brauchst du eine passende Route oder einen Proxy.
- **LAN-Brücke** auf einer vorhandenen Linux-Bridge. Der Container kann
  eine eigene IP vom Router bekommen. Eine feste Adresse stellst du im
  Router oder im Gast ein. oraOS ändert die Netzwerkkarte des Hosts nicht.
- Belegt dein LAN bereits das private Netz, wähle eine passende vorhandene
  Brücke. Eigene Firewall-Regeln und Sperren haben Vorrang. Bei Docker mit
  gesperrter Weiterleitung ergänzt oraOS beim Start seiner privaten Brücke
  zwei Regeln für den Standard-Uplink. Nach einem Wechsel des Uplinks
  kannst du sie mit `sudo systemctl restart oraos-lxc-forward.service` erneuern.

## Sicherung und Wiederherstellung

Für einen konsistenten Stand beende Datenbanken und fahre den Container
vor der Sicherung herunter. Ein Export im laufenden Betrieb enthält das
Dateisystem und die Konfiguration. Daten im RAM, Schnappschüsse und die
Daten externer Dienste sind nicht enthalten.

- Mit täglicher Sicherung prüft oraOS zwischen 03 und 04 Uhr Ortszeit
  alle zehn Minuten, ob für den Tag noch eine Sicherung fehlt. Sieben
  erfolgreiche automatische Stände bleiben je Container erhalten.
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
