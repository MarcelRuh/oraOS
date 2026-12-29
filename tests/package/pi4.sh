#!/usr/bin/env bash
# Testet den originalen Pi-4-Kernel, Device Tree und Dienst aus dem fertigen
# Abbild direkt in QEMU. Der Test überspringt Firmware und Firstboot.
set -euo pipefail
export LC_ALL=C PATH="$PATH:/usr/sbin:/sbin"
die() { echo "test-pi4: $*" >&2; exit 1; }
[[ $# == 1 && -r $1 ]] || die "Pfad zum lokal gebauten .img.xz fehlt"
[[ $(id -u) != 0 ]] || die "Bitte als normaler Benutzer ausführen."
image=$(realpath "$1")
busybox=$(realpath "${BUSYBOX_ARM64:?Pfad zu busybox-static für arm64 angeben}")
file "$busybox" | grep -E 'ARM aarch64.*statically linked' >/dev/null || die "busybox-static für arm64 benötigt"
qemu-system-aarch64 -machine help | grep -E '^raspi4b ' >/dev/null || die "QEMU mit raspi4b benötigt"
# shellcheck source=scripts/dev/test-process.sh
source "$(dirname "${BASH_SOURCE[0]}")/../../scripts/dev/test-process.sh"
work=$(mktemp -d)
trap 'stop_test_process; rm -rf -- "$work"' EXIT
cd "$work"
# Derselbe festgelegte Partitionsaufbau wie in build-image.sh. Kein Mount.
xz -dc "$image" | {
	dd iflag=fullblock bs=1M count=520 status=none of=boot
	dd bs=1M status=none conv=sparse of=root.ext4
}
for f in bcm2711-rpi-4-b.dtb kernel8.img; do mcopy -i boot@@8388608 "::$f" .; done
gzip -dc kernel8.img > Image
debugfs -R 'dump /opt/oraos-firstboot/oraos.deb oraos.deb' root.ext4
[[ $(dpkg-deb -f oraos.deb Architecture) == arm64 ]] || die "Falsche Paketarchitektur"
dpkg-deb -x oraos.deb pkg
mkdir -p rd/{bin,dev,sys,proc,tmp,etc,run}
cp "$busybox" rd/bin/busybox
cp pkg/usr/sbin/orad rd/bin/
cat > rd/init <<'EOF'
#!/bin/busybox sh
export PATH=/bin
/bin/busybox --install -s /bin
mount -t devtmpfs devtmpfs /dev
mount -t proc proc /proc
mount -t sysfs sysfs /sys
# Der Pi kann in QEMU ohne primäre Konsole starten.
exec >/dev/kmsg 2>&1
uname -a
cat /proc/device-tree/model
ip link set lo up
orad -version
orad -dev -listen 127.0.0.1:8000 -tls=false -redirect= -data-dir /tmp/data >/tmp/log 2>&1 &
pid=$!
for i in $(seq 1 36); do
	if wget -T 2 -O /tmp/health http://127.0.0.1:8000/api/v1/health 2>/dev/null && grep -q '"status":"ok"' /tmp/health; then
		echo ORAOS-PI4-OK
		break
	fi
	kill -0 "$pid" || break
	sleep 1
done
poweroff -f
EOF
(cd rd && chmod +x init && find . | cpio -o -H newc --quiet | gzip -1 > ../initrd)
start_test_process 180 qemu-system-aarch64 -machine raspi4b -display none -serial stdio \
	-net none -no-reboot -dtb bcm2711-rpi-4-b.dtb -kernel Image -initrd initrd \
	-append 'earlycon=pl011,mmio32,0xfe201000 console=ttyAMA0,115200 rdinit=/init panic=1 loglevel=8 keep_bootcon' \
	>console.log
wait_test_process || { tail -30 console.log; die "QEMU-Fehler"; }
grep -aE 'Machine model:|Linux version |orad [0-9]|ORAOS-PI4-OK' console.log
grep -aq 'ORAOS-PI4-OK' console.log || { tail -30 console.log; die "Dienst antwortet nicht"; }
