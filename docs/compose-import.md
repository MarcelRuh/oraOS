# Eine Docker-App mit ihren Daten nach oraOS übernehmen

Der Import legt eine neue eigene App an. Die alte Installation und der Importordner bleiben erhalten. Für ein bestehendes oraOS-Archiv verwende unter **Sicherung → Sichern → App-Daten** wie gewohnt **Vorhandene Sicherungen**.

## Auf dem bisherigen Server

1. Prüfe, welche Ordner und Volumes die App verwendet. Verwende die tatsächlich eingesetzte Compose-Datei einschließlich der passenden Umgebungsvariablen und desselben Projektnamens. Bei einer Datenbank empfiehlt sich zusätzlich ein eigener Datenbankexport.
2. Beende die App und alle anderen Dienste, die in diese Daten schreiben. Lösche keine Container oder Volumes. Verwende für die Kopie einen privaten, ausreichend großen Speicher außerhalb aller Quellordner.
3. Lade [export-compose.py](../scripts/export-compose.py) auf den bisherigen Server. Das Werkzeug benötigt Linux mit Python ab 3.9, Docker Compose v2 und Lesezugriff auf die Daten und den lokalen Docker-Dienst. Wechsle ins Projektverzeichnis und passe die beiden Pfade an.

```sh
python3 /pfad/export-compose.py ./docker-compose.yml /mnt/backup/meine-app
```

Der Zielordner muss neu sein. Das Werkzeug löst die Compose-Konfiguration einschließlich der verwendeten Umgebungsvariablen auf und kopiert eingebundene Dateien, Verzeichnisse und benannte lokale Docker-Volumes. Unter `/DATA/AppData/<App>` übernimmt es den gesamten App-Ordner, wenn ein Pfad darin eingebunden ist. Ein eingebundenes Medienverzeichnis wird ebenfalls kopiert, auch wenn andere Apps es mitverwenden. Rechne den Platz dafür mit ein. Vermeide Änderungen während der Kopie.

**Der Export kann Passwörter im Klartext enthalten.** Bewahre ihn geschützt auf. Übertrage ihn einschließlich versteckter Dateien, Eigentümer, Gruppen und Rechte auf einen Linux-Datenträger oder über eine entsprechend geschützte Verbindung. Eine unvollständige Kopie kann unbemerkt Dateien innerhalb eines vorhandenen Ordners vermissen.

## In oraOS

1. Hänge die USB-Platte unter **Speicher → Externe Speicher** ein. Du kannst direkt von der Platte importieren. Alternativ lege den Paketordner lokal außerhalb von AppData ab, z. B. unter `/DATA/Import/meine-app`.
2. Öffne als Administrator **Sicherung → Sichern → App-Daten → App übernehmen**. Wähle über **Ordner wählen** das Laufwerk und den Ordner mit der Compose-Datei. Vergib einen freien Namen wie `medien-alt`.
3. Prüfe die Dienste und Zuordnungen. Importiere nur vertrauenswürdige Projekte. Die App startet nach dem Kopieren. Das Paket muss unverändert und der Datenträger bis zum Abschluss angeschlossen bleiben.
4. Überprüfe nach dem Start die App, ihre Benutzer, Datenbanken und Medien. Bewahre das Original bis zur erfolgreichen Kontrolle und einer zusätzlichen Sicherung auf.

oraOS kopiert das Paket in den Standardspeicher der App unter `import/`. Bisherige Datenquellen werden zu lokalen Einbindungen. Mehrere Dienste desselben Projekts verwenden dieselbe Kopie einer gemeinsamen Quelle. Änderungen werden nicht zum alten Server zurückgeschrieben. Eine spätere oraOS-App-Sicherung enthält das Projekt und diese importierten Daten. Zusätzlich außerhalb des App-Ordners eingebundene Freigaben anderer Apps bleiben eigenständige Sicherungsziele.

## Wenn der bisherige Server kein Exportwerkzeug ausführen kann

Du kannst den Paketordner auch selbst aus einer vollständigen, ruhenden Kopie zusammenstellen. Er enthält genau eine Datei `compose.yaml`, `compose.yml`, `docker-compose.yaml` oder `docker-compose.yml`, bei Bedarf eine einfache `.env` und folgende Daten.

| Quelle in Compose | Ort im Paket |
| --- | --- |
| `./config` oder `/DATA/AppData/meine-app/config` | `data/config` |
| `/DATA/Media` | `binds/DATA/Media` |
| Benanntes Volume `db` | `volumes/db` |

Die Reihenfolge der Ordner im Paket ist beliebig. Nutze das Werkzeug bei mehreren Projekten mit abweichenden Pfaden, mehreren Umgebungsdateien oder gleichnamigen Verzeichnissen. Jeder Import verarbeitet genau ein Projekt.

## Grenzen

Das Verfahren verarbeitet Docker-Compose-Projekte, etwa von ZimaOS oder CasaOS. Proprietäre Systemarchive, externe Datenbankserver, nur im beschreibbaren Container-Layer gespeicherte Dateien und Docker-Images sind nicht enthalten. Die Images müssen auf dem Ziel verfügbar und kompatibel sein. Für reproduzierbare Versionsstände verwende feste Image-Versionen. Prüfe vorab auch nicht in Compose aufgeführte Volumes und sichere sie separat.

Die Schutzregeln für eigene Apps gelten weiter. Dazu gehören die Beschränkungen für privilegierte Dienste und Systempfade. Anonyme Volumes, spezielle Volume-Treiber, externe Configs und Secrets müssen vorab angepasst werden. Das Kopieren bewahrt reguläre Dateien, Verzeichnisse und zulässige relative Verweise. Es ist kein Abbild eines Dateisystems mit ACLs, erweiterten Attributen oder Geräte-Dateien. Die Vorschau prüft die Konfiguration und erwarteten Quellen. Sie vergleicht keine Dateiinhalte mit dem Quellserver.
