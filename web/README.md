# web – Weboberfläche

React + TypeScript + Vite + Tailwind. Wird mit `make web` gebaut und per
`embed` in `orad` eingebettet – es gibt nur ein Programm.

| Befehl | Zweck |
|---|---|
| `make web` | bauen und nach `backend/internal/webui/dist` legen |
| `make web-lint` | ESLint + TypeScript-Prüfung |
| `make web-dev` | Vite-Entwicklungsserver mit Proxy auf orad (`make run`, 127.0.0.1:8080) |
| `npm run gen:api` | API-Typen (`src/api/schema.d.ts`) aus `backend/api/openapi.yaml` erzeugen |

Seiten (`src/pages/`): Willkommen/Einrichtung, Anmeldung, Übersicht, Platten,
Speicher, Freigaben, Konten, Apps, Virtuelle Maschinen, Terminal,
Benachrichtigungen, System (Update, Sicherung) und das eigene Konto.

Grundsätze:
- Texte auf Deutsch und Englisch, ohne Fachbegriffe (höchstens klein darunter).
- Hell/dunkel, große Kacheln, bedienbar per Tastatur und am Handy.
- Verständliche Fehlermeldungen; technische Einzelheiten nur im Protokoll.
- Zerstörerische Aktionen nur über Trockenlauf + Bestätigung (`ConfirmPlan`).
- Keine Telemetrie, keine externen Schriften oder Skripte.
