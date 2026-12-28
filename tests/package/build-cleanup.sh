#!/usr/bin/env bash
# Ausschließlich in einer eigenen Projektkopie testen, auch gegen ältere Makefiles.
set -euo pipefail
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cd "$(dirname "$0")/../.."
mkdir -p "$tmp"/{repo/{build/dev-data,dist,backend/internal/webui/dist,web/node_modules,scripts/dev,packaging/deb},bin,scratch}
cp Makefile "$tmp/repo/"
cp scripts/dev/{build.sh,workdir.sh,cleanup.py} "$tmp/repo/scripts/dev/"
cd "$tmp/repo"
export TMPDIR="$tmp/scratch" PATH="$tmp/bin:$PATH"
echo original >build/dev-data/store
echo original >backend/internal/webui/dist/original
echo original >dist/old
echo original >build/orad
ln -s "$PWD/build/dev-data" build/arm64
cat >"$tmp/bin/go" <<'STUB'
#!/usr/bin/env bash
set -eu
if [[ $1 == env ]]; then echo amd64; exit; fi
[[ $1 == build ]]
while [[ $1 != -o ]]; do shift; done
printf '%s' "$GOARCH" >"$2"
if [[ $GOARCH == "$FAIL_ARCH" ]]; then exit 13; fi
STUB
cat >"$tmp/bin/npm" <<'STUB'
#!/usr/bin/env bash
set -eu
out=dist
while (( $# )); do
    if [[ $1 == --outDir ]]; then out=$2; break; fi
    shift
done
mkdir -p "$out/assets"
echo page >"$out/index.html"
echo script >"$out/assets/app.js"
STUB
cat >packaging/deb/build-deb.sh <<'STUB'
#!/usr/bin/env bash
set -eu
[[ $(cat "$2") == "$ARCH" ]]
mkdir -p "$3"
name="oraos_$1_$ARCH.deb"
cp "$2" "$3/$name"
(cd "$3" && sha256sum "$name" >SHA256SUMS)
STUB
cat >"$tmp/bin/dpkg-deb" <<'STUB'
#!/usr/bin/env bash
set -eu
[[ $1 == -f && $3 == Architecture ]]
cat "$2"
STUB
chmod +x "$tmp/bin/"* packaging/deb/build-deb.sh
make_test() {
    make --no-print-directory VERSION=1.2.3 COMMIT=test ARCH=amd64 GO=go \
        BUILD_DIR=build DIST_DIR=dist "$@"
}
clean_state() {
    [[ -z $(ls -A "$TMPDIR") ]]
    [[ $(cat build/orad) == original && $(cat build/dev-data/store) == original ]]
    [[ -L build/arm64 && ! -e build/dev-data/orad && ! -e web/dist ]]
    [[ $(cat backend/internal/webui/dist/original) == original && $(cat dist/old) == original ]]
}
export FAIL_ARCH=''
make_test build
clean_state
make_test check-build REPO=
[[ $(ls -A dist) == old ]]
clean_state
# Zwei Läufe mit gemeinsamem Elternordner dürfen einander nicht aufräumen.
bash scripts/dev/build.sh -- bash -eu -c '
    echo "$TMPDIR" >first
    touch "$TMPDIR/marker"
    for ((i=0;i<200;i++)); do
        [[ ! -f finished ]] || break
        sleep 0.02
    done
    [[ -f finished && -f $TMPDIR/marker ]]
' &
pid=$!
for ((i=0;i<200;i++)); do [[ ! -s first ]] || break; sleep 0.02; done
bash scripts/dev/build.sh -- bash -eu -c '
    [[ $TMPDIR != "$(cat first)" ]]
    ln -s "$PWD/build/dev-data" "$TMPDIR/link"
'
touch finished
wait "$pid"
clean_state
# Die Signalbehandlung darf auch dann keinen Erfolg melden, wenn der
# abgebrochene Unterprozess selbst erfolgreich beendet wurde.
rc=0
bash scripts/dev/build.sh -- bash -c 'touch "$TMPDIR/unfinished"; kill -TERM "$PPID"' || rc=$?
[[ $rc == 143 ]]
clean_state
export FAIL_ARCH=arm64
if make_test deb-all >"$tmp/failure.log" 2>&1; then exit 1; fi
clean_state
[[ $(ls -A dist) == old ]]
export FAIL_ARCH=''
make_test deb-all
clean_state
(cd dist && sha256sum -c SHA256SUMS && [[ $(wc -l <SHA256SUMS) == 2 ]])
make_test binary BUILD_DIR=exported
[[ $(cat exported/orad) == amd64 ]]
clean_state
# Bei einem ausgetauschten Arbeitsordner darf das Ersatzverzeichnis nicht
# gelöscht werden, selbst wenn es denselben Namen trägt.
if bash scripts/dev/build.sh -- bash -eu -c '
    echo "$TMPDIR" >swapped
    mv "$TMPDIR" "$TMPDIR.old"
    mkdir "$TMPDIR"
    touch "$TMPDIR/preserve"
' 2>"$tmp/swap.log"; then exit 1; fi
[[ -f $(cat swapped)/preserve ]]
echo "Build-Bereinigung OK"
