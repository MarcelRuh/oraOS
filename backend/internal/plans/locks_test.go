package plans

import (
	"errors"
	"testing"
)

func TestLXCPoolLock(t *testing.T) {
	s := &Service{}
	keys := []string{poolLock("tank")}
	if !s.locks.tryLock("destroy", keys) {
		t.Fatal("Löschplan blockiert")
	}
	called := false
	setup := func() error { called = true; return nil }
	if s.WithLXCPool("tank", setup) == nil || called {
		t.Fatal("gleichzeitiges Anlegen möglich")
	}
	if err := s.WithLXCPool("anderer", setup); err != nil || !called {
		t.Fatal("unabhängiger Speicher blockiert")
	}
	s.locks.unlock("destroy", keys)
	want := errors.New("Abbruch")
	if err := s.WithLXCPool("tank", func() error {
		if s.locks.tryLock("destroy", keys) {
			t.Fatal("gleichzeitiges Löschen möglich")
		}
		return want
	}); !errors.Is(err, want) {
		t.Fatal(err)
	}
	if s.locks.anyLocked(keys) {
		t.Fatal("Sperre nach Fehler nicht aufgehoben")
	}
}
