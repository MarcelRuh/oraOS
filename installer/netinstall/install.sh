#!/usr/bin/env bash
# oraOS – Installation auf einem vorhandenen Debian 13 „Trixie“ (amd64 oder arm64)
#
#   curl -fsSL https://github.com/@ORAOS_REPO@/releases/latest/download/install.sh | sudo bash
#
# Was das Skript tut:
#   1. prüft: root, Debian 13, amd64 oder arm64
#   2. lädt das neueste oraos-Paket und die Prüfsummen aus den GitHub-Releases
#      und prüft Ed25519-Signatur und SHA-256-Prüfsumme
#   3. schaltet den Debian-Bereich „contrib“ frei und installiert ZFS
#      (zfs-dkms baut das Kernelmodul passend zum laufenden Kernel)
#   4. installiert oraOS mit Samba, Avahi, Docker und automatischen
#      Sicherheitsupdates (alles aus Debian)
#   5. prüft, ob die Weboberfläche antwortet, und zeigt den Einrichtungs-Code
#
# Was es NICHT tut: Platten, Partitionen oder Pools anfassen. Speicher wird
# später ausschließlich in der Weboberfläche eingerichtet – mit Vorschau und
# Bestätigung (siehe ARCHITECTURE.md, Sicherheitsregeln).
#
# Optionen (als Umgebungsvariable, z. B. „… | sudo ORAOS_NO_DOCKER=1 bash“):
#   ORAOS_NO_ZFS=1      ZFS nicht installieren (ohne ZFS keine Speicher, Ordner,
#                       Freigaben und Apps – nur zum Ausprobieren). In einem
#                       Container (LXC) wird ZFS automatisch übersprungen.
#   ORAOS_NO_DOCKER=1   Docker nicht installieren (kein App-Store)
#   ORAOS_BASE_URL=…    andere Quelle (Ordner mit .deb und SHA256SUMS, für Tests)

# Alles steht in Funktionen und läuft erst in der letzten Zeile an: Bricht der
# Download des Skripts mittendrin ab („curl | bash“), passiert gar nichts.

set -euo pipefail

ORAOS_REPO="${ORAOS_REPO:-@ORAOS_REPO@}"

say()  { printf '\033[1m%s\033[0m\n' "$*"; }
warn() { printf '\033[33mHinweis:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[31mFehler:\033[0m %s\n' "$*" >&2; exit 1; }

# container_kind gibt die Container-Art aus (z. B. „lxc“) oder nichts.
container_kind() {
	local kind=""
	if command -v systemd-detect-virt >/dev/null; then
		kind=$(systemd-detect-virt --container 2>/dev/null || true)
		[[ $kind == none ]] && kind=""
	elif [[ -r /run/systemd/container ]]; then
		kind=$(tr -d '[:space:]' </run/systemd/container)
	fi
	printf '%s' "$kind"
}

# fetch URL ZIEL – lädt eine Datei mit curl oder wget.
fetch() {
	local url=$1 dest=$2
	if command -v curl >/dev/null; then
		if [[ $url == https://* ]]; then
			curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o "$dest" "$url"
		else
			curl -fsSL --retry 3 -o "$dest" "$url"
		fi
	elif command -v wget >/dev/null; then
		wget -q --tries=3 -O "$dest" "$url"
	else
		die "Weder curl noch wget gefunden. Bitte zuerst installieren: apt-get install curl"
	fi
}

# health – fragt die eigene Weboberfläche ab (selbstsigniertes Zertifikat,
# daher ohne Zertifikatsprüfung – nur für 127.0.0.1).
health() {
	local url="https://127.0.0.1/api/v1/health"
	if command -v curl >/dev/null; then
		curl -kfsS --max-time 3 -o /dev/null "$url" 2>/dev/null
	else
		wget -q --no-check-certificate --timeout=3 -O /dev/null "$url" 2>/dev/null
	fi
}

check_system() {
	[[ $(id -u) -eq 0 ]] ||
		die "Bitte mit Administratorrechten starten, z. B.:  … | sudo bash   (oder vorher: su -)"

	[[ -r /etc/os-release ]] || die "/etc/os-release fehlt – ist das wirklich Debian?"
	local id codename
	# shellcheck source=/dev/null
	id=$(. /etc/os-release && echo "${ID:-}")
	# shellcheck source=/dev/null
	codename=$(. /etc/os-release && echo "${VERSION_CODENAME:-}")
	[[ $id == debian && $codename == trixie ]] ||
		die "oraOS braucht Debian 13 (Trixie). Gefunden: ${id:-unbekannt} ${codename:-}"

	arch=$(dpkg --print-architecture)
	case "$arch" in
		amd64|arm64) ;;
		*) die "oraOS benötigt ein 64-Bit-System (amd64 oder arm64). Gefunden: $arch" ;;
	esac

	if [[ ! -d /run/systemd/system ]]; then
		warn "systemd läuft nicht (Container?) – oraOS wird installiert, aber nicht gestartet."
	fi
}

# has_contrib – ist der Debian-Bereich „contrib“ (für ZFS) schon eingetragen?
has_contrib() {
	local f
	for f in /etc/apt/sources.list /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources; do
		[[ -f $f ]] || continue
		if [[ $f == *.sources ]]; then
			grep -Eiq '^[[:space:]]*Components:.*[[:space:]]contrib([[:space:]]|$)' "$f" && return 0
		else
			grep -Eq '^[[:space:]]*deb[[:space:]].*[[:space:]]contrib([[:space:]]|$)' "$f" && return 0
		fi
	done
	return 1
}

enable_contrib() {
	if has_contrib; then
		echo "   contrib ist bereits eingetragen."
		return
	fi
	cat >/etc/apt/sources.list.d/oraos-contrib.sources <<-'EOF'
		# oraOS: Debian-Bereich „contrib“ (wird für ZFS gebraucht)
		Types: deb
		URIs: http://deb.debian.org/debian
		Suites: trixie trixie-updates
		Components: contrib
		Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg

		Types: deb
		URIs: http://security.debian.org/debian-security
		Suites: trixie-security
		Components: contrib
		Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg
	EOF
	echo "   contrib eingetragen (/etc/apt/sources.list.d/oraos-contrib.sources)."
}

# Beim Pi die Header für den tatsächlich gestarteten Board-Kernel verwenden.
header_package() {
	case "$1:$2" in
		arm64:*-rpi-2712) echo linux-headers-rpi-2712 ;;
		arm64:*-rpi-v8) echo linux-headers-rpi-v8 ;;
		arm64:*-rpi-*) return 0 ;;
		*:*-cloud-"$1") echo "linux-headers-cloud-$1" ;;
		*) echo "linux-headers-$1" ;;
	esac
}

# install_zfs – ZFS-Werkzeuge und (falls nötig) das Kernelmodul per DKMS.
install_zfs() {
	local pkgs=(zfsutils-linux zfs-zed)
	if modinfo zfs >/dev/null 2>&1; then
		echo "   Das ZFS-Kernelmodul ist bereits vorhanden."
	else
		# Kernel-Header passend zum laufenden Kernel, damit DKMS bauen kann.
		local kver headers
		kver=$(uname -r)
		headers=$(header_package "$arch" "$kver")
		pkgs+=(zfs-dkms)
		if [[ ! -e /lib/modules/$kver/build/Makefile ]]; then
			if apt-cache show "linux-headers-$kver" >/dev/null 2>&1; then
				pkgs+=("linux-headers-$kver")
			elif [[ $kver == *-rpi-* ]]; then
				die "Kernel-Header für $kver fehlen. Raspberry Pi OS aktualisieren und neu starten."
			fi
		fi
		[[ -z $headers ]] || pkgs+=("$headers")
		# Kein debconf-Preseed für den Lizenzhinweis von zfs-dkms: Vor der
		# Installation gibt es die Frage noch nicht, debconf-set-selections
		# bricht dann ab. Mit DEBIAN_FRONTEND=noninteractive (siehe main)
		# erscheint der Hinweis ohnehin nicht.
		echo "   Das ZFS-Kernelmodul wird jetzt gebaut – das dauert einige Minuten."
	fi
	apt-get install -y -q "${pkgs[@]}"
	if ! modprobe zfs 2>/dev/null; then
		warn "Das ZFS-Modul lässt sich nicht laden."
		if command -v mokutil >/dev/null && mokutil --sb-state 2>/dev/null | grep -qi enabled; then
			warn "Secure Boot ist eingeschaltet: Entweder im BIOS ausschalten oder den Schlüssel"
			warn "registrieren (mokutil --import /var/lib/dkms/mok.pub) und neu starten."
		else
			warn "Nach einem Neustart erneut versuchen. Details: dkms status"
		fi
	fi
}

# show_access – Adresse und Einrichtungs-Code anzeigen.
show_access() {
	local ip host code exp until=""
	ip=$(hostname -I 2>/dev/null | awk '{print $1}')
	host=$(hostname 2>/dev/null || echo oraos)
	echo
	say "So geht es weiter:"
	echo "  1. Im Browser öffnen:  https://${ip:-<IP-Adresse>}   oder   https://${host}.local"
	echo "     Der Browser warnt beim ersten Mal vor dem Zertifikat – das ist bei"
	echo '     oraOS normal (eigenes Zertifikat). „Trotzdem fortfahren“ wählen.'
	if [[ -r /var/lib/oraos/setup-code ]]; then
		code=$(sed -n 1p /var/lib/oraos/setup-code)
		exp=$(sed -n 2p /var/lib/oraos/setup-code)
		[[ -n $exp ]] && until=$(date -d "$exp" +%H:%M 2>/dev/null || true)
		echo "  2. Einrichtungs-Code eingeben:  $code${until:+   (gültig bis $until Uhr)}"
		echo "     Läuft er ab, steht ein neuer Code am Bildschirm des Servers oder hier:"
		echo "     sudo cat /var/lib/oraos/setup-code"
	else
		echo "  2. Mit dem Admin-Konto anmelden."
	fi
	echo '  3. Unter „Speicher“ die Datenplatten einrichten.'
}

package_line() {
	local arch=$1
	case "$arch" in amd64|arm64) ;; *) return 1;; esac
	grep -E '^[0-9a-f]{64}  oraos_[0-9][0-9A-Za-z.+~-]*_'"$arch"'\.deb$' "$2"
}

main() {
	say "oraOS – Installation"
	echo "Testversion: Bitte noch nicht als einzigen Speicherort für wichtige Daten verwenden."
	echo

	check_system

	local base=${ORAOS_BASE_URL:-}
	if [[ -z $base ]]; then
		[[ $ORAOS_REPO =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] ||
			die "Dieses Skript stammt nicht aus einem oraOS-Release (Repository unbekannt)."
		base="https://github.com/${ORAOS_REPO}/releases/latest/download"
	elif [[ $base != https://* ]]; then
		warn "Unverschlüsselte Quelle ($base) – nur für Tests gedacht."
	fi
	base=${base%/}

	local tmp
	tmp=$(mktemp -d)
	# shellcheck disable=SC2064  # $tmp soll jetzt eingesetzt werden
	trap "rm -rf '$tmp'" EXIT
	# apt lädt lokale Pakete als Benutzer _apt – der muss sie lesen dürfen.
	chmod 0755 "$tmp"

	say "1/5 Lade oraOS und prüfe Signatur und Prüfsumme …"
	fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" ||
		die "Konnte $base/SHA256SUMS nicht laden. Internetverbindung prüfen."

	command -v openssl >/dev/null || die "Bitte installiere openssl zur Signaturprüfung."
	fetch "$base/SHA256SUMS.sig" "$tmp/SHA256SUMS.sig" ||
		die "Die Signatur des Updates fehlt."
	cat >"$tmp/release.pub" <<'KEY'
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEAv6r9IG5IC22ljWVcRr/88o1Dr99UZWsgV4uAqIa0FDI=
-----END PUBLIC KEY-----
KEY
	openssl pkeyutl -verify -pubin -inkey "$tmp/release.pub" -rawin \
		-in "$tmp/SHA256SUMS" -sigfile "$tmp/SHA256SUMS.sig" >/dev/null ||
		die "Ungültige Signatur der Prüfsummen. Abbruch, nichts installiert."

	# Genau ein Paket mit erwartbarem Namen – keine Pfade, keine Sonderzeichen.
	local line deb expected actual
	line=$(package_line "$arch" "$tmp/SHA256SUMS" || true)
	[[ -n $line && $(wc -l <<<"$line") -eq 1 ]] ||
		die "SHA256SUMS enthält nicht genau ein oraos-Paket für $arch – Release beschädigt?"
	expected=${line%% *}
	deb=${line##* }
	fetch "$base/$deb" "$tmp/$deb" || die "Konnte $base/$deb nicht laden."
	chmod 0644 "$tmp/$deb"
	actual=$(sha256sum "$tmp/$deb" | cut -d' ' -f1)
	[[ $actual == "$expected" ]] ||
		die "Prüfsumme stimmt nicht – Download beschädigt oder verändert. Abbruch, nichts installiert."
	[[ $(dpkg-deb -f "$tmp/$deb" Package) == oraos && $(dpkg-deb -f "$tmp/$deb" Architecture) == "$arch" &&
		oraos_$(dpkg-deb -f "$tmp/$deb" Version)_${arch}.deb == "$deb" ]] || die "Paketmetadaten passen nicht zum Download."
	echo "   $deb ok ($expected)"

	provision "$tmp/$deb"
}

provision() {
	local package=$1
	export DEBIAN_FRONTEND=noninteractive
	local ctr
	ctr=$(container_kind)
	if [[ -n $ctr && -z ${ORAOS_NO_ZFS:-} ]]; then
		warn "oraOS läuft in einem Container ($ctr). Das ZFS-Kernelmodul gehört dort dem Host – ZFS wird nicht installiert."
		warn "Ohne ZFS gibt es keine Speicher, Ordner, Freigaben und Apps. Für den vollen Umfang oraOS in einer VM oder direkt installieren."
		ORAOS_NO_ZFS=1
	fi
	say "2/5 Paketquellen …"
	if [[ -z ${ORAOS_NO_ZFS:-} ]]; then
		enable_contrib
	fi
	if [[ -n ${ORAOS_FIRSTBOOT:-} ]]; then
		apt-get -o Acquire::Retries=3 -o APT::Update::Error-Mode=any update -qq
	else
		apt-get update -qq || warn "apt-get update meldete Fehler – versuche trotzdem zu installieren."
	fi

	if [[ -z ${ORAOS_NO_ZFS:-} ]]; then
		say "3/5 Installiere ZFS …"
		install_zfs
	else
		say "3/5 ZFS übersprungen${ctr:+ (Container)}."
	fi

	say "4/5 Installiere oraOS …"
	local extra=(unattended-upgrades libnss-mdns)
	if [[ -z ${ORAOS_NO_DOCKER:-} ]]; then
		extra+=(docker.io docker-cli docker-compose apparmor)
	fi
	# Empfohlene Pakete gezielt statt pauschal: ZFS kommt aus Schritt 3
	# (oder gar nicht), große Extras wie samba-ad-dc braucht oraOS nicht.
	apt-get install -y -q --no-install-recommends "$package" "${extra[@]}"

	say "5/5 Prüfe die Weboberfläche …"
	if [[ -d /run/systemd/system ]]; then
		local ok=""
		for _ in $(seq 1 20); do
			if health; then
				ok=1
				break
			fi
			sleep 1
		done
		if [[ -n $ok ]]; then
			say "Fertig – oraOS läuft."
			if [[ -z ${ORAOS_FIRSTBOOT:-} ]]; then show_access; fi
		else
			warn "Die Weboberfläche antwortet (noch) nicht. Status: systemctl status orad"
			warn "Protokoll: journalctl -u orad -n 50"
		fi
	else
		say "Fertig – oraOS ist installiert (Dienst nicht gestartet, kein systemd)."
	fi
	cat <<-'EOF'

		  Status:         systemctl status orad
		  Protokoll:      journalctl -u orad
		  Aktualisieren:  in der Weboberfläche unter System → Update
		  Entfernen:      apt remove oraos   (Pools und Daten bleiben erhalten)
	EOF
}

main "$@"
