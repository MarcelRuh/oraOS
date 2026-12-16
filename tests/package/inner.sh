#!/usr/bin/env bash
# Läuft IM Chroot (siehe chroot-test.sh). Bricht beim ersten Fehler ab.
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive LC_ALL=C.UTF-8

step() { printf '\n=== %s\n' "$*"; }
fail() { echo "FEHLER: $*" >&2; exit 1; }
count() { grep -c -- "$1" "$2" || true; }

cd /tmp/oraos
deb=$(ls oraos_*_amd64.deb)

step "install.sh (lokale Quelle, ohne ZFS)"
ORAOS_BASE_URL=file:///tmp/oraos ORAOS_NO_ZFS=1 bash install.sh

step "Paket und Abhängigkeiten"
dpkg-query -W -f='${Status}\n' oraos | grep -q 'install ok installed' || fail "oraos nicht installiert"
for p in samba avahi-daemon smartmontools unattended-upgrades docker.io docker-cli docker-compose libnss-mdns; do
	dpkg-query -W -f='${Status}\n' "$p" 2>/dev/null | grep -q 'install ok installed' || fail "$p fehlt"
done
/usr/sbin/orad -version
docker compose version
test -x /usr/lib/oraos/oraos-update || fail "oraos-update fehlt"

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
cp "$deb" $upd/pending.deb
ORAOS_UPDATE_DIR=$upd /usr/lib/oraos/oraos-update || fail "oraos-update fehlgeschlagen"
cat $upd/result.json
grep -q '"state":"done"' $upd/result.json || fail "Erfolg nicht gemeldet"
test ! -e $upd/pending.deb || fail "pending.deb nicht entfernt"
printf 'kein deb' >$upd/pending.deb
if ORAOS_UPDATE_DIR=$upd /usr/lib/oraos/oraos-update; then fail "Müll sollte abgelehnt werden"; fi
grep -q 'kein oraOS-Paket' $upd/result.json || fail "Müll nicht erkannt"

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
