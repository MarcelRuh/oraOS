package api

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"oraos/internal/files"
)

// maxUploadBody begrenzt POST /files/upload (1 TiB – der freie Platz setzt
// die eigentliche Grenze).
const maxUploadBody = 1 << 40

// uploadIdle: so lange darf ein Upload ohne neue Daten bleiben.
const uploadIdle = 2 * time.Minute

func (s *Server) filesReady(w http.ResponseWriter) bool {
	if s.Files == nil {
		unavailable(w)
		return false
	}
	return true
}

// Der Zugriff auf entfernbare Laufwerke gilt nur für die Dateiaktionen.
// Freigabelinks, andere Module und gewöhnliche Pfadwähler bleiben getrennt.
func (s *Server) fileAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.admin(func(w http.ResponseWriter, r *http.Request) {
		next(w, r.WithContext(files.WithUSB(r.Context())))
	})
}

// GET /files/roots
func (s *Server) handleFileRoots(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	ctx := r.Context()
	switch r.URL.Query().Get("usb") {
	case "only":
		// Regelmäßige Aktualisierung im Dateimanager ohne ZFS- und Favoritenabfrage.
		roots := s.Files.USBRoots(files.WithUSB(ctx), "")
		writeJSON(w, http.StatusOK, map[string]any{"roots": roots, "favorites": []files.Favorite{}})
		return
	case "1":
		ctx = files.WithUSB(ctx)
	}
	roots, err := s.Files.Roots(ctx)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if roots == nil {
		roots = []files.Root{}
	}
	favs := s.Files.Favorites(r.Context(), mustSession(r).UserID, roots)
	writeJSON(w, http.StatusOK, map[string]any{"roots": roots, "favorites": favs})
}

// POST /files/favorites und /files/favorites/remove
func (s *Server) handleFileFavorite(add bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.filesReady(w) {
			return
		}
		var req struct {
			Path string `json:"path"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		uid := mustSession(r).UserID
		var err error
		if add {
			err = s.Files.AddFavorite(r.Context(), uid, req.Path)
		} else {
			err = s.Files.RemoveFavorite(r.Context(), uid, req.Path)
		}
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// GET /files?path=
func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	l, err := s.Files.List(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

// GET /files/download?path=
func (s *Server) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	f, fi, err := s.Files.Open(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	defer f.Close()
	release, err := s.Files.Transfer(r.Context(), f)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	defer release()
	attachment(w, fi.Name())
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// GET /files/preview?path=&version=
func (s *Server) handleFilePreview(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	q := r.URL.Query()
	p, err := s.Files.Preview(r.Context(), q.Get("path"), q.Get("version"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, p)
}

// GET /files/media?path=&version= – nur Bild-, Video- und Tonformate, die im
// Browser keinen Code ausführen können.
func (s *Server) handleFileMedia(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	q := r.URL.Query()
	f, fi, typ, err := s.Files.Media(r.Context(), q.Get("path"), q.Get("version"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	defer f.Close()
	release, err := s.Files.Transfer(r.Context(), f)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	defer release()
	attachment(w, fi.Name())
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Content-Disposition", "inline")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// GET /files/versions?path=
func (s *Server) handleFileVersions(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	list, err := s.Files.Versions(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// GET /files/versions/download?path=&version=
func (s *Server) handleFileVersionDownload(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	q := r.URL.Query()
	f, fi, err := s.Files.OpenVersion(r.Context(), q.Get("path"), q.Get("version"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	defer f.Close()
	release, err := s.Files.Transfer(r.Context(), f)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	defer release()
	attachment(w, fi.Name())
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// POST /files/versions/restore
func (s *Server) handleFileVersionRestore(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	var req struct {
		Path    string `json:"path"`
		Version string `json:"version"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// Auch große Dateien werden vor der Antwort kopiert.
	vmCopyDeadline(w)
	saved, err := s.Files.RestoreVersion(r.Context(), actorOf(r), req.Path, req.Version)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": saved})
}

type fileNameReq struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// POST /files/folder
func (s *Server) handleFileMkdir(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	var req fileNameReq
	if !decodeJSON(w, r, &req) {
		return
	}
	p, err := s.Files.Mkdir(r.Context(), actorOf(r), req.Path, req.Name)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"path": p})
}

type fileTransferRequest struct {
	Path        string `json:"path"`
	Destination string `json:"destination"`
}

func (s *Server) handleFileCopyJob(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths       []string `json:"paths"`
		Destination string   `json:"destination"`
	}
	if !s.filesReady(w) || !decodeJSON(w, r, &req) {
		return
	}
	notify := func(id string) {
		if s.Hub != nil {
			s.Hub.Publish("job", map[string]string{"id": id, "kind": files.JobCopy})
		}
	}
	s.jobAccepted(w, r)(s.Files.StartCopy(r.Context(), actorOf(r), req.Paths, req.Destination, notify))
}

func (s *Server) handleFileCopyCancel(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	if err := s.Files.CancelCopy(mustSession(r).UserID, r.PathValue("id")); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleFileCopyAnswer(w http.ResponseWriter, r *http.Request) {
	var req files.CopyAnswer
	if !s.filesReady(w) || !decodeJSON(w, r, &req) {
		return
	}
	if err := s.Files.AnswerCopy(mustSession(r).UserID, r.PathValue("id"), req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /files/copy
func (s *Server) handleFileCopy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		fileTransferRequest
		files.CopyOptions
	}
	if !s.filesReady(w) || !decodeJSON(w, r, &req) {
		return
	}
	vmCopyDeadline(w)
	result, err := s.Files.CopyWithOptions(r.Context(), actorOf(r), req.Path, req.Destination, req.CopyOptions)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if result.Conflict != nil {
		writeJSON(w, http.StatusOK, result)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

// POST /files/move
func (s *Server) handleFileMove(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	var req fileTransferRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	p, err := s.Files.Move(r.Context(), actorOf(r), req.Path, req.Destination)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.Files.MoveFavorites(r.Context(), mustSession(r).UserID, req.Path, p)
	writeJSON(w, http.StatusOK, map[string]any{"path": p})
}

// POST /files/rename
func (s *Server) handleFileRename(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	var req fileNameReq
	if !decodeJSON(w, r, &req) {
		return
	}
	p, err := s.Files.Rename(r.Context(), actorOf(r), req.Path, req.Name)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.Files.MoveFavorites(r.Context(), mustSession(r).UserID, req.Path, p)
	writeJSON(w, http.StatusOK, map[string]any{"path": p})
}

// POST /files/delete
func (s *Server) handleFileDelete(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	var req struct {
		Path string `json:"path"`
		// Permanent: endgültig löschen statt in den Papierkorb.
		Permanent bool `json:"permanent"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	var err error
	if req.Permanent {
		err = s.Files.Delete(r.Context(), actorOf(r), req.Path)
	} else {
		err = s.Files.MoveToTrash(r.Context(), actorOf(r), req.Path)
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type trashRef struct {
	Base string `json:"base"`
	ID   string `json:"id"`
}

// GET /files/trash
func (s *Server) handleTrash(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	l, err := s.Files.Trash(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

// POST /files/trash/restore
func (s *Server) handleTrashRestore(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	var req trashRef
	if !decodeJSON(w, r, &req) {
		return
	}
	p, err := s.Files.Restore(r.Context(), actorOf(r), req.Base, req.ID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": p})
}

// POST /files/trash/delete
func (s *Server) handleTrashDelete(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	var req trashRef
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.Files.DeleteTrash(r.Context(), actorOf(r), req.Base, req.ID); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /files/trash/empty
func (s *Server) handleTrashEmpty(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	if err := s.Files.EmptyTrash(r.Context(), actorOf(r)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// idleReader verlängert die Lesefrist der Verbindung, solange Daten kommen:
// Große Uploads dürfen länger als ReadTimeout dauern, hängende nicht.
type idleReader struct {
	r    io.Reader
	rc   *http.ResponseController
	last time.Time
}

func (i *idleReader) Read(p []byte) (int, error) {
	if now := time.Now(); now.Sub(i.last) > 10*time.Second {
		_ = i.rc.SetReadDeadline(now.Add(uploadIdle))
		i.last = now
	}
	return i.r.Read(p)
}

type uploadedFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// POST /files/upload?path= (multipart/form-data: ein oder mehrere „file“)
func (s *Server) handleFileUpload(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" {
		writeError(w, http.StatusUnsupportedMediaType, codeUnsupportedType,
			"Bitte die Dateien als Formular senden (multipart/form-data).")
		return
	}
	dir := r.URL.Query().Get("path")
	r.Body = io.NopCloser(&idleReader{r: r.Body, rc: http.NewResponseController(w)})
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Ungültige Anfrage.")
		return
	}
	out := []uploadedFile{}
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.uploadReadError(w, err)
			return
		}
		if p.FormName() != "file" {
			_, err = io.Copy(io.Discard, io.LimitReader(p, 4096))
			_ = p.Close()
			if err != nil {
				s.uploadReadError(w, err)
				return
			}
			continue
		}
		name := p.FileName()
		if name == "" {
			_ = p.Close()
			writeError(w, http.StatusBadRequest, codeBadRequest, "Jede Datei braucht einen Namen.")
			return
		}
		path, n, err := s.Files.Upload(r.Context(), actorOf(r), dir, name, p)
		_ = p.Close()
		if err != nil {
			var re *files.ReadError
			if errors.As(err, &re) {
				s.uploadReadError(w, re.Err)
				return
			}
			s.writeErr(w, r, err)
			return
		}
		out = append(out, uploadedFile{Path: path, Size: n})
	}
	if len(out) == 0 {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Bitte mindestens eine Datei senden.")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"files": out})
}

func (s *Server) uploadReadError(w http.ResponseWriter, err error) {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, "Die Datei ist zu groß.")
		return
	}
	s.log.Info("Upload abgebrochen", "err", err)
	writeError(w, http.StatusBadRequest, codeBadRequest, "Der Upload wurde unterbrochen.")
}
