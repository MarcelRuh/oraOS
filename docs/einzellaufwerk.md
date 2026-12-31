# Eine einzelne SSD oder Festplatte verwenden

oraOS kann zusätzlich zur Systemplatte und zu vorhandenen ZFS-Pools ein
einzelnes Laufwerk mit ext4 verwalten. Es braucht dafür kein RAID. Beim Ausfall
dieser Platte gibt es keine Redundanz. Bewahre eine aktuelle, geprüfte
Sicherung auf einem anderen Datenträger auf.

## Laufwerk einrichten

1. Öffne als Administrator **Speicher → Übersicht → Speicher einrichten**.
   Klicke unter **Einzellaufwerk** auf **Laufwerk einrichten**.
   Vergleiche Modell, Größe und Seriennummer mit deiner SSD oder Festplatte.
   Die Systemplatte, eingehängte Laufwerke und Mitglieder aktiver
   Speicherverbünde bleiben gesperrt.
2. Wähle die Platte aus und vergib einen Namen. Erkennt oraOS alte Partitionen
   oder Dateisysteme, prüfe die Hinweise und sichere alles, was du behalten
   möchtest, auf einem anderen Datenträger. **Die Einrichtung löscht alle
   Daten auf dem gesamten Laufwerk.** Bestätige das Löschen nur, wenn du
   die alten Daten entbehren kannst.
3. Klicke auf **Weiter** und prüfe den SMART-Zustand. Öffne die Vorschau,
   vergleiche die Angaben und tippe die Seriennummer der ausgewählten Platte ein.
   Bei vorhandenen Daten startet erst **Laufwerk löschen und einrichten**
   den Vorgang. oraOS entfernt die alten Kennungen und formatiert die
   Platte mit ext4. Das ist keine sichere Datenvernichtung zur Weitergabe
   des Laufwerks.
4. In **Dateien** steht das Laufwerk für eigene Ordner bereit. Auf dem
   Schreibtisch steht es zwischen Systemplatte und Speicherverbünden.
   `/DATA` und AppData bleiben bis zum gesonderten Umzug am bisherigen Ort.

## Virtuelle Maschinen und Container

Unter **Virtualisierung** kannst du das eingerichtete Laufwerk beim Anlegen
einer VM oder eines LXC-Containers als Speicherort auswählen. Dafür kannst du
`/DATA` auf der Systemplatte lassen. Die Dateien der Gäste liegen in einem
geschützten Bereich außerhalb von **Dateien**.

Die virtuelle Platte, die ISO-Kopie und die Snapshots einer VM liegen zusammen
auf dem gewählten Laufwerk. Für eine vorhandene VM kannst du einen Klon oder
eine Wiederherstellung aus einer Sicherung auf dem anderen Laufwerk anlegen.
Ein Umzug von `/DATA` ändert den Speicherort bestehender Gäste nicht.
LXC-Sicherungen liegen weiterhin auf der Systemplatte.

Fehlt das Laufwerk, schließe die ursprüngliche Platte wieder an, bevor du
die betroffenen Gäste startest. Sichere wichtige Daten zusätzlich auf einem
anderen Datenträger.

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
- Nach dem Umzug erscheint jedes Laufwerk einmal. Auf einer Platte namens
  „SSD“ findest du die Standardordner unter **Dateien → SSD → DATA** und
  die App-Daten unter **DATA → AppData**. **SSD → Files** öffnet die
  bisherige Ablage für eigene Dateien. Ein dort selbst angelegter Ordner
  „AppData“ bleibt getrennt.
- **Dateien → Systemplatte** öffnet jetzt eine eigene Ablage auf der
  Systemplatte (`/srv/oraos-system/Files`). Sie ist anfangs leer. Wenn du
  dort Dateien ablegst, sichere sie zusätzlich zu `/DATA`.
- Kontrolliere nach dem Start den Status im Speicherfenster und öffne deine
  Apps und Dateien. Die bisherige Kopie bleibt verdeckt auf der Systemplatte
  und belegt dort weiterhin Platz. Änderungen werden nicht zurückgespiegelt.
  Der Umzug ist keine laufende Synchronisation.

## /DATA auf die Systemplatte zurückverschieben

1. Sichere deine Daten und prüfe den freien Platz auf der Systemplatte. Auch
   wenn dort noch eine ältere Kopie liegt, braucht oraOS Platz für eine
   **vollständige neue Kopie**. Für das System bleiben zusätzlich 5 % der
   Kapazität, höchstens 1 GiB, als Reserve eingeplant.
2. Öffne als Administrator **Speicher → Übersicht**. Wähle beim aktiven
   Einzellaufwerk **Zurück auf die Systemplatte …**. Gib den Laufwerksnamen
   ein und wähle **Rückumzug vormerken**. Lass das Laufwerk angeschlossen.
   Bis zum manuellen Neustart bleibt es der aktive Speicherort.
3. Starte oraOS neu. Vor dem Start der Apps kopiert oraOS den aktuellen
   Inhalt von `/DATA` einschließlich AppData. Erst nach dem Vergleich
   von Prüfsummen und Metadaten schaltet es auf die Systemplatte um.
   Dateien, die du auf dem Einzellaufwerk gelöscht hast, bleiben gelöscht.
4. Prüfe den Status unter **Speicher** und die Dateien auf der Systemplatte.
   Unter **Dateien → Systemplatte → DATA** findest du wieder **AppData**.
   **Systemplatte → Files** enthält weiterhin deine dort abgelegten Dateien.
   Das Einzellaufwerk öffnet wieder seinen eigenen Dateibereich.
   Die Kopie auf dem Einzellaufwerk und der vorherige Stand auf der
   Systemplatte bleiben erhalten. Sie belegen weiterhin Platz und werden
   nicht synchronisiert. Auch ein erneuter Wechsel ist möglich.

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
`/srv/oraos-disk/Files`, die Laufwerkskopie unter
`/srv/oraos-disk/.oraos/Data`. Nach der Rückkehr liegt der vorherige
Systemstand im geschützten Ordner `/.oraos-return`.
