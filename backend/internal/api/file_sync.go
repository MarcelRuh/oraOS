package api

import (
	"net/http"
	"path"
	"strconv"

	"oraos/internal/files"
)

func (s *Server) handleShareUsage(w http.ResponseWriter, r *http.Request) {
	if s.Shares == nil || s.Shares.Storage == nil {
		unavailable(w)
		return
	}
	usage, err := s.Shares.Usage(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, usage)
}

func (s *Server) handleFileSync(w http.ResponseWriter, r *http.Request) {
	if s.FileSync == nil {
		unavailable(w)
		return
	}
	var err error
	switch r.Method {
	case http.MethodGet:
		kind := path.Base(r.URL.Path)
		if kind == "rescue-log" {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.Header().Set("Content-Disposition", `attachment; filename="oraos-rescue.jsonl"`)
			dest := &logAttachment{ResponseWriter: w}
			if err = s.FileSync.RescueLog(r.Context(), r.URL.Query().Get("id"), dest); err != nil {
				if dest.started {
					panic(http.ErrAbortHandler)
				}
				w.Header().Del("Content-Disposition")
				s.writeErr(w, r, err)
			}
			return
		}
		if kind == "rescue" {
			args := r.URL.Query()
			n := 0
			if raw := args.Get("offset"); raw != "" {
				v, e := strconv.Atoi(raw)
				if e != nil {
					v = -1
				}
				n = v
			}
			page, e := s.FileSync.RescuePage(args.Get("token"), n)
			w.Header().Set("Cache-Control", "no-store")
			if e != nil {
				s.writeErr(w, r, e)
				return
			}
			writeJSON(w, http.StatusOK, page)
			return
		}
		if kind == "protection" {
			args := r.URL.Query()
			p, e := s.FileSync.Coverage(r.Context(), args.Get("revision"), args.Get("q"), args.Get("after"), args.Get("failed"), args.Get("analysis"), args.Get("riskOnly") == "true")
			if e != nil {
				s.writeErr(w, r, e)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, p)
			return
		}
		if kind == "catalog" {
			inventory, e := s.FileSync.Inventory(r.Context(), r.URL.Query().Get("q"))
			if e != nil {
				s.writeErr(w, r, e)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, inventory)
			return
		}
		if kind == "history" || kind == "trash" {
			var page files.SyncPage
			args := r.URL.Query()
			if kind == "trash" && args.Get("versions") == "1" {
				page, err = s.FileSync.Timeline(r.Context(), args.Get("before"), args.Get("q"))
			} else {
				page, err = s.FileSync.Journal(r.Context(), kind, args.Get("before"))
			}
			w.Header().Set("Cache-Control", "no-store")
			if err != nil {
				s.writeErr(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, page)
			return
		}
	case http.MethodPut:
		var plan files.SyncPlan
		if !decodeJSON(w, r, &plan) {
			return
		}
		err = s.FileSync.Save(r.Context(), actorOf(r), plan)
	case http.MethodPost:
		if path.Base(r.URL.Path) == "recover" {
			var req files.Recovery
			if !decodeJSON(w, r, &req) {
				return
			}
			err = s.FileSync.Recover(r.Context(), actorOf(r), req)
			break
		}
		var req struct {
			Revision string `json:"revision"`
			Token    string `json:"token"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		err = s.FileSync.Action(r.Context(), actorOf(r), path.Base(r.URL.Path), req.Revision, req.Token)
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	v, err := s.FileSync.View(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

type logAttachment struct {
	http.ResponseWriter
	started bool
}

func (w *logAttachment) Write(p []byte) (int, error) {
	w.started = true
	return w.ResponseWriter.Write(p)
}
