# Eigene Ordner sichern und den Server wechseln

## Die erste Sicherung

1. Richte unter **Sicherung → Schutz** bei Bedarf die Verschlüsselung ein und verwahre den Schlüssel getrennt vom Server.
2. Wähle unter **Sicherung → Sichern → Ordner** bis zu 32 Quellordner. Verwende als Ziel einen vorhandenen Ordner außerhalb der Quellen oder einen [externen Speicher](../README.md#externe-sicherungsziele-und-update-schutz) wie USB, SMB, NFS oder WebDAV.
3. Speichere den Plan. Starte die erste Sicherung von Hand und prüfe das Ergebnis. Für tägliche Sicherungen gilt die Uhrzeit des Servers.
4. Wähle zur Probe das neue Archiv und ein Wiederherstellungsziel. oraOS legt die Daten in einem neuen Unterordner ab. Die nummerierten Verzeichnisse darin entsprechen den Quellen. Öffne einige Dateien und vergleiche sie mit den Originalen.

Jeder Lauf erzeugt ein vollständiges Archiv. Ältere Archive bleiben erhalten. Plane Platz für mehrere Läufe ein und prüfe den freien Speicher auch auf dem Zielgerät. Eine lokale Sicherung auf demselben Laufwerk geht bei dessen Ausfall ebenfalls verloren.

oraOS sichert die Inhalte normaler Dateien und die Ordnerstruktur. Symlinks, Spezialdateien, Papierkorb und laufende Übertragungen werden übersprungen. Die Wiederherstellung richtet die Rechte am Zielordner aus. Sie rekonstruiert keine individuellen Eigentümer, ACLs oder erweiterten Attribute. Die Dateien werden nacheinander gelesen. Für Datenbanken und virtuelle Platten nutze die eigenen App- und VM-Sicherungen.

## Umzug

**Sicherung → Wiederherstellen → Serverumzug** führt durch Export, Speicher, Einstellungen, Ordner, Apps, VMs und Kontrolle. Am Quellgerät erstellst du aktuelle Sicherungen und bewahrst die Einstellungsdatei sowie den Schlüssel getrennt auf. Auf dem Zielgerät installierst du oraOS, bindest vorhandene Datenträger und Sicherungsziele ein und stellst die einzelnen Bereiche wieder her. Prüfe vor dem Start der Dienste mögliche Adress- und Namenskonflikte mit dem alten Gerät.

Der Assistent merkt sich im Browser nur den Schritt. Du bestätigst jeden Import selbst. Gleiche Benutzer, Freigaben, laufende Dienste und erreichbare Daten ab, bevor du den alten Server außer Betrieb nimmst.

## Dateien und Speicher

- Unter **Speicher → Analyse** zeigt oraOS die 20 größten Ordner und Dateien nach Dateigröße. Platz auf dem Laufwerk kann durch Kompression oder gemeinsam genutzte Blöcke abweichen. Die optionale Duplikatsuche vergleicht gleich große Dateien per SHA-256. Sie löscht nichts. Bei sehr großen Verzeichnissen wähle einen Unterordner.
- In **Dateien** kannst du bis zu acht Ordner in Reitern öffnen und zwei davon gleichzeitig ansehen. Auf schmalen Bildschirmen stehen sie untereinander.
- Uploads über 8 MiB laufen in Abschnitten. Lass die Seite geöffnet. Bei einer Unterbrechung wird der letzte vollständige Abschnitt bis zu 30 Minuten vorgehalten. Nach einem Neuladen der Seite, einem Serverneustart oder Ablauf der Frist musst du die Datei erneut hochladen.
