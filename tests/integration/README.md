# Integrationstests (ab Phase 1)

Laufen **nur in der Test-VM als root** (Build-Tag `integration`), nie auf
einem Rechner mit echten Daten. Sie legen Image-Dateien mit `truncate` an,
bauen daraus Pools (`zpool create`) und prüfen Anlegen, Ausfall
(`zpool offline`), Tausch, Erweiterung und Scrub.

Aufruf (in der VM): `make test-integration`
