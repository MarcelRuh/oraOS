# oraOS in einer Test-VM

Die Skripte richten einen Debian-13-Gast für amd64 ein. Die Befehle unten beginnen jeweils im Ordner `scripts/vm` des ausgecheckten Projekts. **Host** ist der Entwicklungsrechner. **Gast** ist das Debian innerhalb der VM.

| Anschluss im Gast | Linux mit KVM | Windows mit Hyper-V |
| --- | --- | --- |
| Systemplatte | 20 GiB, Seriennummer `ORA-SYSTEM` | 32 GiB, SCSI-Controller 0, Platz 0 |
| Datenplätze 1–4 | je 10 GiB | je 10 GiB |
| Datenplatz 5 | 20 GiB | 20 GiB |

Die Datenplatten wachsen beim Schreiben. Die abweichende fünfte Kapazität dient zum Testen der Größenempfehlung. Standard für beide Gäste sind zwei virtuelle CPUs und 4 GiB RAM.

## Linux mit QEMU/KVM

1. **Host vorbereiten.** Auf einem Debian-amd64-Rechner mit aktivierter Hardwarevirtualisierung die folgenden Pakete installieren. Der Benutzer braucht Schreibzugriff auf `/dev/kvm`. Bei Bedarf den Benutzer der Gruppe `kvm` hinzufügen und neu anmelden. Die VM als dieser Benutzer starten.

   ```bash
   sudo apt install qemu-system-x86 qemu-utils ovmf cloud-image-utils curl ca-certificates python3 openssh-client iproute2 util-linux
   test -r /dev/kvm && test -w /dev/kvm && echo "KVM bereit"
   ```

   Für das Startmedium funktioniert auch `xorriso` oder `genisoimage` anstelle von `cloud-image-utils`. OVMF ermöglicht UEFI. Ohne passende Firmware verwendet QEMU das BIOS.

2. **VM anlegen und starten.** Das Skript lädt das Debian-Cloud-Image `debian-13-generic-amd64.qcow2`, prüft es mit SHA512SUMS und erstellt eine beschreibbare Systemplatte darüber. Als Ziel dient `~/.local/share/oraos-vm`. Ein vorhandener Ordner wird bei `create` abgewiesen. [Debian-Cloud-Images für Trixie](https://cloud.debian.org/images/cloud/trixie/latest/)

   ```bash
   ./oraos-testvm.sh create
   ./oraos-testvm.sh start
   ./oraos-testvm.sh status
   ```

   Für einen anderen Zielordner vor allen Aufrufen `export ORAOS_VM_DIR="$HOME/vms/oraos"` setzen. Bei Bedarf vor `create` die fünf Größen mit `export ORAOS_DATA_SIZES="10G 10G 10G 10G 20G"` angeben. Vor `start` lassen sich `ORAOS_CPUS` und `ORAOS_RAM_MB` setzen.

3. **Anmelden und provisionieren.** Beim ersten Start kurz auf cloud-init warten. Das Skript übernimmt beim Anlegen den öffentlichen Schlüssel aus `~/.ssh/id_ed25519.pub` oder `~/.ssh/id_rsa.pub`. Fehlen beide, lautet das Passwort für den Benutzer `ora` zunächst `oraos`. In diesem Fall nach der ersten Anmeldung mit `passwd` ändern.

   ```bash
   ./oraos-testvm.sh ssh 'cloud-init status --wait'
   ./oraos-testvm.sh ssh 'cat > ~/provision-guest.sh && sudo bash ~/provision-guest.sh' < provision-guest.sh
   ./oraos-testvm.sh ssh
   ```

   Mit `exit` zurück zum Host. SSH ist dort über `127.0.0.1:2222` erreichbar. Die Ports 8080 und 8443 leiten lokal auf Gast-Port 80 und 443 weiter. Eine Webseite ist erreichbar, sobald ein Dienst im Gast auf dem jeweiligen Port läuft. Für Bootmeldungen siehe `console.log` im VM-Ordner.

4. **Eine Datenplatte austauschen.** Die Befehle verwenden als Beispiel Datenplatz 3. Im Gast zeigen die by-id-Links vor und nach jedem Schritt, welches Gerät verschwunden oder hinzugekommen ist.

   ```bash
   ./oraos-testvm.sh ssh 'ls -l /dev/disk/by-id/'
   ./oraos-testvm.sh fail-disk 3
   ./oraos-testvm.sh ssh 'ls -l /dev/disk/by-id/'
   ./oraos-testvm.sh replace-disk 3
   ./oraos-testvm.sh ssh 'lsblk -o NAME,SIZE,SERIAL,MODEL; ls -l /dev/disk/by-id/'
   ```

   Beim ersten Tausch wird aus `ORA-DATA-3` die leere `ORA-DATA-3-R1`. Ein abgezogener Platz bleibt auch nach einem Neustart leer, bis er ersetzt wird. Der Host simuliert den Hardwaretausch. Einen verwendeten Pool anschließend über den vorgesehenen Tauschablauf im Gast reparieren.

5. **Zurücksetzen oder entfernen.** `stop` fordert das Gastbetriebssystem zum Herunterfahren auf. Nach 60 Sekunden erzwingt das Skript das Abschalten. `reset-disks` verwirft den Inhalt aller fünf Datenplätze der gestoppten VM.

   ```bash
   ./oraos-testvm.sh stop
   ./oraos-testvm.sh reset-disks
   ./oraos-testvm.sh start
   ```

   Zum vollständigen Entfernen zuerst stoppen und dann `./oraos-testvm.sh destroy` ausführen. Für automatisierte Läufe überspringt `destroy --yes` die Rückfrage. Ein abgebrochenes `create` lässt sich auf dieselbe Weise aufräumen.

## Windows 11 Pro mit Hyper-V

1. **Host vorbereiten.** Hardwarevirtualisierung in UEFI und **Hyper-V** einschließlich Verwaltungstools in den Windows-Features aktivieren. Nach einem erforderlichen Neustart Windows PowerShell 5.1 als Administrator oder als Mitglied der Gruppe „Hyper-V-Administratoren“ öffnen. Hyper-V benötigt einen virtuellen Switch, standardmäßig `Default Switch`. Für die SSH-Beispiele wird der Windows-OpenSSH-Client verwendet.

2. **VM erstellen und die Konsole öffnen.**

   ```powershell
   .\oraos-testvm.ps1 -Action create
   .\oraos-testvm.ps1 -Action start
   vmconnect.exe localhost oraos-dev
   ```

   Das Skript ermittelt die aktuelle Debian-13-Netinst-ISO anhand von SHA256SUMS und prüft die heruntergeladene Datei. Eine bereits vorhandene aktuelle ISO lässt sich bei `create` mit `-IsoPath 'D:\Downloads\debian.iso'` angeben. Auch dabei wird die offizielle Prüfliste online abgerufen. [Debian-Netinst für amd64](https://cdimage.debian.org/debian-cd/current/amd64/iso-cd/)

   Standard ist `%LOCALAPPDATA%\oraOS\VMs\oraos-dev`. Mit `-VMPath 'D:\VMs'` ändert sich der **übergeordnete Ordner**, mit `-VMName` der Name des darunter angelegten VM-Ordners. Beide Parameter bei allen Folgeaufrufen wiederverwenden. Bei `create` sind außerdem `-Switch`, `-CpuCount`, `-MemoryGB`, `-SystemGB` und beispielsweise `-DataGB 10,10,10,10,20` möglich.

3. **Debian installieren.** In der VM-Konsole von DVD booten. Als Benutzer beispielsweise `ora` anlegen. Das Root-Passwort im Debian-Installer leer lassen, damit der erste Benutzer `sudo` verwenden kann. Einen Debian-Netzwerkspiegel wählen.

   **Für die Partitionierung die erste virtuelle Platte an SCSI 0:0 wählen. Sie hat standardmäßig 32 GiB (im Installer ungefähr 34,4 GB). Die fünf übrigen Platten bleiben leer.** Bei der Softwareauswahl nur „SSH-Server“ und „Standard-Systemwerkzeuge“ markieren. Nach Abschluss das ISO über das DVD-Menü der VM-Konsole auswerfen und von der Systemplatte booten. Secure Boot ist in dieser Entwicklungs-VM für den lokalen ZFS-Modulbau ausgeschaltet.

4. **Per SSH verbinden und provisionieren.** In der Debian-Konsole mit `hostname -I` die Gast-IPv4-Adresse ablesen. Alternativ zeigt `.\oraos-testvm.ps1 -Action status` die von Hyper-V erkannten Adressen. Auf dem Host in PowerShell ausführen und die angezeigte Adresse eingeben.

   ```powershell
   $gast = Read-Host 'IPv4-Adresse des Debian-Gastes'
   scp .\provision-guest.sh "ora@${gast}:provision-guest.sh"
   ssh -t "ora@$gast" 'sudo bash ~/provision-guest.sh'
   ssh "ora@$gast"
   ```

   Bei einem Git-Checkout mit Windows-Zeilenenden kann Bash auf dem Gast `pipefail` als ungültige Option melden. In diesem Fall vor der Provisionierung im Gast `sed -i 's/\r$//' ~/provision-guest.sh` ausführen. Wenn im Installer ein Root-Passwort gesetzt wurde, im Gast mit `su -` anmelden und `bash /home/ora/provision-guest.sh` ausführen.

5. **Ausfall und Ersatz testen.** In der laufenden VM mit `lsblk -o NAME,SIZE,SERIAL,MODEL` und `ls -l /dev/disk/by-id/` die Ausgangslage festhalten. In einer zweiten PowerShell auf dem Host die folgenden Befehle einzeln ausführen und die by-id-Links nach jedem Schritt vergleichen. Hyper-V vergibt der neuen VHDX eine neue Identität.

   ```powershell
   .\oraos-testvm.ps1 -Action fail-disk -Disk 3
   .\oraos-testvm.ps1 -Action replace-disk -Disk 3
   ```

6. **Prüfpunkt oder leere Datenplatten verwenden.** Für einen wiederverwendbaren Ausgangsstand nach der Provisionierung den Gast stoppen und einmal `clean` erstellen.

   ```powershell
   .\oraos-testvm.ps1 -Action stop
   .\oraos-testvm.ps1 -Action checkpoint
   .\oraos-testvm.ps1 -Action start
   ```

   Nach dem Test wieder stoppen. `-Action restore` lädt den gesamten Stand `clean`, einschließlich Systemplatte und Daten. Für einen Test mit derselben Installation und fünf leeren Datenplatten stattdessen `-Action reset-disks` wählen. Danach die VM wieder starten. Alte VHDX verbleiben für Prüfpunkte im VM-Ordner. `-Action destroy` entfernt die gestoppte VM samt Ordner nach Bestätigung (`-Yes` für Automatisierung).

## Automatischer Integrationstest (`oraos-itest.sh`)

Für `make test-integration` braucht es keine der VMs oben. `oraos-itest.sh` baut einmalig ein schlankes Gast-Image und startet für jeden Lauf eine Wegwerf-VM. Darin laufen der echte `orad` und echtes OpenZFS. Das klappt mit KVM und ohne KVM per TCG, also auch in Containern ohne `/dev/kvm`. Unter TCG dauert ein Lauf etwa 2 Minuten.

```bash
sudo apt install mmdebstrap qemu-system-x86 qemu-utils e2fsprogs
make itest-image        # einmalig, ca. 15–30 Min. (zfs-dkms wird gebaut)
make test-integration   # bootet die VM, testet, schaltet ab
make itest-clean        # Image und Protokolle löschen
```

- **Image:** `~/.cache/oraos-itest` (änderbar über `ORAOS_ITEST_DIR`). Der Bau braucht `sudo` für mmdebstrap.
- **Gast-Skript:** Jeder Lauf überträgt Gast-Skript und Dienst per `debugfs` neu ins Image. Änderungen daran erfordern also keinen Neubau.
- **Platten:** Für jeden Lauf entstehen neue, leere qcow2-Platten: `ORA-SYSTEM` als virtio, `ORA-DATA-1…5` als SCSI. Hinzu kommt ein Overlay über dem Image. Nach dem Lauf werden alle gelöscht.
- **Ergebnis:** Test und `orad` kommen über eine 9p-Freigabe in den Gast. Protokolle und Konsole landen in `last-run/`.
- **Beschleunigung:** `ORAOS_ACCEL=tcg` erzwingt Software-Emulation. Außerdem lassen sich `ORAOS_ITEST_MEM` und `ORAOS_ITEST_TIMEOUT` setzen.

Einzelheiten zum Prüfumfang stehen in [`tests/integration/README.md`](../../tests/integration/README.md).

Die automatisierten Tests für Integration, ISO und Pi 4 starten QEMU zeitlich begrenzt mit `timeout` und `setpriv` (util-linux). Beim Beenden oder Abbrechen mit Strg+C stoppen sie ihren eigenen Gast und entfernen die temporären Testplatten. Protokolle und das wiederverwendbare Basisabbild bleiben erhalten. Bei einem harten Abbruch mit SIGKILL können Dateien zurückbleiben. Die manuell verwaltete Test-VM bleibt unabhängig davon.

## Installations-ISO testen (`oraos-isotest.sh`)

`oraos-isotest.sh ISO [ARBEITSORDNER]` prüft die fertige ISO von Anfang bis Ende. Die CI führt den Test nach jedem ISO-Bau aus (`.github/workflows/iso.yml`).

1. **Installer starten:** QEMU startet die ISO mit `oraos.install` und dem festen Zugangscode `ABCD-2345`. Als Ziel dient eine leere 12-GiB-Platte (virtio, Seriennummer `ORATEST1`).
2. **Installieren:** Der Test spricht die Installer-API aus der Ferne an, genau wie die Weboberfläche. Er prüft, dass Anfragen ohne Sitzung, mit falschem Code oder mit falscher Bestätigung abgewiesen werden. Danach installiert er oraOS und gibt das Protokoll fortlaufend aus.
3. **Installiertes System starten:** Die Platte startet ohne ISO, zuerst mit BIOS und, wenn OVMF vorhanden ist, auch mit UEFI. In beiden Fällen muss `/api/v1/health` antworten.

Gebraucht werden `qemu-system-x86`, `qemu-utils`, `xorriso`, `curl` und `python3`, für UEFI zusätzlich `ovmf`. Mit KVM dauert ein Lauf etwa 10 Minuten, unter TCG deutlich länger. `ORAOS_ISOTEST_BOOT="bios"` beschränkt Schritt 3 auf das BIOS, ein leerer Wert lässt ihn weg. Protokolle (Konsole, Installationsprotokoll, API-Antworten) bleiben im Arbeitsordner.

## Was die Provisionierung prüft

`provision-guest.sh` läuft als root im Gast, prüft Debian-Version, Virtualisierung und die sechs sichtbaren Festplatten. Es ergänzt die Paketquellen, installiert die NAS-Werkzeuge und lädt das ZFS-Kernelmodul. Das kann beim ersten Mal einige Minuten dauern. Falls Debian inzwischen einen neueren Kernel installiert hat und sich ZFS im laufenden Kernel nicht laden lässt, den Gast neu starten und denselben Provisionierungsbefehl wiederholen.

Zum Abschluss erscheinen die ZFS-Version und das Platteninventar. Avahi veröffentlicht den Gastnamen als `oraos.local` auf dem Gastnetz. Die Erreichbarkeit per mDNS hängt vom virtuellen Netz ab. Der direkte SSH-Zugang erfolgt wie oben über die Portweiterleitung oder die Gast-IP.

## Warum nur in der VM?

Ein Ausfalltest zieht eine Platte im Betrieb ab. Beim Zurücksetzen gehen alle Testdaten auf den fünf Datenplatten verloren. Deshalb ausschließlich die vom Skript erzeugten Image-Dateien verwenden und keine physischen Platten durchreichen. Für Storage-Operationen im Gast immer den passenden Link aus `/dev/disk/by-id/` anhand der Geräteidentität wählen. Namen wie `/dev/sdb` können sich nach einem Tausch ändern.
