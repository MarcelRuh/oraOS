package sysexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Fehler der Ausführung.
var (
	ErrNoPermit       = errors.New("verändernder Befehl ohne Freigabe")
	ErrTimeout        = errors.New("Zeitlimit überschritten")
	ErrOutputLimit    = errors.New("Ausgabe zu groß")
	ErrProgramMissing = errors.New("Programm nicht installiert")
	ErrUnsafeProgram  = errors.New("Programmdatei ist nicht sicher")
	// ErrZFSUnavailable: Die ZFS-Werkzeuge sind da, aber der Kernel bietet
	// kein ZFS an (/dev/zfs fehlt) – typisch in Containern (LXC) oder wenn
	// das Modul nicht geladen ist. Kein interner Fehler, sondern ein Zustand.
	ErrZFSUnavailable = errors.New("ZFS ist in diesem System nicht verfügbar")
)

// zfsDevice ist die Steuerdatei des ZFS-Kernelmoduls.
const zfsDevice = "/dev/zfs"

// ExitError meldet einen Exit-Code ungleich 0. Das Result ist trotzdem gefüllt.
type ExitError struct {
	Cmd    string
	Code   int
	Stderr string
}

func (e *ExitError) Error() string {
	msg := e.Stderr
	if len(msg) > 500 {
		msg = msg[:500] + "…"
	}
	return fmt.Sprintf("%s endete mit Code %d: %s", e.Cmd, e.Code, bytes.TrimSpace([]byte(msg)))
}

// Result ist das Ergebnis eines Befehls.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
	Duration time.Duration
}

// Runner führt Befehle aus. Echte Ausführung: Exec; Tests: sysexectest.Fake.
type Runner interface {
	Run(ctx context.Context, c Cmd) (Result, error)
}

// Permit gibt verändernde Befehle frei. Check läuft unmittelbar vor jedem
// verändernden Befehl und prüft Regel 1 und 4 erneut (Systemplatte,
// Seriennummer, Größe). Ohne Check wird nichts ausgeführt.
//
//   - Zerstörende Befehle (Class Destroy) brauchen eine PlanID: Sie laufen nur
//     im Rahmen eines bestätigten Plans mit Trockenlauf (Regel 2).
//   - Ändernde Befehle (Class Change) brauchen eine PlanID oder eine
//     Operation (Op, z. B. "share.create"), die im Audit-Protokoll steht.
type Permit struct {
	PlanID string
	Op     string
	Check  func(ctx context.Context, c Cmd) error
}

type permitKey struct{}

// WithPermit hängt eine Freigabe an den Kontext.
func WithPermit(ctx context.Context, p Permit) context.Context {
	return context.WithValue(ctx, permitKey{}, p)
}

// WithOp gibt ändernde (nicht zerstörende) Befehle für eine Operation frei.
func WithOp(ctx context.Context, op string, check func(ctx context.Context, c Cmd) error) context.Context {
	return WithPermit(ctx, Permit{Op: op, Check: check})
}

// Authorize prüft, ob c im Kontext ausgeführt werden darf.
func Authorize(ctx context.Context, c Cmd) error {
	if err := c.validate(); err != nil {
		return err
	}
	class := c.Class()
	if class == ReadOnly {
		return nil
	}
	p, ok := ctx.Value(permitKey{}).(Permit)
	if !ok || p.Check == nil {
		return fmt.Errorf("%w: %s", ErrNoPermit, c)
	}
	switch class {
	case Change:
		if p.PlanID == "" && p.Op == "" {
			return fmt.Errorf("%w: %s", ErrNoPermit, c)
		}
	default:
		if p.PlanID == "" {
			return fmt.Errorf("%w (nur über einen bestätigten Plan): %s", ErrNoPermit, c)
		}
	}
	if err := p.Check(ctx, c); err != nil {
		return fmt.Errorf("Prüfung vor %q fehlgeschlagen: %w", c.String(), err)
	}
	return nil
}

// Ausgabegrenzen.
const (
	maxStdout = 32 << 20
	maxStderr = 256 << 10
)

// Exec ist der echte Runner.
type Exec struct {
	log *slog.Logger
	// statFn ist für Tests austauschbar.
	statFn func(string) (os.FileInfo, error)
}

// NewExec erzeugt den echten Runner.
func NewExec(log *slog.Logger) *Exec {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Exec{log: log, statFn: os.Stat}
}

var execEnv = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}

// Run führt c aus: fester Pfad, keine Shell, feste Umgebung, Zeitlimit,
// begrenzte Ausgabe, eigene Prozessgruppe (wird beim Abbruch ganz beendet).
func (e *Exec) Run(ctx context.Context, c Cmd) (Result, error) {
	if err := Authorize(ctx, c); err != nil {
		return Result{}, err
	}
	path := programs[c.prog]
	if err := e.checkBinary(path); err != nil {
		return Result{}, err
	}
	if c.prog == Zpool || c.prog == Zfs {
		if _, err := e.statFn(zfsDevice); errors.Is(err, os.ErrNotExist) {
			return Result{}, fmt.Errorf("%s: %w (%s fehlt)", c.prog, ErrZFSUnavailable, zfsDevice)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, path, c.args...)
	cmd.Env = execEnv
	cmd.Dir = "/"
	if len(c.stdin) > 0 {
		cmd.Stdin = bytes.NewReader(c.stdin)
	}
	stdout := &capBuffer{limit: maxStdout}
	stderr := &capBuffer{limit: maxStderr}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	var out, diag *pullWriter
	if fn, ok := ctx.Value(pullKey{}).(LayerProgress); ok && fn != nil && c.prog == Docker && len(c.args) >= 4 && c.args[len(c.args)-3] == "--progress" && c.args[len(c.args)-1] == "pull" {
		out, diag = &pullWriter{dst: stdout, fn: fn}, &pullWriter{dst: stderr, fn: fn}
		cmd.Stdout, cmd.Stderr = out, diag
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second

	start := time.Now()
	err := cmd.Run()
	if out != nil {
		out.flush()
		diag.flush()
	}
	res := Result{Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes(), Duration: time.Since(start)}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	level := slog.LevelDebug
	if c.Destructive() {
		level = slog.LevelInfo
	}
	e.log.Log(ctx, level, "Systembefehl", "cmd", c.String(), "exit", res.ExitCode,
		"ms", res.Duration.Milliseconds(), "class", c.Class().String())

	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return res, fmt.Errorf("%s: %w (%s)", c.prog, ErrTimeout, c.timeout)
	case ctx.Err() != nil:
		return res, ctx.Err()
	case stdout.over || stderr.over:
		return res, fmt.Errorf("%s: %w", c.prog, ErrOutputLimit)
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return res, &ExitError{Cmd: string(c.prog), Code: res.ExitCode, Stderr: string(res.Stderr)}
	}
	if err != nil {
		return res, fmt.Errorf("%s: %w", c.prog, err)
	}
	return res, nil
}

// checkBinary stellt sicher, dass die Programmdatei existiert, eine normale
// Datei ist, root gehört und für Gruppe/andere nicht beschreibbar ist.
func (e *Exec) checkBinary(path string) error {
	fi, err := e.statFn(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrProgramMissing, path)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%w: %s", ErrUnsafeProgram, path)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid != 0 {
		return fmt.Errorf("%w: %s gehört nicht root", ErrUnsafeProgram, path)
	}
	return nil
}

// capBuffer sammelt höchstens limit Bytes und verwirft den Rest. Der Prozess
// läuft weiter (kein Blockieren an einer vollen Pipe), das Ergebnis wird
// danach als Fehler gemeldet.
type capBuffer struct {
	buf   bytes.Buffer
	limit int
	over  bool
}

func (b *capBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
			b.over = true
		} else {
			b.buf.Write(p)
		}
	} else if len(p) > 0 {
		b.over = true
	}
	return len(p), nil
}
