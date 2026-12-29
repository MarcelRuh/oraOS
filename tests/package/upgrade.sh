#!/usr/bin/env bash
# Aus dem Repo-Stamm aufrufen. Nur den signierten Vorgänger und die schon
# gebaute AMD64-Datei verwenden. Kein Zugriff auf produktive Signierschlüssel.
set -euo pipefail
version=$1
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
new=oraos_${version}_amd64.deb
candidate=${2:-dist}/$new
test -f "$candidate"
# shellcheck source=scripts/dev/workdir.sh
source scripts/dev/workdir.sh "${TMPDIR:-/tmp}" oraos-build.
# Bei einem erneuten Lauf zum selben Tag ebenfalls einen echten Wechsel testen.
gh release list --repo "$GITHUB_REPOSITORY" --exclude-drafts --exclude-pre-releases \
    --limit 100 --json tagName --jq '.[].tagName' >"$work/tags"
old=
while read -r tag; do
    if [[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] && dpkg --compare-versions "${tag#v}" lt "$version"; then
        old=${tag#v}
        break
    fi
done < <(sort -Vr "$work/tags")
[[ -n $old ]] || { echo "Kein veröffentlichtes Vorgängerpaket für $version gefunden." >&2; exit 1; }
prev=oraos_${old}_amd64.deb
echo "Update von $old auf $version"
gh release download "v$old" --repo "$GITHUB_REPOSITORY" -D "$work" \
    -p "$prev" -p SHA256SUMS -p SHA256SUMS.sig
unset GH_TOKEN
openssl pkeyutl -verify -pubin -inkey backend/internal/system/release.pub -rawin \
    -in "$work/SHA256SUMS" -sigfile "$work/SHA256SUMS.sig"
(
    cd "$work"
    awk -v file="$prev" '$2 == file { print }' SHA256SUMS | cmp - <(sha256sum "$prev")
)
cp "$candidate" tests/package/upgrade.py "$work/"
# Nur die Testkopie des alten Update-Skripts bekommt diesen flüchtigen Schlüssel.
openssl genpkey -algorithm ED25519 -out "$work/key"
openssl pkey -in "$work/key" -pubout -out "$work/test.pub"
(cd "$work" && sha256sum "$new" >pending.sums)
openssl pkeyutl -sign -inkey "$work/key" -rawin -in "$work/pending.sums" -out "$work/pending.sig"
rm -- "$work/key"
# Debian 13, ohne Host-Mounts, Docker-Socket oder GitHub-Zugang im Gast.
tar -C "$work" -cf - "$prev" "$new" test.pub pending.sums pending.sig upgrade.py |
    docker run --rm -i --init --workdir /tmp/check -e DEBIAN_FRONTEND=noninteractive \
    debian@sha256:db311a288aef4e4e0a3c2c1de9a948150774c7a16ac449fc117c899faff8902c \
    bash -euc '
        tar xf -
        test ! -d /run/systemd/system
        apt-get -o Acquire::Retries=3 update -qq
        apt-get -o Acquire::Retries=3 install -y --no-install-recommends \
            python3-requests "./oraos_${1}_amd64.deb" >install.log 2>&1 || { tail -60 install.log; exit 1; }
        python3 -I -u upgrade.py "$1" "$2"
    ' check "$old" "$version"
