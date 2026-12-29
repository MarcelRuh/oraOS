#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
#
# oraos-itest.sh – Integrationstest von orad mit echtem OpenZFS in einer
# Wegwerf-VM. Läuft auch ohne KVM (QEMU/TCG, z. B. in LXC-Containern) und
# ohne Cloud-Image: Das Gast-System wird mit mmdebstrap gebaut.
#
#   scripts/vm/oraos-itest.sh image   Gast-Image bauen (einmalig, braucht sudo)
#   scripts/vm/oraos-itest.sh run     Test in frischer VM ausführen
#   scripts/vm/oraos-itest.sh clean   Arbeitsordner löschen
#
# Die VM hat KEINEN Zugriff auf Platten des Hosts: nur eine Overlay-Systemplatte
# (Seriennummer ORA-SYSTEM) und fünf frische Image-Dateien (ORA-DATA-1…5).
# Ergebnis: Exit-Code 0 = bestanden; Protokolle im Arbeitsordner (last-run/).
set -euo pipefail

WORK="${ORAOS_ITEST_DIR:-$HOME/.cache/oraos-itest}"
SUITE="${ORAOS_ITEST_SUITE:-trixie}"
MIRROR="${ORAOS_ITEST_MIRROR:-http://deb.debian.org/debian}"
MEM="${ORAOS_ITEST_MEM:-2048}"
SMP="${ORAOS_ITEST_SMP:-$(nproc)}"
TIMEOUT="${ORAOS_ITEST_TIMEOUT:-50m}"
REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

die() { echo "oraos-itest: $*" >&2; exit 1; }
need() { PATH="$PATH:/usr/sbin:/sbin" command -v "$1" >/dev/null 2>&1 || die "$1 fehlt (${2:-apt install $1})"; }
usage() { sed -n '4,15p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 2; }

# Gast-Skript: läuft beim Booten der VM als oneshot-Dienst.
guest_runner() {
	cat <<'EOF'
#!/bin/sh
# oraos-itest-run – startet den Test von der 9p-Freigabe und schaltet ab.
set -u
# Sofort ausschalten: Das Overlay wird ohnehin verworfen, und ein regulärer
# Poweroff kann an eingehängten Pools/9p hängen bleiben.
off() {
	sync
	echo "ORAOS-ITEST-EXIT: $1" > /dev/console
	echo 1 > /proc/sys/kernel/sysrq
	echo o > /proc/sysrq-trigger
	sleep 30
	exit 0
}
mkdir -p /mnt/host
modprobe 9pnet_virtio 2>/dev/null || true
mount -t 9p -o trans=virtio,version=9p2000.L,msize=262144 host0 /mnt/host || off 98
udevadm settle
modprobe zfs || off 97
rc=0
sh /mnt/host/run.sh > /mnt/host/itest.log 2>&1 || rc=$?
echo "$rc" > /mnt/host/exit-code
off "$rc"
EOF
}

guest_unit() {
	cat <<'EOF'
[Unit]
Description=oraOS Integrationstest
After=local-fs.target systemd-udev-settle.service
Wants=systemd-udev-settle.service

[Service]
Type=oneshot
ExecStart=/usr/local/sbin/oraos-itest-run
StandardOutput=journal+console
StandardError=journal+console
TimeoutStartSec=45min
SuccessAction=poweroff-force
FailureAction=poweroff-force

[Install]
WantedBy=multi-user.target
EOF
}

cmd_image() {
	need mmdebstrap
	need mkfs.ext4 "apt install e2fsprogs"
	need sudo
	mkdir -p "$WORK"
	local root="$WORK/rootfs" img="$WORK/guest.raw"
	[ -e "$img" ] && die "$img existiert schon (erst: $0 clean)"
	sudo rm -rf "$root"
	guest_runner > "$WORK/oraos-itest-run"
	guest_unit > "$WORK/oraos-itest.service"

	echo "==> Gast-System bauen ($SUITE, mit zfs-dkms – dauert)"
	sudo mmdebstrap --variant=apt --components=main,contrib \
		--include=systemd-sysv,udev,kmod,initramfs-tools,linux-image-amd64,linux-headers-amd64,zfs-dkms,zfsutils-linux,smartmontools,util-linux,e2fsprogs \
		--essential-hook='mkdir -p "$1/etc/dpkg/dpkg.cfg.d" && printf "path-exclude=/usr/share/doc/*\npath-exclude=/usr/share/man/*\npath-exclude=/usr/share/locale/*\n" > "$1/etc/dpkg/dpkg.cfg.d/oraos-itest"' \
		--customize-hook='set -e
			kver=$(ls "$1/lib/modules" | sort -V | tail -n1)
			if ! find "$1/lib/modules/$kver" -name "zfs.ko*" | grep -q .; then
				zver=$(ls "$1/usr/src" | sed -n "s/^zfs-//p" | sort -V | tail -n1)
				chroot "$1" dkms install -m zfs -v "$zver" -k "$kver"
			fi
			find "$1/lib/modules/$kver" -name "zfs.ko*" | grep -q . || { echo "zfs.ko fehlt" >&2; exit 1; }
			chroot "$1" update-initramfs -u -k "$kver"
			rm -rf "$1"/var/lib/dkms/zfs/*/build "$1"/var/cache/apt/archives/*.deb
			echo oraos-itest > "$1/etc/hostname"
			echo "/dev/vda / ext4 errors=remount-ro 0 1" > "$1/etc/fstab"' \
		--customize-hook="copy-in $WORK/oraos-itest-run /usr/local/sbin" \
		--customize-hook="copy-in $WORK/oraos-itest.service /etc/systemd/system" \
		--customize-hook='chmod 0755 "$1/usr/local/sbin/oraos-itest-run"
			chown root:root "$1/usr/local/sbin/oraos-itest-run" "$1/etc/systemd/system/oraos-itest.service"
			chroot "$1" systemctl enable oraos-itest.service
			chroot "$1" systemctl mask getty@tty1.service serial-getty@ttyS0.service apt-daily.timer apt-daily-upgrade.timer zfs-zed.service' \
		"$SUITE" "$root" "$MIRROR"

	echo "==> Kernel und initrd übernehmen"
	local kver
	kver=$(sudo ls "$root/lib/modules" | sort -V | tail -n1)
	sudo cp "$root/boot/vmlinuz-$kver" "$WORK/vmlinuz"
	sudo cp "$root/boot/initrd.img-$kver" "$WORK/initrd"
	echo "$kver" > "$WORK/kernel-version"

	echo "==> Systemplatte erzeugen"
	truncate -s 6G "$img"
	sudo mkfs.ext4 -q -L oraos-itest -d "$root" "$img"
	sudo chown "$(id -u):$(id -g)" "$img" "$WORK/vmlinuz" "$WORK/initrd"
	sudo rm -rf "$root"
	echo "Fertig: $img (Kernel $kver)"
}

# Gast-Skript und -Dienst aus diesem Skript ins Image übernehmen – per
# debugfs direkt im ext4-Abbild, ohne Neubau und ohne Einhängen.
sync_guest_files() (
	local dbg tmp
	dbg=$(PATH="$PATH:/usr/sbin:/sbin" command -v debugfs) || die "debugfs fehlt – apt install e2fsprogs"
	tmp=$(mktemp -d)
	trap 'rm -rf -- "$tmp"' EXIT
	guest_runner > "$tmp/run"
	guest_unit > "$tmp/unit"
	"$dbg" -w -f - "$WORK/guest.raw" > /dev/null 2>&1 <<EOF
rm /usr/local/sbin/oraos-itest-run
write $tmp/run /usr/local/sbin/oraos-itest-run
sif /usr/local/sbin/oraos-itest-run mode 0100755
sif /usr/local/sbin/oraos-itest-run uid 0
sif /usr/local/sbin/oraos-itest-run gid 0
rm /etc/systemd/system/oraos-itest.service
write $tmp/unit /etc/systemd/system/oraos-itest.service
sif /etc/systemd/system/oraos-itest.service mode 0100644
sif /etc/systemd/system/oraos-itest.service uid 0
sif /etc/systemd/system/oraos-itest.service gid 0
EOF
	if ! "$dbg" -R "cat /usr/local/sbin/oraos-itest-run" "$WORK/guest.raw" 2> /dev/null | cmp -s - "$tmp/run" ||
		! "$dbg" -R "cat /etc/systemd/system/oraos-itest.service" "$WORK/guest.raw" 2> /dev/null | cmp -s - "$tmp/unit"; then
		die "Gast-Image ließ sich nicht aktualisieren"
	fi
)

cmd_run() {
	need qemu-system-x86_64 "apt install qemu-system-x86"
	need qemu-img "apt install qemu-utils"
	need go "Go ≥ 1.24.4"
	[ -f "$WORK/guest.raw" ] || die "kein Gast-Image – erst: $0 image"

	local run="$WORK/last-run"
	rm -rf "$run"
	mkdir -p "$run/share"
	# shellcheck source=scripts/dev/test-process.sh
	source "$REPO/scripts/dev/test-process.sh"
	trap 'stop_test_process; rm -f -- "$WORK/last-run/"{system,data[1-5]}.qcow2 "$WORK/last-run/share/"{itest.test,orad}' EXIT

	echo "==> Test und orad bauen (statisch)"
	(cd "$REPO/backend" &&
		CGO_ENABLED=0 go test -c -tags integration -o "$run/share/itest.test" ./internal/itest &&
		CGO_ENABLED=0 go build -trimpath -o "$run/share/orad" ./cmd/orad)
	cat > "$run/share/run.sh" <<'EOF'
#!/bin/sh
set -eu
echo "Gast: $(uname -r), $(zfs version 2>&1 | head -n1)"
lsblk -o NAME,SIZE,SERIAL,TYPE
ls -l /dev/disk/by-id/
cd /tmp
ORAOS_INTEGRATION=1 ORAOS_ITEST_ORAD=/mnt/host/orad \
	/mnt/host/itest.test -test.v -test.timeout 40m
EOF

	echo "==> Gast-Skript ins Image übernehmen"
	sync_guest_files

	echo "==> Platten anlegen"
	qemu-img create -q -f qcow2 -b "$WORK/guest.raw" -F raw "$run/system.qcow2"
	local i size args=()
	for i in 1 2 3 4 5; do
		size=2G
		[ "$i" = 5 ] && size=3G
		qemu-img create -q -f qcow2 "$run/data$i.qcow2" "$size"
		args+=(-drive "if=none,id=d$i,file=$run/data$i.qcow2,format=qcow2,cache=unsafe"
			-device "scsi-hd,bus=scsi0.0,drive=d$i,serial=ORA-DATA-$i")
	done

	local accel="tcg,thread=multi" cpu="max"
	if [ -w /dev/kvm ] && [ "${ORAOS_ACCEL:-}" != tcg ]; then
		accel=kvm cpu=host
	fi
	echo "==> VM starten (accel=${accel%%,*}, $SMP CPUs, $MEM MiB, Zeitlimit $TIMEOUT)"
	local qrc=0
	start_test_process "$TIMEOUT" qemu-system-x86_64 \
		-machine q35 -accel "$accel" -cpu "$cpu" -smp "$SMP" -m "$MEM" \
		-display none -monitor none -serial "file:$run/console.log" \
		-nic none -no-reboot \
		-kernel "$WORK/vmlinuz" -initrd "$WORK/initrd" \
		-append "root=/dev/vda rw console=ttyS0 panic=1 net.ifnames=0 systemd.show_status=0" \
		-drive "if=none,id=sys,file=$run/system.qcow2,format=qcow2,cache=unsafe" \
		-device virtio-blk-pci,drive=sys,serial=ORA-SYSTEM \
		-device virtio-scsi-pci,id=scsi0 "${args[@]}" \
		-fsdev "local,id=fs0,path=$run/share,security_model=none" \
		-device virtio-9p-pci,fsdev=fs0,mount_tag=host0
	wait_test_process || qrc=$?

	cp -f "$run/share/itest.log" "$run/itest.log" 2>/dev/null || true
	if [ "$qrc" = 124 ]; then
		tail -n 30 "$run/console.log" >&2 || true
		die "Zeitlimit überschritten (Protokolle: $run)"
	fi
	[ -f "$run/share/exit-code" ] || { tail -n 40 "$run/console.log" >&2; die "VM lieferte kein Ergebnis (QEMU $qrc, Protokolle: $run)"; }
	local rc
	rc=$(cat "$run/share/exit-code")
	grep -E '^(=== RUN|--- (PASS|FAIL|SKIP)|PASS|FAIL|ok|    vm_test)' "$run/itest.log" | tail -n 60 || true
	if [ "$rc" = 0 ]; then
		echo "==> BESTANDEN (Protokolle: $run)"
	else
		echo "==> FEHLGESCHLAGEN, Exit-Code $rc (Protokolle: $run)" >&2
	fi
	return "$rc"
}

cmd_clean() {
	[ -d "$WORK" ] || exit 0
	sudo rm -rf "$WORK/rootfs"
	rm -rf "$WORK"
}

exec 9>"${TMPDIR:-/tmp}/oraos-itest.lock"
flock -n 9 || die "läuft schon"
case "${1:-}" in
image) cmd_image ;;
run) cmd_run ;;
clean) cmd_clean ;;
*) usage ;;
esac
