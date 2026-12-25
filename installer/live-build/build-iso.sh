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
chmod 0755 "$work"/config/hooks/normal/*.hook.*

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
