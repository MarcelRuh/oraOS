package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/files"
)

const (
	// Gleichzeitige öffentliche Downloads: Langsame Empfänger dürfen das Gerät
	// nicht belegen und ein einzelner nicht alle Plätze.
	maxShared   = 16
	maxSharedIP = 4
	// sharedChunk muss innerhalb von sharedIdle ankommen.
	sharedChunk = 256 << 10
	sharedIdle  = time.Minute
)

// sharing begrenzt die Endpunkte, die ohne Anmeldung erreichbar sind.
type sharing struct {
	requests  *limiter // je IP
	passwords *limiter // Passwortversuche je Link, egal von wem
	// So oft wird während eines Downloads geprüft, ob der Link noch gilt.
	recheck time.Duration

	mu     sync.Mutex
	active map[string]int
	total  int
}

func newSharing(now func() time.Time) *sharing {
	return &sharing{
		requests: newLimiter(30, time.Minute, now), passwords: newLimiter(20, time.Minute, now),
		recheck: 2 * time.Second, active: map[string]int{},
	}
}

func (s *sharing) begin(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.total >= maxShared || s.active[ip] >= maxSharedIP {
		return false
	}
	s.total++
	s.active[ip]++
	return true
}

func (s *sharing) end(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total--
	if s.active[ip]--; s.active[ip] <= 0 {
		delete(s.active, ip)
	}
}

// GET /files/links
func (s *Server) handleFileLinks(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	list, err := s.Files.Links(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

// POST /files/links
func (s *Server) handleFileLinkCreate(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	var req struct {
		Path      string    `json:"path"`
		Password  string    `json:"password"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	l, token, err := s.Files.CreateLink(r.Context(), actorOf(r), req.Path, req.Password, req.ExpiresAt)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, struct {
		Link  files.Link `json:"link"`
		Token string     `json:"token"`
	}{l, token})
}

// DELETE /files/links/{id}
func (s *Server) handleFileLinkRevoke(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	if err := s.Files.RevokeLink(r.Context(), actorOf(r), r.PathValue("id")); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// openShared prüft Kennung und Passwort. Ob jemand angemeldet ist, spielt
// keine Rolle: Der Link gibt nie mehr frei als seine eine Datei.
func (s *Server) openShared(w http.ResponseWriter, r *http.Request, token, password string) (*files.SharedFile, bool) {
	w.Header().Set("Cache-Control", "no-store")
	id, err := s.Files.LinkID(r.Context(), token)
	if err != nil {
		s.writeErr(w, r, err)
		return nil, false
	}
	if password != "" {
		if ok, wait := s.sharing.passwords.allow(id); !ok {
			writeRateLimited(w, wait)
			return nil, false
		}
	}
	f, err := s.Files.OpenLink(r.Context(), token, password)
	if err != nil {
		s.writeErr(w, r, err)
		return nil, false
	}
	return f, true
}

// shared schützt die öffentlichen Endpunkte je IP.
func (s *Server) shared(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := s.sharing.requests.allow(clientIP(r)); !ok {
			writeRateLimited(w, wait)
			return
		}
		if s.filesReady(w) {
			next(w, r)
		}
	}
}

// POST /public/share
func (s *Server) handleShareInfo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	f, ok := s.openShared(w, r, req.Token, req.Password)
	if !ok {
		return
	}
	defer f.Close()
	writeJSON(w, http.StatusOK, struct {
		Name      string    `json:"name"`
		Size      int64     `json:"size"`
		ExpiresAt time.Time `json:"expiresAt"`
	}{f.Info.Name(), f.Info.Size(), f.ExpiresAt.UTC()})
}

// POST /public/share/download (Formular: Kennung und Passwort stehen so weder
// in der Adresse noch in Protokollen)
func (s *Server) handleShareDownload(w http.ResponseWriter, r *http.Request) {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/x-www-form-urlencoded" {
		writeError(w, http.StatusUnsupportedMediaType, codeUnsupportedType, "Bitte die Freigabeseite zum Herunterladen benutzen.")
		return
	}
	if err := r.ParseForm(); err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Ungültige Anfrage.")
		return
	}
	f, ok := s.openShared(w, r, r.PostForm.Get("token"), r.PostForm.Get("password"))
	if !ok {
		return
	}
	defer f.Close()
	ip := clientIP(r)
	if !s.sharing.begin(ip) {
		writeRateLimited(w, 30)
		return
	}
	defer s.sharing.end(ip)
	release, err := s.Files.Transfer(r.Context(), f.File)
	if err != nil {
		return
	}
	defer release()
	if !s.Files.LinkActive(r.Context(), f.LinkID) {
		http.NotFound(w, r)
		return
	}
	s.Files.AuditLink(r.Context(), f, ip)
	attachment(w, f.Info.Name())
	w.Header().Set("Content-Length", strconv.FormatInt(f.Info.Size(), 10))
	if err := s.sendShared(r.Context(), w, f); err != nil {
		s.log.Info("Freigabe-Download abgebrochen", "link", f.LinkID, "err", err)
		// Verbindung sichtbar abbrechen, damit niemand den Rest für die ganze
		// Datei hält.
		panic(http.ErrAbortHandler)
	}
}

var errRevoked = errors.New("Link gilt nicht mehr")

func (s *Server) sendShared(ctx context.Context, w http.ResponseWriter, f *files.SharedFile) error {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()
	left := f.Info.Size()
	last := time.Now()
	for left > 0 {
		if time.Since(last) >= s.sharing.recheck {
			if !s.Files.LinkActive(ctx, f.LinkID) {
				return errRevoked
			}
			last = time.Now()
		}
		_ = rc.SetWriteDeadline(time.Now().Add(sharedIdle))
		n, err := io.CopyN(w, f, min(left, sharedChunk))
		left -= n
		if err != nil {
			return err
		}
	}
	return nil
}

// attachment sorgt dafür, dass der Browser nur speichert und nichts ausführt.
func attachment(w http.ResponseWriter, name string) {
	disp := mime.FormatMediaType("attachment", map[string]string{"filename": name})
	if disp == "" {
		disp = "attachment"
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", disp)
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
}

// GET /share – die Seite für Empfänger. Sie lädt nichts von der angemeldeten
// Oberfläche; die Kennung steht hinter # und erreicht den Server nur im Body.
func (s *Server) handleSharePage(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Content-Security-Policy", sharePolicy)
	_, _ = io.WriteString(w, sharePage)
}

var (
	sharePolicy = "default-src 'none'; script-src " + inlineHash(shareScript) + "; style-src " + inlineHash(shareStyle) +
		"; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
	sharePage = strings.NewReplacer("{{style}}", shareStyle, "{{script}}", shareScript).Replace(shareHTML)
)

func inlineHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

const shareHTML = `<!doctype html>
<html lang="de">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<title>Freigegebene Datei</title>
<style>{{style}}</style>
</head>
<body>
<main>
<h1 id="name">Freigegebene Datei</h1>
<p id="info" role="status">Wird geladen …</p>
<form id="unlock" hidden>
<label for="password" id="password-label">Passwort</label>
<input id="password" type="password" autocomplete="off" maxlength="1024" required>
<button>Öffnen</button>
</form>
<form id="download" method="post" action="/api/v1/public/share/download" hidden>
<input type="hidden" name="token">
<input type="hidden" name="password">
<button>Herunterladen</button>
</form>
<noscript><p>Für diese Seite muss JavaScript eingeschaltet sein.</p><p lang="en">This page needs JavaScript.</p></noscript>
</main>
<script>{{script}}</script>
</body>
</html>
`

const shareStyle = `
:root{color-scheme:light dark;--bg:#f4f5f7;--card:#fff;--text:#16181d;--muted:#5b6270;--line:#8a91a0;--accent:#1d4ed8;--on:#fff}
@media (prefers-color-scheme:dark){:root{--bg:#0f1115;--card:#191c22;--text:#f1f3f6;--muted:#a7aebb;--line:#737b8a;--accent:#8fb0ff;--on:#0f1115}}
*{box-sizing:border-box}
[hidden]{display:none!important}
body{margin:0;min-height:100vh;display:grid;place-items:center;padding:16px;background:var(--bg);color:var(--text);font:16px/1.5 system-ui,sans-serif}
main{width:100%;max-width:26rem;background:var(--card);border-radius:16px;padding:24px}
h1{font-size:1.25rem;line-height:1.3;margin:0 0 8px;overflow-wrap:anywhere}
p{margin:0;color:var(--muted)}
form{margin-top:20px}
label{display:block;margin-bottom:6px;font-weight:600}
input,button{width:100%;min-height:44px;border-radius:10px;font:inherit}
input{border:1px solid var(--line);background:var(--bg);color:var(--text);padding:0 12px;margin-bottom:12px}
button{border:0;background:var(--accent);color:var(--on);font-weight:600;cursor:pointer}
button:disabled{opacity:.6;cursor:default}
:focus-visible{outline:3px solid var(--accent);outline-offset:2px}
`

const shareScript = `
'use strict'
const $ = (id) => document.getElementById(id)
const token = location.hash.slice(1)
const unlock = $('unlock'), download = $('download'), password = $('password'), info = $('info')

// Empfänger haben kein Konto und damit keine gespeicherte Sprache: Es zählt der Browser.
const german = /^de\b/i.test(navigator.language || 'de')
const locale = german ? 'de-DE' : navigator.language
const t = (de, en) => (german ? de : en)
const english = {
  link_not_found: 'This link is invalid, has expired or was withdrawn.',
  link_password_required: 'This link is protected with a password.',
  link_password_wrong: 'The password is wrong.',
  link_owner: 'This link no longer works because the account that created it is no longer an active administrator.',
  link_file: 'The shared file is no longer there.',
  rate_limited: 'Too many attempts. Please wait a moment and try again.',
}
if (!german) {
  document.documentElement.lang = 'en'
  document.title = $('name').textContent = 'Shared file'
  info.textContent = 'Loading …'
  $('password-label').textContent = 'Password'
  unlock.querySelector('button').textContent = 'Open'
  download.querySelector('button').textContent = 'Download'
}

function size(n) {
  const units = ['Byte', 'KiB', 'MiB', 'GiB', 'TiB']
  let i = 0
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++ }
  return n.toLocaleString(locale, { maximumFractionDigits: i ? 1 : 0 }) + ' ' + units[i]
}

async function open(secret) {
  const button = unlock.querySelector('button')
  button.disabled = true
  try {
    const res = await fetch('/api/v1/public/share', {
      method: 'POST', credentials: 'omit', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token, password: secret }),
    })
    const body = await res.json()
    if (!res.ok) {
      const code = body.error && body.error.code
      if (code === 'link_password_required' || code === 'link_password_wrong' || secret) unlock.hidden = false
      info.textContent = (german ? body.error && body.error.message : english[code]) || t('Die Datei ist gerade nicht erreichbar.', 'The file is not available right now.')
      if (!unlock.hidden) password.focus()
      return
    }
    $('name').textContent = body.name
    document.title = body.name
    info.textContent = size(body.size) + t(' · verfügbar bis ', ' · available until ') + new Date(body.expiresAt).toLocaleString(locale, { dateStyle: 'medium', timeStyle: 'short' })
    download.elements.token.value = token
    download.elements.password.value = secret
    unlock.hidden = true
    download.hidden = false
    download.querySelector('button').focus()
  } catch {
    info.textContent = t('Keine Verbindung. Lade die Seite neu und versuche es noch einmal.', 'No connection. Reload the page and try again.')
  } finally {
    button.disabled = false
  }
}

unlock.addEventListener('submit', (e) => { e.preventDefault(); void open(password.value) })
addEventListener('hashchange', () => location.reload())
if (token) void open('')
else info.textContent = t('Dieser Link ist unvollständig. Bitte noch einmal vollständig kopieren.', 'This link is incomplete. Please copy the whole link again.')
`
