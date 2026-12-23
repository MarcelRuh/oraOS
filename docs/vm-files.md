# VMs und Dateien: Einrichtung und Grenzen

## Geräte an eine VM durchreichen

Unter **Virtuelle Maschinen → Geräte** wählst du als Administrator bei ausgeschalteter
VM bis zu vier USB-Geräte oder Grafikkarten aus. oraOS bietet nur Geräte an, die
der Server gerade nicht benutzt. Es trennt nie selbst einen Treiber und hängt
nichts aus. Bei gesperrten Geräten steht der Grund dabei.

oraOS prüft die Auswahl beim Speichern und vor jedem Start erneut. Fehlt ein
Gerät oder ist es nicht mehr frei, startet die VM nicht. Jedes Gerät gehört zu
höchstens einer VM. Rechte bekommt nur diese eine VM, nur für die gewählten
Geräte und nur, solange sie läuft.

### USB

- Am Gerät darf kein Treiber des Servers hängen. Tastaturen, Speicher-Sticks und
  viele andere Geräte belegt Linux sofort. Du musst sie vorher ausnehmen.
- Beispiel für einen USB-Speicher mit der Kennung `1234:5678` (siehe `lsusb`):
  Lege `/etc/modprobe.d/oraos-usb.conf` mit der Zeile
  `options usb-storage quirks=1234:5678:iu` an, führe `update-initramfs -u` aus
  und starte den Server neu. Die Buchstaben erklärt die
  [Kernel-Dokumentation](https://docs.kernel.org/admin-guide/kernel-parameters.html)
  unter `usb-storage.quirks`. Der Server selbst kann das Gerät danach nicht mehr
  benutzen.
- Die Auswahl gilt für Gerät **und** Anschluss. Nach dem Umstecken wählst du neu.
  Ziehst du das Gerät im Betrieb ab, musst du die VM danach neu starten.
- USB-Hubs lassen sich nicht durchreichen.

### Grafikkarte

Die Karte muss vor dem Start des Servers vorbereitet sein:

1. IOMMU (Intel VT-d oder AMD-Vi) im BIOS einschalten. Bei Intel zusätzlich
   `intel_iommu=on` als Kernel-Parameter setzen.
2. Alle Funktionen der Karte (Bild, Ton, manchmal USB) an `vfio-pci` binden, zum
   Beispiel über `/etc/modprobe.d/` mit `options vfio-pci ids=…`. Der übliche
   Grafiktreiber darf die Karte nicht vorher belegen.
3. Server neu starten und die Karte in oraOS auswählen.

oraOS lehnt die Karte ab, wenn

- der Server seinen eigenen Bildschirm darüber ausgibt,
- in ihrer IOMMU-Gruppe weitere Hardware steckt,
- KVM oder IOMMU fehlen oder
- der Kernel mit `pcie_acs_override`, ohne IOMMU-Schutz (noiommu) oder mit
  unsicheren Interrupts läuft. Dann ist die Trennung nicht verlässlich.

Hintergrund: [VFIO in der Kernel-Dokumentation](https://docs.kernel.org/driver-api/vfio.html).

Grenzen:

- Der Arbeitsspeicher der VM ist im Betrieb fest belegt.
- Die gewohnte Konsole bleibt aktiv. Das Bild der Karte siehst du nur an ihrem
  eigenen Anschluss.
- Karten ohne sauberen Reset laufen nach einem Neustart der VM eventuell erst
  wieder, wenn auch der Server neu startet.
- Manche Karten laufen mit der Firmware oder dem Aufbau der VM nicht.

## VM klonen

**Klonen** kopiert eine ausgeschaltete VM: Platte, Ausstattung, ISO und
gegebenenfalls Firmware- und TPM-Zustand. Die Kopie bekommt eine neue
MAC-Adresse. Sie startet mit NAT, ohne Autostart, Snapshots und durchgereichte
Geräte. Lass den Dialog offen, bis die Kopie fertig ist.

Das Betriebssystem in der Kopie weiß nichts davon. Benutze Original und Kopie
nicht zusammen, bevor du das angepasst hast:

- **Linux:** Rechnername ändern, `/etc/machine-id` neu erzeugen und die
  SSH-Hostschlüssel ersetzen.
- **Windows:** Vor dem Klonen `sysprep` mit „Verallgemeinern“ ausführen. Prüfe
  auch die Lizenz. Ist die Platte mit BitLocker verschlüsselt, halte den
  Wiederherstellungsschlüssel bereit.

## Vorlagen

Neben Debian 13 und Windows 11 gibt es Ubuntu Server 26.04 LTS und AlmaLinux 10.
oraOS lädt das Installationsmedium auf Wunsch vom Hersteller und prüft die
SHA-256-Summe. Die Installation machst du danach selbst in der Konsole.
AlmaLinux 10 braucht einen Prozessor nach x86-64-v3 (Intel ab etwa Haswell, AMD
ab Zen).

## Dateien ansehen

In der Dateien-Ansicht öffnet **⋯ → Vorschau** Texte (die ersten 256 KiB in
UTF-8), Bilder bis 64 MiB sowie gängige Video- und Tonformate. Ob ein Video
läuft, hängt vom Browser ab. HTML und SVG erscheinen als reiner Text. PDF und
Office-Dateien gibt es nur als Download.

## Freigabelinks

**⋯ → Link teilen** gibt genau eine Datei zum Herunterladen frei, auf Wunsch mit
Passwort und immer mit Ablaufdatum (höchstens ein Jahr). Unter **Freigabelinks**
in der Seitenleiste siehst und widerrufst du alle Links. Ein Widerruf bricht
auch laufende Downloads ab.

- Der Link erscheint nur einmal, direkt nach dem Erstellen. oraOS speichert ihn
  nicht im Klartext und kann ihn nicht erneut anzeigen.
- Er funktioniert nur dort, wo die Adresse des Servers erreichbar ist. oraOS
  öffnet dafür keinen Zugang ins Internet.
- Er zeigt immer den aktuellen Inhalt der Datei. Verschiebst du sie oder ersetzt
  du einen Ordner im Pfad durch eine Verknüpfung, ist der Link nicht nutzbar.
- Er gilt nur, solange das Konto, das ihn erstellt hat, aktiv und Administrator ist.
- Ordner, Hochladen und Bearbeiten sind über Links nicht möglich.
- Grenzen: 100 Links insgesamt, 30 Anfragen je Minute und IP-Adresse, 20
  Passwortversuche je Minute und Link, 16 Downloads gleichzeitig, davon 4 je
  IP-Adresse. Abgebrochene Downloads beginnen von vorn.
- Hinter einem Reverse-Proxy können alle Empfänger dieselbe IP-Adresse haben und
  teilen sich dann diese Grenzen.

## Frühere Versionen

**⋯ → Frühere Versionen** zeigt ältere Stände aus den ZFS-Snapshots des
Speicherbereichs. Du kannst sie herunterladen oder als Kopie neben die Datei
legen. Die aktuelle Datei wird nie überschrieben.

- Ohne ZFS oder ohne Snapshots gibt es keine früheren Versionen. Dateien auf der
  Systemplatte haben deshalb meist keinen Verlauf.
- Zwischen zwei Snapshots geänderte Stände fehlen.
- Durchsucht werden die 200 neuesten Snapshots, immer unter dem heutigen Pfad.
  Für umbenannte oder verschobene Dateien fehlt der ältere Verlauf.
- Ein Snapshot ersetzt keine Sicherung auf einem anderen Gerät.
