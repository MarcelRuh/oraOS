#!/usr/bin/env bash
# Prüft, dass build-iso.sh seinen Arbeitsordner nach Erfolg, Fehler und Abbruch
# entfernt und dabei nichts Fremdes anfasst. Ohne root, Netz und echten
# live-build: lb, id, mktemp, cat und sleep sind Attrappen in einem eigenen Ordner.
set -Eeuo pipefail
cd "$(dirname "$0")/../.."
script=$PWD/installer/live-build/build-iso.sh
tmp=$(readlink -f "$(mktemp -d)")
case=Vorbereitung
trap 'rm -rf -- "$tmp"' EXIT
trap 'echo "FEHLER: $case (Zeile $LINENO)" >&2; cat "$tmp/run.log" >&2 || true' ERR
unset ORAOS_ISO_CONFIG_ONLY

export STATE=$tmp/state VARTMP=$tmp/vartmp FOREIGN=$tmp/foreign MODE=''
deb=$tmp/oraos_1.2.3_amd64.deb
dist=$tmp/dist
iso=$dist/oraos-1.2.3-amd64.iso
mkdir -p "$tmp/bin" "$FOREIGN"
echo paket >"$deb"

cat >"$tmp/bin/id" <<'STUB'
#!/usr/bin/env bash
echo 0
STUB
cat >"$tmp/bin/mktemp" <<'STUB'
#!/usr/bin/env bash
# /var/tmp in den Testordner umleiten.
exec /usr/bin/mktemp "${@/#\/var\/tmp\//$VARTMP/}"
STUB
cat >"$tmp/bin/cat" <<'STUB'
#!/usr/bin/env bash
if [[ $* == /proc/self/mountinfo ]]; then
	[[ $MODE != unreadable ]] || exit 1
	/usr/bin/cat "$@"
	if [[ -f $STATE/mount ]]; then
		printf '99 1 8:1 / %s rw - ext4 /dev/x rw\n' "$(/usr/bin/cat "$STATE/mount")"
	fi
	exit
fi
exec /usr/bin/cat "$@"
STUB
cat >"$tmp/bin/sleep" <<'STUB'
#!/usr/bin/env bash
if [[ $MODE == stubborn ]]; then set -- 0.005; fi
exec /usr/bin/sleep "$@"
STUB
cat >"$tmp/bin/lb" <<'STUB'
#!/usr/bin/env bash
set -eu
echo "$1" >>"$STATE/calls"
if [[ $1 == config ]]; then
	mkdir -p config/hooks/normal .build
	ln -s "$FOREIGN/data" config/hooks/normal/0010-system.hook.chroot
	[[ $MODE != configfail ]] || exit 5
	exit 0
fi
[[ $1 == build ]]
echo "Protokoll $MODE"
mkdir -p chroot/mnt
echo system >chroot/file
ln -s "$FOREIGN" chroot/link
finish() { echo iso-neu >oraos-1.2.3-amd64.hybrid.iso; }
case $MODE in
	ok | unreadable) finish ;;
	fail) exit 7 ;;
	noiso) ;;
	mount)
		path=$PWD/chroot/mnt
		printf '%s' "${path// /'\040'}" >"$STATE/mount"
		finish
		;;
	bind)
		mount --bind "$FOREIGN" chroot/mnt
		finish
		;;
	swap)
		dir=$PWD
		mv "$dir" "$dir.moved"
		ln -s "$FOREIGN" "$dir"
		exit 7
		;;
	hang)
		trap 'echo ja >"$STATE/unmounted"; exit 1' TERM
		/usr/bin/sleep 300 &
		echo "$!" >"$STATE/child"
		touch "$STATE/ready"
		wait
		;;
	stubborn)
		trap '' TERM
		echo "$$" >"$STATE/child"
		touch "$STATE/ready"
		while :; do echo x >>chroot/file; /usr/bin/sleep 0.01; done
		;;
esac
STUB
chmod +x "$tmp/bin/"*
export PATH="$tmp/bin:$PATH"

reset() { # reset FALL
	case=$1
	rm -rf -- "$STATE" "$VARTMP" "$dist" "$tmp/base" "$tmp/mit leer"
	mkdir -p "$STATE" "$VARTMP" "$dist"
	echo fremd >"$FOREIGN/data"
	chmod 0600 "$FOREIGN/data"
	: >"$tmp/run.log"
}
run() { # run MODUS EXITCODE [ARBEITSORDNER]
	local status=0
	MODE=$1 "$script" "$deb" "$dist" "${@:3}" >"$tmp/run.log" 2>&1 || status=$?
	[[ $status -eq $2 ]]
}
listing() { find "$1" -mindepth 1 -printf '%P\n' | LC_ALL=C sort | paste -sd' '; }
foreign_ok() { [[ $(listing "$FOREIGN") == data && $(<"$FOREIGN/data") == fremd && $(stat -c %a "$FOREIGN/data") == 600 ]]; }
iso_ok() {
	[[ $(<"$iso") == iso-neu ]]
	(cd "$dist" && sha256sum "${iso##*/}" | cmp - "${iso##*/}.sha256")
	[[ $(listing "$dist") == "oraos-1.2.3-amd64.iso oraos-1.2.3-amd64.iso.sha256" ]]
}

reset "Erfolg ersetzt die alte ISO, Arbeitsordner weg"
echo alt >"$iso"
run ok 0
iso_ok
foreign_ok
[[ -z $(listing "$VARTMP") ]]

reset "Erfolg mit neuem Arbeitsordner"
run ok 0 "$tmp/base/w"
iso_ok
[[ ! -e $tmp/base/w ]]

reset "Fremde Daten im Arbeitsordner bleiben"
mkdir -p "$tmp/base/config" "$tmp/base/chroot" "$tmp/base/oraos-iso-fremd"
echo fremd | tee "$tmp/base/config/a" "$tmp/base/chroot/b" "$tmp/base/build.log" >/dev/null
before=$(listing "$tmp/base")
run ok 0 "$tmp/base"
iso_ok
[[ $(listing "$tmp/base") == "$before" ]]
run fail 1 "$tmp/base"
[[ $(<"$tmp/base/build.log") == fremd ]]
logs=("$tmp/base"/build-??????.log)
[[ ${#logs[@]} -eq 1 && $(<"${logs[0]}") == "Protokoll fail" ]]
rm -- "${logs[0]}"
[[ $(listing "$tmp/base") == "$before" ]]

reset "Fehler: Protokoll in der Ausgabe, alte ISO bleibt"
echo alt >"$iso"
run fail 1
[[ -z $(listing "$VARTMP") && $(<"$iso") == alt ]]
[[ $(listing "$dist") == "oraos-1.2.3-amd64.build.log oraos-1.2.3-amd64.iso" ]]
[[ $(<"$dist/oraos-1.2.3-amd64.build.log") == "Protokoll fail" ]]
foreign_ok

reset "Fehler in der CI: Protokoll unter ARBEITSORDNER/build.log"
run fail 1 "$tmp/base/w"
[[ $(listing "$tmp/base/w") == build.log && $(<"$tmp/base/w/build.log") == "Protokoll fail" ]]
[[ -z $(listing "$dist") ]]

reset "Keine ISO erzeugt"
run noiso 1
[[ -z $(listing "$VARTMP") && $(listing "$dist") == oraos-1.2.3-amd64.build.log ]]

reset "Fehler in lb config"
run configfail 5
[[ -z $(listing "$VARTMP")$(listing "$dist") ]]

reset "Ziel nicht ersetzbar"
mkdir "$iso"
run ok 1
[[ -z $(listing "$VARTMP") && -d $iso ]]
[[ $(listing "$dist") == "oraos-1.2.3-amd64.build.log oraos-1.2.3-amd64.iso" ]]

abort() { # abort MODUS SIGNAL EXITCODE
	local pid status=0
	# Hintergrundprozesse können ignorierte Signale erben (auch per nohup).
	MODE=$1 env --default-signal=HUP,INT,QUIT,TERM "$script" "$deb" "$dist" >"$tmp/run.log" 2>&1 &
	pid=$!
	for _ in {1..200}; do
		[[ ! -e $STATE/ready ]] || break
		/usr/bin/sleep 0.05
	done
	[[ -e $STATE/ready ]]
	kill "-$2" "$pid"
	wait "$pid" || status=$?
	[[ $status -eq $3 ]]
	if kill -0 "$(<"$STATE/child")" 2>/dev/null; then false; fi
	[[ -z $(listing "$VARTMP") && $(listing "$dist") == oraos-1.2.3-amd64.iso && $(<"$iso") == alt ]]
	foreign_ok
}
for signal in HUP:129 INT:130 QUIT:131 TERM:143; do
	reset "Abbruch mit ${signal%:*}"
	echo alt >"$iso"
	abort hang "${signal%:*}" "${signal#*:}"
	[[ -e $STATE/unmounted ]]
done
reset "Abbruch, live-build reagiert nicht"
echo alt >"$iso"
abort stubborn TERM 143

reset "Aktive Einhängung: Ordner bleibt stehen"
run mount 0 "$tmp/mit leer"
iso_ok
grep -q "noch etwas eingehängt" "$tmp/run.log"
kept=("$tmp/mit leer"/oraos-iso-??????)
[[ -f ${kept[0]}/chroot/file ]]
foreign_ok

reset "Einhängungen nicht lesbar: Ordner bleibt stehen"
run unreadable 0
iso_ok
grep -q "nicht prüfbar" "$tmp/run.log"
kept=("$VARTMP"/oraos-iso-??????)
[[ -f ${kept[0]}/chroot/file ]]

reset "Ausgetauschter Ordner: Symlink wird nicht verfolgt"
echo original >"$FOREIGN/build.log"
run swap 1
[[ -f $FOREIGN/build.log && $(<"$FOREIGN/build.log") == original ]]
rm -- "$FOREIGN/build.log"
grep -q "wurde ausgetauscht" "$tmp/run.log"
kept=("$VARTMP"/oraos-iso-??????)
[[ -L ${kept[0]} && -f ${kept[0]}.moved/chroot/file ]]
foreign_ok

reset "Nur Konfiguration"
export ORAOS_ISO_CONFIG_ONLY=1
run ok 0
kept=("$VARTMP"/oraos-iso-??????)
[[ -f ${kept[0]}/config/bootloaders/splash.svg ]]
grep -qF "${kept[0]}/config" "$tmp/run.log"
run ok 0 "$tmp/base/w"
[[ -f $tmp/base/w/config/bootloaders/splash.svg && -d $tmp/base/w/.build ]]
[[ $(find "$tmp/base/w" -mindepth 1 -maxdepth 1 | wc -l) -eq 2 ]]
echo fremd >"$tmp/base/w/config/eigenes"
run ok 0 "$tmp/base/w"
kept=("$tmp/base/w"/oraos-iso-??????)
[[ -f ${kept[0]}/config/bootloaders/splash.svg && $(<"$tmp/base/w/config/eigenes") == fremd ]]
[[ -z $(listing "$dist") && $(sort -u "$STATE/calls") == config ]]
run configfail 5 "$tmp/base/neu"
[[ ! -e $tmp/base/neu ]]
unset ORAOS_ISO_CONFIG_ONLY

reset "Rest nach SIGKILL: nur gemeldet, gezielt löschbar"
cleanup=(python3 -I scripts/dev/cleanup.py)
mkdir "$tmp/base"
MODE=hang "$script" "$deb" "$dist" "$tmp/base" >"$tmp/run.log" 2>&1 &
pid=$!
for _ in {1..200}; do
	[[ ! -e $STATE/ready ]] || break
	/usr/bin/sleep 0.05
done
kept=("$tmp/base"/oraos-iso-?????? "$dist"/.oraos-iso-??????)
[[ ${#kept[@]} -eq 2 && -f ${kept[0]}/.oraos-work && -f ${kept[1]}/.oraos-work ]]
kill -KILL "$pid"
wait "$pid" 2>/dev/null || true
# live-build lebt noch: Der Ordner ist in Arbeit und kein Rest.
if "${cleanup[@]}" select --yes "${kept[@]}" >"$tmp/run.log" 2>&1; then false; fi
grep -q "läuft noch" "$tmp/run.log"
kill -KILL -- "-$(ps -o pgid= "$(<"$STATE/child")" | tr -d ' ')"
while [[ $(ps -o stat= "$(<"$STATE/child")") == [!Z]* ]]; do /usr/bin/sleep 0.02; done
run ok 0 "$tmp/base"
grep -qF -- "${kept[0]}" "$tmp/run.log"
grep -qF -- "${kept[1]}" "$tmp/run.log"
[[ -f ${kept[0]}/chroot/file && -d ${kept[1]} && $(<"$iso") == iso-neu ]]
"${cleanup[@]}" select --yes "${kept[@]}" >"$tmp/run.log" 2>&1
[[ -z $(listing "$tmp/base") ]]
iso_ok
foreign_ok

# Echter Bind-Mount, nur in einem privaten Namensraum und ohne root.
reset "Echter Bind-Mount"
if unshare -rm true 2>/dev/null; then
	MODE=bind unshare -rm "$script" "$deb" "$dist" >"$tmp/run.log" 2>&1
	iso_ok
	grep -q "noch etwas eingehängt" "$tmp/run.log"
	kept=("$VARTMP"/oraos-iso-??????)
	[[ -f ${kept[0]}/chroot/file ]]
	foreign_ok
else
	echo "Übersprungen: echter Bind-Mount (keine Namensräume ohne root)"
fi
echo "ISO-Bereinigung OK"
