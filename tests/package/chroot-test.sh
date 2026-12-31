#!/usr/bin/env bash
# Paket- und Installer-Test in einem frischen Debian-13-Chroot (mmdebstrap).
#
#   sudo tests/package/chroot-test.sh dist/oraos_<VERSION>_<arch>.deb [ARBEITSORDNER]
#   (normalerweise über:  make test-package)
#
# Prüft ohne VM und ohne echte Platten:
#   - install.sh (mit lokaler Quelle, ohne ZFS-Modulbau) installiert das Paket
#     samt Samba, Avahi, Docker-Client und automatischen Updates
#   - postinst: Benutzer oraos-share, Samba-Einbindung (genau einmal, gültig)
#   - erneute Installation verdoppelt nichts
#   - oraos-update installiert ein bereitgestelltes Paket und meldet „done“
#   - contrib-Freischaltung macht ZFS-Pakete verfügbar
#   - remove/purge räumen auf, smb.conf bleibt gültig
set -euo pipefail

die() { echo "chroot-test: $*" >&2; exit 1; }

[[ $(id -u) -eq 0 ]] || die "bitte mit sudo starten"
[[ $# -ge 1 ]] || die "Aufruf: $0 <oraos_…_<arch>.deb> [ARBEITSORDNER]"
deb=$(readlink -f "$1")
[[ -f $deb ]] || die "Paket fehlt: $1"
[[ $(dpkg-deb -f "$deb" Architecture) == "$(dpkg --print-architecture)" ]] || die "Paket muss zur Testmaschine passen"
command -v mmdebstrap >/dev/null || die "mmdebstrap fehlt (apt-get install mmdebstrap)"

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo=$(cd "$here/../.." && pwd)
if [[ -n ${2:-} ]]; then
	work=$2
	mkdir -p "$work"
else
	# shellcheck source=scripts/dev/workdir.sh
	source "$repo/scripts/dev/workdir.sh" /var/tmp oraos-chroot-
fi
root="$work/root"
src="$work/src"
rm -rf "$root" "$src"
mkdir -p "$src"

# Lokale „Release“-Quelle wie auf GitHub: Paket, SHA256SUMS, install.sh.
cp "$deb" "$src/"
(cd "$src" && sha256sum ./*.deb | sed 's|  \./|  |' >SHA256SUMS)
# Wie im Release stehen beide Architekturen in derselben signierten Datei.
foreign=arm64
if [[ $(dpkg --print-architecture) == arm64 ]]; then foreign=amd64; fi
printf '%064d  oraos_%s_%s.deb\n' 0 "$(dpkg-deb -f "$deb" Version)" "$foreign" >>"$src/SHA256SUMS"
cp "$repo/installer/netinstall/install.sh" "$src/install.sh"
# Flüchtiger Testschlüssel außerhalb des Chroots. Nur die Testkopie ändern.
testkey=$(mktemp "$work/test-key.XXXXXXXX")
# Der automatische Ordner besitzt bereits einen EXIT-Trap für den ganzen Test.
if [[ -n ${2:-} ]]; then
	trap 'rm -f -- "$testkey"' EXIT
fi
openssl genpkey -algorithm ED25519 -out "$testkey"
openssl pkey -in "$testkey" -pubout -out "$src/test.pub"
pub=$(openssl pkey -in "$testkey" -pubout | sed -n '2p')
sed -i "/^-----BEGIN PUBLIC KEY-----$/ {n;s|.*|$pub|;}" "$src/install.sh"
openssl pkeyutl -sign -inkey "$testkey" -rawin -in "$src/SHA256SUMS" -out "$src/SHA256SUMS.sig"
cp "$here/inner.sh" "$here/test-packages.py" "$src/"
chmod -R a+rX "$src"

echo "→ Chroot in $root (Debian 13, minbase)"
# shellcheck disable=SC2016  # $1 in den Hooks setzt mmdebstrap ein (Chroot-Pfad)
mmdebstrap --variant=minbase --include=ca-certificates,curl,procps trixie "$root" \
	--customize-hook="mkdir -p \"\$1/tmp/oraos\" && cp -a \"$src/.\" \"\$1/tmp/oraos/\"" \
	--customize-hook='chroot "$1" bash /tmp/oraos/inner.sh' \
	--skip=cleanup/tmp

echo "→ Chroot-Test bestanden ($work)"
