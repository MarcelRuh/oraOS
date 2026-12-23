#!/bin/sh
# Bei Docker mit FORWARD DROP nur die passende LAN-Adresse des gerouteten
# Incus-Geräts freigeben. Vorgeschaltete Regeln haben weiter Vorrang.
set -eu
link=$2
case "$link" in
    *[!a-z2-7]*) exit 1 ;;
    vethor?????????) ;;
    *) exit 1 ;;
esac
state=/run/oraos-lxc-lan-"$link"/route
chain() { iptables -w 5 "$@"; }
rules() {
    chain "$1" FORWARD -i "$parent" -o "$link" -d "$addr/32" -m comment --comment oraos-lxc-lan -j ACCEPT
    chain "$1" FORWARD -i "$link" -o "$parent" -s "$addr/32" -m comment --comment oraos-lxc-lan -j ACCEPT
    # Zwei LAN-Container am selben Host erreichen sich direkt.
    chain "$1" FORWARD -i "$link" -o 'vethor+' -s "$addr/32" -d "$lan" -m comment --comment oraos-lxc-lan -j ACCEPT
}
case "$1" in
    start)
        # Der Geräte-Event kommt vor der Route und dem Proxy-ARP-Eintrag.
        for _ in $(seq 1 40); do
            addr=$(ip -4 route show dev "$link" | awk '$1 ~ /^[0-9.]+$/ {print $1; exit}')
            parent=$(ip -4 neigh show proxy | awk -v ip="$addr" '$1==ip && $2=="dev" {print $3; exit}')
            case "$parent" in ''|*[!a-zA-Z0-9_.-]*) sleep 0.25; continue ;; esac
            lan=$(ip -4 -o addr show dev "$parent" scope global | awk '$3=="inet" {print $4; exit}')
            if [ -n "$lan" ]; then
                printf '%s %s %s\n' "$parent" "$addr" "$lan" > "$state"
                # Auch ohne Docker braucht oraos-network den Eintrag für ifup.
                command -v iptables >/dev/null || exit 0
                chain -S DOCKER-USER >/dev/null 2>&1 || exit 0
                chain -S FORWARD | grep -q '^-P FORWARD DROP$' || exit 0
                touch "${state}.rules"
                rules -A
                exit 0
            fi
            sleep 0.25
        done
        echo "Keine passende LAN-Route für $link gefunden." >&2
        exit 1
        ;;
    stop)
        if [ -s "$state" ] && [ -f "${state}.rules" ] && command -v iptables >/dev/null; then
            read -r parent addr lan < "$state"
            set +e
            rules -D
        fi
        ;;
esac
exit 0
