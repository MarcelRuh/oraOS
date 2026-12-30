# shellcheck shell=sh
# Wird von dhcpcd nach 20-resolv.conf eingelesen. Bei nohook oder
# resolvconf gehört die Datei einem anderen Dienst. Niemals exit aufrufen.
if [ "${have_resolvconf:-}" = false ] && [ "${if_configured:-true}" = true ] &&
   { [ "${if_up:-}" = true ] || [ "${if_down:-}" = true ] || [ "${reason:-}" = ROUTERADVERT ]; }; then
	/usr/sbin/orad restore-dns || :
fi
