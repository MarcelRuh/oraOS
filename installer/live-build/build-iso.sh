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
#   - Debian 13 mit oraOS, Samba, Avahi, Docker und ZFS (Modul vorab übersetzt)
#   - Debian-Installer (grafisch), Standard-Eintrag im Startmenü:
#     „oraOS installieren“. Er kopiert das fertige System auf die gewählte Platte.
#   - „Rettungssystem“ (Live-System ohne Installation): nur Konsole,
#     orad und SSH starten dort nicht (Test: Kernel-Parameter oraos.live).
#
# Braucht: root, live-build, ca. 8 GB freien Platz und Internet (Debian-Spiegel).
# ORAOS_ISO_CONFIG_ONLY=1 erzeugt nur die live-build-Konfiguration (Prüfung).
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
work=${3:-$(mktemp -d /var/tmp/oraos-iso-XXXXXX)}
mkdir -p "$work"
work=$(readlink -f "$work")

# Ein alter Lauf im selben Ordner wird vollständig verworfen (lb clean räumt
# auch hängengebliebene Einhängungen in der Chroot auf).
if [[ -d $work/config ]]; then
	(cd "$work" && lb clean --purge >/dev/null 2>&1) || true
	rm -rf "$work/config"
fi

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
	--debian-installer live \
	--debian-installer-gui true \
	--apt-recommends false \
	--apt-indices false \
	--linux-packages "linux-image linux-headers" \
	--firmware-binary false \
	--firmware-chroot false \
	--memtest none \
	--checksums sha256 \
	--zsync false \
	--bootappend-live "boot=live components hostname=oraos username=oraos locales=de_DE.UTF-8 keyboard-layouts=de timezone=Europe/Berlin" \
	--iso-application "oraOS" \
	--iso-publisher "oraOS-Projekt" \
	--iso-volume "oraOS ${version:0:26}" \
	--image-name "oraos-$version" \
	>/dev/null

# Eigene Dateien: Paketliste, Installer-Antworten (preseed), Hook.
cp -a "$here/config/." "$work/config/"
chmod 0755 "$work"/config/hooks/normal/*.hook.*

# Das oraOS-Paket wird wie ein normales Paket in die Chroot installiert.
mkdir -p "$work/config/packages.chroot"
cp "$deb" "$work/config/packages.chroot/"

# --- Startmenü: „oraOS installieren“ ist der Standard ----------------------
# Vorlagen von live-build kopieren und anpassen. Jede Änderung wird geprüft,
# damit eine neue live-build-Version nicht unbemerkt das Menü verändert.
bl="$work/config/bootloaders"
mkdir -p "$bl"
cp -a /usr/share/live/build/bootloaders/{isolinux,syslinux_common,grub-pc} "$bl/"

edit() { # edit DATEI SED-AUSDRUCK ERWARTETER-TEXT
	sed -i -e "$2" "$1"
	grep -qF -- "$3" "$1" || die "Startmenü-Vorlage hat sich geändert: $1 (erwartet: $3)"
}
# BIOS (syslinux/isolinux) – ohne Umlaute, die Schrift dort kennt keine.
edit "$bl/syslinux_common/live.cfg.in" \
	'/menu default/d; s/\^Live system (@FLAVOUR@)/^Rettungssystem (ohne Installation)/; s/Live system (@FLAVOUR@ fail-safe mode)/Rettungssystem (abgesicherter Modus)/' \
	'Rettungssystem (ohne Installation)'
if grep -q 'menu default' "$bl/syslinux_common/live.cfg.in"; then die "live.cfg.in: Standard-Eintrag nicht entfernt"; fi
edit "$bl/syslinux_common/install_gui.cfg" \
	'0,/menu label Start ^installer$/s//menu label oraOS ^installieren\n\tmenu default/; s/menu label Start installer with ^speech synthesis/menu label oraOS installieren mit ^Sprachausgabe/' \
	'menu label oraOS ^installieren'
grep -q 'menu default' "$bl/syslinux_common/install_gui.cfg" || die "install_gui.cfg: Standard-Eintrag fehlt"
edit "$bl/syslinux_common/menu.cfg" "s/^menu title Boot menu/menu title oraOS $version/" "menu title oraOS"
# UEFI (GRUB)
edit "$bl/grub-pc/install_start_gui.cfg" \
	"s/^menuentry 'Start installer' --hotkey=i {/menuentry 'oraOS installieren' --hotkey=i --id oraos-install {/; s/^menuentry 'Start installer with speech synthesis'/menuentry 'oraOS installieren mit Sprachausgabe'/" \
	"--id oraos-install"
edit "$bl/grub-pc/config.cfg" 's/^set default=0$/set default=oraos-install/' 'set default=oraos-install'

# --- Bauen -------------------------------------------------------------------
if [[ -n ${ORAOS_ISO_CONFIG_ONLY:-} ]]; then
	say "Nur Konfiguration (ORAOS_ISO_CONFIG_ONLY): $work/config"
	exit 0
fi
say "Baue die ISO (dauert 20–40 Minuten, Protokoll: $work/build.log)"
if ! lb build >"$work/build.log" 2>&1; then
	tail -n 60 "$work/build.log" >&2
	die "lb build fehlgeschlagen (vollständiges Protokoll: $work/build.log)"
fi

shopt -s nullglob
isos=("$work"/oraos-"$version"*.iso)
[[ ${#isos[@]} -eq 1 ]] || die "ISO nicht gefunden (Protokoll: $work/build.log)"

iso="oraos-$version-amd64.iso"
mv -f "${isos[0]}" "$out/$iso"
(cd "$out" && sha256sum "$iso" >"$iso.sha256")
say "Fertig: $out/$iso ($(du -h "$out/$iso" | cut -f1))"
