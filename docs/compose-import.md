# Eine Docker-App mit ihren Daten nach oraOS übernehmen

Der Import legt eine neue eigene App an. Die alte Installation und der Importordner bleiben erhalten. Für ein bestehendes oraOS-Archiv verwende unter **Sicherung → Sichern → App-Daten** wie gewohnt **Vorhandene Sicherungen**.

Der Import eignet sich für Docker-Compose-Projekte von jedem Server. oraOS nimmt zwei Arten von Ordnern an und zeigt in der Vorschau, welche es erkannt hat.

- Ein **Projektordner** enthält die Compose-Datei und die dazugehörigen Daten. Du kannst ihn direkt verwenden, wenn alle Daten darin liegen.
- Ein **Exportpaket** erstellt das Werkzeug `export-compose.py` auf dem alten Server. Es sammelt verstreute Ordner und Docker-Volumes ein.

Jeder Import verarbeitet genau ein Projekt.

## Vor dem Kopieren

1. Prüfe, welche Ordner und Volumes die App verwendet. Bei einer Datenbank empfiehlt sich zusätzlich ein eigener Datenbankexport.
2. Beende die App und alle anderen Dienste, die in diese Daten schreiben. Lösche keine Container oder Volumes.

**Beide Ordner können Passwörter im Klartext enthalten.** Bewahre sie geschützt auf. Übertrage sie einschließlich versteckter Dateien, Eigentümer, Gruppen und Rechte auf einen Linux-Datenträger oder über eine entsprechend geschützte Verbindung. Vermeide Änderungen während der Kopie. Eine unvollständige Kopie kann unbemerkt Dateien innerhalb eines vorhandenen Ordners vermissen.

## Projektordner verwenden

Kopiere den ganzen Projektordner und behalte seinen Namen bei. Er enthält genau eine Datei `compose.yaml`, `compose.yml`, `docker-compose.yaml` oder `docker-compose.yml` und bei Bedarf eine einfache `.env`. oraOS sucht die Daten nur in diesem Ordner und kopiert daraus nur die in Compose eingebundenen Pfade.

| Quelle in Compose | Ort im Projektordner `meine-app` |
| --- | --- |
| `./config` | `config` |
| `/DATA/AppData/meine-app/data` | `data` |
| `/srv/meine-app/config` | `config` oder `srv/meine-app/config` |
| `/mnt/media` | `mnt/media` |
| Benanntes Volume `db` | `volumes/db` |

Liegt ein fester Pfad außerhalb des Projektordners, lege seine Kopie unter demselben Pfad im Projektordner ab. Trägt ein Ordner im Pfad den Namen des Projektordners, genügt der Teil dahinter. Im Beispiel wird aus `/srv/meine-app/config` der Ordner `config`.

Benannte Volumes speichert Docker außerhalb des Projektordners. Verwende das Exportwerkzeug oder lege eine vollständige Kopie des Volumes unter `volumes/<Name>` ab. Verwende hier den Namen aus der Compose-Datei, etwa `db` für das Docker-Volume `meine-app_db`.

Bindet die App mit `.` den ganzen Projektordner oder mit `/DATA/AppData/meine-app` den ganzen App-Ordner ein, verwende ein Exportpaket.

Fehlt eine Quelle oder passen mehrere vollständige Zuordnungen, stoppt die Prüfung. Ergänze fehlende Daten in einer Arbeitskopie oder trenne Projektordner und Exportpaket. Bewahre die Originaldaten auf.

## Exportpaket erstellen

Nutze das Werkzeug, wenn Daten an vielen Orten liegen, Pfade Variablen enthalten oder das Projekt mehrere Umgebungsdateien verwendet. Es benötigt Linux mit Python ab 3.9, Docker Compose v2 und Lesezugriff auf die Daten und den lokalen Docker-Dienst.

Verwende die tatsächlich eingesetzte Compose-Datei einschließlich der passenden Umgebungsvariablen und desselben Projektnamens. Lade [export-compose.py](../scripts/export-compose.py) auf den bisherigen Server, wechsle ins Projektverzeichnis und passe die beiden Pfade an.

```sh
python3 /pfad/export-compose.py ./docker-compose.yml /mnt/backup/meine-app
```

Der Zielordner muss neu sein und auf einem privaten, ausreichend großen Speicher außerhalb aller Quellordner liegen. Das Werkzeug löst die Compose-Konfiguration einschließlich der verwendeten Umgebungsvariablen auf und kopiert eingebundene Dateien, Verzeichnisse und benannte lokale Docker-Volumes. Unter `/DATA/AppData/<App>` übernimmt es den gesamten App-Ordner, wenn ein Pfad darin eingebunden ist. Ein eingebundenes Medienverzeichnis wird ebenfalls kopiert, auch wenn andere Apps es mitverwenden. Rechne den Platz dafür mit ein.

## In oraOS

1. Hänge die USB-Platte unter **Speicher → Externe Speicher** ein. Du kannst direkt von der Platte importieren. Alternativ lege den Ordner lokal außerhalb von AppData ab, z. B. unter `/DATA/Import/meine-app`.
2. Öffne als Administrator **Sicherung → Sichern → App-Daten → App übernehmen**. Wähle über **Ordner wählen** das Laufwerk und den Ordner mit der Compose-Datei. Vergib einen freien Namen wie `medien-alt`.
3. Prüfe das erkannte Format, die Dienste und die Zuordnungen. Links steht der Pfad im gewählten Ordner, rechts der Pfad in der App. Importiere nur vertrauenswürdige Projekte. Die App startet nach dem Kopieren. Der Ordner muss unverändert und der Datenträger bis zum Abschluss angeschlossen bleiben.
4. Überprüfe nach dem Start die App, ihre Benutzer, Datenbanken und Medien. Bewahre das Original bis zur erfolgreichen Kontrolle und einer zusätzlichen Sicherung auf.

oraOS kopiert die Daten in den Standardspeicher der App unter `import/`. Bisherige Datenquellen werden zu lokalen Einbindungen. Mehrere Dienste desselben Projekts verwenden dieselbe Kopie einer gemeinsamen Quelle. Änderungen werden nicht zum alten Server zurückgeschrieben. Eine spätere oraOS-App-Sicherung enthält das Projekt und diese importierten Daten. Zusätzlich außerhalb des App-Ordners eingebundene Freigaben anderer Apps bleiben eigenständige Sicherungsziele.

## Exportpaket von Hand zusammenstellen

Du kannst ein Paket auch selbst aus einer vollständigen, ruhenden Kopie zusammenstellen. Compose-Datei und `.env` liegen wie beim Projektordner direkt im Paket, die Daten an folgenden Orten.

| Quelle in Compose | Ort im Paket |
| --- | --- |
| `./config` oder `/DATA/AppData/meine-app/config` | `data/config` |
| `/mnt/media` | `binds/mnt/media` |
| Benanntes Volume `db` | `volumes/db` |

## Grenzen

Der Import unterstützt nicht jede Compose-Funktion. Bei einer zusätzlichen Datei wie `docker-compose.override.yml` stoppt die Prüfung. Führe die Konfigurationen vor dem Import in einer Compose-Datei zusammen. Proprietäre Systemarchive, externe Datenbankserver, nur im beschreibbaren Container-Layer gespeicherte Dateien und Docker-Images sind nicht enthalten. Die Images müssen auf dem Ziel verfügbar und kompatibel sein. Für reproduzierbare Versionsstände verwende feste Image-Versionen. Prüfe vorab auch nicht in Compose aufgeführte Volumes und sichere sie separat.

Die Schutzregeln für eigene Apps gelten weiter. Dazu gehören die Beschränkungen für privilegierte Dienste und Systempfade. Anonyme Volumes, spezielle Volume-Treiber, externe Configs und Secrets müssen vorab angepasst werden. Das Kopieren bewahrt reguläre Dateien, Verzeichnisse und zulässige relative Verweise. Es ist kein Abbild eines Dateisystems mit ACLs, erweiterten Attributen oder Geräte-Dateien. Die Vorschau prüft die Konfiguration und erwarteten Quellen. Sie vergleicht keine Dateiinhalte mit dem Quellserver.
