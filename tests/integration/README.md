# Integrationstests

Laufen **nur in einer Wegwerf-VM als root** (Build-Tag `integration`), nie auf
einem Rechner mit echten Daten. Der Code liegt in `backend/internal/itest`.

```sh
make itest-image       # einmalig: Gast-Image (Debian 13 + zfs-dkms) mit mmdebstrap bauen, braucht sudo
make test-integration  # frische VM starten, Test ausführen, VM verwerfen
make itest-clean       # Arbeitsordner (~/.cache/oraos-itest) löschen
```

Ablauf (`scripts/vm/oraos-itest.sh`):

- QEMU mit KVM, sonst TCG (funktioniert auch in LXC-Containern ohne `/dev/kvm`).
- Systemplatte: Overlay auf dem Gast-Image (virtio-blk, Seriennummer `ORA-SYSTEM`).
- Datenplatten: fünf frische qcow2-Dateien (virtio-scsi, `ORA-DATA-1`…`5`;
  4 × 2 GiB, 1 × 3 GiB). Kein Zugriff auf Platten des Hosts, kein Netz.
- Testprogramm und `orad` (statisch gebaut) kommen über eine 9p-Freigabe.
- Der Test bricht vor jeder Änderung ab, wenn er nicht in einer QEMU-VM läuft
  oder eine Platte mit fremder Seriennummer sieht.

Geprüft wird (`TestVMPoolCreate`): Einrichtung mit Code, Inventur und
gesperrte Systemplatte, Ablehnung von Kernel-Pfaden, Spiegel-Pool über die
API mit allen oraOS-Eigenschaften, belegte Platten und vergebene Namen,
Platte verschwindet zwischen Vorschau und Bestätigung (Regel 4),
Einzelplatte nur mit Warnung, Platten mit Dateisystem bzw. alten
ZFS-Kennungen nur mit Löschschritt (Regel 5), `/pools` mit echtem JSON,
Audit-Kette und Neustart von `orad`. Zum Schluss entfernt der Test eine
Spiegelplatte aus der VM und tauscht sie über die API gegen eine größere
Platte aus. Er prüft die Seriennummer zur Bestätigung und wartet, bis ZFS
den Spiegel mit den richtigen Platten wieder als online meldet.

Protokolle des letzten Laufs: `~/.cache/oraos-itest/last-run/`
(`itest.log`, `console.log`).
