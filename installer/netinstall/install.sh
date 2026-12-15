#!/usr/bin/env bash
# oraOS – Installation auf einem vorhandenen Debian 13 „Trixie“ (amd64)
#
#   curl -fsSL https://github.com/@ORAOS_REPO@/releases/latest/download/install.sh | sudo bash
#
# Was das Skript tut:
#   1. prüft: root, Debian 13, amd64
#   2. lädt das neueste oraos-Paket und die Prüfsummen aus den GitHub-Releases
#   3. vergleicht die SHA-256-Prüfsumme des Pakets
#   4. installiert das Paket mit apt (Abhängigkeiten kommen aus Debian)
#   5. prüft, ob der Dienst orad antwortet
#
# Was es NICHT tut: Platten, Partitionen oder Pools anfassen. Speicher wird
# später ausschließlich in der Weboberfläche eingerichtet – mit Vorschau und
# Bestätigung (siehe ARCHITECTURE.md, Sicherheitsregeln).
#
# Für Tests lässt sich die Quelle umstellen:
#   ORAOS_BASE_URL=https://…/download   (Ordner mit .deb und SHA256SUMS)

# Alles steht in Funktionen und läuft erst in der letzten Zeile an: Bricht der
# Download des Skripts mittendrin ab („curl | bash“), passiert gar nichts.

set -euo pipefail

ORAOS_REPO="${ORAOS_REPO:-@ORAOS_REPO@}"

say()  { printf '\033[1m%s\033[0m\n' "$*"; }
warn() { printf '\033[33mHinweis:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[31mFehler:\033[0m %s\n' "$*" >&2; exit 1; }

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

check_system() {
	[[ $(id -u) -eq 0 ]] ||
		die "Bitte mit Administratorrechten starten, z. B.:  … | sudo bash   (oder vorher: su -)"

	[[ -r /etc/os-release ]] || die "/etc/os-release fehlt – ist das wirklich Debian?"
	local id codename
	id=$(. /etc/os-release && echo "${ID:-}")
	codename=$(. /etc/os-release && echo "${VERSION_CODENAME:-}")
	[[ $id == debian && $codename == trixie ]] ||
		die "oraOS braucht Debian 13 (Trixie). Gefunden: ${id:-unbekannt} ${codename:-}"

	local arch
	arch=$(dpkg --print-architecture)
	[[ $arch == amd64 ]] || die "oraOS gibt es nur für 64-Bit-PCs (amd64). Dieses System: $arch"

	if [[ ! -d /run/systemd/system ]]; then
		warn "systemd läuft nicht (Container?) – oraOS wird installiert, aber nicht gestartet."
	fi
}

main() {
	say "oraOS – Installation"
	echo "VORSCHAUVERSION: noch nicht für echte Daten geeignet. Bitte nur in einer Test-VM nutzen."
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

	say "1/4 Lade Prüfsummen …"
	fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" ||
		die "Konnte $base/SHA256SUMS nicht laden. Internetverbindung prüfen."

	# Genau ein Paket mit erwartbarem Namen – keine Pfade, keine Sonderzeichen.
	local line deb expected
	line=$(grep -E '^[0-9a-f]{64}  oraos_[0-9][0-9A-Za-z.+~-]*_amd64\.deb$' "$tmp/SHA256SUMS" || true)
	[[ -n $line && $(wc -l <<<"$line") -eq 1 ]] ||
		die "SHA256SUMS enthält nicht genau ein oraos-Paket – Release beschädigt?"
	expected=${line%% *}
	deb=${line##* }

	say "2/4 Lade $deb …"
	fetch "$base/$deb" "$tmp/$deb" || die "Konnte $base/$deb nicht laden."
	chmod 0644 "$tmp/$deb"

	say "3/4 Prüfe die Prüfsumme …"
	local actual
	actual=$(sha256sum "$tmp/$deb" | cut -d' ' -f1)
	[[ $actual == "$expected" ]] ||
		die "Prüfsumme stimmt nicht – Download beschädigt oder verändert. Abbruch, nichts installiert."
	echo "   ok ($expected)"

	say "4/4 Installiere mit apt …"
	export DEBIAN_FRONTEND=noninteractive
	apt-get update -qq || warn "apt-get update meldete Fehler – versuche trotzdem zu installieren."
	apt-get install -y -q "$tmp/$deb"

	echo
	if [[ -d /run/systemd/system ]]; then
		local ok=""
		for _ in $(seq 1 10); do
			if fetch "http://127.0.0.1:8080/api/v1/health" "$tmp/health" 2>/dev/null; then
				ok=1
				break
			fi
			sleep 1
		done
		if [[ -n $ok ]]; then
			say "Fertig – oraOS läuft."
		else
			warn "orad antwortet (noch) nicht. Status: systemctl status orad"
		fi
	else
		say "Fertig – oraOS ist installiert (Dienst nicht gestartet, kein systemd)."
	fi
	cat <<-'EOF'

		Diese Vorschau enthält bisher nur den Hintergrunddienst orad.
		Die Weboberfläche folgt in einer der nächsten Versionen.

		  Version:        orad -version
		  Status:         systemctl status orad
		  Protokoll:      journalctl -u orad
		  Aktualisieren:  dieses Skript erneut ausführen
		  Entfernen:      apt remove oraos
	EOF
}

main "$@"
