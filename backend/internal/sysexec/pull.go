package sysexec

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ComposePullProgress lässt Compose die einzelnen Schichten als JSON melden.
func ComposePullProgress(p ComposeProject) (Cmd, error) {
	return composeCmd(p, time.Hour, "--progress", "json", "pull")
}

// ComposePullPlain für Debian mit Compose 2.26 ohne JSON-Ausgabe.
func ComposePullPlain(p ComposeProject) (Cmd, error) {
	return composeCmd(p, time.Hour, "--progress", "plain", "pull")
}

func PruneOldImages() Cmd {
	return mustCmd(Docker, 10*time.Minute, "image", "prune", "--force", "--filter", "until=168h")
}

type pullKey struct{}
type LayerProgress func(id string, current, total int64, done bool)

func WithLayerProgress(ctx context.Context, fn LayerProgress) context.Context {
	return context.WithValue(ctx, pullKey{}, fn)
}

// Nur Compose-Pull erhält diesen Filter. Keine beliebigen Docker-Ausgaben
// oder Dateinamen als Auftragsdaten weiterreichen.
type pullWriter struct {
	buf  []byte
	dst  *capBuffer
	fn   LayerProgress
	skip bool
}

func (w *pullWriter) Write(data []byte) (int, error) {
	n := len(data)
	for len(data) > 0 {
		line, tail, ok := bytes.Cut(data, []byte{'\n'})
		if len(w.buf)+len(line) > 32<<10 {
			w.skip = true
		}
		if !w.skip {
			w.buf = append(w.buf, line...)
		}
		if ok {
			w.flush()
		}
		data = tail
	}
	return n, nil
}

func (w *pullWriter) flush() {
	defer func() { w.buf = w.buf[:0]; w.skip = false }()
	if w.skip || len(w.buf) == 0 {
		return
	}
	var v struct {
		ID, Text, Status string
		Current, Total   int64
	}
	if json.Unmarshal(w.buf, &v) != nil || v.ID == "" {
		if w.plain() {
			return
		}
		_, _ = w.dst.Write(append(w.buf, '\n'))
		return
	}
	desc := strings.ToLower(v.Status + " " + v.Text)
	switch {
	case strings.Contains(desc, "error") || strings.Contains(desc, "fail") || strings.Contains(desc, "denied"):
		_, _ = w.dst.Write(append(w.buf, '\n'))
	case strings.Contains(desc, "download complete") || strings.Contains(desc, "pull complete") || strings.Contains(desc, "extracting"):
		w.fn(v.ID, 0, 0, true)
	case strings.Contains(desc, "downloading"):
		w.fn(v.ID, v.Current, v.Total, false)
	}
}

// Ältere Compose-Versionen melden „ID Downloading [====> ] 3.2MB/10MB“.
// Die Werte sind von Docker gerundet. Nur echte Größenangaben zählen.
var pullSize = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*([kKMGT]?i?B)\s*/\s*([0-9]+(?:\.[0-9]+)?)\s*([kKMGT]?i?B)`)

func pullBytes(n, unit string) int64 {
	v, err := strconv.ParseFloat(n, 64)
	if err != nil {
		return 0
	}
	scale := 1000.0
	if strings.Contains(unit, "i") {
		scale = 1024
	}
	for i := strings.IndexByte("BKMGT", strings.ToUpper(unit)[0]); i > 0; i-- {
		v *= scale
	}
	if v > 1<<42 {
		return 0
	}
	return int64(v)
}

func (w *pullWriter) plain() bool {
	line := strings.TrimSpace(string(w.buf))
	id, step, ok := strings.Cut(line, " ")
	if !ok || len(id) < 6 || len(id) > 64 || strings.Trim(id, "0123456789abcdef") != "" {
		return false
	}
	step = strings.TrimSpace(step)
	switch {
	case strings.HasPrefix(step, "Downloading"):
		parts := pullSize.FindStringSubmatch(step)
		if len(parts) == 5 {
			w.fn(id, pullBytes(parts[1], parts[2]), pullBytes(parts[3], parts[4]), false)
		}
	case strings.HasPrefix(step, "Extracting"), strings.HasPrefix(step, "Download complete"), strings.HasPrefix(step, "Pull complete"):
		w.fn(id, 0, 0, true)
	default:
		return false
	}
	return true
}
