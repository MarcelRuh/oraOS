package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestHomeLinkImages(t *testing.T) {
	e := newEnv(t)
	e.setup()
	const path = "/api/v1/home/links"
	png := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000IHDR"))
	a := homeLinkDTO{ID: "a", Name: "Router", URL: "http://192.168.1.1"}
	b := homeLinkDTO{ID: "b", Name: "Wiki", URL: "https://example.org"}
	save := func(links []homeLinkDTO, icon ...string) map[string]string {
		t.Helper()
		body := map[string]any{"links": links}
		if len(icon) > 0 {
			body["icon"] = map[string]string{"key": icon[0], "image": icon[1]}
		}
		var got struct {
			Links []homeLinkDTO
			Icons map[string]string
		}
		e.call("PUT", path, body, http.StatusOK, &got)
		if len(got.Links) != len(links) {
			t.Fatalf("Links = %v", got.Links)
		}
		return got.Icons
	}
	if icons := save([]homeLinkDTO{a}, "link:a", png); icons["link:a"] != png {
		t.Fatal("Bild fehlt nach Anlegen")
	}
	a.Name = "Modem"
	save([]homeLinkDTO{a})
	var stored homeIconsDTO
	e.call("GET", "/api/v1/home/icons", nil, http.StatusOK, &stored)
	if stored.Icons["link:a"] != png {
		t.Fatal("Umbenennen hat Bild entfernt")
	}
	if icons := save([]homeLinkDTO{a}, "link:a", ""); icons == nil || len(icons) != 0 {
		t.Fatal("Leere Bildzuordnung fehlt nach Zurücksetzen")
	}
	e.call("PUT", "/api/v1/home/icons", map[string]string{"key": "app:media", "image": png}, http.StatusOK, nil)
	save([]homeLinkDTO{a}, "link:a", png)
	save([]homeLinkDTO{a, b}, "link:b", png)
	if icons := save([]homeLinkDTO{b}); len(icons) != 2 || icons["app:media"] != png || icons["link:b"] != png {
		t.Fatal("Falsche Zuordnung nach Löschen")
	}
	save([]homeLinkDTO{})
	var left homeIconsDTO
	e.call("GET", "/api/v1/home/icons", nil, http.StatusOK, &left)
	if len(left.Icons) != 1 || left.Icons["app:media"] != png {
		t.Fatal("Beim Löschen sollen nur Bilder entfallener Links entfernt werden")
	}
}

func TestHomeLinkImageRejected(t *testing.T) {
	e := newEnv(t)
	e.setup()
	const path = "/api/v1/home/links"
	png := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000IHDR"))
	old := homeLinkDTO{ID: "a", Name: "Router", URL: "http://192.168.1.1"}
	next := homeLinkDTO{ID: "b", Name: "Wiki", URL: "https://example.org"}
	body := map[string]any{"links": []homeLinkDTO{old}, "icon": map[string]string{"key": "link:a", "image": png}}
	e.fail("PUT", path, body, http.StatusForbidden, codeCSRF, noCSRF)
	e.call("PUT", path, body, http.StatusOK, nil)
	body["links"] = []homeLinkDTO{next}
	for _, icon := range []map[string]any{
		{"key": "app:media", "image": png}, {"key": "link:a", "image": png}, {"key": "link:b"}, {"key": "link:b", "image": nil},
		{"key": "link:b", "image": "https://example.org/example.png"}, {"key": "link:b", "image": "data:image/png;base64,ZmFrZQ=="},
	} {
		body["icon"] = icon
		e.fail("PUT", path, body, http.StatusBadRequest, codeBadRequest)
	}
	var links homeLinksDTO
	var icons homeIconsDTO
	e.call("GET", path, nil, http.StatusOK, &links)
	e.call("GET", "/api/v1/home/icons", nil, http.StatusOK, &icons)
	if len(links.Links) != 1 || links.Links[0] != old || len(icons.Icons) != 1 || icons.Icons["link:a"] != png {
		t.Fatal("Abgelehnte Änderung hat Link oder Bild verändert")
	}
}

func TestHomeLinkImageLimits(t *testing.T) {
	e := newEnv(t)
	sess := e.setup()
	const path = "/api/v1/home/links"
	png := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n"+strings.Repeat("x", maxHomeIconBytes-8)))
	links := make([]homeLinkDTO, maxHomeLinks)
	for i := range links {
		links[i] = homeLinkDTO{ID: strconv.Itoa(i), Name: "Wiki", URL: "https://example.org/" + strings.Repeat("x", 1980)}
	}
	body := map[string]any{"links": links, "icon": map[string]string{"key": "link:0", "image": png}}
	e.call("PUT", path, body, http.StatusOK, nil)
	// Nur die Linkliste samt einem Bild darf den allgemeinen 64-KiB-Rahmen überschreiten.
	e.fail("PUT", "/api/v1/home/icons", map[string]string{"key": "app:a", "image": strings.Repeat("a", maxBody)}, http.StatusRequestEntityTooLarge, codeTooLarge)
	e.fail("PUT", path, map[string]any{"links": links, "icon": map[string]string{"key": "link:0", "image": png + "AAAA"}}, http.StatusBadRequest, codeBadRequest)
	icons := map[string]string{}
	for i := range maxHomeIcons {
		icons["app:"+strconv.Itoa(i)] = "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000IHDR"))
	}
	raw, err := json.Marshal(icons)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetSetting(t.Context(), homeIconsKey+strconv.FormatInt(sess.User.ID, 10), string(raw)); err != nil {
		t.Fatal(err)
	}
	links[0].Name = "Anderer Name"
	e.fail("PUT", path, body, http.StatusBadRequest, codeBadRequest)
	var got homeLinksDTO
	e.call("GET", path, nil, http.StatusOK, &got)
	if len(got.Links) != maxHomeLinks || got.Links[0].Name != "Wiki" {
		t.Fatal("Link trotz Bildlimit geändert")
	}
}
