#!/usr/bin/env bash
# Die Helfer des Installers ohne Root, Netzwerk und apt testen.
set -euo pipefail
script=installer/netinstall/install.sh
[[ $(tail -n1 "$script") == 'main "$@"' ]]
# shellcheck source=/dev/null
source <(sed '$d' "$script")
[[ $(header_package amd64 6.12.0-amd64) == linux-headers-amd64 ]]
[[ $(header_package arm64 6.12.0-arm64) == linux-headers-arm64 ]]
[[ $(header_package arm64 6.12.0-cloud-arm64) == linux-headers-cloud-arm64 ]]
[[ $(header_package amd64 6.12.0-cloud-amd64) == linux-headers-cloud-amd64 ]]
[[ $(header_package arm64 6.18.65+rpt-rpi-2712) == linux-headers-rpi-2712 ]]
[[ $(header_package arm64 6.18.65+rpt-rpi-v8) == linux-headers-rpi-v8 ]]
sums=$(mktemp)
trap 'rm -f -- "$sums"' EXIT
hash=$(printf '%064d' 0)
echo "$hash  oraos_0.72.0_amd64.deb" >"$sums"
if package_line arm64 "$sums"; then exit 1; fi
{
	echo "$hash  oraos_0.72.0_arm64.deb"
	echo "$hash  oraos-0.72.0-raspberrypi-arm64.img.xz"
	echo "$hash  oraos_../_arm64.deb"
} >>"$sums"
for arch in arm64 amd64; do
	[[ $(package_line "$arch" "$sums") == "$hash  oraos_0.72.0_$arch.deb" ]]
done
if package_line armhf "$sums"; then exit 1; fi
echo "Installer amd64, arm64, Pi 4/5 OK"
