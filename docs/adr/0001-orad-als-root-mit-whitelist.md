# ADR-0001: orad läuft als root, Systembefehle nur über eine Whitelist

- Status: vorgeschlagen
- Datum: 2026-12-15

## Ausgangslage
orad muss Pools anlegen, Platten prüfen, Samba-Konten pflegen und Docker
steuern. Die Vorgabe verlangt eine Whitelist fester Befehle ohne Shell.

## Entscheidung
orad läuft als root mit systemd-Härtung. Systembefehle laufen ausschließlich
über das Paket `internal/sysexec` (feste absolute Pfade, typisierte und
geprüfte Argumente, keine Shell, Zeitlimits). Zerstörerische Befehle sind nur
über einen bestätigten Plan ausführbar. Kein anderes Paket importiert `os/exec`
(wird von `make lint` geprüft).

## Folgen
+ Einfacher Aufbau, ein Prozess, keine IPC.
+ `sysexec` kann später ohne Umbau in einen separaten privilegierten Helfer wandern.
− Eine Lücke im Web-Teil hätte root-Rechte; Gegenmittel: Whitelist, Härtung,
  Auth/CSRF/Rate-Limit, Prüfung vor Phase 5, ob die Trennung lohnt.
