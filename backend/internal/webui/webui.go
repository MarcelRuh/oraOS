// Package webui liefert die eingebettete Weboberfläche aus (Single-Page-App).
//
// "make web" baut die Oberfläche aus web/ nach internal/webui/dist; go build
// bettet den Ordner ins Programm ein. Ohne Build zeigt orad eine Hinweisseite.
package webui

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var embedded embed.FS

func init() {
	// Schriften und Web-App-Manifest auch ohne /etc/mime.types korrekt ausliefern.
	_ = mime.AddExtensionType(".woff2", "font/woff2")
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

// FS liefert die eingebetteten Dateien (Wurzel = dist).
func FS() fs.FS {
	sub, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic(err) // kann nicht passieren: dist ist eingebettet
	}
	return sub
}

// Handler liefert Dateien aus files aus. Unbekannte Pfade ohne Dateiendung
// bekommen index.html (Routing im Browser). Gehashte Dateien unter /assets/
// dürfen dauerhaft im Browser-Cache liegen, index.html nie.
func Handler(files fs.FS) http.Handler { return HandlerIndex(files, "index.html") }

// HandlerIndex ist Handler mit einer anderen Startseite (z. B.
// installer.html für den Installer der ISO).
func HandlerIndex(files fs.FS, index string) http.Handler {
	fileServer := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" || name == index {
			serveIndex(w, r, files, index)
			return
		}
		if st, err := fs.Stat(files, name); err == nil && !st.IsDir() && !strings.HasPrefix(path.Base(name), ".") {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		if path.Ext(name) != "" {
			http.NotFound(w, r) // fehlende Datei (z. B. altes Asset)
			return
		}
		serveIndex(w, r, files, index)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, files fs.FS, index string) {
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	b, err := fs.ReadFile(files, index)
	if err != nil {
		b = []byte(placeholder)
	}
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(b)
}

// placeholder erscheint, wenn orad ohne gebaute Oberfläche übersetzt wurde.
const placeholder = `<!doctype html>
<html lang="de"><head><meta charset="utf-8"><title>oraOS</title>
<meta name="viewport" content="width=device-width, initial-scale=1"></head>
<body><h1>oraOS</h1>
<p>Der Dienst läuft, aber die Weboberfläche ist in diesem Programm nicht enthalten.</p>
<p><small>Entwickler: <code>make web</code> ausführen und orad neu bauen.</small></p>
</body></html>
`
