#!/bin/sh
# Docker kann selbst die Standardregel für weitergeleitete Pakete auf DROP
# setzen. Nur die oraOS-Brücke zum Standard-Uplink zulassen. Bestehende
# Regeln, insbesondere DOCKER-USER und explizite Sperren, bleiben davor.
set -eu
command -v iptables >/dev/null || exit 0
chain() { iptables -w 5 "$@"; }
rules() {
    chain "$1" FORWARD -i oraosbr0 -s 10.77.70.0/24 -o "$uplink" -m comment --comment oraos-lxc -j ACCEPT
    chain "$1" FORWARD -o oraosbr0 -d 10.77.70.0/24 -i "$uplink" -m conntrack --ctstate ESTABLISHED,RELATED -m comment --comment oraos-lxc -j ACCEPT
}
state=/run/oraos-lxc-forward/uplink
case "$1" in
    start)
        chain -S DOCKER-USER >/dev/null 2>&1 || exit 0
        chain -S FORWARD | grep -q '^-P FORWARD DROP$' || exit 0
        for _ in $(seq 1 30); do
            if [ -d /var/lib/incus/networks/oraosbr0 ] &&
               ip -4 -o address show dev oraosbr0 | grep -q ' inet 10\.77\.70\.1/24 '; then
                uplink=$(ip -4 route show default | awk '$1=="default" { for(i=2;i<NF;i++) if($i=="dev") {print $(i+1); exit} }')
                case "$uplink" in ''|oraosbr0|docker*|br-*|*+*) exit 0 ;; esac
                printf '%s\n' "$uplink" > "$state"
                rules -A
                exit 0
            fi
            sleep 0.5
        done
        ;;
    stop)
        if [ -s "$state" ]; then
            read -r uplink < "$state"
            set +e
            rules -D
        fi
        ;;
esac
exit 0
