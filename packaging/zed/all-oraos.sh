#!/bin/sh
# oraOS: Reicht ZFS-Ereignisse (ZED) an den Verwaltungsdienst orad weiter.
# orad übersetzt sie in verständliche Meldungen (Oberfläche, E-Mail, ntfy,
# Telegram). Läuft orad gerade nicht, geht nichts verloren, was wichtig ist:
# orad liest den Pool-Zustand beim Start ohnehin neu ein.
[ -x /usr/sbin/orad ] || exit 0
exec /usr/sbin/orad zevent
