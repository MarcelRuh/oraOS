#!/usr/bin/env bash
# Erstellt ohne sudo, Loop-Geräte oder Mounts ein Pi-4/5-Abbild.
# Das Original enthält Firmware, beide Kernel und die automatische Vergrößerung.
set -euo pipefail
export PATH="$PATH:/usr/sbin:/sbin" LC_ALL=C
die() { echo "pi-image: $*" >&2; exit 1; }
[[ $# == 2 ]] || die "Aufruf: $0 ARM64.deb AUSGABEORDNER"
[[ $(id -u) != 0 ]] || die "Bitte als normaler Benutzer ausführen."
here=$(cd "$(dirname "$0")" && pwd)
deb=$(realpath "$1")
[[ $(dpkg-deb -f "$deb" Package) == oraos && $(dpkg-deb -f "$deb" Architecture) == arm64 ]] || die "oraOS arm64 benötigt"
version=$(dpkg-deb -f "$deb" Version)
[[ $version =~ ^[0-9][0-9A-Za-z.+~-]*$ ]] || die "Ungültige Version"
mkdir -p "$2"
out=$(realpath "$2")
name="oraos-$version-raspberrypi-arm64.img.xz"
# shellcheck source=scripts/dev/workdir.sh
source "$here/../../scripts/dev/workdir.sh" "$out" .pi-
base='https://downloads.raspberrypi.com/raspios_lite_arm64/images/raspios_lite_arm64-2026-12-24/2026-12-24-raspios-trixie-arm64-lite.img.xz'
hash=32c714792587ada27dc9fb56fce9fe6f5232705d2321635ee6866078427e8e34
if [[ -n ${PI_BASE_XZ:-} ]]; then
	cp --reflink=auto "$PI_BASE_XZ" "$work/base.xz"
else
	/usr/lib/apt/apt-helper download-file "$base" "$work/base.xz" "SHA256:$hash"
fi
cd "$work"
echo "$hash  base.xz" | sha256sum -c -
# Nur für dieses per SHA-256 fixierte Layout. Keine schreibenden Befehle
# auf Blockgeräten und kein Ausführen von Programmen aus dem Image.
xz -dc base.xz >disk.img
sfdisk --json disk.img | python3 -c '
import json,sys
pt=json.load(sys.stdin)["partitiontable"]
if pt["label"]!="dos" or pt["sectorsize"]!=512 or [(p["start"],p["size"],p["type"]) for p in pt["partitions"]] != [(16384,1048576,"c"),(1064960,5029888,"83")]:
    sys.exit("Unexpected Raspberry Pi OS partition layout")
'
for f in bcm2711-rpi-4-b.dtb bcm2712-rpi-5-b.dtb kernel8.img kernel_2712.img initramfs8 initramfs_2712 cmdline.txt config.txt; do
	mdir -i disk.img@@8388608 "::$f" >/dev/null
done
# Die ersten 520 MiB bleiben unverändert, auch die Startpartition.
dd if=disk.img of=root.ext4 bs=1M skip=520 status=none conv=sparse
truncate -s 520M disk.img
cp "$deb" oraos.deb
cp "$here"/{firstboot.sh,oraos-firstboot.service} .
[[ $(tail -n1 "$here/../netinstall/install.sh") == 'main "$@"' ]] || die "Installer geändert"
sed '$d' "$here/../netinstall/install.sh" >provision.sh
sha256sum oraos.deb provision.sh firstboot.sh >SHA256SUMS
dir=/opt/oraos-firstboot
unit=/etc/systemd/system/oraos-firstboot.service
{
	echo "mkdir $dir"
	for f in oraos.deb firstboot.sh provision.sh SHA256SUMS; do
		echo "write $f $dir/$f"
		echo "sif $dir/$f mode 0100644"
	done
	echo "write oraos-firstboot.service $unit"
	echo "sif $unit mode 0100644"
	echo "symlink /etc/systemd/system/multi-user.target.wants/oraos-firstboot.service $unit"
} >commands
debugfs -w -f commands root.ext4 >debug.log
# debugfs kann bei einzelnen Fehlern trotzdem 0 liefern. Alle Inhalte zurücklesen.
for f in oraos.deb firstboot.sh provision.sh SHA256SUMS oraos-firstboot.service; do
	path=$dir/$f
	if [[ $f == oraos-firstboot.service ]]; then path=$unit; fi
	debugfs -R "dump $path check" root.ext4
	cmp "$f" check
	rm check
	debugfs -R "stat $path" root.ext4 | grep -E 'User: +0 +Group: +0 ' >/dev/null
done
debugfs -R "stat /etc/systemd/system/multi-user.target.wants/oraos-firstboot.service" root.ext4 | grep -F "\"$unit\"" >/dev/null
e2fsck -fn root.ext4
# Eine temporäre Datei erst nach erfolgreicher Kompression veröffentlichen.
# Bis zu vier Kerne für die Kompression nutzen und den Speicherbedarf begrenzen.
threads=$(nproc)
if (( threads > 4 )); then threads=4; fi
cat disk.img root.ext4 | xz -T"$threads" -3 -c >"$name"
xz -t "$name"
sha256sum "$name" >"$name.sha256"
mv "$name" "$name.sha256" "$out/"
echo "→ $out/$name"
