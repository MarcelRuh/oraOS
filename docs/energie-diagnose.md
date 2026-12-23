# Energie und Diagnose

## Energie

Unter **System → Energie** entscheidest du als Verwalter über jede Einstellung einzeln.
Beim ersten Start bleiben die vorhandenen Geräteeinstellungen erhalten.
Nach dem Wiederherstellen der Systemeinstellungen musst du Abschaltzeit,
USV und Geräteoptionen erneut einrichten. Ein normales Update behält sie bei.

- **Herunterfahren** gilt täglich zur ausgewählten Uhrzeit in der angezeigten
  Zeitzone des Servers. Eine leere Zeit schaltet den Zeitplan aus. Bei einer
  Zeitumstellung löst dieselbe Uhrzeit nur einmal aus. Verpasste Termine werden
  nicht nachgeholt.
- **USV** setzt einen eingerichteten [NUT-Server](https://networkupstools.org/docs/developer-guide.chunked/net-protocol.html)
  auf dem Gerät voraus (`127.0.0.1:3493`). Trage den dort verwendeten Gerätenamen
  ein. oraOS liest den Zustand und, falls verfügbar, die Akkuladung. Es meldet
  Akkubetrieb, kritischen Zustand und einen ausgefallenen NUT-Dienst jeweils
  nach zwei Messungen, auch bei reiner Überwachung. Automatisches
  Abschalten ist eine eigene Option. Zwei kritische Meldungen in Folge
  (`OB` mit `LB` oder `FSD`, Prüfung alle 15 Sekunden) lösen die Abschaltprüfung
  aus. Bei einem Verbindungsfehler wird kein Stromausfall angenommen.
- **Schutz laufender Arbeit** gilt für Zeitplan und USV. Aktive VMs, laufende
  Sicherungen, Updates und andere erkannte Aufträge können das Ausschalten
  verhindern. Bei anhaltend kritischem USV-Status versucht oraOS es nach einer
  Minute erneut. Berücksichtige die Akkulaufzeit und teste die eigene
  Abschaltstrategie vor dem Einsatz. oraOS beendet keine VM zwangsweise.
- **Wake-on-LAN** aktiviert den Empfang von Magic Packets auf der gewählten
  Karte über [ethtool](https://manpages.debian.org/trixie/ethtool/ethtool.8.en.html).
  Karte, Stromversorgung und Firmware müssen das Aufwecken unterstützen.
  Das Paket sendest du von einem anderen Gerät im Netz.
- **Festplatten-Ruhezustand** setzt den ATA-Timer mit
  [hdparm](https://manpages.debian.org/trixie/hdparm/hdparm.8.en.html) für eindeutig
  identifizierte interne SATA-Datenfestplatten. Du kannst 10, 20, 30 oder
  60 Minuten wählen oder den Timer ausschalten. Zugriffe und Überwachung können
  die Platten wieder aufwecken. Prüfe, wie oft sie bei deiner Nutzung anlaufen.

## Verlauf und Diagnose

**Aufgabenmanager → Verlauf** zeigt Messwerte seit der Aktualisierung für die
letzten 24 Stunden, 7 oder 30 Tage. Der Server speichert alle fünf Minuten
eine Stichprobe in einer eigenen lokalen Datenbank. Die Anzeige mittelt die
Werte je nach Zeitraum über 15 Minuten, eine Stunde oder sechs Stunden.
Die CPU-Last einer VM oder eines LXC-Containers lässt sich aus zwei
Messungen im laufenden Betrieb berechnen.
Lücken bleiben sichtbar. Die Statistik gehört nicht zur Systemsicherung.

**System → Diagnose** prüft unter anderem die überwachten Dienste, den Speicher
und die Temperatur. Der herunterladbare Bericht enthält keine Protokollauszüge.
Der Assistent prüft einen inaktiven Dienst vor und nach dem bestätigten Start.
Fällt ein zuvor aktiver Dienst bei zwei aufeinanderfolgenden Minutenprüfungen
aus, meldet oraOS das einmal bis zur Erholung.

## Schreibtisch

Nach 30 Sekunden ohne Eingabe aktualisiert Home die Systemwerte und die
Netzwerkkurve etwa alle zehn Sekunden. Alle Messpunkte bleiben im Verlauf.
Bei einer Eingabe, einer Warnung oder einer Entwarnung siehst du die Werte
sofort. Im Aufgabenmanager bleibt der Zwei-Sekunden-Takt erhalten.

Im Kontrollzentrum kannst du eine Akzentfarbe wählen und ein Foto als Hintergrund
setzen. Das Bild wird verkleinert und bleibt mit der Farbwahl für dieses Konto
im aktuellen Browser. Wähle einen eingebauten Hintergrund, um das Foto zu
entfernen. In **Home anpassen** verschiebst du die Karten am Griff oder mit den
Pfeilen. Ziehe für einen Ordner zwei Kacheln auf dem Schreibtisch aufeinander.
