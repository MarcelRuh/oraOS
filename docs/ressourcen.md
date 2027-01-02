# Apps, Raspberry Pi und Home

Die Einstellungen und die Messung für einzelne Geräte sind für Verwalter verfügbar.

## Apps

| Funktion | Wo | Gut zu wissen |
| --- | --- | --- |
| **CPU- und RAM-Grenzen** | App → Grenzen | Begrenzt den Ressourcenverbrauch der zugehörigen Container. |
| **Startreihenfolge** | Apps → Startreihenfolge | Beim Neustart über oraOS halten die Apps in umgekehrter Reihenfolge an und starten danach einzeln. Die Pause dazwischen beträgt 0 bis 300 Sekunden. Nach einem Stromausfall ordnet oraOS den Start nachträglich. |
| **Voraussetzungen** | Apps → Startreihenfolge → App aufklappen | Legt fest, welche Apps vorher laufen sollen, bis zu 20 je App. Voraussetzungen gehen der Liste vor. Kreise lehnt oraOS ab. |
| **Rückkehr nach fehlgeschlagenem Update** | automatisch | Startet die neue Version nicht, läuft danach wieder die vorherige. |
| **Ungenutztes** | Apps → Docker → Images | Zeigt Images und Volumes ohne Container sowie App-Daten ohne App. oraOS löscht dabei nichts. |
| **Verbrauchsvergleich** | Verlauf unter „Aufgabenmanager“ und in der App | Stellt Mittel- und Höchstwerte der letzten 24 Stunden, 7 und 30 Tage nebeneinander. |
| **Speicher der Apps** | Apps → Speicher | Getrennt nach Daten, Images und Protokollen. oraOS misst nur, wenn du die Ansicht öffnest. |
| **RAM-Anstieg** | Benachrichtigung und App-Ansicht | Meldet sich, wenn eine App über mindestens zwei Stunden stetig wächst, um mindestens die Hälfte und um 256 MiB oder mehr. |
| **Verschieben** | App → Auf anderen Speicher verschieben | Bringt Daten und Einstellungen auf einen anderen Pool oder die Systemplatte. |

### RAM-Anstieg einordnen

Nach einer Anlaufzeit vergleicht oraOS drei Abschnitte mit insgesamt mindestens 24 Messwerten. Die App-Ansicht zeigt bei auffälligem Wachstum die Anzahl der Messwerte, den höchsten gemessenen Verbrauch und den geschätzten Anstieg pro Stunde. Für die Rate zählt der zeitliche Abstand zwischen dem mittleren Messpunkt des ersten und des letzten Abschnitts. Ein einzelner hoher Messwert reicht für eine Meldung nicht aus. Nach einem Containerwechsel oder einer Messlücke von mehr als 20 Minuten beginnt die Auswertung neu. Auch wachsende Zwischenspeicher können einen Anstieg erklären.

### Was beim Verschieben passiert

1. oraOS prüft Platz und Ziel, solange die App noch läuft. Am Ziel dürfen keine Daten dieser App liegen.
2. Die App hält an. oraOS kopiert die Daten mit Besitzern, Rechten und Zeiten.
3. Die App startet am neuen Ort. Eine gestoppte App bleibt gestoppt.

Klappt ein Schritt nicht, läuft die App am alten Ort weiter und die halbe Kopie verschwindet. Nach einem Absturz oder Stromausfall räumt oraOS beim nächsten Start selbst auf.

**Die alten Daten löscht oraOS nie.** Du findest sie unter „Speicher“ oder, auf der Systemplatte, unter „Dateien“. Solange sie dort liegen, kann die App nicht dorthin zurückziehen.

Für den Umzug gelten folgende Einschränkungen.

- Zugriffslisten (ACL), erweiterte Attribute und Kontingente ziehen nicht mit um. Harte Links werden zu einzelnen Dateien, Dateien mit Lücken belegen den vollen Platz.
- Schnappschüsse, Freigaben und Zeitpläne des alten Ordners bleiben am alten Ort. Prüfe danach deine Sicherungen.
- Zeigt eine Einstellung auf einen selbst gewählten Ordner im App-Ordner, stelle ihn vorher zurück.

### Grenzen der übrigen Funktionen

- **Startreihenfolge:** Apps mit der Docker-Einstellung `restart: always` startet Docker immer selbst. Startest du eine einzelne App von Hand, startet oraOS ihre Voraussetzungen nicht mit.
- **Stromausfall:** Docker startet zunächst alle Apps gleichzeitig. Ist die Startreihenfolge eingeschaltet, hält oraOS die späteren kurz an und startet sie der Reihe nach. Die erste App und reine Voraussetzungen wie eine Datenbank laufen durch, damit sie ihre Daten in Ruhe prüfen können. Startet eine Voraussetzung nicht, starten die übrigen Apps trotzdem.
- **Rückkehr nach einem Update:** Zurück geht nur die Version, die Daten der App bleiben unverändert. Hat die neue Version ihre Daten schon umgebaut, kommt die alte damit vielleicht nicht zurecht. Dafür gibt es den Update-Schutz, der auch die Daten sichert. Als fehlgeschlagen gilt ein Container, der sich beendet oder ständig neu startet. Startet eine App nur langsam oder meldet sie sich als „unhealthy“, bleibt die neue Version. Bei selbst gebauten Images und wenn die alte Version nicht eindeutig feststeht, ist keine Rückkehr möglich.
- **Ungenutztes:** Images teilen sich Schichten, deshalb ist ihre Größe eine Obergrenze. Die Größe von Volumes nennt Docker nicht. Volumes und Ordner ohne App können persönliche Daten enthalten, prüfe sie vor dem Löschen.
- **Verbrauchsvergleich:** oraOS bewahrt 30 Tage Verlauf auf. Der Trend vergleicht die letzten 24 Stunden mit dem Mittel der 30 Tage und erscheint erst nach zwei Tagen mit Messungen. Die Zahlen sind bis zu fünf Minuten alt und umfassen höchstens 100 Quellen.
- **Speicher der Apps:** Gemeinsam genutzte Images zählen bei jeder App voll. Dauert das Messen eines Datenordners länger als zwei Sekunden, steht dort „unbekannt“. Selbst gewählte Ordner außerhalb des App-Ordners zählen nicht mit.

## Prüfung nach dem oraOS-Update

Nach dem Erfolgssignal des Update-Dienstes prüft die passende oraOS-Version beim Start die Lesbarkeit der Datenbank, die Laufwerkserkennung und ZFS-Pools, die Antwort des Docker-Dienstes und die eingebetteten Startdateien der Weboberfläche. Auf einem Raspberry Pi kommen die verfügbaren Sensorwerte hinzu. Unter **System → Updates** findest du Zeitpunkt und Ergebnisse. Unbekannte Werte bedeuten, dass die Prüfung keine verlässliche Aussage erlaubt. Öffne bei einer Warnung den entsprechenden Bereich und prüfe dort die Details. Die Prüfung verändert keine Daten auf den Sicherungsplatten und startet keine Reparaturen.

## Raspberry Pi und kleine Geräte

Der Sparmodus steht unter **System → Sparmodus und Kapazität** und ist ab Werk aus. oraOS empfiehlt ihn bei weniger als 3 GB RAM oder wenn das System auf einer SD-Karte liegt.

Eingeschaltet wartet Hintergrundarbeit, wenn einer dieser Werte überschritten ist:

| Wert | Vorgabe | Einstellbar |
| --- | --- | --- |
| Last je Kern | 85 % | 50 bis 200 % |
| Temperatur | 75 °C | 50 bis 95 °C |
| Freier Arbeitsspeicher | 10 %, höchstens 512 MiB | 0 (automatisch) bis 512 MiB |

- oraOS misst alle 30 Sekunden. Zwei Messungen über der Grenze bremsen, vier darunter geben wieder frei.
- Die Prüfung der Sicherungen, automatische App-Updates, automatische Systeminstallationen, geplante Ordnersicherungen und automatische Dateiabgleiche warten, bis wieder genügend Ressourcen frei sind. Was du selbst startest, läuft immer sofort.
- Wartet die Arbeit länger als sechs Stunden, bekommst du eine Nachricht.
- **Weniger Schreibzugriffe:** Verlaufswerte schreibt oraOS gesammelt etwa alle 30 Minuten. Bei einem Stromausfall fehlt dann höchstens diese Zeit im Verlauf. Docker und das Systemprotokoll schreiben unverändert weiter.

**Kapazität** zeigt, wie viele kleine (256 MiB), mittlere (768 MiB) und große Apps (2 GiB) noch passen. Zehn Prozent des Arbeitsspeichers bleiben frei, mindestens 256 MiB und höchstens 2 GiB. Hohe Last und Temperatur senken die Bewertung. Das ist eine Schätzung.

## ZFS-Lesecache (ARC)

oraOS setzt beim Start von `orad` und bei Änderungen an den Pools eine gemeinsame Obergrenze für den ZFS-Lesecache. Pro TB Rohkapazität rechnet oraOS mit 1 GiB Cache, höchstens mit der Hälfte des Arbeitsspeichers. Bei vier 4-TB-Platten und 64 GiB RAM ergibt das **16 GiB**. ZFS belegt den Speicher nach Bedarf. Häufig gelesene Daten passen bei einer kleineren Grenze seltener in den Cache.

- Es zählen die Datengeräte aller importierten Pools einschließlich Parität und Spiegeln. Bei Partitionen zählt deren Größe. Separate Log-, Cache-, Special-, Dedup- und Reservegeräte sowie Platten außerhalb der Pools bleiben außen vor.
- Die Summe wird auf ganze TB gerundet. Für kleine Pools gilt mindestens 1 GiB, soweit die RAM-Grenze es zulässt. Das Maximum muss über dem ZFS-Minimum liegen. Lässt sich die Größe nicht zuverlässig bestimmen oder fehlt der Spielraum, bleibt die bisherige Einstellung erhalten.
- Manuelle Werte für `zfs_arc_max` haben Vorrang. Im Entwicklungsmodus und in Containern ändert oraOS die Grenze nicht. Mit `ORAD_AUTO_ARC=off` in `/etc/default/orad` und einem Rechnerneustart übernimmt wieder das ZFS-Modul.

Die wirksame Grenze zeigt `c_max`, die aktuelle Belegung `size` in `/proc/spl/kstat/zfs/arcstats` (jeweils in Bytes). [OpenZFS](https://manpages.debian.org/trixie/zfsutils-linux/zfs.4.en.html#zfs_arc_max) kann nach dem Senken der Grenze bereits belegten Speicher noch halten, bis andere Dienste RAM benötigen.

Für die App-Kapazität und den Sparmodus rechnet oraOS vorsichtig die Hälfte des Caches oberhalb des ZFS-Minimums (`c_min`) zum verfügbaren RAM. Dazu müssen die Werte zusammenpassen und Linux noch verfügbaren Speicher melden. Zeigt der [Linux-Speicherdruck](https://docs.kernel.org/accounting/psi.html) im kurzen Mittel (`full avg10`) gemeinsame Wartezeiten aller aktiven Prozesse, zählt nur noch `MemAvailable`. Ohne diese Kernelstatistik bleibt die bisherige Schätzung erhalten. Die Anzeige auf Home verwendet immer den Wert von Linux.

## Speicher

Die Poolübersicht fragt den nutzbaren Platz direkt am Wurzel-Dateisystem jedes ZFS-Pools ab. Die Ordneransicht erfasst weiterhin alle untergeordneten Dateisysteme.

Bei Linux-RAID siehst du, ob gerade ein Abgleich, eine Konsistenzprüfung, ein Wiederaufbau, eine Reparatur oder ein Umbau läuft. Sobald der Kernel Messwerte liefert, zeigt oraOS den Fortschritt und die [mittlere Geschwindigkeit der letzten 30 Sekunden](https://docs.kernel.org/admin-guide/md.html) an. Eine laufende Prüfung allein sagt nichts über einen Laufwerksausfall aus. Eine vorhandene Warnung über fehlende Laufwerke bleibt sichtbar.

## Home

**Stromverbrauch** zeigt die aktuelle Leistung in Watt (W) neben der Temperatur oder der Laufzeit. Der Zusatz sagt dir, was deine Hardware erfasst.

- **Gesamtes System** kommt von einem ausdrücklich als Systemzähler erkannten Leistungssensor.
- **Plattform** umfasst die vom Plattformzähler erfassten Komponenten. Je nach Hardware können zum Beispiel Laufwerke fehlen.
- **Nur CPU** umfasst die Prozessorpakete. Der gesamte Rechner kann deutlich mehr verbrauchen.

oraOS bevorzugt den Systemwert. Bei [RAPL-Energiezählern](https://docs.kernel.org/power/powercap/powercap.html) berechnet es die mittlere Leistung zwischen zwei Messungen, üblicherweise über zwei Sekunden. Bis zur zweiten Messung oder ohne lesbaren Sensor steht dort „Kein Messwert“. Für den genauen Verbrauch an der Steckdose brauchst du ein externes Messgerät.

Klicke auf **Stromverbrauch**, um die erkannten Sensoren einzusehen. Über die [Linux-Sensorschnittstelle](https://docs.kernel.org/hwmon/sysfs-interface.html) können auch Werte für RAM, Grafik, Mainboard und Netzteil vorliegen. Die Bereiche können sich überschneiden. Zum Beispiel umfasst ein [AMD-Grafiksensor](https://docs.kernel.org/gpu/amdgpu/thermal.html) bei manchen Prozessoren auch die CPU. oraOS addiert diese Werte deshalb nicht. Unterstützt dein Server [IPMI/DCMI](https://manpages.debian.org/trixie/ipmitool/ipmitool.1.en.html), kann oraOS bei vorhandenem lokalem IPMI-Gerät und installiertem `ipmitool` die Systemleistung auslesen. Eine Anmeldung über das Netzwerk ist dafür nicht nötig.

Als Admin kannst du **24 Stunden**, **7 Tage** oder **30 Tage** auswählen. oraOS führt die Messung auch bei geschlossener Oberfläche fort. Der Verlauf beginnt mit dem Update und zeigt Mittelwerte pro Zeitabschnitt. Die heutigen Werte gelten ab Mitternacht in der Zeitzone des Servers und nur für den angezeigten Messbereich. Der Durchschnitt gewichtet die Messdauer. Die Spitze ist der höchste erfasste Einzelwert. Für die Energie in kWh zählen nur erfasste Zeiträume. Zeiten ohne Messung sind am fehlenden Anteil der erfassten Zeit erkennbar.

Die Kostenschätzung rechnet die heutige Durchschnittsleistung auf 30 Tage hoch. Bei 42 W und einem Beispielpreis von 0,35 €/kWh ergeben sich 42 × 720 ÷ 1.000 × 0,35 = 10,58 €. Ein kurzer Messzeitraum kann das Ergebnis stark beeinflussen. Bei „Nur CPU“ oder „Plattform“ zeigt die Schätzung nur die Kosten dieses Teilbereichs. Der eingetragene Strompreis bleibt im verwendeten Browser.

Die **RAM-Belegung** zeigt belegten und verfügbaren Arbeitsspeicher. Ein schraffierter Bereich markiert den Anteil des ZFS-Lesecaches am belegten RAM. Er erscheint ab 64 MB oder einem Prozent des RAM, je nachdem, was zuerst erreicht ist. Passt der Messwert nicht in den belegten Bereich, blendet oraOS ihn aus.

Tippe auf **ZFS-Cache**, um den übrigen RAM-Verbrauch von Apps und System und die wirksame Cachegrenze zu sehen. Die Trefferquote zeigt, welchen Anteil der Zugriffe der ARC seit der letzten Messung bedienen konnte. Bei vielen neuen Daten kann der Anteil niedrig sein. Im Leerlauf, nach einem Zählerneustart und bei unvollständigen Messungen entfällt die Quote. Null Prozent heißt, dass Zugriffe stattfanden und keiner den ARC traf.

Die Spitzenwerte für CPU und Netzwerk beziehen sich auf den gerade angezeigten Verlauf.

- **Neue Karten:** Übertragungen, Sicherungen und Platz für weitere Apps. Platz und Breite änderst du wie bei allen Karten im Bearbeiten-Modus.
- **Übertragungen:** Laufende Aufträge und der Dateiabgleich an einer Stelle.
- **Sicherungen:** Grün heißt, dass die letzte Prüfung geklappt hat und höchstens einen Monat alt ist. Gelb heißt, dass eine Prüfung fehlt oder veraltet ist. Rot heißt, dass sie fehlgeschlagen ist. Die Ampel sagt nicht, ob jede App eine Sicherung hat.
- **Netz:** Zusätzlich zu den Raten je Schnittstelle, App und VM findest du unter **Netzwerk → Geräte im Heimnetz** den TCP-Durchsatz je privater oder linklokaler IP-Adresse. Die erste Messung dauert rund fünf Sekunden. Der Pfeil nach unten zeigt, was der Server empfängt. Die Gegenstellen werden nur bei geöffneter Anzeige abgefragt.

  oraOS vergleicht die Bytezähler von Verbindungen, die bei beiden Messungen aktiv sind. Kurze Übertragungen, UDP, eigenständige Container-Netze und Verkehr zwischen anderen Geräten bleiben außen vor. Mehrere IP-Adressen können zu einem Gerät gehören. Hinter einem Proxy kann dieselbe Adresse für mehrere Geräte stehen.
- **Suche:** Findet neben Apps und Einstellungen auch Apps aus dem App-Store sowie Dateien und Ordner nach Namen. Die Dateisuche arbeitet ohne Index, deshalb begrenzt auf 30 Treffer, 3000 Ordner und vier Sekunden. Links werden nicht verfolgt.
- **Smartphone:** Nachrichten gehen über die vorhandenen Kanäle ntfy, Telegram, Discord und E-Mail. Die Karte „Sicherungen“ erinnert, wenn noch keiner eingerichtet ist.

## Für Entwickler

| Schnittstelle | Zweck |
| --- | --- |
| `GET`, `PUT /api/v1/resources/saver` | Sparmodus und aktuelle Lage |
| `GET /api/v1/resources/capacity` | Kapazität |
| `GET`, `PUT /api/v1/resources/autostart` | Startreihenfolge und Voraussetzungen. Fehlt `dependencies` beim Speichern, bleiben sie unverändert. |
| `GET /api/v1/resources/unused` | Ungenutzte Images, Volumes und App-Daten |
| `GET /api/v1/resources/compare` | Verbrauch über 24 Stunden, 7 und 30 Tage |
| `GET /api/v1/resources/storage` | Speicher der Apps |
| `GET /api/v1/resources/search?q=` | Dateisuche |
| `GET /api/v1/resources/peers` | Aktive TCP-Übertragungen je lokaler IP-Adresse |
| `GET`, `POST /api/v1/apps/{id}/move` | Ziele abfragen, App verschieben (Auftrag `app.move`) |

- Alle Routen verlangen einen Verwalter. Speichermessung und Suche teilen sich eine eigene Aufrufgrenze von 60 Anfragen pro Minute.
- Nach einem fehlgeschlagenen Update endet der Auftrag `app.update` mit `version_reverted` (alte Version läuft) oder `rollback_failed` (auch sie startet nicht). Das Protokoll nennt die Rückkehr als `app.revert`.
- `system.BackgroundBusy()` sagt anderen Paketen, ob Hintergrundarbeit warten soll. Bei ausgeschaltetem Sparmodus ist es immer `false`.
- Die Netzwerkmessung ist auf 30 Anfragen pro Minute begrenzt. Es gibt keinen Verlauf der Geräteadressen.
