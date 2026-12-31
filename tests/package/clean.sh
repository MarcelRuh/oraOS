#!/usr/bin/env bash
# Prüft make clean, clean-list und clean-select sowie das Erkennen von Resten
# nach SIGKILL. Läuft nur in einer eigenen Projektkopie, ohne root und Netz.
set -Eeuo pipefail
cd "$(dirname "$0")/../.."
tmp=$(readlink -f "$(mktemp -d)")
case=Vorbereitung
child=''
trap '[[ -z $child ]] || kill -KILL "$child" 2>/dev/null || true; chmod -R u+rwX "$tmp"; rm -rf --one-file-system -- "$tmp"' EXIT
trap 'echo "FEHLER: $case (Zeile $LINENO)" >&2; cat "$tmp/run.log" >&2 || true' ERR
mkdir -p "$tmp"/{seed/scripts/dev,scratch,foreign}
cp Makefile "$tmp/seed/"
cp scripts/dev/{build.sh,workdir.sh,cleanup.py} "$tmp/seed/scripts/dev/"
mkdir -p "$tmp/seed/installer/raspberrypi"
cp installer/raspberrypi/build-image.sh "$tmp/seed/installer/raspberrypi/"
mkdir -p "$tmp/seed/tests/package" "$tmp/seed/installer/netinstall"
cp tests/package/chroot-test.sh "$tmp/seed/tests/package/"
touch "$tmp/seed/tests/package/inner.sh" "$tmp/seed/tests/package/test-packages.py" "$tmp/seed/installer/netinstall/install.sh"
unset ITEMS YES BUILD_DIR DIST_DIR ORAOS_VM_DIR ORAOS_ITEST_DIR
export TMPDIR="$tmp/scratch" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
repo=$tmp/repo
marker=.oraos-work

age() { find "$@" -exec touch -h -d '2 days ago' -- {} +; }
reset() { # reset FALL: frische Projektkopie mit bekannten und eigenen Dateien
	case=$1
	cd "$tmp"
	rm -rf -- "$repo" "$tmp/scratch" "$tmp/foreign"
	mkdir -p "$tmp/scratch" "$tmp/foreign"
	cp -a seed repo
	cd "$repo"
	git init -q .
	git add Makefile scripts
	mkdir -p build/{arm64,dev-data,rel1/src,rel2,vm,backup} dist
	echo daten >build/dev-data/store
	echo '# Testsystem' >build/vm/.oraos-testvm
	echo platte >build/vm/disk.qcow2
	head -c 3145728 /dev/zero >build/rel1/src/gross
	echo klein >build/rel2/klein
	echo fremd >build/backup/wichtig
	echo fremd >dist/notizen.txt
	echo fremd >"$tmp/foreign/data"
	local name
	for name in build/orad build/arm64/orad dist/oraos_1.2.3_amd64.deb dist/oraos_1.2.3~test_arm64.deb \
		dist/SHA256SUMS dist/SHA256SUMS.sig dist/install.sh dist/oraos-1.2.3-amd64.iso \
		dist/oraos-1.2.3-amd64.iso.sha256 dist/oraos-1.2.3-amd64.iso.sha256.sig \
		dist/oraos-1.2.3-amd64.build.log dist/oraos-1.2.3-amd64.build-AbC123.log \
		dist/oraos-1.2.3-raspberrypi-arm64.img.xz dist/oraos-1.2.3-raspberrypi-arm64.img.xz.sha256; do
		echo ergebnis >"$name"
	done
	age build dist
	: >"$tmp/run.log"
}
run() { # run EXITCODE BEFEHL…
	local want=$1 status=0
	shift
	"$@" >"$tmp/run.log" 2>&1 || status=$?
	[[ $status -eq $want ]] || { echo "Exit $status statt $want: $*" >>"$tmp/run.log"; return 1; }
}
mk() { make --no-print-directory VERSION=1.2.3 COMMIT=test ARCH=amd64 GO=true "$@"; }
tool() { python3 -I "$repo/scripts/dev/cleanup.py" "$@"; }
says() { grep -qF -- "$1" "$tmp/run.log"; }
silent() { if says "$1"; then return 1; fi; }
# Pfad, Typ, Rechte, Zeit und Inode: jede Änderung fällt auf.
state() { find "$@" -printf '%p %y %m %T@ %i %l\n' | LC_ALL=C sort; }
refused() { # refused BEGRÜNDUNG PFAD…: ausdrücklich ausgewählt, trotzdem bleibt alles
	local reason=$1 before
	shift
	before=$(state "$tmp/repo" "$tmp/foreign" "$tmp/scratch")
	run 1 tool select --yes -- "$@"
	says "$reason"
	[[ $(state "$tmp/repo" "$tmp/foreign" "$tmp/scratch") == "$before" ]]
}

# --- make clean ------------------------------------------------------------------
reset "clean: nur bekannte Ergebnisse verschwinden"
run 0 mk clean
[[ $(ls -A dist) == notizen.txt ]]
[[ $(find build -mindepth 1 -maxdepth 1 -printf '%f\n' | sort | paste -sd' ') == "backup dev-data rel1 rel2 vm" ]]
[[ $(<build/dev-data/store) == daten && $(<build/vm/disk.qcow2) == platte && -f build/vm/.oraos-testvm ]]
[[ $(<build/backup/wichtig) == fremd && -f build/rel1/src/gross ]]
says "make clean-list"
run 0 mk clean

reset "clean: leere Ordner verschwinden, fehlende sind kein Fehler"
rm -rf build/{dev-data,rel1,rel2,vm,backup} dist/notizen.txt
run 0 mk clean
[[ ! -e build && ! -e dist ]]
run 0 mk clean
run 0 mk clean-list

reset "clean: Links und gleichnamige Ordner bleiben"
rm -rf build/arm64 build/orad dist/SHA256SUMS dist/install.sh
echo daten >build/dev-data/orad
ln -s "$PWD/build/dev-data" build/arm64
ln -s "$tmp/foreign/data" build/orad
ln -s "$tmp/foreign/data" dist/SHA256SUMS
mkdir dist/install.sh
run 0 mk clean
[[ $(<build/dev-data/orad) == daten && -L build/arm64 && -L build/orad && -L dist/SHA256SUMS && -d dist/install.sh ]]
[[ $(<"$tmp/foreign/data") == fremd ]]

reset "clean: Ausgabeordner als Link, außerhalb, versioniert oder leer angegeben"
cp -a dist/. "$tmp/foreign/"
rm -rf dist
ln -s "$tmp/foreign" dist
before=$(state "$tmp/foreign" "$repo/scripts" "$repo/.git/HEAD" "$repo/Makefile")
run 2 mk clean
[[ ! -e build/orad ]] # Der sichere Ordner wird trotzdem bereinigt.
for dir in "$tmp/foreign" ../foreign . scripts .git / ''; do
	run 2 mk clean "DIST_DIR=$dir"
	run 2 mk clean "BUILD_DIR=$dir"
done
[[ $(state "$tmp/foreign" "$repo/scripts" "$repo/.git/HEAD" "$repo/Makefile") == "$before" ]]

reset "clean: Datei in Benutzung bleibt"
exec {busy}<dist/oraos_1.2.3_amd64.deb
run 2 mk clean
exec {busy}<&-
[[ -f dist/oraos_1.2.3_amd64.deb && ! -e dist/install.sh ]]
says "in Benutzung"

# --- Vorschau --------------------------------------------------------------------
reset "Vorschau: Größe, Status und keine Änderung"
before=$(state "$repo/build" "$repo/dist")
run 0 mk clean-list
says "3,0 MiB"
grep -q '3,0 MiB .*build/rel1' "$tmp/run.log"
grep -q 'build/dev-data.*geschützt' "$tmp/run.log"
grep -q 'build/vm.*make vm-destroy' "$tmp/run.log"
grep -q 'build/orad.*make clean' "$tmp/run.log"
says "dist/notizen.txt"
run 0 mk clean-list ITEMS=build/rel1
says "build/rel1/src"
silent "build/rel2"
# YES zählt nur auf der Befehlszeile.
YES=1 run 0 mk clean-select ITEMS="build/rel1 build/rel2"
says "Vorschau"
says "3,0 MiB"
says "YES=1"
[[ $(state "$repo/build" "$repo/dist") == "$before" ]]
run 2 mk clean-select
says "ITEMS="
run 0 mk help
says clean-list
says clean-select

# --- Auswahl ---------------------------------------------------------------------
reset "Auswahl: nur Gewähltes verschwindet"
ln -s "$tmp/foreign" build/rel1/aussen
mkdir -p build/rel1/cache "build/mit leer" build/-strich
echo x >build/rel1/cache/x
age build
chmod 0555 build/rel1/cache
run 0 mk clean-select ITEMS="build/rel1 build/rel1/src" YES=1
[[ ! -e build/rel1 && -f build/rel2/klein && $(<"$tmp/foreign/data") == fremd ]]
run 0 tool select --yes -- "build/mit leer" "$repo/build/-strich"
[[ ! -e "build/mit leer" && ! -e build/-strich ]]
[[ $(find build -mindepth 1 -maxdepth 1 -printf '%f\n' | sort | paste -sd' ') == "arm64 backup dev-data orad rel2 vm" ]]
run 0 mk clean-select ITEMS=dist/oraos_1.2.3_amd64.deb YES=1
[[ ! -e dist/oraos_1.2.3_amd64.deb && -f dist/notizen.txt ]]

reset "Auswahl: Geschütztes bleibt, auch gemeinsam mit Erlaubtem"
mkdir -p build/rel2/build/dev-data
age build
refused "dev-data" build/dev-data
refused "dev-data" build/dev-data/store
refused "dev-data" build/rel1 build/rel2
refused "make vm-destroy" build/vm
refused "make vm-destroy" build/vm/disk.qcow2
for path in build dist . .. / "$tmp/foreign" "$tmp/foreign/data" scripts/dev Makefile .git build/../scripts build/fehlt; do
	refused "build" "$path"
done
case="Auswahl: eingestellter Testordner"
export ORAOS_ITEST_DIR="$repo/build/rel1/src"
refused "Testsystem" build/rel1
unset ORAOS_ITEST_DIR

reset "Pi-Abbild: Kennung, aktive Sperre, Resthinweis und Fehlerbereinigung"
mkdir -p dist/.pi-TEST1234 "$tmp/pi-stubs"
printf '.pi-TEST1234 %s\n' "$(stat -c %i dist/.pi-TEST1234)" >dist/.pi-TEST1234/.oraos-work
cat >"$tmp/pi-stubs/dpkg-deb" <<'STUB'
#!/usr/bin/env bash
case "$3" in
	Package) echo oraos ;;
	Architecture) echo arm64 ;;
	Version) echo 1.2.3 ;;
	*) exit 42 ;;
esac
STUB
cat >"$tmp/pi-stubs/cp" <<'STUB'
#!/usr/bin/env bash
set -eu
d=$(dirname -- "$3")
[[ -s $d/.oraos-work ]] && ! flock -n "$d" true || exit 42
echo "Pi-Sperre aktiv"
exec /bin/cp "$@"
STUB
chmod +x "$tmp/pi-stubs/"*
# Die lokale Testdatei muss an der Prüfsumme scheitern, kein Download.
run 1 env PATH="$tmp/pi-stubs:$PATH" PI_BASE_XZ="$tmp/foreign/data" bash installer/raspberrypi/build-image.sh dist/oraos_1.2.3_arm64.deb dist
says "Pi-Sperre aktiv"
says ".pi-TEST1234"
says "base.xz: FAILED"
[[ $(find dist -name '.pi-*') == dist/.pi-TEST1234 ]]
run 0 mk clean-select ITEMS=dist/.pi-TEST1234 YES=1
[[ ! -e dist/.pi-TEST1234 ]]

reset "Debian-Pakettest: Nur selbst erzeugte Arbeitsordner entfernen"
mkdir -p "$tmp/chroot-stubs"
# Kein sudo, kein Chroot. Das Testprogramm simuliert einen Pakettest.
cat >"$tmp/chroot-stubs/id" <<'STUB'
#!/usr/bin/env bash
echo 0
STUB
cat >"$tmp/chroot-stubs/mktemp" <<'STUB'
#!/usr/bin/env bash
exec /usr/bin/mktemp "${@/#\/var\/tmp\//$TMPDIR/}"
STUB
cat >"$tmp/chroot-stubs/realpath" <<'STUB'
#!/usr/bin/env bash
if [[ $* == *'/var/tmp' ]]; then echo "$TMPDIR"; else exec /usr/bin/realpath "$@"; fi
STUB
cat >"$tmp/chroot-stubs/mmdebstrap" <<'STUB'
#!/usr/bin/env bash
set -eu
d=$(dirname -- "$4")
[[ $d == "$TMPDIR/"* ]] || exit 42
[[ $d == "$TMPDIR/explicit" || -s $d/.oraos-work ]] || exit 43
echo "Pakettest simuliert"
exit "$RESULT"
STUB
cat >"$tmp/chroot-stubs/dpkg-deb" <<'STUB'
#!/usr/bin/env bash
case "$3" in
	Architecture) dpkg --print-architecture ;;
	Version) echo 1.2.3 ;;
	*) exit 42 ;;
esac
STUB
chmod +x "$tmp/chroot-stubs/"*
for rc in 0 23; do
	run "$rc" env PATH="$tmp/chroot-stubs:$PATH" RESULT="$rc" bash tests/package/chroot-test.sh dist/oraos_1.2.3_amd64.deb
	says "Pakettest simuliert"
	[[ -z $(ls -A "$TMPDIR") ]]
done
run 0 env PATH="$tmp/chroot-stubs:$PATH" RESULT=0 bash tests/package/chroot-test.sh dist/oraos_1.2.3_amd64.deb "$TMPDIR/explicit"
[[ -d $TMPDIR/explicit/src && ! -e $TMPDIR/explicit/.oraos-work ]]
if compgen -G "$TMPDIR/explicit/test-key.*" >/dev/null; then exit 1; fi

reset "Restordner: Kennung ersetzt keinen Schutz für Entwicklungsdaten"
mkdir -p build/dev-data/oraos-build.DATEN123 dist/.pi-ALT12345 dist/.pi-NEU12345/dev-data
for rest in build/dev-data/oraos-build.DATEN123 dist/.pi-NEU12345; do
	printf '%s %s\n' "${rest##*/}" "$(stat -c %i "$rest")" >"$rest/$marker"
done
age build dist
refused "dev-data" build/dev-data/oraos-build.DATEN123
refused "dev-data" dist/.pi-NEU12345
refused "unklar" dist/.pi-ALT12345
run 0 mk clean-select ITEMS=build/rel1 YES="0 1"
[[ -d build/rel1 ]]

reset "Auswahl: Links"
ln -s ../rel1 build/rel2/werkzeuge
ln -s "$tmp/foreign" build/aussen
age build
refused "verlinkt" build/rel1
refused "verlinkt" build/rel1/src
refused "Link" build/aussen/data
refused "Link" build/rel2/werkzeuge/src
run 0 mk clean-list
grep -q 'build/rel1 .*verlinkt.*build/rel2/werkzeuge' "$tmp/run.log"
run 0 tool select --yes build/aussen build/rel1 build/rel2
[[ ! -e build/rel1 && ! -e build/rel2 && ! -L build/aussen && $(<"$tmp/foreign/data") == fremd ]]

reset "Auswahl: laufende und eben erst geänderte Arbeit"
(cd build/rel1/src && exec sleep 60) &
child=$!
for _ in {1..100}; do [[ $(readlink "/proc/$child/cwd") != "$PWD/build/rel1/src" ]] || break; sleep 0.02; done
refused "in Benutzung" build/rel1
kill "$child"; wait "$child" 2>/dev/null || true
child=''
exec {busy}<build/rel1/src/gross
flock "$busy"
refused "in Benutzung" build/rel1
exec {busy}<&-
echo neu >build/rel1/src/neu
refused "gerade erst geändert" build/rel1
age build
run 0 tool select --yes build/rel1

reset "Auswahl: fremde Eigentümer"
python3 -I - "$repo/scripts/dev/cleanup.py" >"$tmp/run.log" 2>&1 <<'PY'
import os, runpy, sys
tool = runpy.run_path(sys.argv[1], run_name='test')
scan, path = tool['scan'], os.path.abspath('build/rel1')
assert not scan(path, {os.geteuid()}).blocked
assert 'enthält Dateien von' in scan(path, {os.geteuid() + 1}).blocked[0]
tool['main'].__globals__['own_uids'] = lambda: {os.geteuid() + 1}
assert tool['main'](['select', '--yes', 'build/rel1']) == 1
assert os.path.isfile('build/rel1/src/gross')
PY

reset "Auswahl: Hardlink nach außen gibt keinen Platz frei"
ln build/rel1/src/gross "$tmp/foreign/gross"
age build
run 0 tool select build/rel1
grep -q '3,0 MiB .*build/rel1' "$tmp/run.log"
says "Hardlink"

reset "Einhängungen"
if unshare -rm true 2>/dev/null; then
	mkdir build/rel1/mnt
	age build
	# shellcheck disable=SC2016 # läuft erst in der inneren Shell
	unshare -rm bash -euc '
		mount --bind "$1" build/rel1/mnt
		if python3 -I scripts/dev/cleanup.py select --yes build/rel1; then exit 1; fi
		mount --bind "$1" dist
		if python3 -I scripts/dev/cleanup.py clean; then exit 1; fi
	' - "$tmp/foreign" >"$tmp/run.log" 2>&1
	says "build/rel1/mnt (siehe findmnt)"
	says "dist ist eingehängt"
	[[ $(<"$tmp/foreign/data") == fremd && -f build/rel1/src/gross ]]
else
	echo "Übersprungen: Einhängungen (keine Namensräume ohne root)"
fi

# --- Reste nach SIGKILL ----------------------------------------------------------
reset "Rest nach SIGKILL"
mkdir "$tmp/scratch/oraos-build.FREMD123"
echo fremd >"$tmp/scratch/oraos-build.FREMD123/data"
# shellcheck disable=SC2016 # läuft erst in der inneren Shell
bash scripts/dev/build.sh -- bash -c 'head -c 2097152 /dev/zero >"$TMPDIR/teil"; echo "$$ $TMPDIR" >"$1.neu"; mv "$1.neu" "$1"; exec sleep 60' - "$tmp/ready" >"$tmp/run.log" 2>&1 &
pid=$!
for _ in {1..200}; do [[ ! -s $tmp/ready ]] || break; sleep 0.02; done
read -r child rest <"$tmp/ready"
rm "$tmp/ready"
[[ -f $rest/$marker ]]
refused "läuft" "$rest"
kill -KILL "$pid"
wait "$pid" 2>/dev/null || true
# Der Build selbst ist weg, sein Unterprozess arbeitet noch.
refused "läuft" "$rest"
run 0 bash scripts/dev/build.sh -- true
silent "$rest"
kill -KILL "$child"
while kill -0 "$child" 2>/dev/null; do sleep 0.02; done
child=''
before=$(state "$rest")
# Der nächste Build meldet den Rest einmal und löscht nichts, auch verschachtelt.
run 0 bash scripts/dev/build.sh -- bash scripts/dev/build.sh -- true
says "$rest"
says "2,0 MiB"
says "clean-select"
[[ $(grep -cF -- "$rest" "$tmp/run.log") -eq 1 ]]
run 0 mk clean-list
says "$rest"
grep -q 'oraos-build.FREMD123.*unklar' "$tmp/run.log"
run 0 mk clean
run 0 mk clean-select ITEMS="$rest"
[[ $(state "$rest") == "$before" ]]
refused "unklar" "$rest" "$tmp/scratch/oraos-build.FREMD123"
case="Rest: Kopie und Link mit passendem Namen"
cp -a "$rest" "$tmp/kopie"
mv "$rest" "$tmp/original"
mv "$tmp/kopie" "$rest"
refused "unklar" "$rest"
rm -r "$rest"
ln -s "$tmp/original" "$rest"
refused "Link" "$rest"
rm "$rest"
mv "$tmp/original" "$rest"
case="Rest: Auswahl"
run 0 mk clean-select ITEMS="$rest" YES=1
[[ ! -e $rest && $(<"$tmp/scratch/oraos-build.FREMD123/data") == fremd ]]
run 0 bash scripts/dev/build.sh -- true
silent "clean-select"
[[ $(ls -A "$tmp/scratch") == oraos-build.FREMD123 ]]

reset "Ein Fehler der Prüfung hält keinen Build auf"
echo 'raise SystemExit(3)' >scripts/dev/cleanup.py
run 0 bash scripts/dev/build.sh -- true
rm scripts/dev/cleanup.py
run 0 bash scripts/dev/build.sh -- true
echo "Auswahl, Reste und make clean OK"
