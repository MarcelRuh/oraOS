#!/usr/bin/env bash
# Aufruf über Makefile. Nur das Ergebnis eines ausdrücklich gewählten
# Ausgabeziels verlässt den privaten Arbeitsordner.
set -euo pipefail
# Auch für lokale Prüfungen mit mehreren Schritten. Der Befehl legt alle
# kurzlebigen Dateien unter $TMPDIR ab und wartet auf seine Unterprozesse.
# shellcheck source=scripts/dev/workdir.sh
source "$(dirname -- "$0")/workdir.sh" "${TMPDIR:-/tmp}" oraos-build.
export TMPDIR="$work"
if [[ $1 == -- ]]; then
    shift
    (( $# )) || { echo "Aufruf: $0 -- BEFEHL [ARGUMENT…]" >&2; exit 2; }
    "$@"
    exit 0
fi

target=$1
case "$target" in
    build|binary|package|deb) architectures=("$ARCH") ;;
    deb-all|check-build) architectures=(amd64 arm64) ;;
    *) exit 2 ;;
esac
for arch in "${architectures[@]}"; do
    case "$arch" in amd64|arm64) ;; *) echo "Ungültige Zielarchitektur: $arch" >&2; exit 2 ;; esac
done

out="$work/dist"
flags=()
if [[ $target == deb || $target == deb-all || $target == check-build ]]; then
    # Go liest nur für diesen Build die frische Oberfläche ein. Kein Austausch
    # von Dateien unter laufenden Tests oder parallel gebauten Paketen.
    (cd web && npm run build -- --outDir "$work/web")
    python3 -I - "$work/web" >"$work/overlay.json" <<'PY'
import json
from pathlib import Path
import sys

web = Path(sys.argv[1])
dist = Path('backend/internal/webui/dist').resolve()
if not (web / 'index.html').is_file():
    sys.exit('Web-Build unvollständig')
# Vormalige Entwicklungs-Assets ausblenden, auch wenn ihre Hashes abweichen.
files = {str(f): '' for f in dist.rglob('*') if f.is_file() and f.name not in ('.gitkeep', '.gitignore')}
files.update({str(dist / f.relative_to(web)): str(f) for f in web.rglob('*') if f.is_file()})
print(json.dumps({'Replace': files}))
PY
    flags+=("-overlay=$work/overlay.json")
fi

for arch in "${architectures[@]}"; do
    binary="$work/orad"
    (cd backend && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
        "$GO" build -trimpath "${flags[@]}" -ldflags "$LDFLAGS" -o "$binary" ./cmd/orad)
    test -s "$binary"
    case "$target" in
        build) echo "orad ($arch, $VERSION) gebaut, Prüfbuild wird entfernt." ;;
        binary)
            dest=${BUILD_DIR:?}
            if [[ $arch == arm64 ]]; then dest="$dest/arm64"; fi
            mkdir -p -- "$dest"
            mv -fT -- "$binary" "$dest/orad"
            echo "→ $dest/orad ($VERSION)"
            ;;
        *)
            ARCH="$arch" packaging/deb/build-deb.sh "$VERSION" "$binary" "$out"
            rm -- "$binary"
            ;;
    esac
done
if [[ $target == build || $target == binary ]]; then exit 0; fi

# Erst nach erfolgreichem Bau und Prüfung aller Pakete an den Aufrufer übergeben.
packages=()
for arch in "${architectures[@]}"; do
    matches=("$out"/oraos_*_"$arch".deb)
    [[ ${#matches[@]} == 1 && -f ${matches[0]} ]]
    [[ $(dpkg-deb -f "${matches[0]}" Architecture) == "$arch" ]]
    packages+=("${matches[0]##*/}")
done
(cd "$out" && sha256sum "${packages[@]}" >SHA256SUMS)
if [[ $target == check-build && -n $REPO ]]; then
    installer/netinstall/render.sh "$REPO" "$out"
    bash -n "$out/install.sh"
fi
(cd "$out" && sha256sum -c SHA256SUMS)
if [[ $target != check-build ]]; then
    mkdir -p -- "${DIST_DIR:?}"
    for name in "${packages[@]}" SHA256SUMS; do
        mv -fT -- "$out/$name" "$DIST_DIR/$name"
        echo "→ $DIST_DIR/$name"
    done
fi
