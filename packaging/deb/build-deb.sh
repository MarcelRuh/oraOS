#!/usr/bin/env bash
# Baut das Debian-Paket „oraos“ aus dem fertig gebauten orad-Binary.
#
#   packaging/deb/build-deb.sh <VERSION> <ORAD-BINARY> <AUSGABEORDNER>
#   (normalerweise über:  make deb VERSION=0.1.0)
#
# Ergebnis im Ausgabeordner:
#   oraos_<VERSION>_amd64.deb   – das Paket
#   SHA256SUMS                  – Prüfsumme (wird neu geschrieben)
#
# Bewusst ohne debhelper: Das Paket ist klein, und so baut es auf jedem
# Debian/Ubuntu (auch im GitHub-Runner) nur mit dpkg-deb.
set -euo pipefail

die() { echo "build-deb: $*" >&2; exit 1; }

[[ $# -eq 3 ]] || die "Aufruf: $0 <VERSION> <ORAD-BINARY> <AUSGABEORDNER>"
version=$1 binary=$2 outdir=$3

# Repo-Wurzel = zwei Ebenen über diesem Skript.
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo=$(cd "$here/../.." && pwd)

# --- Version in eine gültige Debian-Version umwandeln -------------------------
# Tags heißen v1.2.3 → 1.2.3. Ohne Tag liefert `git describe` nur einen
# Commit-Hash (z. B. ee55171-dirty); Debian-Versionen müssen mit einer Ziffer
# beginnen, daher 0.0.0~git… („~“ sortiert vor jeder echten Version).
version=${version#v}
if [[ ! $version =~ ^[0-9] ]]; then
	version="0.0.0~git${version//-/.}"
fi
[[ $version =~ ^[0-9][0-9A-Za-z.+~-]*$ ]] || die "Ungültige Version: $version"

[[ -f $binary ]] || die "orad-Binary fehlt: $binary (zuerst: make build)"
command -v dpkg-deb >/dev/null || die "dpkg-deb fehlt (sudo apt-get install dpkg)"

# --- Paketinhalt zusammenstellen ------------------------------------------------
root=$(mktemp -d)
chmod 0755 "$root"   # mktemp legt 0700 an – das Paket-Wurzelverzeichnis muss 0755 sein
trap 'rm -rf "$root"' EXIT

install -D -m 0755 "$binary"                             "$root/usr/sbin/orad"
install -D -m 0644 "$repo/packaging/systemd/orad.service" "$root/usr/lib/systemd/system/orad.service"
install -D -m 0644 "$here/orad.default"                  "$root/etc/default/orad"
install -D -m 0644 "$here/copyright"                     "$root/usr/share/doc/oraos/copyright"
install -D -m 0644 "$repo/README.md"                     "$root/usr/share/doc/oraos/README.md"
install -D -m 0644 "$repo/ARCHITECTURE.md"               "$root/usr/share/doc/oraos/ARCHITECTURE.md"

install -d -m 0755 "$root/DEBIAN"
for script in postinst prerm postrm; do
	install -m 0755 "$here/$script" "$root/DEBIAN/$script"
done
# /etc/default/orad gehört dem Nutzer: dpkg fragt bei Updates nach, statt
# eigene Änderungen zu überschreiben.
echo "/etc/default/orad" >"$root/DEBIAN/conffiles"

installed_size=$(du -sk --exclude=DEBIAN "$root" | cut -f1)
homepage=""
if [[ -n ${ORAOS_REPO:-} ]]; then
	homepage="Homepage: https://github.com/${ORAOS_REPO}"
fi

# Feldreihenfolge wie bei Debian üblich; die Beschreibung ist absichtlich
# deutlich: Das ist eine Vorschau, kein fertiges NAS-System.
{
	echo "Package: oraos"
	echo "Version: $version"
	echo "Architecture: amd64"
	echo "Maintainer: oraOS-Projekt <dev@oraos.local>"
	echo "Installed-Size: $installed_size"
	echo "Depends: systemd"
	echo "Section: admin"
	echo "Priority: optional"
	[[ -n $homepage ]] && echo "$homepage"
	echo "Description: oraOS - einfaches Betriebssystem fuer Heimserver und NAS"
	echo " oraOS macht aus einem Debian-13-Rechner einen Heimserver mit ZFS,"
	echo " Freigaben und App-Store, bedienbar ueber eine Weboberflaeche."
	echo " ."
	echo " VORSCHAUVERSION: enthaelt bisher nur den Hintergrunddienst orad."
	echo " Nicht fuer echte Daten verwenden."
} >"$root/DEBIAN/control"

# --- Bauen -------------------------------------------------------------------------
mkdir -p "$outdir"
deb="oraos_${version}_amd64.deb"
# Reproduzierbare Zeitstempel: Zeit des letzten Commits (falls git vorhanden).
SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git -C "$repo" log -1 --format=%ct 2>/dev/null || date +%s)}
export SOURCE_DATE_EPOCH
dpkg-deb --root-owner-group -Zxz --build "$root" "$outdir/$deb" >/dev/null

(cd "$outdir" && sha256sum "$deb" >SHA256SUMS)
echo "→ $outdir/$deb"
