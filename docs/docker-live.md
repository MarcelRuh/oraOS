# Docker, Grenzen, Gesundheitsprüfung und VMs im Betrieb sichern

Alles hier ist Verwaltern vorbehalten.

## Laufende VMs sichern

Unter **Virtuelle Maschinen → Sichern** und im Zeitplan sichert oraOS VMs auch
im Betrieb. Die VM läuft dabei weiter.

QEMU hält den Stand der virtuellen Platte zu einem Zeitpunkt fest und kopiert
ihn in eine neue Datei. Was die VM danach schreibt, landet nicht in der
Sicherung. oraOS kopiert nie die Plattendatei, mit der die VM gerade arbeitet.

### Was in der Sicherung steckt

- Die Sicherung entspricht dem Stand nach einem **Stromausfall**. Dateisysteme
  mit Journal (ext4, XFS, NTFS) kommen damit zurecht. Der Arbeitsspeicher ist
  nicht enthalten.
- oraOS hat keinen Zugriff in die VM hinein und kann Programme dort nicht
  anhalten. Für Datenbanken sicherst du zusätzlich mit deren eigenem Werkzeug
  oder fährst die VM vorher herunter.
- Beim Wiederherstellen entsteht eine ausgeschaltete VM.

### Voraussetzungen und Grenzen

- **Platz:** Während der Sicherung braucht der VM-Speicher zusätzlich die volle
  Größe der virtuellen Platte und 2 GiB Reserve. oraOS belegt den Platz vorab,
  damit er nicht mittendrin ausgeht. Reicht er nicht, beginnt die Sicherung
  nicht (`vm_live_space`).
- **TPM:** Der Inhalt des virtuellen TPM (Windows 11) gehört nicht zum
  festgehaltenen Plattenstand. oraOS vergleicht ihn vorher und nachher und
  beginnt bei einer Änderung neu, höchstens dreimal. Ändert er sich weiter,
  bricht die Sicherung ab (`vm_live_tpm`). Schalte die VM dann zum Sichern aus.
- Während eine VM startet oder herunterfährt, ist keine Sicherung möglich
  (`vm_state`).
- Solange QEMU kopiert, sind andere Aktionen an dieser VM gesperrt
  (`vm_saving`). Der Server lässt sich bis zum Ende der Sicherung nicht über
  oraOS ausschalten oder neu starten.
- Endet die VM während der Kopie, verwirft oraOS die Sicherung. Unfertige
  Sicherungen erscheinen nie in der Liste.

## Docker

Unter **Apps → Docker** stehen alle Container, Images, Volumes und Netzwerke des
Servers, auch die von Hand angelegten.

| Objekt | Aktionen |
| --- | --- |
| Container einer oraOS-App | neu starten, Protokoll |
| Anderer Container | starten, anhalten, neu starten, Protokoll, entfernen (angehalten) |
| Image, Volume, Netzwerk | entfernen, wenn kein Container es benutzt und es zu keiner App gehört |

- Vor dem Entfernen zeigt oraOS, was passiert. Die Bestätigung gilt fünf Minuten
  und einmal. Ändert sich das Objekt inzwischen, brauchst du eine neue.
- Bei Volumes tippst du den Namen ab, denn die Daten darin sind danach weg.
- „Alles Unbenutzte löschen“ (`prune`) und erzwungenes Entfernen gibt es nicht.
- Beim Entfernen eines Containers bleiben seine Volumes erhalten, auch unbenannte.
- Umgebungsvariablen, Startbefehle und Treiberoptionen fragt oraOS für diese
  Ansicht nicht ab, weil darin Passwörter stehen können. Protokolle zeigt es so,
  wie der Container sie schreibt.
- Neue Container legst du weiter über **Eigene App** an.

## Bei Störung neu starten

Der Schalter steht bei jeder App und ist anfangs aus. Ist er an, schaut oraOS
jede Minute nach den Containern der App. Es startet einen Container neu, wenn er
dreimal hintereinander

- laut seiner eigenen Gesundheitsprüfung nicht in Ordnung ist (`unhealthy`) oder
- mit einem Fehler beendet ist und Docker ihn nicht selbst neu startet.

**Bremse:** Nach dem ersten Neustart wartet oraOS mindestens 5 Minuten, danach
jeweils 15. Nach drei Neustarts ohne Erfolg versucht es oraOS nicht weiter. Die
Zählung beginnt neu, wenn die App 30 Minuten fehlerfrei lief, du sie selbst
bedienst oder den Schalter neu einschaltest. Ein Neustart von oraOS setzt sie
nicht zurück.

**Angehalten bleibt angehalten:** oraOS startet nie eine App, die du gestoppt
hast. Das gilt auch für einzelne Container, die du mit `docker stop` anhältst.

Grenzen:

- Ohne Gesundheitsprüfung im Image oder in der Compose-Datei erkennt oraOS nur
  Abstürze. Ob ein laufendes Programm noch antwortet, weiß es dann nicht.
- Beendete Container mit Neustart-Regel (`restart:`) gelten als von Hand
  angehalten, denn sonst hätte Docker sie schon neu gestartet.
- Die Rückgabewerte 0, 130, 137 und 143 gelten als Absicht. Auch ein Container,
  den der Kernel wegen zu wenig Speicher beendet, endet mit 137. Ohne
  Neustart-Regel startet oraOS ihn nicht.
- Endet ein Programm nach `docker stop` mit einem anderen Fehlerwert und hat der
  Container keine Neustart-Regel, sieht das wie ein Absturz aus. Halte solche
  Apps in oraOS an.

## CPU und Arbeitsspeicher begrenzen

100 % CPU entsprechen einem Kern, 250 % also zweieinhalb Kernen. Die CPU-Priorität
(niedrig, normal, hoch) zählt nur, wenn die CPU ausgelastet ist.

### Apps

- CPU und Arbeitsspeicher gelten **je Container**, nicht für die App zusammen.
- Eine laufende App startet beim Speichern kurz neu. Eine gestoppte bleibt aus.
- Die Grenzen bleiben bei Updates und beim Bearbeiten der App bestehen. Sie haben
  Vorrang vor Werten in der Compose-Datei.
- Braucht ein Container mehr Arbeitsspeicher als erlaubt, beendet ihn der Kernel.
- Compose-Dateien, deren Dienste YAML-Verweise (`*name`, `<<`) benutzen, lehnt
  oraOS hier ab. Trage die Grenzen dann in der Datei selbst ein.

### VMs

- CPU-Grenze und CPU-Priorität gelten für die ganze VM samt QEMU. Sie wirken sofort,
  auch im Betrieb.
- Den Arbeitsspeicher legst du in den Einstellungen der VM fest. Eine zweite
  Grenze gibt es nicht, weil QEMU selbst etwas mehr braucht und die VM sonst
  abstürzen könnte.
