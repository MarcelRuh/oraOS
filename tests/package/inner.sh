#!/usr/bin/env bash
# Läuft IM Chroot (siehe chroot-test.sh). Bricht beim ersten Fehler ab.
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive LC_ALL=C.UTF-8

step() { printf '\n=== %s\n' "$*"; }
fail() { echo "FEHLER: $*" >&2; exit 1; }
count() { grep -c -- "$1" "$2" || true; }

cd /tmp/oraos
deb=$(ls oraos_*_"$(dpkg --print-architecture)".deb)

step "Installationsskript verweigert manipulierte Prüfsummen"
cp SHA256SUMS SHA256SUMS.orig
echo '# verändert' >>SHA256SUMS
if ORAOS_BASE_URL=file:///tmp/oraos ORAOS_NO_ZFS=1 bash install.sh >test-signatur.log 2>&1; then
	fail "Ungültige Signatur akzeptiert"
fi
grep -q 'Ungültige Signatur' test-signatur.log || { cat test-signatur.log; fail "Signatur nicht geprüft"; }
mv SHA256SUMS.orig SHA256SUMS

step "install.sh (lokale Quelle, ohne ZFS)"
ORAOS_BASE_URL=file:///tmp/oraos ORAOS_NO_ZFS=1 bash install.sh

step "Paket und Abhängigkeiten"
dpkg-query -W -f='${Status}\n' oraos | grep -q 'install ok installed' || fail "oraos nicht installiert"
for p in qemu-system-x86 ovmf swtpm iputils-arping incus-base uidmap dnsmasq-base nftables apparmor login cifs-utils nfs-common rclone hdparm ethtool fuse3 samba avahi-daemon smartmontools unattended-upgrades docker.io docker-cli docker-compose libnss-mdns; do
	dpkg-query -W -f='${Status}\n' "$p" 2>/dev/null | grep -q 'install ok installed' || fail "$p fehlt"
done
[[ -x /usr/bin/arping && -x /usr/bin/systemd-run ]] || fail "LXC-IP-Prüfung fehlt"
test -x /usr/sbin/hdparm || fail "hdparm fehlt"
[[ -x /usr/bin/rsync && -x /usr/sbin/mke2fs ]] || fail "Werkzeuge für das Einzellaufwerk fehlen"
test -s /usr/lib/systemd/system/oraos-data.service || fail "Datenumzug fehlt"
for unit in orad docker smbd nfs-server incus; do
    test -s "/usr/lib/systemd/system/$unit.service.d/oraos-data.conf" || fail "Startreihenfolge für $unit fehlt"
done
test -x /usr/sbin/ethtool || fail "ethtool fehlt"
test -s /usr/share/doc/oraos/energie-diagnose.md || fail "Energieanleitung fehlt"
test -s /usr/lib/systemd/system/oraos-cloud@.service || fail "WebDAV-Dienst fehlt"
test -f /usr/lib/systemd/system/oraos-vm@.service || fail "VM-Dienst fehlt"
test -x /usr/lib/oraos/lxc-lan || fail "LXC-Heimnetzhelfer fehlt"
test -s /usr/lib/systemd/system/oraos-lxc-lan@.service || fail "LXC-Heimnetzdienst fehlt"
test -s /usr/lib/systemd/system/docker.service.wants/oraos-lxc-docker.service || fail "Anbindung der LAN-Container an Docker fehlt"
test -x /usr/lib/oraos/lxc-forward || fail "LXC-Netzwerkhelfer fehlt"
test -s /usr/lib/udev/rules.d/90-oraos-lxc.rules || fail "LXC-Geräteregel fehlt"
test -s /usr/lib/systemd/system/oraos-lxc-forward.service || fail "LXC-Netzwerkdienst fehlt"
test -s /usr/share/doc/oraos/lxc.md || fail "LXC-Anleitung fehlt"
test -x /usr/lib/oraos/oraos-vm || fail "VM-Starter fehlt"
test -x /usr/lib/oraos/oraos-vm-net || fail "VM-Netzwerkhelfer fehlt"
test -x /usr/sbin/ip || fail "iproute2 fehlt"
LAN='' /usr/lib/oraos/oraos-vm-net up 0123456789abcdef || fail "NAT benötigt keinen Macvtap-Anschluss"
test -s /usr/share/OVMF/OVMF_CODE_4M.ms.fd || fail "Secure-Boot-Firmware fehlt"
test -s /usr/share/OVMF/OVMF_VARS_4M.ms.fd || fail "UEFI-Vorlage fehlt"
test -x /usr/bin/login || fail "Linux-Anmeldung fehlt"
test -s /usr/lib/systemd/system/oraos-terminal@.service || fail "Terminaldienst fehlt"
systemctl is-enabled oraos-terminal.socket || fail "Terminal-Socket nicht aktiviert"
/usr/bin/swtpm socket --print-capabilities | grep -q 'nvram-backend-file' || fail "TPM-Speicher nicht unterstützt"
/usr/bin/qemu-system-x86_64 --version
getent group kvm >/dev/null || fail "Gruppe kvm fehlt"
/usr/sbin/orad -version
docker compose version
test -x /usr/lib/oraos/oraos-update || fail "oraos-update fehlt"
test -x /usr/lib/oraos/oraos-packages || fail "Pakethelfer fehlt"
test -s /usr/lib/systemd/system/oraos-packages.service || fail "Paketdienst fehlt"
/usr/bin/python3 -I /tmp/oraos/test-packages.py /usr/lib/oraos/oraos-packages || fail "Paketprüfung fehlgeschlagen"

step "postinst: Benutzer und Samba"
id oraos-share
[[ $(getent passwd oraos-share | cut -d: -f7) == /usr/sbin/nologin ]] || fail "oraos-share hat eine Shell"
smb=/etc/samba/smb.conf
[[ $(count 'include = /etc/samba/oraos-global.conf' $smb) -eq 1 ]] || fail "global-Include nicht genau einmal"
[[ $(count 'include = /etc/samba/oraos-shares.conf' $smb) -eq 1 ]] || fail "shares-Include nicht genau einmal"
# Der global-Include muss im [global]-Abschnitt stehen (vor dem nächsten Abschnitt).
awk '/^[[:space:]]*\[/{sec=$0} /include = \/etc\/samba\/oraos-global.conf/{print sec; exit}' $smb | grep -q '\[global\]' ||
	fail "global-Include steht nicht in [global]"
test -f /etc/samba/oraos-shares.conf || fail "oraos-shares.conf fehlt"
testparm -s $smb >/dev/null 2>&1 || { testparm -s $smb; fail "smb.conf ungültig"; }
vfs=$(testparm -s --parameter-name='vfs objects' --section-name=global $smb 2>/dev/null)
grep -q fruit <<<"$vfs" || fail "fruit-Einstellungen nicht aktiv"
test -f /etc/apt/apt.conf.d/21oraos-auto-upgrades || fail "Auto-Upgrades fehlen"
test -f /etc/avahi/services/oraos.service || fail "Avahi-Dienst fehlt"
test -f /usr/lib/sysctl.d/90-oraos-console.conf || fail "Konsolen-Loglevel fehlt"
[ "$(readlink /etc/systemd/system-generators/systemd-ssh-generator)" = /dev/null ] || fail "ssh-Generator nicht abgeschaltet"
dpkg-query -W -f='${Conffiles}\n' oraos | grep -q /etc/samba/oraos-global.conf || fail "conffiles unvollständig"

step "Erneute Installation verdoppelt nichts"
ORAOS_NO_RESTART=1 dpkg -i "$deb"
[[ $(count 'include = /etc/samba/oraos-global.conf' $smb) -eq 1 ]] || fail "global-Include doppelt"
[[ $(count 'include = /etc/samba/oraos-shares.conf' $smb) -eq 1 ]] || fail "shares-Include doppelt"

step "oraos-update"
upd=/tmp/oraos-updates
mkdir -p $upd
if ORAOS_UPDATE_DIR=$upd /usr/lib/oraos/oraos-update; then fail "ohne Paket sollte es fehlschlagen"; fi
grep -q '"state":"failed"' $upd/result.json || fail "Fehlschlag nicht gemeldet"
# Ausschließlich eine Kopie des Installers vertraut dem flüchtigen Testschlüssel.
test -s /usr/share/oraos/release.pub || fail "Release-Schlüssel fehlt"
sed 's|/usr/share/oraos/release.pub|/tmp/oraos/test.pub|' /usr/lib/oraos/oraos-update >"$upd/test-update"
stage() {
	cp "$deb" "$upd/pending.deb"
	cp SHA256SUMS "$upd/pending.sums"
	cp SHA256SUMS.sig "$upd/pending.sig"
}
# Im Chroot liefert systemctl is-active auch ohne laufenden Dienst Erfolg.
test ! -e /run/systemd/system && test ! -e /usr/sbin/systemctl && test ! -L /usr/sbin/systemctl || exit 1
cat >/usr/sbin/systemctl <<'STUB'
#!/bin/sh
if [ "$*" = "is-active --quiet orad.service" ]; then exit "${TEST_ORAD_STATE:-3}"; fi
exec /usr/bin/systemctl "$@"
STUB
chmod 0755 /usr/sbin/systemctl
stage
if TEST_ORAD_STATE=0 ORAOS_UPDATE_DIR=$upd sh "$upd/test-update" --repair; then fail "Reparatur trotz aktivem Dienst"; fi
if ORAOS_UPDATE_DIR=$upd /usr/lib/oraos/oraos-update --repair; then fail "Fremde Signatur akzeptiert"; fi
grep -q 'Signaturpruefung fehlgeschlagen' "$upd/result.json" || fail "Signatur nicht geprüft"
test -s "$upd/pending.deb" || fail "Fehler hat das Reparaturpaket gelöscht"
printf 'x' >>"$upd/pending.deb"
if ORAOS_UPDATE_DIR=$upd sh "$upd/test-update" --repair; then fail "Verändertes Paket akzeptiert"; fi
grep -q 'Pruefsumme ungueltig' "$upd/result.json" || fail "Prüfsumme nicht geprüft"
stage
ORAOS_UPDATE_DIR=$upd sh "$upd/test-update" || fail "oraos-update fehlgeschlagen"
stage
ORAOS_UPDATE_DIR=$upd sh "$upd/test-update" --repair || fail "Reparatur fehlgeschlagen"
rm /usr/sbin/systemctl
if [[ -e "$upd/pending.sig" || -e "$upd/pending.sums" ]]; then fail "Prüfdaten nicht entfernt"; fi
cat $upd/result.json
grep -q '"state":"done"' $upd/result.json || fail "Erfolg nicht gemeldet"
test ! -e $upd/pending.deb || fail "pending.deb nicht entfernt"
# Ein blockiertes Ziel darf nicht an apt weitergereicht werden.
mkdir /run/oraos-update/oraos.deb
cp "$deb" $upd/pending.deb
if ORAOS_UPDATE_DIR=$upd /usr/lib/oraos/oraos-update; then fail "Kopierfehler übergangen"; fi
grep -q 'Paket konnte nicht bereitgestellt werden' $upd/result.json || fail "Kopierfehler nicht erkannt"
rmdir /run/oraos-update/oraos.deb
printf 'kein deb' >$upd/pending.deb
if ORAOS_UPDATE_DIR=$upd /usr/lib/oraos/oraos-update; then fail "Müll sollte abgelehnt werden"; fi
grep -q 'kein oraOS-Paket' $upd/result.json || fail "Müll nicht erkannt"

step "oraos-network (mit Attrappen für ifup/ifdown)"
test -x /etc/network/if-up.d/oraos-local || fail "Routing-Hook für ifup fehlt"
test -x /etc/network/if-down.d/oraos-local || fail "Routing-Hook für ifdown fehlt"
test -x /etc/network/if-up.d/oraos-dns || fail "DNS-Hook für ifup fehlt"
test -r /usr/lib/dhcpcd/dhcpcd-hooks/21-oraos-dns || fail "DNS-Hook für dhcpcd fehlt"
net=/tmp/oraos-net
mkdir -p $net/bin $net/dir $net/etc/network
printf '#!/bin/sh\ngrep -q "address 10.9.9.9" %s/etc/network/interfaces && exit 1\nexit 0\n' $net >$net/bin/ifup
printf '#!/bin/sh\nexit 0\n' >$net/bin/ifdown
chmod +x $net/bin/ifup $net/bin/ifdown
printf 'allow-hotplug oratest0\niface oratest0 inet dhcp\n' >$net/etc/network/interfaces
echo 'nameserver 192.0.2.1' >$net/etc/resolv.conf
echo oratest0 >$net/dir/iface
printf 'allow-hotplug oratest0\niface oratest0 inet static\n\taddress 10.0.0.5/24\n\tgateway 10.0.0.1\n' >$net/dir/interfaces.new
echo 'nameserver 10.0.0.1' >$net/dir/resolv.new
netrun() { ORAOS_NET_PATH=$net/bin ORAOS_NET_DIR=$net/dir ORAOS_NET_ETC=$net/etc /usr/lib/oraos/oraos-network "$@"; }
netrun apply || fail "oraos-network apply fehlgeschlagen"
grep -q '^applied ' $net/dir/result || fail "apply nicht gemeldet"
grep -q 'address 10.0.0.5/24' $net/etc/network/interfaces || fail "interfaces nicht umgestellt"
grep -q 10.0.0.1 $net/etc/resolv.conf || fail "resolv.conf nicht umgestellt"
netrun rollback || fail "oraos-network rollback fehlgeschlagen"
grep -q '^restored ' $net/dir/result || fail "rollback nicht gemeldet"
grep -q 'inet dhcp' $net/etc/network/interfaces || fail "interfaces nicht zurückgesetzt"
grep -q 192.0.2.1 $net/etc/resolv.conf || fail "resolv.conf nicht zurückgesetzt"
sed -i 's/10.0.0.5/10.9.9.9/' $net/dir/interfaces.new
if netrun apply; then fail "kaputte Einstellung sollte scheitern"; fi
grep -q '^failed ' $net/dir/result || fail "Fehlschlag nicht gemeldet"
grep -q 'inet dhcp' $net/etc/network/interfaces || fail "nach Fehlschlag nicht zurückgesetzt"
mkdir -p $net/sys/oratest0/device $net/sys/lo
printf '#!/bin/sh\nexit 0\n' >$net/bin/ip && chmod +x $net/bin/ip
echo '{"iface":"oratest0"}' >$net/dir/pending.json
ORAOS_NET_SYS=$net/sys netrun reset || fail "oraos-network reset fehlgeschlagen"
grep -q '^auto oratest0' $net/etc/network/interfaces || fail "reset: Karte nicht automatisch"
grep -q 'iface oratest0 inet dhcp' $net/etc/network/interfaces || fail "reset: nicht auf DHCP"
test -f $net/dir/interfaces.vor-reset || fail "reset: keine Sicherung"
test ! -e $net/dir/pending.json || fail "reset: Umstellung nicht abgebrochen"
systemctl cat oraos-network@apply.service >/dev/null 2>&1 || test -f /usr/lib/systemd/system/oraos-network@.service || fail "Unit fehlt"

step "contrib-Freischaltung (für ZFS)"
# Funktionen aus install.sh laden, ohne main auszuführen.
# shellcheck source=/dev/null
source <(sed '$d' install.sh)
enable_contrib
enable_contrib | grep -q 'bereits' || fail "contrib doppelt eingetragen"
apt-get update -qq
# Ausgabe erst sammeln: „| grep -q“ beendet die Pipe früh (SIGPIPE + pipefail).
pol=$(apt-cache policy zfs-dkms)
grep -q 'Candidate: [0-9]' <<<"$pol" || fail "zfs-dkms nicht verfügbar"

step "remove"
echo "test" >/etc/issue.d/oraos.issue 2>/dev/null || { mkdir -p /etc/issue.d && echo test >/etc/issue.d/oraos.issue; }
apt-get remove -y oraos
test ! -e /etc/issue.d/oraos.issue || fail "issue-Datei nicht entfernt"
testparm -s $smb >/dev/null 2>&1 || fail "smb.conf nach remove ungültig"

step "purge"
apt-get purge -y oraos
grep -q oraos $smb && { grep -n oraos $smb; fail "smb.conf enthält noch oraOS-Zeilen"; }
test ! -e /etc/samba/oraos-global.conf || fail "oraos-global.conf nicht entfernt"
testparm -s $smb >/dev/null 2>&1 || fail "smb.conf nach purge ungültig"

printf '\n=== ALLES OK\n'
