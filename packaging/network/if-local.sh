#!/bin/sh
# ifupdown ruft diesen Hook nach ifup und vor ifdown auf. Die zusätzliche
# Adresse antwortet im eigenen Netz über ihre Karte, ohne zweite Default-Route.
set -eu
[ "${ADDRFAM:-}" = inet ] || exit 0
case "${MODE:-}" in start|stop) ;; *) exit 0 ;; esac
case "${IFACE:-}" in ''|lo|[!a-zA-Z0-9]*|*[!a-zA-Z0-9_.-]*) exit 0 ;; esac
dir=/run/oraos-local
[ -n "${IF_ORAOS_LOCAL:-}" ] || [ -d "$dir" ] || exit 0
umask 077
mkdir -p "$dir"
exec 9>"$dir/lock"
flock -w 5 9

# Nur die eigene Regel und Route wieder entfernen, auch nach einem
# abgebrochenen ifup. Keine fremden Tabellen leeren.
state=$dir/local.$IFACE
if [ -s "$state" ]; then
	read -r net addr table <"$state"
	ip -4 rule del pref 30500 from "$addr/32" to "$net" lookup "$table" 2>/dev/null || :
	ip -4 route del table "$table" "$net" dev "$IFACE" src "$addr" 2>/dev/null || :
	rm -f "$state"
fi
if [ "$MODE" = start ] && [ -n "${IF_ORAOS_LOCAL:-}" ]; then
	net=$IF_ORAOS_LOCAL
	addr=${IF_ADDRESS%/*}
	index=$(cat "/sys/class/net/$IFACE/ifindex")
	table=$((100000 + index))
	if [ -n "$(ip -4 route show table "$table" 2>/dev/null)" ] ||
		ip -4 rule show | grep -Eq "lookup $table( |$)"; then
		echo "oraOS: Routing-Tabelle $table ist bereits belegt" >&2
		exit 1
	fi
	ip -4 addr change "$addr/${net#*/}" dev "$IFACE" metric 500
	ip -4 route add table "$table" "$net" dev "$IFACE" src "$addr"
	printf '%s %s %s\n' "$net" "$addr" "$table" >"$state"
	ip -4 rule add pref 30500 from "$addr/32" to "$net" lookup "$table"
fi

# Im selben LAN soll jede Karte nur ihre eigene Adresse per ARP melden.
# Bei beliebiger Startreihenfolge erneut abgleichen. Nur Karten aus der
# interfaces-Datei einbeziehen, keine Bridges von Docker oder Incus.
wanted=""
for file in "$dir"/local.*; do
	[ -s "$file" ] || continue
	read -r net _ <"$file"
	peers=$(ip -4 -o addr show to "$net" scope global | awk '
		NR==FNR {if ($1=="iface" && $3=="inet" && ($4=="static" || $4=="dhcp")) nic[$2]=1; next}
		{sub(/@.*/, "", $2); if (nic[$2] && !seen[$2]++) print $2}
	' /etc/network/interfaces -)
	group=""
	for nic in $peers; do
		[ "$MODE" != stop ] || [ "$nic" != "$IFACE" ] || continue
		group="${group:+$group }$nic"
	done
	case "$group" in *" "*) wanted="$wanted $group" ;; esac
done
conf=/proc/sys/net/ipv4/conf
for nic in $wanted; do
	[ ! -e "$dir/arp.$nic" ] || continue
	ignore=$(cat "$conf/$nic/arp_ignore")
	announce=$(cat "$conf/$nic/arp_announce")
	echo "$ignore $announce" >"$dir/arp.$nic"
	if [ "$ignore" = 0 ]; then echo 1 >"$conf/$nic/arp_ignore"; fi
	if [ "$announce" -lt 2 ]; then echo 2 >"$conf/$nic/arp_announce"; fi
done
for file in "$dir"/arp.*; do
	[ -s "$file" ] || continue
	nic=${file##*/arp.}
	case " $wanted " in *" $nic "*) continue ;; esac
	read -r ignore announce <"$file"
	if [ -d "$conf/$nic" ]; then
		if [ "$ignore" = 0 ] && [ "$(cat "$conf/$nic/arp_ignore")" = 1 ]; then echo 0 >"$conf/$nic/arp_ignore"; fi
		if [ "$(cat "$conf/$nic/arp_announce")" = 2 ]; then echo "$announce" >"$conf/$nic/arp_announce"; fi
	fi
	rm -f "$file"
done
