#!/bin/bash
# Läuft aus dem Paketbestand des geprüften Abbilds.
set -euo pipefail
cd /opt/oraos-firstboot
sha256sum --check --strict SHA256SUMS
# shellcheck source=/dev/null
source ./provision.sh
arch=
check_system
[[ $arch == arm64 ]] || die "Dieses Abbild braucht arm64."
deb=$PWD/oraos.deb
[[ $(dpkg-deb -f "$deb" Package) == oraos && $(dpkg-deb -f "$deb" Architecture) == "$arch" ]] || die "Falsches Paket"
# Kein Downgrade, auch nach unterbrochener Ersteinrichtung.
if installed=$(dpkg-query -W -f='${Version}' oraos 2>/dev/null) && [[ -n $installed ]]; then
	dpkg --compare-versions "$installed" le "$(dpkg-deb -f "$deb" Version)" || die "Eine neuere Version ist installiert."
fi
export ORAOS_FIRSTBOOT=1
provision "$deb"
modprobe zfs || die "ZFS nicht verfügbar. Kernel und DKMS-Protokoll prüfen."
health || die "oraOS noch nicht erreichbar."
install -d -m 0700 /var/lib/oraos-firstboot
touch /var/lib/oraos-firstboot/done
