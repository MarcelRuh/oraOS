package api

import (
	"context"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"oraos/internal/files"
)

const chunkSize = 8 << 20
const chunkTTL = 30 * time.Minute

type chunkKey struct {
	user, session int64
	id            string
}
type chunkStore struct {
	mu     sync.Mutex
	items  map[chunkKey]*partialUpload
	closed bool
}
type chunkResult struct {
	path string
	err  error
}
type partialUpload struct {
	// busy und timer werden unter der Sperre des Verzeichnisses verwaltet.
	// Alle übrigen Felder gehören der einzigen gerade aktiven Anfrage.
	busy         bool
	timer        *time.Timer
	path, name   string
	size, offset int64
	pipe         *io.PipeWriter
	done         chan chunkResult
	saved        string
}

// Beim Abbruch ein echtes Lesefehler-Signal schicken. Nur das reguläre
// Dateiende nach exakt size Bytes darf die temporäre Datei veröffentlichen.
func (u *partialUpload) cancel() {
	if u.pipe != nil {
		u.pipe.CloseWithError(context.Canceled)
		<-u.done
		u.pipe = nil
	}
}

func (c *chunkStore) take(k chunkKey, create bool) (*partialUpload, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, false
	}
	u := c.items[k]
	if u == nil && create {
		active := 0
		for _, v := range c.items {
			if v.busy || v.pipe != nil {
				active++
			}
		}
		if active >= 24 || len(c.items) >= 4096 {
			return nil, false
		}
		if c.items == nil {
			c.items = make(map[chunkKey]*partialUpload)
		}
		u = &partialUpload{}
		c.items[k] = u
	}
	if u != nil {
		if u.busy {
			return nil, false
		}
		u.busy = true
		if u.timer != nil {
			u.timer.Stop()
			u.timer = nil
		}
	}
	return u, true
}

func (c *chunkStore) release(k chunkKey, u *partialUpload) {
	c.mu.Lock()
	defer c.mu.Unlock()
	u.busy = false
	if c.closed && u.pipe != nil {
		_ = u.pipe.CloseWithError(context.Canceled)
	}
	if c.closed || u.pipe == nil && u.saved == "" {
		delete(c.items, k)
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(chunkTTL, func() {
		c.mu.Lock()
		if c.items[k] != u || u.timer != timer {
			c.mu.Unlock()
			return
		}
		delete(c.items, k)
		c.mu.Unlock()
		u.cancel()
	})
	u.timer = timer
}

// DrainFiles beendet nach dem HTTP-Shutdown auch pausierte Uploads. Die
// Schreiber räumen ihre temporären Dateien vor dem Schließen des Stores auf.
func (s *Server) DrainFiles(ctx context.Context) error {
	if s.Files != nil {
		s.Files.StopCopies()
	}
	c := &s.chunks
	c.mu.Lock()
	c.closed = true
	for k, u := range c.items {
		if u.busy {
			continue // release schließt die Pipe nach der letzten Anfrage.
		}
		if u.timer != nil {
			u.timer.Stop()
		}
		if u.pipe != nil {
			_ = u.pipe.CloseWithError(context.Canceled)
		}
		delete(c.items, k)
	}
	c.mu.Unlock()
	for (s.Files != nil && s.Files.Uploading()) || (s.Folders != nil && s.Folders.Running()) || (s.FileSync != nil && s.FileSync.Running()) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil
}

func (s *Server) handleFileChunk(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	q := r.URL.Query()
	a := actorOf(r)
	k := chunkKey{a.UserID, a.SessionID, q.Get("id")}
	id, e := hex.DecodeString(k.id)
	size, se := strconv.ParseInt(q.Get("size"), 10, 64)
	off, oe := strconv.ParseInt(q.Get("offset"), 10, 64)
	dir, name, op := q.Get("path"), q.Get("name"), q.Get("op")
	if e != nil || len(id) != 16 || !files.ValidName(name) || len(dir) > 4096 || se != nil || size <= 0 || size > maxUploadBody ||
		(op != "status" && op != "cancel" && (op != "" || oe != nil || off < 0 || r.ContentLength <= 0 || r.ContentLength > chunkSize || off > size-r.ContentLength)) {
		writeError(w, 400, codeBadRequest, "Ungültiger Dateiabschnitt.")
		return
	}
	u, ok := s.chunks.take(k, op == "" && off == 0)
	if !ok {
		writeError(w, 409, "upload_busy", "Upload noch beschäftigt. Bitte kurz warten.")
		return
	}
	if u == nil {
		if op == "" {
			writeError(w, 409, "upload_expired", "Upload abgelaufen. Bitte erneut versuchen.")
			return
		}
		writeJSON(w, 200, map[string]any{"offset": 0})
		return
	}
	defer s.chunks.release(k, u)
	if u.size == 0 {
		u.path, u.name, u.size = dir, name, size
		pr, pw := io.Pipe()
		u.pipe = pw
		u.done = make(chan chunkResult, 1)
		ctx := context.WithoutCancel(r.Context())
		go func() {
			p, _, err := s.Files.Upload(ctx, a, dir, name, pr)
			u.done <- chunkResult{p, err}
			pr.CloseWithError(err)
		}()
	}
	if u.path != dir || u.name != name || u.size != size || (op == "" && off != u.offset) {
		writeError(w, 409, "upload_offset", "Datei oder Position stimmt nicht überein.")
		return
	}
	switch op {
	case "cancel":
		u.cancel()
	case "status":
	default:
		n, err := io.CopyN(u.pipe, &idleReader{r: r.Body, rc: http.NewResponseController(w)}, r.ContentLength)
		u.offset += n
		if err != nil && n < r.ContentLength {
			select {
			case result := <-u.done:
				u.pipe = nil
				if result.err != nil {
					s.writeErr(w, r, result.err)
					return
				}
			default:
			}
			s.uploadReadError(w, err)
			return
		}
		if u.offset == size {
			u.pipe.Close()
			result := <-u.done
			u.pipe = nil
			if result.err != nil {
				s.writeErr(w, r, result.err)
				return
			}
			u.saved = result.path
		}
	}
	writeJSON(w, 200, map[string]any{"offset": u.offset, "path": u.saved})
}
