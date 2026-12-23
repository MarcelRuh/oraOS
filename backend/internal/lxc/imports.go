package lxc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Länger als die zulässigen 40 Zeichen. Ein Zwischenstand kann über die
// oraOS-API weder angelegt, ausgewählt noch gestartet werden.
const stagePrefix = "oraos-restore-tmp-"
const markerPrefix = ".import-"

// Auch nach einem Neustart nur eigene, lokal protokollierte Zwischenstände
// aufräumen. Das Original und das fertige Ziel tragen immer andere Namen.
func (s *Service) cleanImports() {
	if !s.busy.CompareAndSwap(false, true) {
		return
	}
	defer s.busy.Store(false)
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, d := range entries {
		key, ok := strings.CutPrefix(d.Name(), markerPrefix)
		if ok && d.IsDir() && idRE.MatchString(key) {
			s.cleanImport(key)
		}
	}
}

func (s *Service) cleanImport(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := s.discardStage(ctx, key); err != nil {
		if s.log != nil {
			s.log.Warn("Unfertiger LXC-Import wird später aufgeräumt", "error", err)
		}
		return
	}
	_ = os.Remove(filepath.Join(s.dir, markerPrefix+key))
}

func (s *Service) discardStage(ctx context.Context, key string) error {
	if !idRE.MatchString(key) {
		return invalid()
	}
	if err := s.project(ctx, false); err != nil {
		return err
	}
	name := stagePrefix + key
	path := scoped("/instances/" + name)
	var x instance
	if err := s.get(ctx, path, &x); errors.Is(err, missing) {
		return nil
	} else if err != nil {
		return err
	}
	if x.Name != name || !x.managedGuest() {
		return absent()
	}
	if x.Status == "Running" {
		if err := s.change(ctx, "PUT", scoped("/instances/"+name+"/state"), object{"action": "stop", "force": true}); err != nil {
			return err
		}
	}
	return s.change(ctx, "DELETE", path, nil)
}
