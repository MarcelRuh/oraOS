# Eine einzelne SSD oder Festplatte verwenden

oraOS kann zusätzlich zur Systemplatte und zu vorhandenen ZFS-Pools ein
einzelnes Laufwerk mit ext4 verwalten. Es braucht dafür kein RAID. Beim Ausfall
dieser Platte gibt es keine Redundanz. Bewahre eine aktuelle, geprüfte
Sicherung auf einem anderen Datenträger auf.

## Laufwerk einrichten

1. Prüfe Modell, Größe und Seriennummer deiner leeren Platte. Das Formatieren
   löscht alle Daten auf genau dieser Platte. Eine Platte mit erkannten
   Partitionen oder Dateisystemen kannst du hier nicht übernehmen.
2. Öffne als Administrator **Speicher**, wähle das Einzellaufwerk, vergib einen
   Namen und prüfe die Vorschau. Bestätige mit der Seriennummer.
3. In **Dateien** steht das Laufwerk für eigene Ordner bereit. Auf dem
   Schreibtisch steht es zwischen Systemplatte und Speicherverbünden.

## Standardordner umziehen

- Prüfe den freien Platz und sichere deine Daten. Der Umzug betrifft den
  **gesamten Inhalt von `/DATA`**, auch `/DATA/AppData`. Die neue Platte muss
  genug Platz für die Kopie und künftige Änderungen haben. Weitere bereits
  eingehängte Dateisysteme in oder auf `/DATA` verhindern den Umzug.
- Bestätige den Umzug beim Einzellaufwerk mit dessen Namen und starte das
  System neu. Bis dahin bleibt der bisherige Speicher aktiv. Plane Zeit für
  Kopie und vollständigen Vergleich ein. Währenddessen warten oraOS, Docker
  und Dateifreigaben. Schalte den Rechner nicht aus.
- Nach dem Vergleich von Dateiinhalten und Metadaten bindet oraOS die Kopie
  wieder unter `/DATA` ein. Auch neue Apps mit diesem Standardziel landen auf
  der Platte. Bestehende Ordner im separaten Dateibereich des Laufwerks
  bleiben erhalten. Betriebssystem, Docker-Images, alte App-Pfade außerhalb
  von `/DATA`, ZFS-Pools und individuell gewählte externe Ordner bleiben am
  bisherigen Ort.
- Kontrolliere nach dem Start den Status im Speicherfenster und öffne deine
  Apps und Dateien. Die bisherige Kopie bleibt verdeckt auf der Systemplatte
  und belegt dort weiterhin Platz. Änderungen werden nicht zurückgespiegelt.
  Der Umzug ist keine laufende Synchronisation.

## Wenn etwas schiefgeht

Schlägt die Kopie oder der Vergleich fehl, bleiben die Quelldaten aktiv.
Prüfe freien Platz und Einhängepunkte und merke den Umzug erneut vor.
Fehlt die bereits aktive Platte beim Start, bleibt der Datenpfad gesperrt,
damit Apps keine zweite, abweichende Datenablage anlegen. Schalte den Rechner
aus, schließe die ursprüngliche Platte wieder am selben Anschluss an und
starte erneut. Formatiere sie nicht noch einmal.

Zur Diagnose dienen `systemctl status oraos-data.service` und
`journalctl -b -u oraos-data.service`. Die Zuordnung in
`/var/lib/oraos-disk/single.json` verwendet Gerätekennung und Dateisystem-UUID.
Sie gehört zur jeweiligen Installation. Der Dateibereich liegt unter
`/srv/oraos-disk/Files`, die aktive Kopie unter `/srv/oraos-disk/.oraos/Data`.
