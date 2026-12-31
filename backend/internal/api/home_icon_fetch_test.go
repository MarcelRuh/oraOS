package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"oraos/internal/apps"
)

const iconPreviewPath = "/api/v1/home/icons/fetch"

type iconTransport func(*http.Request) (*http.Response, error)

func (f iconTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHomeIconFetch(t *testing.T) {
	e := newEnv(t)
	req := map[string]string{"url": "https://icons.example/start?token=privat"}
	e.fail("POST", iconPreviewPath, req, http.StatusUnauthorized, "unauthorized")
	e.setup()
	e.fail("POST", iconPreviewPath, req, http.StatusForbidden, codeCSRF, noCSRF)

	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	data, err := base64.StdEncoding.DecodeString(png)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.Apps = &apps.Service{IconClient: &http.Client{Transport: iconTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.Header.Get("Cookie")+r.Header.Get("Authorization")+r.Header.Get("X-CSRF-Token")+r.Referer() != "" {
			t.Error("Unerwartete Methode oder Weitergabe privater Header")
		}
		switch r.URL.String() {
		case req["url"]:
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://cdn.example:443/image"}}, Body: http.NoBody}, nil
		case "https://cdn.example:443/image":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
		default:
			t.Errorf("Unerwartete Anfrage %s", r.URL)
			return nil, http.ErrNotSupported
		}
	})}}
	var preview struct{ Image string }
	res := e.call("POST", iconPreviewPath, req, http.StatusOK, &preview)
	if preview.Image != "data:image/png;base64,"+png || res.Header.Get("Cache-Control") != "no-store" {
		t.Error("Falsche oder zwischenspeicherbare Vorschau")
	}
	var saved homeIconsDTO
	e.call("GET", "/api/v1/home/icons", nil, http.StatusOK, &saved)
	if len(saved.Icons) != 0 {
		t.Error("Vorschau hat bereits ein Bild gespeichert")
	}
}

func TestHomeIconFetchRejectsUnsafeTargets(t *testing.T) {
	e := newEnv(t)
	e.setup()
	for _, target := range []string{
		"http://icons.example/a.png", "https://user:pass@icons.example/", "https://icons.example:8443/",
		"https://127.0.0.1/", "https://[::ffff:192.168.1.1]/", "https://localhost/", "https://169.254.169.254/",
	} {
		const start = "https://icons.example/start"
		e.srv.Apps = &apps.Service{IconClient: &http.Client{Transport: iconTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != start {
				t.Errorf("Verbotenes Ziel angefragt: %s", r.URL)
				return nil, http.ErrNotSupported
			}
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {target}}, Body: http.NoBody}, nil
		})}}
		for _, raw := range []string{target, start} {
			e.fail("POST", iconPreviewPath, map[string]string{"url": raw}, http.StatusBadRequest, codeBadRequest)
		}
	}
}

func TestHomeIconFetchLimitsAndCancel(t *testing.T) {
	e := newEnv(t)
	e.setup()
	started, stopped := make(chan struct{}), make(chan struct{})
	e.srv.Apps = &apps.Service{IconClient: &http.Client{Transport: iconTransport(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		close(stopped)
		return nil, r.Context().Err()
	})}}
	e.srv.iconSlots = make(chan struct{}, 1)
	e.srv.iconLimit.burst = 2
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req := map[string]string{"url": "https://localhost/"}
	call, err := http.NewRequestWithContext(ctx, http.MethodPost, e.ts.URL+iconPreviewPath,
		strings.NewReader(`{"url":"https://icons.example/slow"}`))
	if err != nil {
		t.Fatal(err)
	}
	call.Header.Set("Content-Type", "application/json")
	call.Header.Set("X-CSRF-Token", e.csrf)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if res, err := e.c.Do(call); err == nil {
			res.Body.Close()
		}
	}()
	select {
	case <-started:
	case <-done:
		t.Fatal("Bildabruf nicht gestartet")
	}
	e.fail("POST", iconPreviewPath, req, http.StatusTooManyRequests, codeRateLimited)
	cancel()
	<-done
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Bildabruf nach Abbruch weiter aktiv")
	}
	// Auch bei freiem Platz greift das Limit der Sitzung.
	e.fail("POST", iconPreviewPath, req, http.StatusTooManyRequests, codeRateLimited)
}

func TestHomeIconFetchRejectsInvalidImages(t *testing.T) {
	e := newEnv(t)
	e.setup()
	for _, body := range []string{"<html>Fehler</html>", "<svg onload='alert(1)'/>", "\x89PNG\r\n\x1a\n" + strings.Repeat("x", 5<<20)} {
		e.srv.Apps = &apps.Service{IconClient: &http.Client{Transport: iconTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}}
		e.fail("POST", iconPreviewPath, map[string]string{"url": "https://icons.example/icon.png"}, http.StatusBadRequest, codeBadRequest)
	}
}
