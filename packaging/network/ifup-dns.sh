#!/bin/sh
# Wenn DHCP zuerst lief, existiert die statische Standardroute erst jetzt.
if [ "${ADDRFAM:-}" = inet ] && [ "${METHOD:-}" = static ] &&
   [ -x /usr/sbin/orad ] && ! command -v resolvconf >/dev/null 2>&1; then
	/usr/sbin/orad restore-dns || :
fi
