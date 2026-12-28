#!/usr/bin/env bash
# Baut die oraOS-Installations-ISO (Debian 13 „Trixie“, amd64) mit live-build.
#
#   sudo installer/live-build/build-iso.sh dist/oraos_<VERSION>_amd64.deb [AUSGABE] [ARBEITSORDNER]
#   (normalerweise über:  make iso VERSION=<VERSION>)
#
# Ergebnis in AUSGABE (Standard: Ordner des Pakets):
#   oraos-<VERSION>-amd64.iso          – für USB-Stick (Etcher, dd) und VMs
#   oraos-<VERSION>-amd64.iso.sha256   – Prüfsumme
#
# Inhalt der ISO:
#   - Debian 13 mit oraOS, Samba, Avahi, Docker und ZFS (Quelltext, übersetzt
#     wird auf dem Zielrechner)
#   - eigener oraOS-Installer (Standard-Eintrag im Startmenü „oraOS
#     installieren“, Kernel-Parameter oraos.install): orad installer zeigt die
#     Installer-Oberfläche auf dem Bildschirm (Kiosk: Cage + Firefox ESR) und – mit
#     Zugangscode – per HTTPS im Netzwerk. Er kopiert das fertige System auf
#     die gewählte Platte.
#   - „Rettungssystem“ (Live-System ohne Installation): nur Konsole,
#     orad und SSH starten dort nicht (Test: Kernel-Parameter oraos.live).
#   - Startmenüs (GRUB für UEFI, syslinux für BIOS) und Startbild im ora-Stil:
#     config/bootloaders/
#
# Braucht: root, live-build, ca. 8 GB freien Platz und Internet (Debian-Spiegel).
# ORAOS_ISO_CONFIG_ONLY=1 erzeugt nur die live-build-Konfiguration (Prüfung);
# sie bleibt liegen, weil sie dann das Ergebnis ist.
#
# Gebaut wird immer in einem eigenen Ordner oraos-iso-XXXXXX, in ARBEITSORDNER
# (Standard: /var/tmp). Er verschwindet nach Erfolg, Fehler und Abbruch. Anderes in
# ARBEITSORDNER bleibt unberührt. Nach einem Fehler liegt das Protokoll in
# ARBEITSORDNER/build.log, ohne drittes Argument in AUSGABE/oraos-<VERSION>-amd64.build.log.
# Reste nach SIGKILL oder Stromausfall meldet der nächste Lauf (scripts/dev/cleanup.py).
set -euo pipefail

die() { echo "build-iso: $*" >&2; exit 1; }
say() { echo "→ $*"; }

[[ $(id -u) -eq 0 ]] || die "bitte mit sudo starten"
[[ $# -ge 1 ]] || die "Aufruf: $0 <oraos_…_amd64.deb> [AUSGABE] [ARBEITSORDNER]"
command -v lb >/dev/null || die "live-build fehlt (apt-get install live-build)"

deb=$(readlink -f "$1")
[[ -f $deb ]] || die "Paket fehlt: $1"
name=$(basename "$deb")
[[ $name =~ ^oraos_([0-9][0-9A-Za-z.+~-]*)_amd64\.deb$ ]] || die "unerwarteter Paketname: $name"
version=${BASH_REMATCH[1]}

out=$(readlink -f "${2:-$(dirname "$deb")}")
mkdir -p "$out"
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# --- Aufräumen -----------------------------------------------------------------
work='' work_id='' stage='' stage_id='' base='' base_new='' lb_done='' keep_work=''

hint() { echo "build-iso: Hinweis: $*" >&2; }

# Gerät, Inode und Anlagezeit: erkennt ausgetauschte Ordner und Symlinks.
folder_id() { stat -c '%d:%i:%w' -- "$1" 2>/dev/null; }

# Löscht nur einen selbst angelegten, nicht ausgetauschten Ordner ohne
# Einhängungen. Bind-Mounts vom selben Dateisystem erkennt rm nicht, deshalb
# entscheidet mountinfo. Im Zweifel bleibt der Ordner stehen.
remove_own() { # remove_own ORDNER KENNUNG
	local dir=$1 id=$2 path mounts
	[[ -n $dir ]] || return 0
	[[ -e $dir || -L $dir ]] || return 0
	if [[ -z $id || $(folder_id "$dir") != "$id" ]] || ! path=$(readlink -e -- "$dir"); then
		hint "$dir wurde ausgetauscht und bleibt stehen"
		return 0
	fi
	[[ $(ls -A -- "$dir") != .oraos-work ]] || rm -f -- "$dir/.oraos-work"
	# Leer: rmdir genügt und scheitert an einer Einhängung von selbst.
	rmdir -- "$dir" 2>/dev/null && return 0
	if ! mounts=$(cat /proc/self/mountinfo) || [[ -z $mounts ]]; then
		hint "Einhängungen nicht prüfbar, $dir bleibt stehen"
		return 0
	fi
	# Schreibweise des Kernels für Sonderzeichen in mountinfo.
	path=${path//\\/"\\134"}
	path=${path// /"\\040"}
	path=${path//$'\t'/"\\011"}
	path=${path//$'\n'/"\\012"}
	if [[ $mounts == *" $path "* || $mounts == *" $path/"* ]]; then
		hint "In $dir ist noch etwas eingehängt (siehe findmnt), der Ordner bleibt stehen. Erst aushängen, dann löschen."
		return 0
	fi
	rm -rf --one-file-system -- "$dir" 2>/dev/null || hint "$dir ließ sich nicht vollständig löschen"
}

# Sperre und Kennung für scripts/dev/cleanup.py. live-build erbt die Sperre. Ist
# sie frei und die Kennung noch da, endete der Lauf durch SIGKILL oder Stromausfall.
mark_own() { # mark_own ORDNER
	local fd
	exec {fd}<"$1"
	flock -w 5 "$fd" || return 0
	printf '%s %s\n' "${1##*/}" "$(stat -c %i -- "$1")" >"$1/.oraos-work"
	sync -- "$1/.oraos-work" "$1" || true
}

# Beendet live-build samt Kindprozessen und wartet, bis es seine Einhängungen
# gelöst hat. Vorher darf der Ordner nicht verschwinden.
stop_build() {
	local pid=${!:-} i
	[[ -n $pid && -z $lb_done ]] || return 0
	echo "build-iso: Abbruch, beende live-build …" >&2
	for ((i = 0; i < 300; i++)); do
		kill -0 -- "-$pid" 2>/dev/null || kill -0 "$pid" 2>/dev/null || return 0
		# Wiederholen: live-build macht nach dem ersten TERM manchmal weiter.
		((i % 100)) || kill -TERM -- "-$pid" 2>/dev/null || kill -TERM "$pid" 2>/dev/null
		sleep 0.1
	done
	kill -KILL -- "-$pid" 2>/dev/null
	wait "$pid" 2>/dev/null
}

own_work() {
	[[ -n $work_id && $(folder_id "$work") == "$work_id" ]]
}

# Rettet das Protokoll vor dem Löschen, ohne eine vorhandene Datei zu ersetzen.
save_log() {
	local log=$work/build.log dir=${base:-$out} name=build tmp=''
	own_work && [[ -f $log && ! -L $log ]] || return 0
	[[ -n $base ]] || name=oraos-$version-amd64.build
	if tmp=$(mktemp "$dir/$name-XXXXXX.log" 2>/dev/null) && mv -fT -- "$log" "$tmp" 2>/dev/null; then
		mv -nT -- "$tmp" "$dir/$name.log" 2>/dev/null
		[[ -e $tmp ]] || tmp=$dir/$name.log
		echo "build-iso: vollständiges Protokoll: $tmp" >&2
	else
		[[ -z $tmp ]] || rm -f -- "$tmp"
		hint "Protokoll ließ sich nicht sichern"
	fi
}

cleanup() { # cleanup EXITCODE
	trap '' HUP INT QUIT PIPE TERM
	trap - EXIT
	set +e
	cd /
	stop_build
	# Bei einem Abbruch (über 128) ist das Protokoll uninteressant.
	[[ $1 -eq 0 || $1 -gt 128 ]] || save_log
	remove_own "$stage" "$stage_id"
	[[ -n $keep_work ]] || remove_own "$work" "$work_id"
	# rmdir entfernt nur einen leeren Ordner.
	[[ -z $base_new ]] || rmdir -- "$base" 2>/dev/null
	exit "$1"
}
trap 'cleanup $?' EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 131' QUIT
trap 'exit 141' PIPE
trap 'exit 143' TERM

if [[ -n ${3:-} ]]; then
	[[ -d $3 ]] || base_new=1
	mkdir -p -- "$3"
	base=$(readlink -f -- "$3")
fi
# Reste früherer Läufe nur melden. Python ist für den Bau selbst nicht nötig.
helper=$here/../../scripts/dev/cleanup.py
if [[ -f $helper ]] && command -v python3 >/dev/null; then
	python3 -I "$helper" hint --dir "${base:-/var/tmp}" --dir "$out" || true
fi
work=$(mktemp -d "${base:-/var/tmp}/oraos-iso-XXXXXX") work_id=$(folder_id "$work")
mark_own "$work"
if [[ -z ${ORAOS_ISO_CONFIG_ONLY:-} ]]; then
	# Schon jetzt anlegen: ein nicht beschreibbarer Ausgabeordner fällt sofort auf.
	stage=$(mktemp -d "$out/.oraos-iso-XXXXXX") stage_id=$(folder_id "$stage")
	mark_own "$stage"
fi

# Kernel-Parameter aller Einträge im Startmenü (oraos.install fügen die
# Menüs selbst hinzu: config/bootloaders/).
# Auf der ISO liegt ZFS nur als Quelltext. Nur beim Live-Start den
# automatischen Import auslassen. Der Installer erzeugt eine eigene GRUB-Konfiguration.
append="boot=live components hostname=oraos username=oraos locales=de_DE.UTF-8 keyboard-layouts=de timezone=Europe/Berlin systemd.mask=zfs.target"

cd "$work"
say "live-build-Konfiguration in $work (oraOS $version)"
lb config \
	--mode debian \
	--distribution trixie \
	--architectures amd64 \
	--archive-areas "main contrib non-free-firmware" \
	--security true \
	--updates true \
	--binary-images iso-hybrid \
	--debian-installer none \
	--apt-recommends false \
	--apt-indices false \
	--linux-packages "linux-image linux-headers" \
	--firmware-binary false \
	--firmware-chroot false \
	--memtest none \
	--checksums sha256 \
	--zsync false \
	--bootappend-live "$append" \
	--bootappend-live-failsafe "$append nomodeset noapic noapm nomce nosplash" \
	--iso-application "oraOS" \
	--iso-publisher "oraOS-Projekt" \
	--iso-volume "oraOS ${version:0:26}" \
	--image-name "oraos-$version" \
	>/dev/null

# Eigene Dateien: Paketliste, Hooks, Startmenüs und Startbild.
cp -a "$here/config/." "$work/config/"
# lb config verlinkt hier auch System-Hooks. Deren Rechte bleiben unverändert.
find "$work/config/hooks/normal" -maxdepth 1 -type f -name '*-oraos*.hook.*' -exec chmod 0755 -- {} +

# Das oraOS-Paket wird wie ein normales Paket in die Chroot installiert.
mkdir -p "$work/config/packages.chroot"
cp "$deb" "$work/config/packages.chroot/"

# --- Startmenü: „oraOS installieren“ ist der Standard ----------------------
# Die Menüs liegen fertig in config/bootloaders/ (ersetzen die Vorlagen von
# live-build). Symbol und Version ins Startbild einbetten, damit live-build
# beim Rendern keine externen Dateien benötigt.
bl="$work/config/bootloaders"
icon=$(base64 -w0 "$here/../../web/public/oraos-icon.png")
[[ -n $icon ]] || die "Startbild: oraOS-Symbol fehlt"
printf 's|@ORAOS_ICON@|%s|g\n' "$icon" | sed -i -e "s|@ORAOS_VERSION@|$version|g" -f - "$bl/splash.svg"
need() { # need DATEI TEXT
	grep -qF -- "$2" "$1" || die "Startmenü: $1 enthält nicht: $2"
}
need "$bl/grub-pc/grub.cfg" "--id oraos-install "
need "$bl/grub-pc/grub.cfg" "oraos.install"
need "$bl/grub-pc/config.cfg" "set default=oraos-install"
need "$bl/syslinux_common/live.cfg.in" "oraos.install"
need "$bl/syslinux_common/live.cfg.in" "menu default"
need "$bl/isolinux/isolinux.cfg" "include menu.cfg"
need "$bl/splash.svg" "$version"
need "$bl/splash.svg" "data:image/png;base64,iVBORw0KGgo"
if grep -q "@ORAOS_" "$bl/splash.svg"; then die "Startbild: Platzhalter nicht ersetzt"; fi

# --- Bauen -------------------------------------------------------------------
if [[ -n ${ORAOS_ISO_CONFIG_ONLY:-} ]]; then
	trap '' HUP INT QUIT TERM
	rm -f -- "$work/.oraos-work" # bleibt absichtlich, also kein Rest
	if [[ -n $base ]]; then
		# Wie bisher direkt in ARBEITSORDNER ablegen, wenn dort sonst nichts liegt.
		shopt -s nullglob dotglob
		entries=("$base"/*)
		if [[ ${#entries[@]} -eq 1 ]]; then
			cd /
			mv -n -t "$base" -- "$work"/*
			rmdir -- "$work"
			work=$base
		fi
	fi
	keep_work=1
	say "Nur Konfiguration (ORAOS_ISO_CONFIG_ONLY): $work/config"
	exit 0
fi
say "Baue die ISO (dauert 20–40 Minuten, Protokoll: $work/build.log)"
# Eigene Prozessgruppe und wait: So wirkt ein Abbruch sofort und erreicht auch
# die Kindprozesse von live-build (stop_build).
setsid lb build >"$work/build.log" 2>&1 </dev/null &
lb_status=0
wait "$!" || lb_status=$?
lb_done=1
own_work || die "Arbeitsordner wurde ausgetauscht"
if [[ $lb_status -ne 0 ]]; then
	if [[ ! -L build.log && -f build.log ]]; then tail -n 60 build.log >&2 || true; fi
	die "lb build fehlgeschlagen (Exit-Code $lb_status)"
fi

shopt -s nullglob
isos=("$work"/oraos-"$version"*.iso)
[[ ${#isos[@]} -eq 1 ]] || die "ISO nicht gefunden"

# Erst vollständig neben das Ziel legen, dann umbenennen: So bleibt bei Fehler
# oder Abbruch keine halbe ISO liegen und eine ältere erhalten.
iso="oraos-$version-amd64.iso"
mv -fT -- "${isos[0]}" "$stage/$iso"
(cd "$stage" && sha256sum "$iso" >"$iso.sha256")
trap '' HUP INT QUIT TERM
mv -fT -- "$stage/$iso" "$out/$iso"
mv -fT -- "$stage/$iso.sha256" "$out/$iso.sha256"
say "Fertig: $out/$iso ($(du -h "$out/$iso" | cut -f1))"
