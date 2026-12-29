#!/usr/bin/env bash
# Laufzeit und Abbruch der Testprozesse ohne VM, Netzwerk oder Root prüfen.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
work=$(mktemp -d)
sleep 15 &
other=$!
trap 'kill "$other" 2>/dev/null || true; wait "$other" 2>/dev/null || true; rm -rf -- "$work"' EXIT
die() { echo "Testprozess: $*" >&2; exit 1; }

# Ein alter PID-Eintrag kann inzwischen zu einem anderen Prozess gehören.
mkdir "$work/bin"
for tool in xorriso qemu-img qemu-system-x86_64 curl; do ln -s /bin/false "$work/bin/$tool"; done
touch "$work/fake.iso" "$work/target.qcow2"
echo "$other" > "$work/qemu.pid"
if PATH="$work/bin:$PATH" bash scripts/vm/oraos-isotest.sh "$work/fake.iso" "$work" >/dev/null 2>&1; then
	die "ungültige ISO akzeptiert"
fi
kill -0 "$other" 2>/dev/null || die "fremder Prozess beendet"
[[ -f $work/target.qcow2 && -f $work/qemu.pid ]] || die "fremde Dateien entfernt"
[[ -z $(find "$work" -name 'isotest.*' -print -quit) ]] || die "temporäres Verzeichnis übrig"

for mode in exit term timeout; do
	rc=0
	bash -eu -c '
		source scripts/dev/test-process.sh
		start_test_process 4s bash -c "exit 7"
		wait_test_process && exit 1 || [[ $? == 7 ]] || exit 2
		limit=5s
		if [[ $1 == timeout ]]; then limit=0.4s; fi
		start_test_process "$limit" bash -c '\''echo "$$" > "$1"; exec sleep 8'\'' _ "$2"
		for _ in {1..100}; do [[ -s $2 ]] && break; sleep 0.01; done
		[[ -s $2 ]] || exit 3
		case "$1" in
			term) kill -TERM "$$" ;;
			timeout) wait_test_process ;;
		esac
	' _ "$mode" "$work/$mode" || rc=$?
	case "$mode:$rc" in exit:0|term:143|timeout:124) ;; *) die "$mode endete mit $rc" ;; esac
	if kill -0 "$(cat "$work/$mode")" 2>/dev/null; then die "$mode hinterließ Kindprozess"; fi
done
echo "Testprozesse beendet, fremde Prozesse und Dateien unverändert"
