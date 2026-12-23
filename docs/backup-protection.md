# Schutz der Sicherungen

Stand 0.60. Betrifft die Sicherungen von Ordnern, Apps und VMs (von Hand, nach Zeitplan
und vor Updates) sowie die Sicherungsdatei von oraOS. Bedienung in der
Web-Oberfläche: **Sicherung → Schutz**.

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

## Prüfung und Testwiederherstellung

- **Prüfen** liest die ganze Sicherung und findet beschädigte oder veränderte
  Stellen.
- **Testweise wiederherstellen** entpackt sie zusätzlich in einen
  vorübergehenden Ordner, der danach entfernt wird. Vorhandene Apps, VMs und
  Daten bleiben unverändert, gestartet wird nichts.
- Die regelmäßige Prüfung (Voreinstellung: alle 7 Tage um 04:30 Uhr) umfasst die
  Speicherorte der beiden Zeitpläne. Auf Wunsch wird je App und VM die neueste
  Sicherung testweise wiederhergestellt.
- Auffällige Sicherungen werden gemeldet, aber nie automatisch gelöscht. Sie
  zählen beim Aufräumen nicht mit und verdrängen keine heile Sicherung.
- Die Sicherungsdatei von oraOS lässt sich mit „Nur prüfen“ testen, ohne etwas
  zu ändern.

## Grenzen

- age schützt Vertraulichkeit und erkennt Veränderungen, belegt aber nicht, wer
  eine Datei erstellt hat. Wer den öffentlichen Teil des Schlüssels kennt, kann
  eine gültige eigene Datei ablegen.
- Ist der Dateikopf an der Stelle des Empfängers beschädigt, meldet oraOS
  „Schlüssel fehlt“ statt „beschädigt“.
- Eine Testwiederherstellung zeigt, dass sich die Daten vollständig entpacken
  lassen, nicht, dass die App oder VM damit startet.
- Eine Prüfung liest jede Sicherung vollständig und hat keine Zeitgrenze; sie
  lässt sich stoppen. Automatische Systemupdates warten so lange.
- Snapshots von VMs bleiben unverschlüsselt auf dem Speicher der VMs.
- Ältere Versionen von oraOS kennen `.age`-Dateien nicht und nehmen eine
  Sicherungsdatei von oraOS mit enthaltenem Schlüssel nicht an.
- Eine Sicherungsdatei von oraOS aus der Zeit vor 0.41 stellt die Einstellungen
  unter „Schutz“ auf „aus“ zurück. Vorhandene Schlüssel bleiben erhalten.
- Beim Prüfen und Einspielen der Sicherungsdatei von oraOS liegt deren Datenbank
  kurz entpackt in einem Ordner, den nur root lesen kann.
