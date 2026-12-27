package sysexec

import (
	"strings"
	"testing"
)

func TestLayerProgress(t *testing.T) {
	p, err := ParseComposeProject("oraos-demo", "/tmp/apps/demo")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ComposePullProgress(p)
	if err != nil || c.Class() != Change || PruneOldImages().Class() != Change {
		t.Fatal(c, err)
	}
	if classify(Docker, []string{"image", "prune", "--force", "--filter", "until=1h"}) != Destroy {
		t.Fatal("Grenze umgangen")
	}
	var got []string
	w := pullWriter{dst: &capBuffer{limit: 1024}, fn: func(id string, current, total int64, done bool) {
		if !done && (current != 50 || total != 100) {
			t.Fatal(current, total)
		}
		got = append(got, id)
	}}
	for _, s := range []string{`{"id":"abc","status":"Downloading",`, "\"current\":50,\"total\":100}\n", `{"id":"abc","text":"Download complete"}`, "\n", strings.Repeat("x", 70000), "\nfailed: no space"} {
		_, _ = w.Write([]byte(s))
	}
	w.flush()
	if strings.Join(got, ",") != "abc,abc" || w.dst.buf.String() != "failed: no space\n" {
		t.Fatal(got, w.dst.buf.String())
	}
}
func TestLayerPlain(t *testing.T) {
	var current, total int64
	w := pullWriter{dst: &capBuffer{limit: 50}, fn: func(id string, received, size int64, done bool) {
		current, total = received, size
	}}
	_, _ = w.Write([]byte(" 417de8afe424 Downloading [==>    ]  6.123MB/14.34MB\n"))
	if current != 6123000 || total != 14340000 {
		t.Fatal(current, total)
	}
}
