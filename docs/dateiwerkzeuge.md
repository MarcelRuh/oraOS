# Dateiwerkzeuge

Verwalter öffnen die Werkzeuge in **Dateien** über das Speicher-Symbol neben „Neu laden“ oder über **Ansicht und Sortierung**. Sie gelten für den geöffneten Ordner mit allen Unterordnern. Jede Suche startet erst auf Knopfdruck und lässt sich abbrechen. Nur **Umbenennen** ändert etwas, gelöscht wird nie.

| Werkzeug | Was es zeigt |
| --- | --- |
| **Größen** | Kacheln und Liste mit dem Platz je Ordner und Datei. Ein Klick auf einen Ordner geht hinein. |
| **Große Dateien** | Dateien ab einer Mindestgröße, auf Wunsch nur solche, die seit 3 Monaten bis 2 Jahren nicht genutzt wurden. |
| **Duplikate** | Dateien mit gleichem Inhalt und den Platz, der sich höchstens sparen lässt. |
| **Vergleichen** | Ob zwei Dateien gleich sind, sonst die erste abweichende Stelle. |
| **Umbenennen** | Viele Einträge eines Ordners nach einer Regel, mit Vorschau jedes neuen Namens. |

Befristete Links mit Passwort beschreibt [Dateien und virtuelle Maschinen](vm-files.md#freigabelinks).

## Mehrere Dateien umbenennen

1. Wähle die Einträge aus, höchstens 500 auf einmal.
2. Lege die Regel fest: Text ersetzen, davor oder danach einfügen, ganzen Namen ersetzen, Groß- und Kleinschreibung ändern oder nummerieren. Die Dateiendung bleibt, solange du sie nicht ausdrücklich einbeziehst.
3. Prüfe die Vorschau. Solange ein Name vergeben, geschützt oder nicht erlaubt ist, bleibt der Knopf gesperrt.

oraOS überschreibt dabei keine vorhandene Datei. Ändert sich der Ordner nach der Vorschau, musst du sie neu erstellen. Scheitert ein Schritt, nimmt oraOS die vorherigen zurück. Geht das nicht vollständig, steht in der Meldung, wie viele Einträge schon den neuen Namen haben. Tauschen Dateien ihre Namen untereinander, heißt eine davon kurz `<name>.umbenennen-…`. Diesen Namen behält sie, wenn genau dann der Strom ausfällt.

Freigabelinks zeigen auf einen festen Pfad und funktionieren nach dem Umbenennen nicht mehr.

## Grenzen

- Ein Durchlauf umfasst höchstens eine Million Einträge und zwei Minuten. Beim Vergleichen von Inhalten sind es zehn Minuten und 64 GiB. Darüber hinaus steht am Ergebnis, dass es unvollständig ist.
- Listen zeigen bis zu 200 Zeilen, eine Duplikatgruppe bis zu 50 Pfade.
- Verknüpfungen, Geräte und den Papierkorb lässt oraOS aus. Was sich nicht lesen lässt, zählt als übersprungen.
- Die Größen sind Dateigrößen. Komprimierung, Lücken und Schnappschüsse bleiben unberücksichtigt, der belegte Platz kann also abweichen.
- Dateien mit mehreren Namen (Hardlinks) zählen einmal und gelten nicht als Duplikat.
- Wann eine Datei zuletzt gelesen wurde, wissen viele Dateisysteme nur auf etwa einen Tag genau. Mit abgeschalteten Zugriffszeiten (`atime=off`, `noatime`) zählt nur die letzte Änderung. Die Ansicht weist darauf hin.
- Es laufen höchstens zwei Durchläufe gleichzeitig. Ein dritter wartet kurz und meldet dann, dass oraOS beschäftigt ist.

## Für Entwickler

| Schnittstelle | Zweck |
| --- | --- |
| `GET /api/v1/files/tools/sizes?path=` | Größe der direkten Einträge |
| `GET /api/v1/files/tools/large?path=&minBytes=&days=` | Große, lange ungenutzte Dateien |
| `POST /api/v1/files/tools/duplicates` | Duplikate (gleiche Größe, dann SHA-256) |
| `POST /api/v1/files/tools/compare` | Zwei Dateien vergleichen |
| `POST /api/v1/files/tools/rename/preview` | Vorschau mit `token` |
| `POST /api/v1/files/tools/rename` | Umbenennen, nur mit dem `token` der Vorschau |

- Alle Routen verlangen einen Verwalter. Schließt der Browser die Verbindung, endet der Durchlauf. Ein begonnenes Umbenennen läuft zu Ende.
- Umbenennen steht als `files.rename_many` im Protokoll.
- `build/suite-agent/spec.py` ergänzt die Beschreibung dieser Routen in `backend/api/openapi.yaml`. Mit `--check` prüft es nur, ob sie vollständig ist.
