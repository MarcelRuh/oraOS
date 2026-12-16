#!/usr/bin/env bash
# Als root im frisch installierten Debian-Gast ausführen.
set -euo pipefail

die() { printf 'Fehler: %s\n' "$*" >&2; exit 1; }
((EUID == 0)) || die 'Bitte im Gast als root starten (sudo oder su -).'
# shellcheck source=/dev/null
. /etc/os-release
[[ $ID == debian && ${VERSION_CODENAME:-} == trixie && $(dpkg --print-architecture) == amd64 ]] ||
    die 'Debian 13 (trixie) für amd64 erforderlich.'
case $(systemd-detect-virt) in
    kvm|qemu|microsoft) ;;
    *) die 'Provisionierung nur in der QEMU/KVM- oder Hyper-V-Test-VM erlaubt.' ;;
esac
count=$(lsblk -dnro TYPE | awk '$1=="disk" {n++} END {print n+0}')
[[ $count == 6 ]] || die "Eine Systemplatte und fünf Datenplatten erwartet, $count Platten erkannt."

# Nur aktive Trixie-Netzquellen von Debian ergänzen. Kommentare, weitere
# Komponenten und Signed-By (auch mehrzeilige Schlüssel) bleiben erhalten.
# Aktivierte Installations-DVDs würden eine unbeaufsichtigte Installation anhalten.
perl <<'PERL'
use strict;
use warnings;
use File::Temp qw(tempfile);
use File::Basename qw(dirname);

sub components {
    my ($text) = @_;
    my %seen = map { $_ => 1 } split ' ', $text;
    return $text . join('', map { " $_" } grep { !$seen{$_} } qw(contrib non-free-firmware));
}
my $debian = qr{(?:https?://(?:[a-z0-9-]+\.)*debian\.org(?::\d+)?/|mirror\+file:/+etc/apt/mirrors/debian(?:-security)?\.list\b)}i;
my $base = 0;
for my $path ('/etc/apt/sources.list', glob('/etc/apt/sources.list.d/*.list'),
              glob('/etc/apt/sources.list.d/*.sources')) {
    next unless -f $path;
    open my $in, '<', $path or die "$path: $!";
    my $old = do { local $/; <$in> } // '';
    close $in or die "$path: $!";
    my $new;
    if ($path =~ /\.sources$/) {
        my @parts = split /(\n[ \t]*\n)/, $old, -1;
        for my $p (@parts) {
            next if $p =~ /^Enabled:\s*no\s*$/mi;
            if ($p =~ /^URIs:[ \t]*cdrom:/mi) {
                if ($p !~ s/^Enabled:.*$/Enabled: no/mi) { $p = "Enabled: no\n$p" }
                next;
            }
            my ($uris) = $p =~ /^URIs:[ \t]*([^\n]*(?:\n[ \t]+[^\n]*)*)/mi;
            my ($suites) = $p =~ /^Suites:[ \t]*([^\n]*(?:\n[ \t]+[^\n]*)*)/mi;
            next unless defined $uris && defined $suites && $uris =~ $debian &&
                $suites =~ /(?:^|\s)trixie(?:[-\s]|$)/;
            if ($p =~ s/^(Components:[ \t]*)([^\n]*(?:\n[ \t]+[^\n]*)*)/$1 . components($2)/emi) {
                $base = 1 if $suites =~ /(?:^|\s)trixie(?:\s|$)/ &&
                    $p =~ /^Types:[^\n]*\bdeb\b(?!-src)/mi;
            }
        }
        $new = join '', @parts;
    } else {
        my @lines = split /(?<=\n)/, $old;
        for (@lines) {
            if (/^\s*deb(?:-src)?\s+(?:\[[^\]]+\]\s+)?cdrom:/i) { s/^/# /; next }
            if (/^(\s*(deb(?:-src)?)\s+(?:\[[^\]]+\]\s+)?$debian\S*\s+(trixie(?:-[\w-]+)?)\s+)([^#\n]+)(.*)$/i) {
                my ($prefix, $type, $suite, $list, $comment) = ($1,$2,$3,$4,$5);
                $base = 1 if $suite eq 'trixie' && $type eq 'deb';
                $list =~ s/[ \t]+$//;
                $_ = $prefix . components($list) . ($comment ? " $comment" : '') . "\n";
            }
        }
        $new = join '', @lines;
    }
    next if $old eq $new;
    my ($tmp, $name) = tempfile('.oraos-XXXXXX', DIR => dirname($path), UNLINK => 1);
    print {$tmp} $new or die "$name: $!";
    chmod((stat($path))[2] & 0777, $name) or die "$name: $!";
    close $tmp or die "$name: $!";
    rename $name, $path or die "$path: $!";
}
unless ($base) {
    my $path = '/etc/apt/sources.list.d/oraos-trixie.sources';
    die "Eigene APT-Datei bereits vorhanden: $path\n" if -e $path;
    open my $out, '>', $path or die "$path: $!";
    for my $repo (['deb.debian.org/debian', 'trixie trixie-updates'],
                  ['security.debian.org/debian-security', 'trixie-security']) {
        print {$out} "Types: deb\nURIs: https://$repo->[0]\nSuites: $repo->[1]\n",
            "Components: main contrib non-free-firmware\n",
            "Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg\n\n";
    }
    close $out or die "$path: $!";
}
PERL

# noninteractive unterdrückt auch den Lizenzhinweis von zfs-dkms; ein
# "seen"-Preseed dafür scheitert, solange das Paket fehlt.
export DEBIAN_FRONTEND=noninteractive
echo "mdadm mdadm/mail_to string root" | debconf-set-selections
apt-get update
# Kernel und Header als Paar mitführen, falls der Installer-Kernel älter ist.
apt-get install -y linux-image-amd64 linux-headers-amd64 zfs-dkms zfsutils-linux zfs-zed \
    mdadm smartmontools samba avahi-daemon nfs-kernel-server sqlite3 curl jq
hostnamectl set-hostname oraos
if grep -qE '^127\.0\.1\.1[[:space:]]' /etc/hosts; then
    sed -i -E '/^127\.0\.1\.1[[:space:]]/ { /[[:space:]]oraos([[:space:]]|$)/! s/^(127\.0\.1\.1)[[:space:]]+/\1 oraos /; }' /etc/hosts
else
    printf '\n127.0.1.1 oraos\n' >>/etc/hosts
fi
systemctl enable --now avahi-daemon
if ! modprobe zfs; then
    die "ZFS lädt unter $(uname -r) nicht. Bei neu installiertem Kernel den Gast neu starten und das Skript erneut ausführen. Sonst dkms status und Secure Boot prüfen."
fi
zfs version
lsblk -o NAME,SIZE,SERIAL,MODEL
ls -l /dev/disk/by-id/
