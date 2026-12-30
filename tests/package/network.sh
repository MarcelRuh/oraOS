#!/bin/bash
# Den echten Umstellungshelfer mit Attrappen in einem leeren Testnetz prüfen.
set -euo pipefail
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export ORAOS_NET_DIR="$tmp" ORAOS_NET_ETC="$tmp/etc" ORAOS_NET_PATH="$tmp/bin"
mkdir -p "$tmp/bin" "$tmp/etc/network"
cat > "$tmp/bin/ifup" <<'STUB'
#!/bin/sh
echo "up $*" >>"$ORAOS_NET_DIR/log"
if [ "$1" = lan2 ] && grep -q broken "$ORAOS_NET_ETC/network/interfaces"; then exit 1; fi
STUB
cat > "$tmp/bin/ifdown" <<'STUB'
#!/bin/sh
echo "down $*" >>"$ORAOS_NET_DIR/log"
STUB
chmod +x "$tmp/bin/"*
run() { sh packaging/network/oraos-network "$@"; }
echo old >"$tmp/etc/network/interfaces"
echo dns >"$tmp/etc/old-dns"
ln -s old-dns "$tmp/etc/resolv.conf"
echo new >"$tmp/interfaces.new"
printf 'lan1\nlan2\n' >"$tmp/iface"
run apply
grep -qx new "$tmp/etc/network/interfaces"
grep -q '^applied ' "$tmp/result"
[ "$(head -n2 "$tmp/log" | grep -c '^down ')" = 2 ]
for nic in lan1 lan2; do
	grep -qx "up $nic" "$tmp/log"
	grep -qx "down --force $nic" "$tmp/log"
done
run rollback
grep -q '^restored ' "$tmp/result"
grep -qx old "$tmp/etc/network/interfaces"
test -L "$tmp/etc/resolv.conf"
echo broken >"$tmp/interfaces.new"
if run apply; then exit 1; fi
grep -q '^failed ' "$tmp/result"
grep -qx old "$tmp/etc/network/interfaces"
for nic in lan1 lan2; do
	[ "$(grep -cx "up $nic" "$tmp/log")" = 4 ]
done
for bad in 'lo' 'lan1' '../lan2' 'lan2 lan3' ''; do
	: >"$tmp/log"
	printf 'lan1\n%s\n' "$bad" >"$tmp/iface"
	if run apply; then exit 1; fi
	test ! -s "$tmp/log"
done

# Falls unprivilegierte Namensräume erlaubt sind, den echten Kernel mit
# zwei isolierten Testkarten prüfen. Niemals auf das Hostnetz ausweichen.
if ! command -v ip >/dev/null || ! unshare -Urnm true 2>/dev/null || [ ! -d /etc/network ]; then
	echo "Kein isoliertes Testnetz verfügbar, Routing-Test übersprungen."
	exit 0
fi
unshare -Urnm bash -seu <<'NS'
mount --make-rprivate /
mount -t tmpfs none /run
mount -t tmpfs none /etc/network
mount -t sysfs sysfs /sys
for nic in lan1 lan2; do
	echo "iface $nic inet static" >>/etc/network/interfaces
	ip link add "$nic" type dummy
	ip link set "$nic" up
done
hook() {
	ADDRFAM=inet MODE="$1" IFACE="$2" IF_ADDRESS="$3" IF_ORAOS_LOCAL="${4:-}" sh packaging/network/if-local.sh
}
before=$(cat /proc/sys/net/ipv4/conf/lan1/arp_ignore)
ip addr add 192.0.2.253/24 dev lan2
hook start lan2 192.0.2.253 192.0.2.0/24
ip addr add 192.0.2.254/24 dev lan1
hook start lan1 192.0.2.254
ip -4 route get 192.0.2.1 | grep -q 'dev lan1'
ip -4 route get 192.0.2.1 from 192.0.2.253 | grep -q 'dev lan2'
for nic in lan1 lan2; do
	test "$(cat /proc/sys/net/ipv4/conf/$nic/arp_ignore)" -ge 1
done
hook stop lan2 192.0.2.253 192.0.2.0/24
test "$(cat /proc/sys/net/ipv4/conf/lan1/arp_ignore)" = "$before"
if ip -4 rule show | grep -q 30500; then exit 1; fi
NS
