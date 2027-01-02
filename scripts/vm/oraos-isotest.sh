#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
#
# oraos-isotest.sh – Ende-zu-Ende-Test der Installations-ISO in QEMU.
#
#   scripts/vm/oraos-isotest.sh ISO [ARBEITSORDNER]
#
# 1. Startet die ISO mit dem oraOS-Installer (oraos.install, fester Zugangscode)
#    und einer leeren 12-GiB-Zielplatte (virtio, Seriennummer ORATEST1).
# 2. Installiert oraOS über die Installer-API wie die Weboberfläche aus der
#    Ferne: Anmelden, Platten lesen, Installation starten, Fortschritt verfolgen.
# 3. Startet die fertige Platte ohne ISO – mit BIOS und, wenn OVMF vorhanden
#    ist, auch mit UEFI – und prüft den direkten Web-Login als erster Admin.
#
# Läuft mit KVM oder (langsamer) mit QEMU/TCG. Braucht qemu-system-x86,
# qemu-utils, xorriso, curl, python3; für UEFI zusätzlich ovmf.
# Umgebung: ORAOS_ISOTEST_MEM (MiB, 3072), ORAOS_ISOTEST_PORT (8443),
#           ORAOS_ISOTEST_BOOT ("bios uefi"; leer = Platte nicht starten).
# Ergebnis: Exit-Code 0 = bestanden. Protokolle im Arbeitsordner.
set -euo pipefail

CODE="ABCD2345"
SERIAL="ORATEST1"
PASSWORD="oraos-isotest-1"
MEM="${ORAOS_ISOTEST_MEM:-3072}"
PORT="${ORAOS_ISOTEST_PORT:-8443}"
BASE="https://127.0.0.1:${PORT}"

die() { echo "oraos-isotest: FEHLER: $*" >&2; exit 1; }
say() { echo "oraos-isotest: $*"; }
need() { PATH="$PATH:/usr/sbin:/sbin" command -v "$1" >/dev/null 2>&1 || die "$1 fehlt (${2:-apt install $1})"; }

if [ $# -lt 1 ] || [ $# -gt 2 ]; then sed -n '4,19p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 2; fi
ISO="$(realpath "$1")"
[ -f "$ISO" ] || die "ISO nicht gefunden: $1"
WORK="${2:-$(mktemp -d /var/tmp/oraos-isotest.XXXXXX)}"
mkdir -p "$WORK"
WORK="$(realpath "$WORK")"

need qemu-system-x86_64 qemu-system-x86
need qemu-img qemu-utils
need xorriso
need curl
need python3

OVMF_CODE=/usr/share/OVMF/OVMF_CODE_4M.fd
OVMF_VARS=/usr/share/OVMF/OVMF_VARS_4M.fd
if [ -z "${ORAOS_ISOTEST_BOOT+x}" ]; then
	BOOT="bios"
	[ -r "$OVMF_CODE" ] && [ -r "$OVMF_VARS" ] && BOOT="bios uefi"
else
	BOOT="$ORAOS_ISOTEST_BOOT"
fi

ACCEL=tcg
SLOW=4 # Zeitfaktor ohne KVM
if [ -w /dev/kvm ]; then ACCEL=kvm; SLOW=1; fi
say "Beschleunigung: $ACCEL, Arbeitsordner: $WORK"

# shellcheck source=scripts/dev/test-process.sh
source "$(dirname "${BASH_SOURCE[0]}")/../dev/test-process.sh"
scratch=$(mktemp -d "$WORK/isotest.XXXXXXXX")
trap 'stop_test_process; rm -rf -- "$scratch"' EXIT

# jget DATEI AUSDRUCK – liest einen Wert aus einer JSON-Datei (Python-Ausdruck über d).
jget() { python3 -I -c 'import json,sys; d=json.load(open(sys.argv[1])); v=eval(sys.argv[2]); print("" if v is None else v)' "$1" "$2"; }

COOKIES="$scratch/cookies.txt"
# api METHODE PFAD [JSON] – Anfrage an den Installer, Antwort nach $WORK/resp.json, gibt den HTTP-Status aus.
api() {
	local args=(-sk --max-time 20 -o "$WORK/resp.json" -w '%{http_code}' -b "$COOKIES" -c "$COOKIES" -X "$1")
	if [ $# -ge 3 ]; then args+=(-H 'Content-Type: application/json' --data-binary "$3"); fi
	curl "${args[@]}" "$BASE$2" || echo 000
}

# ---------------------------------------------------------------------------
# 1. Installer starten
# ---------------------------------------------------------------------------
say "Kernel und initrd aus der ISO holen"
files="$(xorriso -indev "$ISO" -find /live -type f 2>/dev/null)"
kernel="$(grep -m1 -E "^'?/live/vmlinuz" <<<"$files" | tr -d "'" || true)"
initrd="$(grep -m1 -E "^'?/live/initrd" <<<"$files" | tr -d "'" || true)"
if [ -z "$kernel" ] || [ -z "$initrd" ]; then die "Kernel/initrd nicht in der ISO"; fi
xorriso -osirrox on -indev "$ISO" -extract "$kernel" "$scratch/vmlinuz" -extract "$initrd" "$scratch/initrd.img" 2>/dev/null
if [ ! -s "$scratch/vmlinuz" ] || [ ! -s "$scratch/initrd.img" ]; then die "Kernel/initrd ließen sich nicht entpacken"; fi

TARGET="$scratch/target.qcow2"
qemu-img create -q -f qcow2 "$TARGET" 12G

say "Installer starten (Zugangscode $CODE, Zielplatte $SERIAL)"
start_test_process "$((55 * SLOW))m" qemu-system-x86_64 -machine "q35,accel=$ACCEL" -cpu max -smp 2 -m "$MEM" \
	-kernel "$scratch/vmlinuz" -initrd "$scratch/initrd.img" \
	-append "boot=live components hostname=oraos username=oraos oraos.install oraos.code=$CODE console=ttyS0" \
	-drive "file=$ISO,media=cdrom,readonly=on" \
	-drive "file=$TARGET,if=none,id=target,format=qcow2" \
	-device "virtio-blk-pci,drive=target,serial=$SERIAL" \
	-nic "user,model=virtio-net-pci,hostfwd=tcp:127.0.0.1:${PORT}-:443" \
	-display none -serial "file:$WORK/installer-serial.log"

say "Warten auf den Installer"
ok=
for _ in $(seq 1 $((60 * SLOW))); do
	test_process_running || break
	if [ "$(api GET /api/install/info)" = 200 ]; then ok=1; break; fi
	sleep 5
done
[ -n "$ok" ] || { tail -n 60 "$WORK/installer-serial.log" >&2 || true; die "Der Installer antwortet nicht"; }
cp "$WORK/resp.json" "$WORK/info.json"
say "Installer: $(jget "$WORK/info.json" 'd.get("product","?")+" "+d.get("version","?")')"
[ "$(jget "$WORK/info.json" 'd.get("remoteEnabled")')" = True ] || die "Fernzugriff ist aus"
[ "$(jget "$WORK/info.json" 'd.get("local")')" = False ] || die "Anfrage gilt fälschlich als lokal"

# Ohne Anmeldung muss alles gesperrt sein.
[ "$(api GET /api/install/disks)" = 401 ] || die "Plattenliste ohne Anmeldung erreichbar"
[ "$(api POST /api/install/login '{"code":"ZZZZ-9999"}')" = 401 ] || die "Falscher Code wird nicht abgewiesen"
[ "$(api POST /api/install/login "{\"code\":\"${CODE:0:4}-${CODE:4}\"}")" = 200 ] || die "Anmeldung mit Zugangscode fehlgeschlagen: $(cat "$WORK/resp.json")"
say "Anmeldung: ok (falscher Code und fehlende Sitzung werden abgewiesen)"

# ---------------------------------------------------------------------------
# 2. Installieren
# ---------------------------------------------------------------------------
st="$(api GET /api/install/disks)"
[ "$st" = 200 ] || die "Plattenliste: HTTP $st $(cat "$WORK/resp.json")"
cp "$WORK/resp.json" "$WORK/disks.json"
# tdisk FELD – Feld der Zielplatte (Seriennummer $SERIAL) aus der Plattenliste.
tdisk() { jget "$WORK/disks.json" '(next((x for x in d["disks"] if x.get("serial")=="'"$SERIAL"'"), None) or {"missing":True}).get("'"$1"'")'; }
[ "$(tdisk missing)" != True ] || die "Zielplatte $SERIAL nicht in der Liste: $(cat "$WORK/disks.json")"
[ "$(tdisk eligible)" = True ] || die "Zielplatte nicht wählbar: $(tdisk why)"
disk="$(tdisk byId)"
confirm="$(tdisk confirm)"
say "Zielplatte: $disk (Bestätigung $confirm)"

# Falsche Bestätigung muss scheitern, ohne etwas anzufassen.
body() { printf '{"disk":"%s","confirm":"%s","hostname":"oratest","timezone":"Europe/Berlin","keyboard":"de","user":"sysadmin","password":"%s"}' "$disk" "$1" "$PASSWORD"; }
st="$(api POST /api/install/start "$(body FALSCH)")"
[ "$st" = 400 ] || die "Falsche Bestätigung nicht abgewiesen (HTTP $st)"
[ "$(jget "$WORK/resp.json" 'd["error"].get("field")')" = confirm ] || die "Falsche Bestätigung: unerwartete Antwort $(cat "$WORK/resp.json")"
st="$(api POST /api/install/start "$(body "$confirm")")"
[ "$st" = 202 ] || die "Start abgelehnt: HTTP $st $(cat "$WORK/resp.json")"
say "Installation läuft"

seq=0
phase=running
deadline=$(($(date +%s) + 1800 * SLOW))
: >"$WORK/install.log"
# fetch_log holt neue Protokolleinträge ab Nummer $seq.
fetch_log() {
	[ "$(api GET "/api/install/log?since=$seq")" = 200 ] || return 0
	python3 -I -c 'import json,sys
d=json.load(open(sys.argv[1]))
for e in d.get("entries") or []:
    print("  [%s] %s" % (e.get("level",""), e.get("text","")))' "$WORK/resp.json" | tee -a "$WORK/install.log"
	seq="$(jget "$WORK/resp.json" 'd.get("seq",0)')"
}
while :; do
	test_process_running || die "Installer vorzeitig beendet"
	fetch_log
	if [ "$(api GET /api/install/status)" = 200 ]; then
		cp "$WORK/resp.json" "$WORK/status.json"
		phase="$(jget "$WORK/status.json" 'd.get("phase")')"
		[ "$phase" = running ] || break
	fi
	[ "$(date +%s)" -lt "$deadline" ] || die "Zeitüberschreitung bei der Installation"
	sleep 5
done
fetch_log
[ "$phase" = "done" ] || die "Installation fehlgeschlagen: $(jget "$WORK/status.json" 'd.get("error")')"
say "Installation abgeschlossen ($(jget "$WORK/status.json" 'd.get("percent")') %)"
# Ohne live/filesystem.size (Hook 7100-oraos-size) steht der Kopierfortschritt still.
grep -q 'Systemabbild:' "$WORK/install.log" ||
	die "Größe des Systemabbilds fehlt auf der ISO (live/filesystem.size) – kein Kopierfortschritt"
warn="$(jget "$WORK/status.json" '"; ".join(d.get("warnings") or [])')"
[ -z "$warn" ] || say "Hinweise: $warn"

# Ausschalten über die API, sonst hart beenden.
api POST /api/install/power '{"action":"poweroff"}' >/dev/null || true
for _ in $(seq 1 $((24 * SLOW))); do
	test_process_running || break
	sleep 5
done
stop_test_process

# ---------------------------------------------------------------------------
# 3. Installiertes System starten
# ---------------------------------------------------------------------------
# Erstes Anmelden mit genau dem Konto aus der Installation. Die Cookies
# des Live-Installers und der anderen Firmware bleiben außen vor.
check_web_login() {
	local fw="$1" csrf
	local jar="$scratch/web-$fw.cookies" response="$scratch/web-$fw.json"
	local args=(-fsSk --max-time 60 -c "$jar" -b "$jar" -o "$response")
	curl "${args[@]}" "$BASE/api/v1/setup"
	[ "$(jget "$response" 'd["needed"]')" = False ] || die "$fw: Weboberfläche verlangt einen zweiten Admin"
	curl "${args[@]}" "$BASE/api/v1/auth/csrf"
	csrf="$(jget "$response" 'd["csrfToken"]')"
	printf '{"name":"sysadmin","password":"%s"}' "$PASSWORD" |
		curl "${args[@]}" -H "Origin: $BASE" -H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
			--data-binary @- "$BASE/api/v1/auth/login" || die "$fw: Anmeldung mit dem ISO-Konto fehlgeschlagen"
	curl "${args[@]}" "$BASE/api/v1/auth/session"
	[ "$(jget "$response" 'd["user"]["name"]')" = sysadmin ] || die "$fw: Falsches Webkonto"
	[ "$(jget "$response" 'd["user"]["role"]')" = admin ] || die "$fw: Falsches Webkonto oder falsche Rolle"
	say "$fw: Web-Anmeldung als sysadmin mit Adminrechten ohne erneute Einrichtung bestanden"
}

boot_disk() {
	local fw="$1" fwargs=() health=
	case "$fw" in
	bios) ;;
	uefi)
		cp "$OVMF_VARS" "$scratch/ovmf-vars.fd"
		fwargs=(-drive "if=pflash,format=raw,unit=0,readonly=on,file=$OVMF_CODE"
			-drive "if=pflash,format=raw,unit=1,file=$scratch/ovmf-vars.fd")
		;;
	*) die "unbekannte Firmware: $fw" ;;
	esac
	say "Installiertes System starten ($fw)"
	qemu-img create -q -f qcow2 -b "$TARGET" -F qcow2 "$scratch/boot-$fw.qcow2"
	start_test_process "$((12 * SLOW))m" qemu-system-x86_64 -machine "q35,accel=$ACCEL" -cpu max -smp 2 -m "$MEM" "${fwargs[@]}" \
		-drive "file=$scratch/boot-$fw.qcow2,if=none,id=target,format=qcow2" \
		-device "virtio-blk-pci,drive=target,serial=$SERIAL,bootindex=0" \
		-nic "user,model=virtio-net-pci,hostfwd=tcp:127.0.0.1:${PORT}-:443" \
		-display none -serial "file:$WORK/boot-$fw-serial.log"
	for _ in $(seq 1 $((60 * SLOW))); do
		test_process_running || break
		if health="$(curl -fsSk --max-time 5 "$BASE/api/v1/health")"; then break; fi
		health=
		sleep 5
	done
	[ -n "$health" ] || { tail -n 60 "$WORK/boot-$fw-serial.log" >&2 || true; die "Installiertes System ($fw) antwortet nicht"; }
	grep -q '"status":"ok"' <<<"$health" || die "Installiertes System ($fw) meldet: $health"
	check_web_login "$fw"
	stop_test_process
	rm -f "$scratch/boot-$fw.qcow2"
	say "Installiertes System ($fw): orad antwortet ($health)"
}

for fw in $BOOT; do boot_disk "$fw"; done
say "BESTANDEN"
