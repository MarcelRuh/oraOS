#!/usr/bin/env bash
# Baut das Debian-Paket „oraos“ aus dem fertig gebauten orad-Binary.
#
#   packaging/deb/build-deb.sh <VERSION> <ORAD-BINARY> <AUSGABEORDNER>
#   (normalerweise über:  make deb VERSION=0.1.0)
#
# Ergebnis im Ausgabeordner:
#   oraos_<VERSION>_<ARCH>.deb   – das Paket
#   SHA256SUMS                  – Prüfsumme (wird neu geschrieben)
#
# Bewusst ohne debhelper: Das Paket ist klein, und so baut es auf jedem
# Debian/Ubuntu (auch im GitHub-Runner) nur mit dpkg-deb.
set -euo pipefail

die() { echo "build-deb: $*" >&2; exit 1; }

[[ $# -eq 3 ]] || die "Aufruf: $0 <VERSION> <ORAD-BINARY> <AUSGABEORDNER>"
version=$1 binary=$2 outdir=$3

# Repo-Wurzel = zwei Ebenen über diesem Skript.
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo=$(cd "$here/../.." && pwd)

# --- Version in eine gültige Debian-Version umwandeln -------------------------
# Tags heißen v1.2.3 → 1.2.3. Ohne Tag liefert `git describe` nur einen
# Commit-Hash (z. B. ee55171-dirty); Debian-Versionen müssen mit einer Ziffer
# beginnen, daher 0.0.0~git… („~“ sortiert vor jeder echten Version).
version=${version#v}
if [[ ! $version =~ ^[0-9] ]]; then
	version="0.0.0~git${version//-/.}"
fi
[[ $version =~ ^[0-9][0-9A-Za-z.+~-]*$ ]] || die "Ungültige Version: $version"

[[ -f $binary ]] || die "orad-Binary fehlt: $binary (zuerst: make binary)"
command -v dpkg-deb >/dev/null || die "dpkg-deb fehlt (sudo apt-get install dpkg)"

# ELF64 Little Endian, e_machine an Offset 18. Auch bei Cross-Builds
# das tatsächliche Ziel prüfen, bevor das Paket beschriftet wird.
[[ $(od -An -tx1 -N6 "$binary" | tr -d '[:space:]') == 7f454c460201 ]] || die "Kein ELF64-Binary"
case $(od -An -tx1 -j18 -N2 "$binary" | tr -d '[:space:]') in
	3e00) arch=amd64 ;;
	b700) arch=arm64 ;;
	*) die "Nicht unterstütztes ELF-Ziel" ;;
esac
[[ ${ARCH:-$arch} == "$arch" ]] || die "Binary passt nicht zur Zielarchitektur $ARCH"

# --- Paketinhalt zusammenstellen ------------------------------------------------
root=$(mktemp -d)
trap 'rm -rf -- "$root"' EXIT
chmod 0755 "$root"   # mktemp legt 0700 an – das Paket-Wurzelverzeichnis muss 0755 sein

install -D -m 0755 "$binary"                             "$root/usr/sbin/orad"
install -D -m 0644 "$repo/packaging/systemd/oraos-data.service" "$root/usr/lib/systemd/system/oraos-data.service"
for unit in orad docker smbd nfs-server incus; do
	install -D -m 0644 "$repo/packaging/systemd/oraos-data.conf" "$root/usr/lib/systemd/system/$unit.service.d/oraos-data.conf"
done
install -D -m 0644 "$repo/packaging/systemd/orad.service" "$root/usr/lib/systemd/system/orad.service"
install -D -m 0644 "$repo/packaging/systemd/oraos-cloud@.service" "$root/usr/lib/systemd/system/oraos-cloud@.service"
install -D -m 0644 "$repo/packaging/systemd/oraos-vm@.service" "$root/usr/lib/systemd/system/oraos-vm@.service"
install -D -m 0755 "$repo/packaging/vm/oraos-vm" "$root/usr/lib/oraos/oraos-vm"
install -D -m 0755 "$repo/packaging/vm/oraos-vm-net" "$root/usr/lib/oraos/oraos-vm-net"
install -D -m 0644 "$repo/packaging/systemd/oraos-terminal.socket" "$root/usr/lib/systemd/system/oraos-terminal.socket"
install -D -m 0644 "$repo/packaging/systemd/oraos-terminal@.service" "$root/usr/lib/systemd/system/oraos-terminal@.service"
install -D -m 0644 "$repo/docs/licenses/backup-gateway.txt" "$root/usr/share/doc/oraos/backup-gateway.txt"
for guide in backup-protection energie-diagnose vm-files; do
    install -D -m 0644 "$repo/docs/$guide.md" "$root/usr/share/doc/oraos/$guide.md"
done
install -D -m 0644 "$repo/docs/licenses/xterm.txt" "$root/usr/share/doc/oraos/xterm.txt"
install -D -m 0644 "$here/orad.default"                  "$root/etc/default/orad"
install -D -m 0644 "$here/copyright"                     "$root/usr/share/doc/oraos/copyright"
install -D -m 0644 "$repo/docs/lxc.md" "$root/usr/share/doc/oraos/lxc.md"
install -D -m 0644 "$repo/README.md"                     "$root/usr/share/doc/oraos/README.md"
install -D -m 0644 "$repo/docs/arm64.md"                 "$root/usr/share/doc/oraos/docs/arm64.md"
install -D -m 0644 "$repo/ARCHITECTURE.md"               "$root/usr/share/doc/oraos/ARCHITECTURE.md"
install -D -m 0644 "$repo/docs/licenses/noVNC.txt"          "$root/usr/share/doc/oraos/noVNC.txt"
# Update über die Weboberfläche (orad lädt und prüft, der Dienst installiert).
install -D -m 0644 "$repo/backend/internal/system/release.pub" "$root/usr/share/oraos/release.pub"
install -D -m 0755 "$repo/packaging/update/oraos-update"         "$root/usr/lib/oraos/oraos-update"
install -D -m 0644 "$repo/packaging/systemd/oraos-update.service" "$root/usr/lib/systemd/system/oraos-update.service"
install -D -m 0755 "$repo/packaging/update/oraos-packages" "$root/usr/lib/oraos/oraos-packages"
install -D -m 0644 "$repo/packaging/systemd/oraos-packages.service" "$root/usr/lib/systemd/system/oraos-packages.service"
install -D -m 0755 "$repo/packaging/network/oraos-network"        "$root/usr/lib/oraos/oraos-network"
install -D -m 0755 "$repo/packaging/network/if-local.sh"         "$root/etc/network/if-up.d/oraos-local"
install -D -m 0755 "$repo/packaging/network/if-local.sh"         "$root/etc/network/if-down.d/oraos-local"
install -D -m 0755 "$repo/packaging/network/ifup-dns.sh"         "$root/etc/network/if-up.d/oraos-dns"
install -D -m 0644 "$repo/packaging/network/dhcpcd-dns.sh"       "$root/usr/lib/dhcpcd/dhcpcd-hooks/21-oraos-dns"
install -D -m 0644 "$repo/packaging/systemd/oraos-network@.service" "$root/usr/lib/systemd/system/oraos-network@.service"
install -D -m 0755 "$repo/packaging/network/lxc-forward.sh" "$root/usr/lib/oraos/lxc-forward"
install -D -m 0755 "$repo/packaging/network/lxc-lan.sh" "$root/usr/lib/oraos/lxc-lan"
install -D -m 0644 "$repo/packaging/systemd/oraos-lxc-lan@.service" "$root/usr/lib/systemd/system/oraos-lxc-lan@.service"
install -D -m 0644 "$repo/packaging/systemd/oraos-lxc-docker.service" "$root/usr/lib/systemd/system/oraos-lxc-docker.service"
install -d -m 0755 "$root/usr/lib/systemd/system/docker.service.wants"
ln -s ../oraos-lxc-docker.service "$root/usr/lib/systemd/system/docker.service.wants/oraos-lxc-docker.service"
install -D -m 0644 "$repo/packaging/network/90-oraos-lxc.rules" "$root/usr/lib/udev/rules.d/90-oraos-lxc.rules"
install -D -m 0644 "$repo/packaging/systemd/oraos-lxc-forward.service" "$root/usr/lib/systemd/system/oraos-lxc-forward.service"
# ZFS-Ereignisse (Plattenfehler, Scrub) an orad melden.
install -D -m 0755 "$repo/packaging/zed/all-oraos.sh"            "$root/etc/zfs/zed.d/all-oraos.sh"
# Samba: macOS-/Time-Machine-Einstellungen (Freigaben erzeugt orad).
install -D -m 0644 "$repo/packaging/samba/oraos-global.conf"     "$root/etc/samba/oraos-global.conf"
# Debian-Sicherheitsupdates automatisch (unattended-upgrades).
install -D -m 0644 "$repo/packaging/apt/21oraos-auto-upgrades"   "$root/etc/apt/apt.conf.d/21oraos-auto-upgrades"
# Weboberfläche im Heimnetz bekannt machen (Avahi/Bonjour).
install -D -m 0644 "$repo/packaging/avahi/oraos.service"         "$root/etc/avahi/services/oraos.service"

# Konsole: nur kritische Kernel-Meldungen über der Anmeldung.
install -D -m 0644 "$repo/packaging/sysctl/90-oraos-console.conf" "$root/usr/lib/sysctl.d/90-oraos-console.conf"
# systemd-ssh-generator (SSH über AF_VSOCK, nur in VMs sinnvoll) abschalten:
# Auf echter Hardware meldet er bei jedem „daemon-reload“ (Docker, Updates)
# „Failed to query local AF_VSOCK CID“ auf der Konsole. Normales ssh bleibt.
install -d -m 0755 "$root/etc/systemd/system-generators"
ln -s /dev/null "$root/etc/systemd/system-generators/systemd-ssh-generator"

install -d -m 0755 "$root/DEBIAN"
for script in postinst prerm postrm; do
	install -m 0755 "$here/$script" "$root/DEBIAN/$script"
done
# Alles unter /etc gehört dem Nutzer: dpkg fragt bei Updates nach (bzw.
# behält bei Updates über die Weboberfläche die eigene Fassung), statt
# Änderungen zu überschreiben.
(cd "$root" && find etc -type f | sort | sed 's|^|/|') >"$root/DEBIAN/conffiles"

# Debian Policy 5.6.20: pro Datei und Link auf volle KiB aufrunden,
# sonst je 1 KiB. So bleibt der Wert unabhängig vom Build-Dateisystem.
installed_size=$(
	cd "$root"
	find . -path ./DEBIAN -prune -o -printf '%y %s\n' |
		awk '$1 == "f" || $1 == "l" { kib += int(($2 + 1023) / 1024); next }
		     { kib++ } END { print kib }'
)
homepage=""
if [[ -n ${ORAOS_REPO:-} ]]; then
	homepage="Homepage: https://github.com/${ORAOS_REPO}"
fi

# Feldreihenfolge wie bei Debian üblich. ZFS und Docker sind nur empfohlen:
# ZFS braucht contrib (zfs-dkms baut das Kernelmodul), und ohne Docker läuft
# alles außer dem App-Store. Der Installer richtet beides ein.
{
	echo "Package: oraos"
	echo "Version: $version"
	echo "Architecture: $arch"
	echo "Maintainer: oraOS-Projekt <dev@oraos.local>"
	echo "Installed-Size: $installed_size"
	echo "Depends: systemd (>= 253), dbus | dbus-system-bus, passwd, udev, iproute2, iputils-arping, util-linux, ca-certificates, openssl, samba, avahi-daemon, smartmontools, qemu-system-x86, ovmf, swtpm, incus-base, uidmap, dnsmasq-base, nftables, apparmor, login, cifs-utils, nfs-common, rclone, hdparm, ethtool, fuse3, cryptsetup-bin, e2fsprogs, rsync, mdadm, apt, python3-apt"
	echo "Recommends: zfsutils-linux, zfs-zed, docker.io, docker-cli, docker-compose, unattended-upgrades, libnss-mdns"
	echo "Section: admin"
	echo "Priority: optional"
	[[ -n $homepage ]] && echo "$homepage"
	echo "Description: oraOS - einfaches Betriebssystem fuer Heimserver und NAS"
	echo " oraOS macht aus einem Debian-13-Rechner einen Heimserver mit ZFS,"
	echo " Netzlaufwerken (Samba), App-Store (Docker) und automatischen Updates."
	echo " Bedient wird alles ueber eine Weboberflaeche im Browser:"
	echo " https://<Rechnername>.local"
	echo " ."
	echo " Testversion: Bitte noch nicht als einzigen Speicherort fuer wichtige"
	echo " Daten verwenden."
} >"$root/DEBIAN/control"

# --- Bauen -------------------------------------------------------------------------
mkdir -p "$outdir"
deb="oraos_${version}_${arch}.deb"
# Reproduzierbare Zeitstempel: Zeit des letzten Commits (falls git vorhanden).
SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git -C "$repo" log -1 --format=%ct 2>/dev/null || date +%s)}
export SOURCE_DATE_EPOCH
dpkg-deb --root-owner-group -Zxz --build "$root" "$outdir/$deb" >/dev/null

(cd "$outdir" && sha256sum "$deb" >SHA256SUMS)
echo "→ $outdir/$deb"
