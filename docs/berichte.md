# Berichte und Einrichtung

Öffne als Verwalter **System → Berichte**. Unter **Übersicht** findest du die aktuellen Messwerte und konkrete nächste Schritte. **Dienste prüfen** öffnet die Systemdiagnose. Wenn Daten fehlen, nennt oraOS die betroffenen Bereiche.

## Sicherungen

**Sicherung → Sicherungsübersicht** zeigt die täglichen Pläne für Apps, virtuelle Maschinen, Linux-Container, Hauptordner und eingebundene Datenbereiche. Mit **Nur offene Einträge** siehst du, was noch zu tun ist.

- **Kein Zeitplan** oder **Nur Teilordner** zeigt, wo ein täglicher Plan fehlt oder nur einzelne Unterordner ausgewählt sind. Prüfe die Auswahl über **Zum Plan**. Bei Ordnern zählt die direkte Auswahl. Ein eingebundener Unterbereich kann eigene Sicherungen benötigen.
- **Erster Lauf offen** erscheint nach einer neuen Auswahl bis zum ersten erfassten Lauf. Alte Läufe ohne eindeutige Planzuordnung zählen erst nach einer neuen Sicherung. Bei LXC zählt das jüngste bekannte Archiv des Containers.
- **Überfällig** erscheint nach 26 Stunden seit dem letzten Lauf oder der ersten Beobachtung eines offenen Plans. Ein erkannter Fehler erscheint sofort als **Fehlgeschlagen**. Prüfe das Ziel und seinen freien Platz, korrigiere den Fehler und starte die Sicherung erneut.
- **Lauf erfolgreich** bezieht sich auf den erfassten Lauf. Kontrolliere die Lesbarkeit der Archive unter **Sicherungen prüfen** und teste die Wiederherstellung. Die Übersicht durchsucht keine Dateien. Manuelle Kopien, Synchronisation, externe Programme und die Sicherung der Systemeinstellungen werden hier nicht bewertet.

Der Dienst prüft nach dem Start und danach stündlich. Er meldet überfällige und fehlgeschlagene Sicherungen gesammelt höchstens einmal am Tag. Der erste Wochenbericht entsteht beim ersten aktiven Prüflauf, die weiteren jeweils nach mindestens sieben Tagen. Die Zusammenfassung enthält Anzahlen für Platten, Speicher, Sicherungen und Ressourcen. Namen und Pfade bleiben in der geschützten Detailansicht. Beide Meldungen lassen sich unabhängig unter **Automatische Berichte** abschalten. Die Zustellung stellst du unter **Benachrichtigungen** ein.

## Speicher und Laufwerke

Die Schätzung verwendet bis zu 30 tägliche Messwerte des freien Platzes. Sie beginnt bei sinkendem freien Platz ab drei Tageswerten über mindestens 48 Stunden. Starke Größenänderungen starten die Messung neu. Bei sehr langsamer Änderung über mehr als zehn Jahre erscheint keine Schätzung. Bei höchstens zehn Prozent freiem Platz oder geschätzten 30 Tagen Restzeit weist der Diagnoseassistent auf knappen Platz hin.

Öffne **Einbaupositionen**. Vergleiche die Seriennummer am Gerät und trage die Position ein, etwa „Gehäuse links, Fach 3“. Unter **Letzter Plattenbericht** kannst du die Werte aus dem jüngsten Wochenbericht mit den aktuellen Daten vergleichen. Die Beschriftung folgt der dauerhaften Gerätekennung. Nach einem Tausch oder Umstecken kontrolliere sie erneut. Eine ruhende oder unbekannte Platte kann ohne aktuelle SMART-Werte erscheinen.

Unter **Speicher** findest du beim betreffenden Pool die Erweiterung und den Fortschritt einer laufenden Wiederherstellung. Eine Restzeit erscheint, wenn die Messwerte dafür ausreichen. Für eine automatische Abschaltung bei Stromausfall richte eine [USV über NUT](energie-diagnose.md) ein.

## Welche Kopie wurde geprüft?

Unter **System → Berichte** siehst du die Sicherungen ohne Prüfnachweis sowie die letzten erfolgreichen Kopien, Prüfungen und Wiederherstellungen je Ziel und Quelle. Ein Gedankenstrich bedeutet, dass dafür kein Nachweis vorliegt. Eine ältere Prüfung eines anderen Archivs zählt für die aktuelle Sicherung nicht. Bei der Synchronisation zählt ein abgeschlossener Vergleich ohne Konflikte und ohne wiederverwendete Prüfsummen als vollständige Prüfung. Ein Test durch Entpacken und ein Starttest der App werden getrennt ausgewertet.

## Weitere Server

1. Öffne auf dem gewünschten Gerät über eine vertrauenswürdige Verbindung **System → Berichte → Server**. Prüfe und kopiere den SHA-256-Fingerabdruck dieses Servers.
2. Trage auf dem zentralen Gerät einen Namen, die private IP-Adresse mit HTTPS-Port und den Fingerabdruck ein. Erlaubt sind Port 443 und Ports ab 1024. Bis zu zwölf Einträge sind möglich.
3. **Status prüfen** fragt Erreichbarkeit, Version und Laufzeit über HTTPS ab. Bei abweichendem oder abgelaufenem Zertifikat bleibt der Server gesperrt. Prüfe einen Zertifikatswechsel direkt am Gerät, bevor du den Eintrag änderst.
4. Über die Verknüpfungen öffnest du den jeweiligen Server im Browser. Die Anmeldung und alle Änderungen erfolgen dort. Die Übersicht überträgt keine Anmeldedaten. **Aus Liste entfernen** entfernt nur den lokalen Eintrag.

## Geführte Einrichtung

Wähle unter **System → Einrichten** das Profil **NAS**, **Medienserver** oder **Smart Home**. Über **Bereich öffnen** gelangst du zu den passenden Einstellungen oder zum Store. Bestätige Änderungen dort und markiere den Schritt anschließend im Assistenten als erledigt. Der Fortschritt gilt für diesen Browser-Tab. Bei einem Profilwechsel beginnt die neue Anleitung beim ersten Schritt. Unter **Mein Konto** findest du die Hinweise für die Installation der Web-App auf dem Startbildschirm.
