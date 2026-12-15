#!/usr/bin/env bash
# Erzeugt das Installationsskript für ein Release: setzt den Repository-Namen
# (owner/name) fest ein und trägt die Prüfsumme in SHA256SUMS ein.
#
#   installer/netinstall/render.sh <owner/name> <AUSGABEORDNER>
#   (normalerweise über:  make install-script REPO=owner/name)
set -euo pipefail

die() { echo "render: $*" >&2; exit 1; }

[[ $# -eq 2 ]] || die "Aufruf: $0 <owner/name> <AUSGABEORDNER>"
repo=$1 outdir=$2
# GitHub-Namen: Buchstaben, Ziffern, Punkt, Unterstrich, Bindestrich.
[[ $repo =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || die "Ungültiger Repository-Name: $repo"

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
mkdir -p "$outdir"
sed "s|@ORAOS_REPO@|$repo|g" "$here/install.sh" >"$outdir/install.sh"
chmod 0755 "$outdir/install.sh"
grep -q '@ORAOS_REPO@' "$outdir/install.sh" && die "Platzhalter nicht ersetzt"

# Prüfsumme ergänzen (ältere install.sh-Zeile vorher entfernen).
sums="$outdir/SHA256SUMS"
touch "$sums"
grep -v '  install\.sh$' "$sums" >"$sums.tmp" || true
(cd "$outdir" && sha256sum install.sh) >>"$sums.tmp"
mv "$sums.tmp" "$sums"
echo "→ $outdir/install.sh ($repo)"
