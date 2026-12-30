package system

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type checkFailure struct {
	kind      string
	cause     error
	retryAt   *time.Time
	temporary bool
}

// Die technische Ursache ist nur für das Dienstprotokoll bestimmt.
func (f *checkFailure) Error() string { return f.cause.Error() }
func (f *checkFailure) Unwrap() error { return f.cause }

func checkMessage(err error) string {
	var f *checkFailure
	if errors.As(err, &f) {
		switch f.kind {
		case "rate_limit":
			return "GitHub begrenzt gerade die Anzahl der Anfragen. Bitte warte mit der nächsten Suche."
		case "dns":
			return "Der Name des Update-Servers konnte nicht aufgelöst werden. Prüfe die DNS-Einstellungen."
		case "timeout":
			return "Der Update-Server hat nicht rechtzeitig geantwortet. Versuche es später erneut."
		case "tls":
			return "Die sichere Verbindung zum Update-Server ist fehlgeschlagen. Prüfe Datum und Uhrzeit."
		case "network":
			return "Keine Verbindung zum Update-Server. Prüfe die Netzwerkverbindung."
		case "invalid":
			return "Die Antwort des Update-Servers konnte nicht gelesen werden. Versuche es später erneut."
		case "server":
			return "Der Update-Server hat die Anfrage abgewiesen oder ist vorübergehend nicht verfügbar."
		case "unavailable":
			return "Für die neue Version fehlt ein eindeutiges Paket mit Signatur für dieses System."
		}
	}
	return "Die Suche nach Updates ist fehlgeschlagen. Versuche es später erneut."
}

func (u *Updater) checkTime() time.Time {
	if u.S.nowFn != nil {
		return u.S.nowFn().UTC()
	}
	return time.Now().UTC()
}

// Nur die lesende Release-Abfrage einmal wiederholen. Eine vom Server
// vorgegebene Wartefrist gilt gemeinsam für manuelle und geplante Suchen.
func (u *Updater) fetchRelease(ctx context.Context) (*release, *checkFailure) {
	now := u.checkTime()
	u.mu.Lock()
	pause := u.paused
	u.mu.Unlock()
	if pause != nil && now.Before(*pause.retryAt) {
		return nil, pause
	}

	rel, failure := u.requestRelease(ctx)
	if failure != nil && failure.temporary && ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return nil, connectionFailure(ctx.Err())
		case <-time.After(time.Second):
			rel, failure = u.requestRelease(ctx)
		}
	}
	if failure != nil && failure.retryAt != nil {
		u.mu.Lock()
		u.paused = failure
		u.mu.Unlock()
	}
	return rel, failure
}

func (u *Updater) requestRelease(ctx context.Context) (*release, *checkFailure) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.API, nil)
	if err != nil {
		return nil, &checkFailure{kind: "invalid", cause: err}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "oraOS-updater")
	resp, err := u.Client.Do(req)
	if err != nil {
		return nil, connectionFailure(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, responseFailure(resp, u.checkTime())
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAPISize+1))
	if err != nil {
		return nil, connectionFailure(err)
	}
	var rel release
	if len(body) > maxAPISize || json.Unmarshal(body, &rel) != nil || rel.Draft || rel.Prerelease || parseVersion(strings.TrimPrefix(rel.Tag, "v")) == nil {
		return nil, &checkFailure{kind: "invalid", cause: errors.New("release-abfrage: unbrauchbare Antwort")}
	}
	return &rel, nil
}

func connectionFailure(err error) *checkFailure {
	f := &checkFailure{kind: "network", cause: err, temporary: true}
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var netErr net.Error
	switch {
	case errors.As(err, &cert), errors.As(err, &record):
		f.kind, f.temporary = "tls", false
	case errors.As(err, &dns):
		f.kind, f.temporary = "dns", !dns.IsNotFound
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		f.kind = "timeout"
	}
	return f
}

func responseFailure(resp *http.Response, now time.Time) *checkFailure {
	code, h := resp.StatusCode, resp.Header
	f := &checkFailure{kind: "server", cause: fmt.Errorf("release-abfrage: HTTP %d", code)}
	until, _ := http.ParseTime(h.Get("Retry-After"))
	if seconds, err := strconv.ParseUint(h.Get("Retry-After"), 10, 32); err == nil {
		until = now.Add(time.Duration(seconds) * time.Second)
	}
	if code == http.StatusTooManyRequests || code == http.StatusForbidden {
		exhausted := h.Get("X-RateLimit-Remaining") == "0"
		limited := exhausted || code == http.StatusTooManyRequests || h.Get("Retry-After") != ""
		if !limited {
			// GitHub kann eine sekundäre Grenze auch ohne Wartezeit melden.
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			limited = strings.Contains(strings.ToLower(string(b)), "secondary rate limit")
		}
		if limited {
			f.kind = "rate_limit"
			if sec, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); exhausted && err == nil && time.Unix(sec, 0).After(until) {
				until = time.Unix(sec, 0).UTC()
			}
			if !until.After(now) {
				until = now.Add(time.Minute)
			}
		}
	}
	if until.After(now) {
		if maxWait := now.Add(24 * time.Hour); until.After(maxWait) {
			until = maxWait
		}
		f.retryAt = &until
	} else {
		f.temporary = code == http.StatusRequestTimeout || code == 500 || code == 502 || code == 503 || code == 504
	}
	return f
}
