package apps

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/store"
	"oraos/internal/sysexec"
)

// Nur der letzte fehlgeschlagene App-Auftrag wird gemerkt. Wie bei der
// Gesundheitsprüfung teilen alle Ansichten einen Cache pro Dienst.
const settingIssues = "apps.issues"

type issueState struct {
	mu    sync.Mutex
	codes map[string]jobFailure
}

func (s *Service) issuesLocked(ctx context.Context) (map[string]jobFailure, error) {
	if s.issues.codes == nil {
		raw, ok, err := s.Store.Setting(ctx, settingIssues)
		if err != nil {
			return nil, err
		}
		codes := map[string]jobFailure{}
		if ok {
			if err := json.Unmarshal([]byte(raw), &codes); err != nil {
				return nil, err
			}
		}
		if codes == nil {
			codes = map[string]jobFailure{}
		}
		s.issues.codes = codes
	}
	return s.issues.codes, nil
}

type jobFailure struct {
	Code   string `json:"code"`
	Action string `json:"action"`
	Port   int    `json:"port,omitempty"`
}

var failedActions = map[string][2]string{
	"install": {"Die letzte Installation ist fehlgeschlagen.", "The last installation failed."},
	"update":  {"Das letzte Update ist fehlgeschlagen.", "The last update failed."},
	"start":   {"Der letzte Start ist fehlgeschlagen.", "The last start failed."},
	"restart": {"Der letzte Neustart ist fehlgeschlagen.", "The last restart failed."},
	"health":  {"Der automatische Neustart ist fehlgeschlagen.", "The automatic restart failed."},
	"stop":    {"Die App ließ sich nicht anhalten.", "The app failed to stop."},
	"edit":    {"Die letzte Änderung ist fehlgeschlagen.", "The last change failed."},
	"restore": {"Die letzte Wiederherstellung ist fehlgeschlagen.", "The last restore failed."},
	"remove":  {"Die App ließ sich nicht entfernen.", "The app could not be removed."},
}

func (s *Service) lastIssue(ctx context.Context, id string) *AppIssue {
	s.issues.mu.Lock()
	defer s.issues.mu.Unlock()
	m, err := s.issuesLocked(ctx)
	if err != nil {
		return nil
	}
	f := m[id]
	d := f.diagnosis()
	if d != nil {
		if label, ok := failedActions[f.Action]; ok {
			d.Detail = label[0] + " " + d.Detail
			d.DetailEn = label[1] + " " + d.DetailEn
		}
	}
	return d
}

func (f jobFailure) diagnosis() *AppIssue {
	d := issue(f.Code)
	if d == nil {
		return nil
	}
	if f.Port > 0 && f.Port <= 65535 && f.Code == "port_busy" {
		d.Title = "Port " + strconv.Itoa(f.Port) + " bereits belegt"
		d.TitleEn = "Port " + strconv.Itoa(f.Port) + " already in use"
	}
	return d
}

// Nur feste Schritttexte und Namen aus dem mitgelieferten Katalog verwenden.
// Insbesondere keine Pfade, Formulareingaben oder Docker-Ausgaben übernehmen.
type appStepError struct {
	error
	de, en string
}

func (e *appStepError) Unwrap() error { return e.error }

func volumeError(name string, err error) error {
	return &appStepError{err, "App-Ordner „" + name + "“ konnte nicht vorbereitet werden.", "Could not prepare app folder “" + name + "”."}
}

func (f jobFailure) jobDiagnosis(err error) *AppIssue {
	d := f.diagnosis()
	if d == nil {
		d = issue("unknown")
	}
	var step *appStepError
	if errors.As(err, &step) {
		d.Detail = step.de + " " + d.Detail
		d.DetailEn = step.en + " " + d.DetailEn
	}
	// Der CLI-Status ist kein Container-Exit-Code.
	var ex *sysexec.ExitError
	var ce *ComposeError
	var exit int
	switch {
	case errors.As(err, &ex) && ex.Cmd == string(sysexec.Docker):
		exit = ex.Code
	case errors.As(err, &ce):
		exit = ce.exitCode
	}
	if exit > 0 && exit <= 255 {
		d.Detail += " Docker meldet Exit-Code " + strconv.Itoa(exit) + "."
		d.DetailEn += " Docker reported exit code " + strconv.Itoa(exit) + "."
	}
	if f.Action == "install" && d.Code == "unknown" {
		d.Hint = "Prüfe die App-Einstellungen, den Speicher und die Ordnerrechte. Versuche die Installation erneut."
		d.HintEn = "Check app settings, storage and folder permissions, then retry installation."
	}
	return d
}

// Die App-Sperre verhindert, dass ein späterer Auftrag überholt wird.
func (s *Service) rememberIssue(ctx context.Context, id string, failure jobFailure) {
	s.issues.mu.Lock()
	defer s.issues.mu.Unlock()
	m, err := s.issuesLocked(ctx)
	if err == nil && m[id] == failure {
		return
	}
	if err == nil {
		next := maps.Clone(m)
		if failure.Code == "" {
			delete(next, id)
		} else {
			next[id] = failure
		}
		b, _ := json.Marshal(next)
		if err = s.Store.SetSetting(ctx, settingIssues, string(b)); err == nil {
			s.issues.codes = next
			return
		}
	}
	s.log().Warn("App-Fehlerklasse nicht gespeichert", "app", id, "err", err)
}

// Host-Port nur in bekannten Docker-Fehlerformaten und nach Abgleich mit
// der gespeicherten Zuordnung der App übernehmen.
var bindPort = regexp.MustCompile(`(?i)(?:bind for |listen (?:tcp|udp)(?:4|6)? |host port for )[^[:space:]]*:([0-9]{1,5})(?:[[:space:]:/]|$)`)

// Auch nach einer zurückgenommenen Installation gehört die Diagnose zum
// Auftrag. An der App selbst darf sie nur hängen, solange diese existiert.
func (s *Service) recordJobIssue(ctx context.Context, id, op string, err error) jobFailure {
	if err == nil {
		s.rememberIssue(ctx, id, jobFailure{})
		return jobFailure{}
	}
	f := jobFailure{Code: failureCode(err), Action: op}
	var conflict *ConflictError
	if errors.As(err, &conflict) {
		f.Port = conflict.port
	}
	app, e := s.Store.AppByID(ctx, id)
	if e != nil {
		s.rememberIssue(ctx, id, jobFailure{})
		return f
	}
	var ex *sysexec.ExitError
	if f.Code == "port_busy" && errors.As(err, &ex) {
		if pair := bindPort.FindStringSubmatch(ex.Stderr); len(pair) == 2 {
			port, _ := strconv.Atoi(pair[1])
			for _, p := range app.Ports {
				if port == p && port > 0 && port <= 65535 {
					f.Port = port
					break
				}
			}
		}
	}
	s.rememberIssue(ctx, id, f)
	return f
}

// Die laufende Prüfung braucht nur die ohnehin vorliegenden Containerdaten.
// Ein sauber beendeter Einmal-Container und ein manueller Stopp sind kein Absturz.
func (s *Service) currentIssue(ctx context.Context, a store.App, state string, cs []Container) *AppIssue {
	switch state {
	case StateInstalling, StateUpdating, StateRemoving:
		return nil
	}
	for _, c := range cs {
		var code string
		switch {
		case c.State == "dead":
			code = "dead"
		case c.State == "restarting":
			code = "restarting"
		case c.State == "exited" && c.exitCode != 0 && a.State != StateStopped:
			code = "exit"
		case c.Health == "unhealthy":
			code = "unhealthy"
		default:
			continue
		}
		i := issue(code)
		i.Container = c.Name
		if c.State == "exited" {
			i.ExitCode = &c.exitCode
		}
		return i
	}
	last := s.lastIssue(ctx, a.ID)
	if last != nil && last.Code != "unknown" {
		return last
	}
	if state == StatePartial {
		i := issue("partial")
		for _, c := range cs {
			if c.State != "running" {
				i.Container = c.Name
				break
			}
		}
		return i
	}
	if state == StateError && last == nil {
		// Ältere Versionen speicherten nur diese Texte, teils mit Vermutungen.
		// Lediglich den Vorgang übernehmen und keine Freitexte weiterreichen.
		switch {
		case strings.HasPrefix(a.Message, "Die App konnte nicht gestartet werden."):
			return issue("start")
		case strings.HasPrefix(a.Message, "Die App konnte nicht heruntergeladen werden."):
			return issue("download")
		}
		return issue("unknown")
	}
	return last
}

// Diagnosis prüft nur auf Anfrage tiefer. Die App-Zuordnung und Container-ID
// stammen aus der aktuellen Docker-Abfrage, niemals aus dem HTTP-Aufruf.
func (s *Service) Diagnosis(ctx context.Context, id string) (*AppIssue, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	a, err := s.appByID(ctx, id)
	if err != nil {
		return nil, err
	}
	switch a.State {
	case StateInstalling, StateUpdating, StateRemoving:
		return issue("busy"), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	live, err := s.containersOf(ctx, []store.App{a})
	if err != nil {
		if last := s.lastIssue(ctx, id); last != nil {
			return last, nil
		}
		if failureCode(err) == "docker" {
			return issue("docker"), nil
		}
		return issue("unavailable"), nil
	}
	list, ok := live[id]
	if !ok {
		return issue("missing_files"), nil
	}
	cs := viewContainers(list)
	d := s.currentIssue(ctx, a, deriveState(a.State, cs, true), cs)
	if d == nil {
		return issue("ok"), nil
	}
	if d.Container == "" || d.Code == "partial" {
		return d, nil
	}
	for _, c := range list {
		if c.name() == d.Container {
			return s.containerIssue(ctx, c.ID, d), nil
		}
	}
	return d, nil
}

func (s *Service) containerIssue(ctx context.Context, id string, d *AppIssue) *AppIssue {
	details, err := s.containerDetails(ctx, []string{id})
	info, ok := details[id]
	if err != nil || !ok {
		return d
	}
	if d.Code == "exit" || d.Code == "restarting" || d.Code == "dead" {
		if info.ExitCode != 0 {
			d.ExitCode = &info.ExitCode
		}
		if info.OOMKilled {
			mem := issue("oom")
			mem.Container, mem.ExitCode = d.Container, d.ExitCode
			return mem
		}
	}
	// Kein Rückschluss aus alten Starts, und bei einem laufenden Container
	// nur aktuelle Hinweise. Auch stderr kann App-Ausgaben enthalten.
	start, err := time.Parse(time.RFC3339Nano, info.StartedAt)
	if err != nil || start.IsZero() {
		return d
	}
	if recent := s.now().Add(-5 * time.Minute); d.Code == "unhealthy" && recent.After(start) {
		start = recent
	}
	cmd, err := sysexec.ContainerLogs(id, 40)
	if err != nil {
		return d
	}
	res, err := s.Run.Run(ctx, cmd)
	if err != nil {
		return d
	}
	var best time.Time
	var candidate *AppIssue
	for _, stream := range [][]byte{res.Stdout, res.Stderr} {
		if len(stream) > 64<<10 {
			stream = stream[len(stream)-(64<<10):]
		}
		for line := range strings.SplitSeq(string(stream), "\n") {
			stamp, text, ok := strings.Cut(line, " ")
			if !ok {
				continue
			}
			at, err := time.Parse(time.RFC3339Nano, stamp)
			if err != nil || at.Before(start) || at.Before(best) {
				continue
			}
			if found := issue(matchFailure(text)); found != nil {
				best, candidate = at, found
			}
		}
	}
	if candidate == nil {
		return d
	}
	// Eine Meldung ist ein Hinweis, kein sicherer Nachweis der Absturzursache.
	candidate.Detail = "Der Container meldet einen möglichen Grund. " + candidate.Detail
	candidate.DetailEn = "The container reported a possible cause. " + candidate.DetailEn
	candidate.Container, candidate.ExitCode = d.Container, d.ExitCode
	return candidate
}
