#!/usr/bin/env bash
set -euo pipefail
umask 077

die() { printf 'Fehler: %s\n' "$*" >&2; exit 1; }
need() { command -v "$1" >/dev/null || die "Es fehlt $1 (Debian-Paket $2)."; }
usage() {
    cat <<'HELP'
oraos-testvm.sh create | start | stop | status | ssh [Befehl …]
                fail-disk N | replace-disk N | reset-disks | destroy [--yes]
N ist der Datenplatz 1 bis 5. reset-disks verwirft alle fünf Datenplatten.
ORAOS_VM_DIR: eigener VM-Ordner. ORAOS_CPUS / ORAOS_RAM_MB: Standard 2 / 4096.
ORAOS_DATA_SIZES: fünf Größen, Standard "10G 10G 10G 10G 20G" (bei create).
HELP
}

action=${1:-help}
if (($#)); then shift; fi
case $action in
    help|-h|--help) usage; exit ;;
    fail-disk|replace-disk) [[ $# == 1 && $1 =~ ^[1-5]$ ]] || die 'Datenplatz 1 bis 5 angeben.' ;;
    destroy) [[ $# == 0 || ( $# == 1 && $1 == --yes ) ]] || die 'Erlaubt: destroy [--yes].' ;;
    ssh) ;;
    create|start|stop|status|reset-disks) (($# == 0)) || die 'Zu viele Argumente.' ;;
    *) usage >&2; exit 2 ;;
esac
need flock util-linux
dir=$(realpath -m -- "${ORAOS_VM_DIR:-$HOME/.local/share/oraos-vm}")
[[ $dir != / && $dir != "$(realpath -- "$HOME")" && $dir != *','* && $dir != *$'\n'* ]] ||
    die 'Eigenen VM-Unterordner ohne Komma oder Zeilenumbruch verwenden.'
if [[ $action == create ]]; then
    need qemu-img qemu-utils
    need curl curl
    need sha512sum coreutils
    seedtool=
    for tool in cloud-localds xorriso genisoimage; do
        if command -v "$tool" >/dev/null; then seedtool=$tool; break; fi
    done
    [[ -n $seedtool ]] || die 'cloud-image-utils, xorriso oder genisoimage installieren.'
    read -ra sizes <<<"${ORAOS_DATA_SIZES:-10G 10G 10G 10G 20G}"
    [[ ${#sizes[@]} == 5 ]] || die 'Genau fünf Datenplattengrößen angeben.'
    for size in "${sizes[@]}"; do [[ $size =~ ^[1-9][0-9]*[MGT]$ ]] || die "Ungültige Größe $size."; done
    mkdir -p -- "$(dirname -- "$dir")"
    mkdir -m 700 -- "$dir" || die 'create benötigt einen neuen VM-Ordner.'
elif [[ ! -d $dir && $action == status ]]; then
    echo 'VM nicht angelegt.'; exit
fi
cd -- "$dir" || die 'VM-Ordner fehlt.'
# Sperre auf dem Verzeichnis-Inode: keine getrennte, löschbare Sperrdatei.
exec 9<.
flock -n 9 || die 'Ein anderer VM-Befehl läuft.'
if [[ $action == create ]]; then
    cat /proc/sys/kernel/random/uuid >.oraos-testvm
fi
[[ -O .oraos-testvm && -f .oraos-testvm && ! -L .oraos-testvm ]] || die 'VM-Kennung fehlt.'
uuid=$(<.oraos-testvm)
[[ $uuid =~ ^[[:xdigit:]]{8}(-[[:xdigit:]]{4}){3}-[[:xdigit:]]{12}$ ]] || die 'Ungültige VM-Kennung.'

seed() {
    local key kind data
    printf 'instance-id: %s\nlocal-hostname: oraos\n' "$uuid" >meta-data
    cat >user-data <<'USER'
#cloud-config
hostname: oraos
manage_etc_hosts: true
users:
  - name: ora
    shell: /bin/bash
    groups: [sudo]
    sudo: ["ALL=(ALL) NOPASSWD:ALL"]
USER
    for key in "$HOME/.ssh/id_ed25519.pub" "$HOME/.ssh/id_rsa.pub"; do
        [[ -r $key ]] || continue
        read -r kind data _ <"$key"
        [[ $kind =~ ^(ssh-ed25519|ssh-rsa)$ && $data =~ ^[A-Za-z0-9+/]+=*$ ]] || die "Ungültiger SSH-Schlüssel in $key."
        printf '    ssh_authorized_keys:\n      - %s %s\nssh_pwauth: false\n' "$kind" "$data" >>user-data
        break
    done
    if ! grep -q '^ssh_pwauth:' user-data; then
        cat >>user-data <<'PASS'
    lock_passwd: false
ssh_pwauth: true
chpasswd:
  expire: false
  users:
    - {name: ora, password: oraos, type: text}
PASS
        echo 'Ohne SSH-Schlüssel gilt das Testpasswort oraos für ora. Nach der Anmeldung mit passwd ändern.'
    fi
    case $seedtool in
        cloud-localds) cloud-localds seed.img user-data meta-data ;;
        xorriso) xorriso -as mkisofs -quiet -output seed.img -volid cidata -joliet -rock user-data meta-data ;;
        genisoimage) genisoimage -quiet -output seed.img -volid cidata -joliet -rock user-data meta-data ;;
    esac
}

create() {
    local url image digest i
    url=https://cloud.debian.org/images/cloud/trixie/latest
    image=debian-13-generic-amd64.qcow2
    local -a fetch=(curl --fail --location --proto '=https' --proto-redir '=https' --retry 3 --show-error --silent)
    "${fetch[@]}" "$url/SHA512SUMS" -o SHA512SUMS
    # Einige Manifeste nennen den datierten Build hinter dem latest-Link.
    digest=$(awk '{n=$2; sub(/^\*/,"",n); sub(/^\.\//,"",n);
        if(n=="debian-13-generic-amd64.qcow2") exact=$1;
        else if(n ~ /^debian-13-generic-amd64-[0-9]+-[0-9]+\.qcow2$/) {build=$1; count++}}
        END {if(exact) print exact; else if(count==1) print build}' SHA512SUMS)
    [[ $digest =~ ^[[:xdigit:]]{128}$ ]] || die "Kein eindeutiger SHA512-Eintrag für $image."
    "${fetch[@]}" "$url/$image" -o "$image"
    printf '%s  %s\n' "$digest" "$image" | sha512sum --check --strict
    chmod 400 "$image"
    qemu-img create -q -f qcow2 -F qcow2 -b "$image" system.qcow2
    qemu-img resize -q system.qcow2 20G
    for i in {1..5}; do
        qemu-img create -q -f qcow2 "data-$i-0.qcow2" "${sizes[i-1]}"
        printf '%s 0 on\n' "${sizes[i-1]}" >>disks.new
    done
    seed
    mv disks.new disks
    echo "VM angelegt in $dir."
}

# Jede Zeile beschreibt einen festen SCSI-Platz: Kapazität, Generation, Anschluss.
load_disks() {
    [[ -f disks ]] || die 'Anlage unvollständig. Mit destroy entfernen und erneut anlegen.'
    local i=1 size rev state extra
    while read -r size rev state extra; do
        [[ $size =~ ^[1-9][0-9]*[MGT]$ && $rev =~ ^(0|[1-9][0-9]*)$ &&
           $state =~ ^(on|off)$ && -z $extra ]] || die 'Ungültige Plattenliste.'
        sizes[i]=$size; revisions[i]=$rev; states[i]=$state
        ((i+=1))
    done <disks
    [[ $i == 6 ]] || die 'Fünf Datenplätze erwartet.'
}
save_disks() {
    local i
    for i in {1..5}; do printf '%s %s %s\n' "${sizes[i]}" "${revisions[i]}" "${states[i]}"; done >disks.new
    mv -f disks.new disks
}
serial() {
    printf 'ORA-DATA-%s' "$1"
    if (( $2 > 0 )); then printf -- '-R%s' "$2"; fi
}
running() {
    local p
    if [[ -s qemu.pid ]]; then
        read -r p <qemu.pid
        if [[ $p =~ ^[1-9][0-9]*$ && -r /proc/$p/cmdline ]] &&
           grep -Fzxq -- "$uuid" "/proc/$p/cmdline"; then return 0; fi
    fi
    # Bei widersprüchlichem Zustand nie Platten verändern.
    if [[ -S qmp.sock ]] && ss -xlH | grep -F -- "$dir/qmp.sock" >/dev/null; then
        die 'QMP aktiv, PID nicht zuordenbar.'
    fi
    return 1
}
start_vm() {
    need qemu-system-x86_64 qemu-system-x86
    [[ -r /dev/kvm && -w /dev/kvm ]] || die 'KVM fehlt oder Zugriff verweigert. Virtualisierung und Gruppe kvm prüfen.'
    [[ ${ORAOS_CPUS:-2} =~ ^[1-9][0-9]*$ && ${ORAOS_RAM_MB:-4096} =~ ^[1-9][0-9]*$ ]] || die 'CPU und RAM müssen positive ganze Zahlen sein.'
    local -a args=()
    local i r code vars suffix
    for suffix in _4M ''; do
        code=/usr/share/OVMF/OVMF_CODE$suffix.fd
        vars=/usr/share/OVMF/OVMF_VARS$suffix.fd
        if [[ -r $code && -r $vars ]]; then
            [[ -f "nvram$suffix.fd" ]] || cp -- "$vars" "nvram$suffix.fd"
            args+=(-drive "if=pflash,unit=0,format=raw,readonly=on,file=$code"
                   -drive "if=pflash,unit=1,format=raw,file=$dir/nvram$suffix.fd")
            break
        fi
    done
    for i in {1..5}; do
        [[ ${states[i]} == on ]] || continue
        r=${revisions[i]}
        args+=(-blockdev "driver=qcow2,node-name=node$i,file.driver=file,file.filename=$dir/data-$i-$r.qcow2"
               -device "scsi-hd,bus=scsi0.0,scsi-id=$i,lun=0,drive=node$i,id=disk$i,serial=$(serial "$i" "$r")")
    done
    qemu-system-x86_64 -machine q35,accel=kvm -cpu host -smp "${ORAOS_CPUS:-2}" -m "${ORAOS_RAM_MB:-4096}" \
        -uuid "$uuid" -display none -daemonize -pidfile "$dir/qemu.pid" -monitor none \
        -qmp "unix:$dir/qmp.sock,server=on,wait=off" -serial "file:$dir/console.log" \
        -drive "if=none,id=os,format=qcow2,file=$dir/system.qcow2" -device virtio-blk-pci,drive=os,bootindex=1,serial=ORA-SYSTEM \
        -drive "if=none,id=seed,format=raw,readonly=on,file=$dir/seed.img" \
        -device virtio-scsi-pci,id=scsi0 -device scsi-cd,bus=scsi0.0,scsi-id=6,drive=seed \
        -netdev user,id=net0,hostfwd=tcp:127.0.0.1:2222-:22,hostfwd=tcp:127.0.0.1:8080-:80,hostfwd=tcp:127.0.0.1:8443-:443 \
        -device virtio-net-pci,netdev=net0 "${args[@]}" 9<&-
    echo 'VM gestartet. SSH wird nach Abschluss von cloud-init erreichbar.'
}

# QMP antwortet und sendet Ereignisse auf derselben Verbindung. Beim Wiederholen
# eines unterbrochenen Hot-Plug-Vorgangs den tatsächlichen Gerätezustand abfragen.
qmp() {
    # -I: Python lädt keine Module aus dem aktuellen Ordner (VM-Ordner) oder der Umgebung.
    python3 -I - "$@" <<'PY'
import json
import os
import socket
import sys
import time

def run():
    with socket.socket(socket.AF_UNIX) as sock:
        sock.settimeout(8)
        sock.connect("qmp.sock")
        with sock.makefile("rb") as stream:
            def receive():
                line = stream.readline()
                if not line:
                    raise RuntimeError("Verbindung geschlossen")
                return json.loads(line)

            def command(name, **args):
                msg = {"execute": name, "arguments": args}
                sock.sendall(json.dumps(msg).encode() + b"\n")
                while True:
                    reply = receive()
                    if "error" in reply:
                        raise RuntimeError(reply["error"]["desc"])
                    if "return" in reply:
                        return reply["return"]

            if "QMP" not in receive():
                raise RuntimeError("QMP-Begrüßung fehlt")
            command("qmp_capabilities")
            action = sys.argv[1]
            if action in ("system_powerdown", "quit"):
                command(action)
                return
            slot, rev, serial = sys.argv[2:]
            device, node = "disk" + slot, "node" + slot
            def attached():
                return any(obj["name"] == device for obj in
                           command("qom-list", path="/machine/peripheral"))
            def backend():
                return next((b for b in command("query-named-block-nodes")
                             if b["node-name"] == node), None)
            if action == "fail":
                if attached():
                    command("device_del", id=device)
                    deadline = time.monotonic() + 10
                    while attached():
                        if time.monotonic() >= deadline:
                            raise RuntimeError("Gerät noch angeschlossen")
                        time.sleep(0.1)
                if backend():
                    command("blockdev-del", **{"node-name": node})
            else:
                filename = os.path.abspath(f"data-{slot}-{rev}.qcow2")
                current = backend()
                if current and current["image"]["filename"] != filename:
                    raise RuntimeError("Falsches Medium am Datenplatz")
                if not current:
                    command("blockdev-add", driver="qcow2", **{"node-name": node},
                            file={"driver": "file", "filename": filename})
                if not attached():
                    command("device_add", driver="scsi-hd", drive=node, id=device,
                            bus="scsi0.0", lun=0, serial=serial, **{"scsi-id": int(slot)})

try:
    run()
except (OSError, RuntimeError, ValueError) as error:
    sys.exit(f"QMP-Fehler: {error}")
PY
}

if [[ $action == create ]]; then create; exit; fi
need ss iproute2
case $action in
    status) if running; then echo 'VM läuft.'; else echo 'VM gestoppt.'; fi ;;
    start) running && die 'VM läuft bereits.'; load_disks; start_vm ;;
    stop)
        running || { echo 'VM bereits gestoppt.'; exit; }
        need python3 python3
        qmp system_powerdown || echo 'ACPI-Anforderung fehlgeschlagen.' >&2
        for ((i=0;i<60;i++)); do running || { echo 'VM gestoppt.'; exit; }; sleep 1; done
        echo 'Zeitüberschreitung. VM wird hart abgeschaltet.' >&2
        qmp quit || true
        for ((i=0;i<5;i++)); do running || exit 0; sleep 1; done
        if running; then kill -KILL "$(<qemu.pid)"; fi
        for ((i=0;i<5;i++)); do running || exit 0; sleep 1; done
        die 'VM-Prozess läuft weiterhin.' ;;
    ssh)
        need ssh openssh-client
        running || die 'VM ist gestoppt.'
        exec ssh -p 2222 -o "UserKnownHostsFile=\"$dir/known_hosts\"" -o StrictHostKeyChecking=accept-new ora@127.0.0.1 "$@" 9<&- ;;
    fail-disk|replace-disk)
        running || die 'Hot-Plug benötigt eine laufende VM.'
        need python3 python3
        load_disks
        n=$1; r=${revisions[n]}
        if [[ $action == fail-disk ]]; then
            [[ ${states[n]} == on ]] || die 'Platte ist bereits abgezogen.'
            qmp fail "$n" "$r" "$(serial "$n" "$r")"
            states[n]=off
        else
            [[ ${states[n]} == off ]] || die 'Zuerst fail-disk für diesen Platz ausführen.'
            need qemu-img qemu-utils
            ((r+=1))
            if [[ ! -f data-$n-$r.qcow2 ]]; then
                qemu-img create -q -f qcow2 "data-$n-$r.new" "${sizes[n]}"
                mv "data-$n-$r.new" "data-$n-$r.qcow2"
            fi
            qmp replace "$n" "$r" "$(serial "$n" "$r")"
            revisions[n]=$r; states[n]=on
        fi
        save_disks
        echo "Datenplatz $n: ${states[n]}, Seriennummer $(serial "$n" "$r")." ;;
    reset-disks)
        running && die 'VM zuerst stoppen.'
        need qemu-img qemu-utils
        load_disks
        for n in {1..5}; do
            r=$((revisions[n]+1))
            while [[ -e data-$n-$r.qcow2 ]]; do ((r+=1)); done
            qemu-img create -q -f qcow2 "data-$n-$r.qcow2" "${sizes[n]}"
            revisions[n]=$r; states[n]=on
        done
        save_disks
        for n in {1..5}; do
            for file in data-"$n"-*.qcow2; do
                [[ $file == "data-$n-${revisions[n]}.qcow2" ]] || rm -- "$file"
            done
        done
        echo 'Fünf leere Datenplatten bereit.' ;;
    destroy)
        running && die 'VM zuerst stoppen.'
        if [[ ${1:-} != --yes ]]; then
            read -rp "VM-Ordner $dir endgültig löschen? Zum Bestätigen ja eingeben: " answer
            [[ $answer == ja ]] || die 'Abgebrochen.'
        fi
        [[ $dir -ef . && ! -L $dir ]] || die 'VM-Ordner hat sich geändert.'
        cd /
        rm -r --one-file-system -- "$dir"
        echo 'VM-Ordner gelöscht.' ;;
esac
