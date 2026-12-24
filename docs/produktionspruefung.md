# Vor dem produktiven Einsatz prüfen

Halte zu jedem Durchlauf den Commit, die Paketversion, die getestete Hardware
und fehlgeschlagene oder übersprungene Prüfungen fest. Wiederhole die betroffenen
Tests nach jeder Änderung. Verwende Testdaten, ein isoliertes Netz und
entbehrliche Platten. Übe die Wiederherstellung vor dem ersten Einsatz mit
wichtigen Daten.

## Quellstand und Paket

Die Voraussetzungen stehen im [Entwicklungsabschnitt](../README.md).
Die Versionsnummer des Pakets muss für einen Update-Test höher liegen
als die der installierten Version.

```sh
git rev-parse HEAD
git status --short
make web-lint
make test
make test-integration
make deb VERSION="$VERSION"
make install-script REPO=MarcelRuh/oraOS
(cd dist && sha256sum -c SHA256SUMS)
make test-package VERSION="$VERSION"
```

Setze `VERSION` vorab auf die zu prüfende Version. Kontrolliere, dass QEMU
und ShellCheck vorhanden sind und die entsprechenden Tests ausgeführt
wurden. Der ZFS-Test läuft in einer eigenen VM. Der Pakettest benötigt
ein frisches Debian-13-Chroot und verwendet `sudo`.

Installiere anschließend in einer separaten Umgebung die zuletzt veröffentlichte
Version und spiele das neue Paket über den vorgesehenen Update-Weg ein.
Prüfe Version, Dienststart, Anmeldung, Samba und Host-Netzwerk. Ein bereits
geöffneter Tab soll nach einmaligem Neuladen keinen weiteren Hinweis anzeigen.
Prüfe bei einer Veröffentlichung auch die Signatur der Prüfsummen mit dem
bisher ausgelieferten Schlüssel sowie die Prüfsummen der Downloads.

## Abläufe und Fehlerfälle

| Bereich | Was im Test funktionieren muss |
| --- | --- |
| Einrichtung, Benutzer und Freigaben | Ersteinrichtung, An- und Abmeldung sowie Zugriff mit eingeschränktem Konto prüfen. SMB mit einem zweiten Gerät testen. Nach Rechteentzug dürfen geschützte Dateien nicht mehr zugänglich sein. |
| Weboberfläche | Alle Einträge im Startmenü auf Desktop und Mobilgerät öffnen. Mit der Tastatur Dialoge bedienen, schließen und erneut öffnen. Fehler und verzögerte Antworten dürfen keine falsche Erfolgsmeldung auslösen. |
| Dateien und Papierkorb | Upload abbrechen, Archiv entpacken und Namenskonflikt beim Wiederherstellen auslösen. Beim Leeren müssen unbekannte oder unvollständige Einträge erhalten bleiben. |
| Speicher und Laufwerke | Im Testspiegel einen Plattenausfall nachstellen, Platte ersetzen und Daten vergleichen. SMART-Warnungen und Gerätezuordnung zusätzlich an der Zielhardware prüfen. |
| Apps | Katalog, „Alle“ und „ora“ prüfen. Eine App installieren, neu starten, entfernen und wieder installieren. Für AdGuard Home TCP und UDP auf Port 53 prüfen, auch bei laufendem Incus-DNS und bei echter Belegung im LAN. |
| VMs | VM starten, Konsole öffnen, laufend sichern und unter neuem Namen wiederherstellen. Den Gast starten und eine bekannte Datei vergleichen. |
| LXC | Private DHCP- und feste Adressen sowie feste LAN-Adresse testen. Doppelte Vergabe auch beim Bearbeiten und Zurücksetzen verhindern. Nach Klon und Wiederherstellung die Adressen von Original und Kopie vergleichen. |
| Sicherungen | Testdateien aus einer externen Kopie zurückholen und Inhalt vergleichen. Beschädigte Sicherung, fehlenden Schlüssel und knappen Speicher prüfen. Bei den [Systemeinstellungen](backup-protection.md) auch den Wiederanlauf nach einem Abbruch testen. |
| Überwachung und Benachrichtigungen | Unter Last Zähler, Verlauf und Aufgabenmanager vergleichen. Eine Testmeldung bis zum vorgesehenen Empfänger prüfen. Das Ereignisprotokoll nach einem Neustart kontrollieren. |
| Netzwerk, Terminal und Energie | Mit lokaler Konsole als Rückweg den Netzwechsel samt Rücknahme üben. HTTPS, Zertifikatswechsel, Terminal und Zeitpläne auf der vorgesehenen Hardware prüfen. |

## Unterbrechungen nachstellen

- Schließe das Dateifenster während eines großen Uploads und öffne es erneut.
  Fortschritt und Abbruch müssen erreichbar bleiben. Beim Verlassen des
  Browser-Tabs soll die Warnung bis zum Ende der Übertragung aktiv sein.
- Öffne nacheinander VM-Konsole und LXC-Terminal. Betätige jeweils „Zurück“
  und „Vorwärts“. Das andere Fenster muss sich bedienen lassen. Beim
  Zurückkehren muss der Fokus wieder in der Konsole liegen.
- Stelle einen Testordner aus dem Papierkorb wieder her und leere
  gleichzeitig in einem zweiten Fenster den Papierkorb. Bei erfolgreicher
  Wiederherstellung müssen alle Testdateien vollständig lesbar sein.
- Öffne den Sicherungsschutz in zwei Sitzungen. Aktiviere in einer die
  Verschlüsselung und speichere in der anderen den Prüfplan. Prüfe nach dem
  Neuladen, dass die Verschlüsselung aktiv ist. Bei zeitgleichem Speichern
  muss sich eine abgewiesene Änderung erneut speichern lassen.
- Teste die Aufbewahrung mit einer App und dem Grenzwert eins. Setze das
  Dateidatum eines älteren Archivs in die Zukunft und sichere erneut.
  Beide Kopien müssen erhalten bleiben. Ersetze in einem separaten Test
  das neue Archiv vor dem Aufräumen. Der Lauf muss einen Fehler melden
  und die vorherige Kopie muss sich wiederherstellen lassen.
- Unterbrich den Wiederanlauf nach dem Austausch der Datenbank. Prüfe nach
  dem erneuten Start die Anmeldung, den Zugang zur SMB-Freigabe und die
  App-Konfiguration. Der Rückfallstand muss die vorherigen Dateien enthalten.
  Eine Sicherung mit neuerem Datenbankschema muss bereits im Probelauf
  abgewiesen werden.

## Freigabe

Kläre vor der Freigabe jeden Datenverlust, unberechtigten Zugriff, unklaren
Wiederherstellungszustand oder fehlgeschlagenen Rückweg. Nutze einen
Probelauf mit der erwarteten Last und beobachte mindestens einen kompletten
Sicherungszyklus. Dokumentiere verbleibende Einschränkungen. Prüfe bei neuer
ISO zusätzlich Rettungssystem, Installation auf leere Platte sowie BIOS-
und UEFI-Start.
