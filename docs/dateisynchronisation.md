# Dateien synchronisieren

Unter **Sicherung → Synchronisation** kannst du als Verwalter einen Plan für den Server speichern. Der Abgleich schreibt gewöhnliche Dateien und Ordner. Du kannst sie am Ziel direkt öffnen. Jeder neue Stand einer Datei ersetzt die bisherige Fassung. Bewahre für ältere Versionen zusätzlich unabhängige [Ordnersicherungen](ordner-umzug.md) auf.

## Erste Kopie vom RAID5

1. Wähle als Quelle den eingebundenen Pool oder einen Unterordner, beispielsweise `/tank/Fotos`. Die einzelnen Mitgliedsplatten eines RAID bleiben unberührt.
2. Füge einen eigenen Zielordner oder eine externe Platte hinzu. Eine USB-Platte richtest du zuerst unter **Speicher → Externe Speicher → Speicher verbinden** ein. oraOS legt auf externen Platten beim ersten Lauf den Ordner `oraos-sync` an. Verwende ihn ausschließlich für diesen Abgleich. Sicherungsarchive in `oraos-backups` liegen getrennt.
3. Lass **Kopieren** ausgewählt und die Automatik beim ersten Versuch aus. Wähle **Speichern und Vorschau**. Prüfe Richtung, Ziele, Datenmenge und Konflikte. Die Vorschau verändert keine Dateien. Sie zählt alle Aktionen und zeigt höchstens 200 Einträge einzeln. Geplante Löschungen stehen dabei vorn.
4. Wähle **Jetzt synchronisieren**. oraOS prüft den Plan und die Inhalte erneut. Wenn sich der Abgleich inzwischen geändert hat, erstelle eine neue Vorschau.
5. Prüfe nach dem ersten Lauf einige Dateien am Ziel. Aktiviere erst dann bei Bedarf die Automatik und speichere die Einstellungen.

## Was passiert mit Änderungen?

| Modus | Wirkung |
| --- | --- |
| **Kopieren** | Neue und geänderte Dateien gehen von der Quelle an alle Ziele. Gleichnamige Dateien können dabei überschrieben werden. Zusätzliche Dateien am Ziel bleiben erhalten. |
| **Spiegeln** | Nach den Kopien entfernt oraOS überzählige Einträge am Ziel **dauerhaft und ohne Papierkorb**. Die manuelle Spiegelung erfordert eine Bestätigung. Fehlt die Quelle, hat sie sich als Speicher geändert oder enthält sie keine normalen Dateien, stoppt die Spiegelung. |
| **In beide Richtungen** | Für genau ein Ziel. Einseitig geänderte Dateien werden übernommen. Wenn beide Fassungen seit dem letzten gemeinsamen Stand geändert wurden oder beim ersten Abgleich voneinander abweichen, bleiben beide erhalten. Entscheide selbst, welche Fassung du behalten willst, und gleiche sie vor dem nächsten Lauf an. Eine nur auf einer Seite gelöschte Datei wird von der anderen Seite wieder kopiert. |

**Mehrere Ziele.** Bis zu acht Ziele können je eine vollständige Kopie erhalten. Mit **Auf mehrere Platten verteilen** im Kopiermodus bekommt jede neue Datei einen Platz auf einem der gewählten Dateisysteme. Größere Dateien werden zuerst zugeordnet. Jede Datei muss vollständig auf eine Platte passen. Vorhandene Zuordnungen bleiben bestehen. Mehrfach vorhandene gleichnamige Dateien werden als Konflikt gemeldet. Bei der Verteilung brauchst du für den vollständigen Bestand alle Zielplatten. Achte selbst darauf, dass die Ziele tatsächlich auf unterschiedlichen physischen Laufwerken liegen.

## Zeitplan und USB

- **Täglich** verwendet die Uhrzeit des Servers. Ist die gewählte Uhrzeit beim Speichern schon vorbei, beginnt der Zeitplan am nächsten Tag.
- **Beim Anschließen einer externen Platte** wartet auf alle gewählten externen Ziele. oraOS prüft etwa alle 20 Sekunden. Bekannte, für diesen Plan ausgewählte USB-Laufwerke kann oraOS wieder einhängen. Manuell eingerichtete Platten müssen unter ihrem ursprünglichen Pfad wieder eingehängt werden. Auch das Einhängen beim Systemstart kann den Abgleich auslösen.
- **Automatische Läufe starten ohne Rückfrage.** Beim Spiegeln gilt das auch für Löschungen. Du kannst die Automatik bei abgezogener Platte ausschalten, solange du Quelle und Ziele beibehältst.
- Beende vor dem Abziehen alle Zugriffe. Wähle bei einem von oraOS verwalteten USB-Laufwerk unter **Speicher → Externe Speicher** die Aktion **Auswerfen** und warte, bis es offline ist. So bleibt die Verbindung gespeichert. Mit **Erneut verbinden** kannst du die Platte auch von Hand wieder einhängen. **Entfernen** löscht die Verbindung.

## Fortschritt und Schutz

Der Server arbeitet weiter, wenn du den Browser schließt. Auf dem Schreibtisch und in der Synchronisation kannst du den Lauf pausieren, fortsetzen oder abbrechen. Die Restzeit beim Kopieren ist eine Schätzung. Beim Abbruch bleiben bereits fertige Änderungen erhalten. Nach einem Dienstneustart erstellst du für einen unterbrochenen manuellen Lauf eine neue Vorschau. Abschluss und Fehler erscheinen in den Benachrichtigungen.

oraOS prüft Dateiinhalte mit SHA-256. Dafür liest es auch unveränderte Dateien. Gerade auf großen Pools kann die Prüfung lange dauern. Neue Daten werden zuerst in eine temporäre Datei geschrieben und zur Kontrolle erneut gelesen. Zum Ersetzen muss daher zusätzlich Platz für die neue Datei frei sein. Kann ein Dateisystem den sicheren Austausch nicht durchführen, kann der Lauf abbrechen.

Wähle getrennte, nicht ineinander liegende Ordner. Als lokale Schreibziele sind geschützte App-Daten ausgeschlossen. Verknüpfungen und Spezialdateien werden übersprungen und als Konflikte angezeigt. Papierkorb, interne temporäre Dateien und `.zfs` bleiben außen vor. Pro Lauf sind über Quelle und Ziele zusammen bis zu 500.000 Einträge möglich. Bei größeren Beständen wähle kleinere Teilordner. Externe Netzwerk- und Cloudziele der Archivsicherung stehen hier nicht zur Verfügung.

Die Synchronisation gleicht Dateiinhalte ab. Sie erstellt keine Momentaufnahme und erhält weder sämtliche Dateirechte noch ACLs und erweiterte Attribute. Für laufende Datenbanken und virtuelle Maschinen verwende die jeweilige App- oder VM-Sicherung. Schütze die Zielplatten vor unbefugtem Zugriff. Die Dateien werden durch den Abgleich selbst nicht verschlüsselt.
