# Schutz der Sicherungen

Unter **Sicherung → Schutz** verwaltest du den Schutz für Ordner-, App- und
VM-Sicherungen. Die Sicherungsdatei der oraOS-Einstellungen hat ein eigenes
Passwort. Bewahre es getrennt vom Server auf.

## Verschlüsselung

- Verfahren: Dateiformat [age](https://age-encryption.org) mit der Bibliothek
  `filippo.io/age`. oraOS enthält keine eigenen Kryptoalgorithmen.
- Archive werden beim Schreiben verschlüsselt. Am Speicherort liegt zu keinem
  Zeitpunkt eine Klartextkopie. Verschlüsselte Dateien enden auf `.age`.
- Einschalten geht erst, wenn ein Schlüssel vorhanden ist und bestätigt wurde,
  dass die Schlüsseldatei außerhalb des Servers liegt.
- Fehlt der gewählte Schlüssel, schlägt eine neue Sicherung fehl. Es wird nie
  stillschweigend unverschlüsselt gesichert.
- Unverschlüsselte Sicherungen aus früheren Versionen bleiben lesbar.

Die Oberfläche übernimmt beim Speichern des Prüfplans die aktuellen
Einstellungen der Verschlüsselung. Ändert ein zweites Gerät den Schutz
während des Speicherns, lehnt oraOS die veraltete Anfrage ab. Kontrolliere
den aktuellen Stand und speichere die gewünschte Änderung erneut. Wenn
ein anderer Tab den Schlüssel gewechselt hat, prüfe vor dem Speichern
erneut, ob du die passende Schlüsseldatei außerhalb des Servers hast.

### Schlüsseldatei aufbewahren

**Ohne Schlüsseldatei lassen sich verschlüsselte Sicherungen nach einem Ausfall
des Servers nicht öffnen.** Es gibt keinen Ersatzweg. Geeignet sind ein
Passwortmanager oder ein USB-Stick, nicht der Speicherort der Sicherungen. Wer
die Datei hat, kann alle damit verschlüsselten Sicherungen lesen.

Ein neuer Schlüssel ersetzt die alten nicht: Sie bleiben für ältere Sicherungen
erhalten, und die Schlüsseldatei enthält immer alle.

### Auf einem neuen Server wiederherstellen

1. oraOS installieren und den Speicherort mit den Sicherungen einhängen.
2. Unter „Schutz“ die Schlüsseldatei einlesen – oder unter „Einstellungen“ die
   Sicherungsdatei von oraOS einspielen, die den Schlüssel ebenfalls enthält.
3. Unter „Ordner“, „App-Daten“ oder „VMs“ den Sicherungsort öffnen und wiederherstellen.

## Nach Ausfall der Systemplatte oder SD-Karte

Öffne **Sicherung → Wiederherstellen → Notfallhilfe** auf dem neu installierten System. Formatiere keine vorhandenen Datenplatten. Die Suche zeigt aktive Pools, auffindbare ZFS-Pools und eingehängte Ziele. Prüfe Geräte und Pool-ID. Importiere fehlende Pools separat und verbinde die Sicherungsziele unter den bisherigen Pfaden. Bei fremden RAID-Verbünden muss die ursprüngliche Speicherverwaltung das Array wieder bereitstellen.

Wähle bei deiner verschlüsselten Systemkopie **Nur prüfen**. Neue Kopien enthalten nach erfolgreicher ZFS-Abfrage die numerischen Pool-IDs. Bei einer Abweichung unter gleichem Namen, einem umbenannten Pool oder einem fehlenden Pool prüfe erst die Zuordnung der Platten. Eine übereinstimmende ID allein sagt nichts über den Zustand der Daten aus. Über die Notfallhilfe kannst du die gespeicherten USB- und Netzwerkverbindungen öffnen. Melde dich nach dem Neustart mit dem wiederhergestellten Konto an. Prüfe die Archive und stelle eine Stichprobe separat wieder her. Nach einer Systemwiederherstellung bleiben die automatischen [Synchronisationspläne](dateisynchronisation.md) angehalten. Prüfe Quelle, Ziel und Vorschau vor dem erneuten Speichern jedes Plans.

## Prüfung und Testwiederherstellung

- **Prüfen** liest die ganze Sicherung und findet beschädigte oder veränderte
  Stellen.
- **Testweise wiederherstellen** entpackt sie zusätzlich in einen
  vorübergehenden Ordner, der danach entfernt wird. Vorhandene Apps, VMs und
  Daten bleiben unverändert.
- Aktiviere bei Bedarf zusätzlich den **Teststart** für Radarr, Sonarr oder Prowlarr. oraOS verwendet das lokal verfügbare LinuxServer-Image und die entpackte Konfiguration. Ein eigener Container ohne externes Netzwerk oder veröffentlichte Ports muss auf die interne HTTP-Prüfung antworten. Andere Apps und VMs erhalten keinen Teststart. Der Bericht unterscheidet Entpacken, Startfehler und übersprungene Tests. Verwende dafür nur vertrauenswürdige Sicherungen und Images.
- Die regelmäßige Prüfung (Voreinstellung: alle 7 Tage um 04:30 Uhr) umfasst die
  Speicherorte der beiden Zeitpläne. Auf Wunsch wird je App und VM die neueste
  Sicherung testweise wiederhergestellt.
- **Sicherung → Schutz → Prüfstand** zeigt das Ergebnis des letzten Gesamtlaufs
  und zählt übersprungene Testwiederherstellungen separat. Im Prüfbericht
  steht für jede Datei ihr letztes Ergebnis mit Zeitpunkt und Hinweisen.
  Das kann aus einem früheren Lauf stammen. Der JSON-Download enthält
  Dateinamen und Pfade. Bewahre ihn vertraulich auf.
- Auffällige Sicherungen werden gemeldet, aber nie automatisch gelöscht. Sie
  zählen beim Aufräumen nicht mit und verdrängen keine heile Sicherung.
- Die Sicherungsdatei von oraOS lässt sich mit „Nur prüfen“ testen, ohne etwas
  zu ändern.

### Ordner und externe Sicherungsziele

Unter **Sicherung → Sichern → Ordner** kannst du zusätzlich die Testwiederherstellung nach jedem neuen Archiv aktivieren. Dazu öffnet oraOS das fertig geschriebene Archiv erneut, entschlüsselt es bei Bedarf und entpackt es vollständig in einen privaten temporären Ordner auf der Systemplatte. Plane freien Platz für die entpackten Daten ein. Bei einem Fehler bleibt das Archiv erhalten und der Ordnerauftrag meldet den fehlgeschlagenen Test. Nach dem Test entfernt oraOS die temporären Daten. Nach einem Stromausfall können unverschlüsselte Reste in einem privaten `.oraos-test-…`-Ordner im Dienstverzeichnis verbleiben.

Die Zielauswahl zeigt für externe Sicherungsziele den aktuellen Verschlüsselungsstatus. Aktiviere den Schutz vor dem ersten Archiv und verwahre den Schlüssel separat. Die Verschlüsselung der Archive erfasst keine gewöhnlichen Synchronisationskopien.

Beim Plattentausch zeigt **Speicher** den letzten Prüfstand für Apps und VMs neben dem ersten Schritt. Kontrolliere separat den letzten erfolgreichen Ordnerauftrag und die Abdeckung aller Pooldaten. Der Tauschassistent ist für von oraOS unterstützte ZFS-Verbünde vorgesehen.

## Aufbewahrung von App-Sicherungen

Der Zeitplan zählt ab dem gerade geprüften Archiv. Steht die Uhr nach
einer Korrektur zurück, bleiben reguläre Archive mit späterem Dateidatum
vorerst zusätzlich erhalten. Sicherungen vor App-Updates werden getrennt
aufbewahrt. Auch hier bleiben als beschädigt gemeldete Archive erhalten.

Fehlt die neue Sicherung beim Aufräumen oder hat sich die Datei erkennbar
geändert, bricht oraOS das Aufräumen ab. Prüfe dann den Speicherort und
die letzte lesbare Sicherung. Wenn sich App-Dateien während des Lesens
ändern, wiederhole die Sicherung mit angehaltener App. Eine laufende
Datenbank kann auch zwischen zwei Lesevorgängen Daten ändern. Gerätedateien
im Datenordner verhindern eine vollständige Sicherung. Sockets und
benannte Pipes überspringt oraOS mit einem Hinweis.

## Systemeinstellungen wiederherstellen

1. Sichere aktuelle Einstellungen separat. Für Freigaben, App-Daten,
   virtuelle Festplatten und LXC brauchst du eigene Datensicherungen.
2. Prüfe den Export unter **Sicherung → Sichern → Einstellungen** mit **Nur prüfen**.
   Vergewissere dich, dass du das Passwort eines aktiven Administrators
   aus diesem Sicherungsstand kennst. Beende laufende Übertragungen und
   warte auf den Abschluss von Updates und Sicherungen.
3. Spiele die Datei ein. Erst beim Neustart des Diensts übernimmt oraOS die
   vorbereiteten Dateien. Bis dahin nimmt es keinen zweiten Auftrag an.
4. Melde dich anschließend erneut an. Kontrolliere Freigaben und App-Pfade.
   Richte bei Bedarf die Passkeys neu ein und prüfe die Energieeinstellungen.

### Wenn die Übernahme abbricht

oraOS hält die vorbereiteten Dateien im Unterordner `restore/` des
Datenverzeichnisses (standardmäßig `/var/lib/oraos`). Vor dem ersten
Austausch legt es die betroffenen Originale unter `before-restore-…/` ab.
Diese Dateien enthalten auch vertrauliche Daten. Halte sie nur für root
zugänglich. Der Ordner liegt auf demselben Datenträger und schützt daher
nicht vor dessen Ausfall.

Bei einem Abbruch versucht der Dienst die Übernahme beim nächsten Start
erneut. Kann er die Dateien nicht vollständig übernehmen, bleibt die
Oberfläche bis zur Behebung des Fehlers unerreichbar.

- Lies an der Konsole mit `sudo journalctl -u orad -b` den Grund für den
  Abbruch. Prüfe freien Speicherplatz, Einhängepunkte und Dateisystemfehler.
- Stoppe vor manuellen Eingriffen den Dienst mit `sudo systemctl stop orad`.
  Sichere das vollständige Datenverzeichnis einschließlich beider Ordner
  auf einem geschützten Datenträger. Belasse die vorbereiteten Dateien
  und die vorherige Datenbank samt Begleitdateien zusammen.
- Behebe die Ursache und starte mit `sudo systemctl start orad` erneut.
  Bei einer beschädigten Quelle oder fehlenden Originalen ist eine
  kontrollierte Wiederherstellung aus einer geprüften Kopie erforderlich.
  Lösche in diesem Fall keinen der beiden Ordner.

## Grenzen

- age schützt Vertraulichkeit und erkennt Veränderungen, belegt aber nicht, wer
  eine Datei erstellt hat. Wer den öffentlichen Teil des Schlüssels kennt, kann
  eine gültige eigene Datei ablegen.
- Ist der Dateikopf an der Stelle des Empfängers beschädigt, meldet oraOS
  „Schlüssel fehlt“ statt „beschädigt“.
- Eine Testwiederherstellung zeigt, dass sich die Daten vollständig entpacken
  lassen. Der zusätzliche Teststart prüft die Antwort der App. Externe Dienste, Medienpfade und die Vollständigkeit einzelner Datensätze musst du separat prüfen.
- Eine Prüfung liest jede Sicherung vollständig und hat keine Zeitgrenze; sie
  lässt sich stoppen. Automatische Systemupdates warten so lange.
- Snapshots von VMs bleiben unverschlüsselt auf dem Speicher der VMs.
- Ältere Versionen von oraOS kennen `.age`-Dateien nicht und nehmen eine
  Sicherungsdatei von oraOS mit enthaltenem Schlüssel nicht an.
- Eine Sicherungsdatei von oraOS aus der Zeit vor 0.41 stellt die Einstellungen
  unter „Schutz“ auf „aus“ zurück. Vorhandene Schlüssel bleiben erhalten.
- Beim Prüfen und Einspielen der Sicherungsdatei von oraOS liegt deren Datenbank
  kurz entpackt in einem Ordner, den nur root lesen kann.
