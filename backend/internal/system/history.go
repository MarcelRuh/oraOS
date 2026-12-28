package system

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// History ist eine getrennte, lokale Zeitreihe. Die Systemsicherung und
// laufende Aufträge teilen mit ihr weder Sperren noch die Datenbankdatei.
type History struct {
	db *sql.DB

	// Im Sparmodus werden Messungen gesammelt und zusammen geschrieben.
	mu      sync.Mutex
	pending []pendingSample
}

type pendingSample struct {
	at     time.Time
	values []Measurement
}

// historyBatch Messungen (30 Minuten) gehen im Sparmodus in einem Rutsch auf
// den Datenträger. Bei einem Stromausfall fehlt höchstens diese Zeit im Verlauf.
const historyBatch = 6

type Measurement struct {
	Source           string
	Name             string
	CPU, RAM, Rx, Tx *float64
}
type Source struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Point struct {
	At  int64    `json:"at"`
	CPU *float64 `json:"cpu,omitempty"`
	RAM *float64 `json:"ram,omitempty"`
	Rx  *float64 `json:"rx,omitempty"`
	Tx  *float64 `json:"tx,omitempty"`
}
type Series struct {
	Sources  []Source `json:"sources"`
	Points   []Point  `json:"points"`
	From     int64    `json:"from"`
	Until    int64    `json:"until"`
	Interval int64    `json:"interval"`
}

func OpenHistory(ctx context.Context, dir string) (*History, error) {
	path := filepath.Join(dir, "usage.sqlite")
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "?#") {
		return nil, fmt.Errorf("ungültiger Statistikpfad")
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(3000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS samples (
 at INTEGER NOT NULL, source TEXT NOT NULL, name TEXT NOT NULL, cpu REAL, ram REAL, rx REAL, tx REAL,
 PRIMARY KEY(at,source)) WITHOUT ROWID;
 CREATE INDEX IF NOT EXISTS by_source ON samples(source, at);`)
	if err == nil {
		err = os.Chmod(path, 0600)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &History{db: db}, nil
}
func (h *History) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return errors.Join(h.flush(ctx), h.db.Close())
}
func HostMeasurement(st Stats) Measurement {
	ram := float64(st.MemUsedBytes)
	var rx, tx float64
	for _, n := range st.Net {
		rx += n.RxBytesPerSec
		tx += n.TxBytesPerSec
	}
	return Measurement{Source: "host", Name: "oraOS", CPU: &st.CPUPercent, RAM: &ram, Rx: &rx, Tx: &tx}
}
func (h *History) Record(ctx context.Context, at time.Time, values []Measurement) error {
	h.mu.Lock()
	h.pending = append(h.pending, pendingSample{at, values})
	wait := SaverEnabled() && len(h.pending) < historyBatch
	h.mu.Unlock()
	if wait {
		return nil
	}
	return h.flush(ctx)
}

// flush schreibt gesammelte Messungen. Nach einem Fehler bleiben sie begrenzt
// erhalten und werden mit der nächsten Messung erneut geschrieben.
func (h *History) flush(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.pending) == 0 {
		return nil
	}
	if err := h.write(ctx, h.pending); err != nil {
		h.pending = h.pending[max(0, len(h.pending)-2*historyBatch):]
		return err
	}
	h.pending = nil
	return nil
}

func (h *History) write(ctx context.Context, samples []pendingSample) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, p := range samples {
		if err := writeSample(ctx, tx, p.at, p.values); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func writeSample(ctx context.Context, tx *sql.Tx, at time.Time, values []Measurement) error {
	slot := at.Truncate(5 * time.Minute).Unix()
	// Erst nach zwei aufeinanderfolgenden Intervallen aufräumen. Ein
	// einzelner falscher Zeitstempel beim Start darf den Verlauf nicht löschen.
	var stable bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM samples WHERE at=?)", slot-300).Scan(&stable); err != nil {
		return err
	}
	if stable {
		if _, err := tx.ExecContext(ctx, "DELETE FROM samples WHERE at < ? OR at > ?", slot-30*86400, slot+30*86400); err != nil {
			return err
		}
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT OR REPLACE INTO samples (at,source,name,cpu,ram,rx,tx) VALUES (?,?,?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, v := range values {
		if _, err := stmt.ExecContext(ctx, slot, v.Source, v.Name, v.CPU, v.RAM, v.Rx, v.Tx); err != nil {
			return err
		}
	}
	return nil
}
func (h *History) Series(ctx context.Context, at time.Time, days int, id string) (Series, error) {
	step := map[int]int64{1: 900, 7: 3600, 30: 21600}[days]
	out := Series{Sources: []Source{}, Points: []Point{}, Interval: step, Until: at.Unix(), From: at.Unix() - 86400*int64(days)}
	if step == 0 {
		return out, fmt.Errorf("ungültiger Zeitraum")
	}
	if err := h.flush(ctx); err != nil {
		return out, err
	}
	// Im Index by_source direkt zur nächsten Quelle springen. So müssen wir
	// für die Auswahl nicht alle 8640 Messungen je Quelle lesen.
	rows, err := h.db.QueryContext(ctx, `WITH RECURSIVE sources(id) AS (
  SELECT MIN(source) FROM samples
  UNION ALL
  SELECT (SELECT MIN(source) FROM samples WHERE source>id) FROM sources WHERE id IS NOT NULL
 )
 SELECT id,name FROM sources JOIN samples ON source=id AND at=(
  SELECT MAX(at) FROM samples WHERE source=id AND at BETWEEN ? AND ?
 ) ORDER BY id='host' DESC,name COLLATE NOCASE`, out.From, out.Until)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var src Source
		if err := rows.Scan(&src.ID, &src.Name); err != nil {
			return out, err
		}
		out.Sources = append(out.Sources, src)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	points, err := h.db.QueryContext(ctx, `SELECT (at / ?) * ? AS bucket,AVG(cpu),AVG(ram),AVG(rx),AVG(tx)
 FROM samples WHERE source=? AND at BETWEEN ? AND ? GROUP BY bucket ORDER BY bucket`, step, step, id, out.From, out.Until)
	if err != nil {
		return out, err
	}
	defer points.Close()
	for points.Next() {
		var p Point
		if err := points.Scan(&p.At, &p.CPU, &p.RAM, &p.Rx, &p.Tx); err != nil {
			return out, err
		}
		out.Points = append(out.Points, p)
	}
	return out, points.Err()
}

// UsageSummary beruht auf den einzelnen Messungen, nicht auf den
// gemittelten Punkten der Verlaufskurve. NULL zählt nicht als Null.
type UsageSummary struct {
	Samples int      `json:"samples"`
	CPUAvg  *float64 `json:"cpuAvg,omitempty"`
	CPUPeak *float64 `json:"cpuPeak,omitempty"`
	RAMAvg  *float64 `json:"ramAvg,omitempty"`
	RAMPeak *float64 `json:"ramPeak,omitempty"`
}

func (h *History) Summary(ctx context.Context, at time.Time, source string) (UsageSummary, error) {
	var v UsageSummary
	if err := h.flush(ctx); err != nil {
		return v, err
	}
	err := h.db.QueryRowContext(ctx, `SELECT COUNT(*), AVG(cpu), MAX(cpu), AVG(ram), MAX(ram)
 FROM samples WHERE source=? AND at>? AND at<=? AND (cpu IS NOT NULL OR ram IS NOT NULL)`, source, at.Unix()-86400, at.Unix()).Scan(&v.Samples, &v.CPUAvg, &v.CPUPeak, &v.RAMAvg, &v.RAMPeak)
	return v, err
}
