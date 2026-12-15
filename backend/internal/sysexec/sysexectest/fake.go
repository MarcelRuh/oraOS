// Package sysexectest stellt einen Fake-Runner für Unit-Tests bereit. Er
// startet nie einen Prozess, prüft Freigaben aber genauso wie der echte
// Runner (sysexec.Authorize).
package sysexectest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"oraos/internal/sysexec"
)

// Response ist die vorbereitete Antwort auf einen Befehl.
type Response struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
	Err      error
}

// Fake beantwortet Befehle aus einer Tabelle (Schlüssel: Cmd.String()).
// Unbekannte Befehle schlagen fehl.
type Fake struct {
	mu        sync.Mutex
	responses map[string][]Response
	calls     []sysexec.Cmd
	denied    []sysexec.Cmd
}

// New erzeugt einen leeren Fake.
func New() *Fake { return &Fake{responses: map[string][]Response{}} }

// On hinterlegt eine Antwort. Mehrere Antworten für denselben Befehl werden
// nacheinander geliefert; die letzte bleibt danach stehen.
func (f *Fake) On(c sysexec.Cmd, r Response) *Fake {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.responses[c.String()] = append(f.responses[c.String()], r)
	return f
}

// OnFile hinterlegt den Inhalt einer Datei als Standardausgabe.
func (f *Fake) OnFile(c sysexec.Cmd, path string) *Fake {
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		panic(err)
	}
	return f.On(c, Response{Stdout: b})
}

// Run beantwortet c.
func (f *Fake) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if err := sysexec.Authorize(ctx, c); err != nil {
		f.mu.Lock()
		f.denied = append(f.denied, c)
		f.mu.Unlock()
		return sysexec.Result{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	key := c.String()
	rs := f.responses[key]
	if len(rs) == 0 {
		return sysexec.Result{}, fmt.Errorf("sysexectest: unerwarteter Befehl: %s", key)
	}
	r := rs[0]
	if len(rs) > 1 {
		f.responses[key] = rs[1:]
	}
	res := sysexec.Result{Stdout: r.Stdout, Stderr: r.Stderr, ExitCode: r.ExitCode}
	if r.Err != nil {
		return res, r.Err
	}
	if r.ExitCode != 0 {
		return res, &sysexec.ExitError{Cmd: string(c.Program()), Code: r.ExitCode, Stderr: string(r.Stderr)}
	}
	return res, nil
}

// Calls liefert alle ausgeführten Befehle als Text.
func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = c.String()
	}
	return out
}

// Destructive liefert alle ausgeführten verändernden Befehle als Text.
func (f *Fake) Destructive() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if c.Destructive() {
			out = append(out, c.String())
		}
	}
	return out
}

// Denied liefert alle abgelehnten Befehle als Text.
func (f *Fake) Denied() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.denied))
	for i, c := range f.denied {
		out[i] = c.String()
	}
	return out
}
