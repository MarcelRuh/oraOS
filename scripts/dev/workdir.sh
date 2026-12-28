#!/usr/bin/env bash
# Gemeinsam von Pakettests, Prüf- und Pi-Builds eingebunden. Argumente sind
# das übergeordnete Verzeichnis und das Präfix für den privaten Ordner.
command -v python3 >/dev/null || { echo "Python 3 fehlt" >&2; exit 1; }
parent=$(realpath -e -- "$1")
# Reste früherer Läufe nur melden, bei verschachtelten Aufrufen einmal.
helper="$(dirname -- "${BASH_SOURCE[0]}")/cleanup.py"
if [[ -z ${ORAOS_BUILD_HINT:-} && -f $helper ]]; then
    python3 -I "$helper" hint --dir "$parent" ${DIST_DIR:+--dir "$DIST_DIR"} || true
fi
export ORAOS_BUILD_HINT=1
work=$(mktemp -d -- "$parent/$2XXXXXXXX")
exec {work_fd}<"$work"
cleanup() {
    # Bei Austausch des Ordners oder verbliebenen Mounts nichts löschen.
    # mountinfo kodiert Leerzeichen, Tabs, Zeilenumbrüche und Backslashes oktal.
    if [[ -L $work || ! $work -ef /proc/$$/fd/$work_fd ]] ||
        ! python3 -I - "$work" <<'PY'
import os, re, sys
root = os.fsencode(sys.argv[1])
with open('/proc/self/mountinfo', 'rb') as table:
    for row in table:
        path = re.sub(rb'\\([0-7]{3})', lambda m: bytes([int(m[1], 8)]), row.split()[4])
        if path == root or path.startswith(root + b'/'):
            sys.exit(1)
PY
    then
        echo "Bereinigung abgebrochen, Arbeitsordner prüfen: $work" >&2
        exit 1
    fi
    rm -rf --one-file-system -- "$work"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
# Sperre und Kennung für scripts/dev/cleanup.py: Unterprozesse erben die Sperre.
# Ist sie frei und die Kennung noch da, endete der Lauf durch SIGKILL oder
# Stromausfall. Ohne Sperre keine Kennung, der Ordner gilt dann als unklar.
if flock -w 5 "$work_fd"; then
    printf '%s %s\n' "${work##*/}" "$(stat -c %i -- "$work")" >"$work/.oraos-work"
    sync -- "$work/.oraos-work" "$work" || true
fi
