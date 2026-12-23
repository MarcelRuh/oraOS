package files

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"oraos/internal/svc"
)

// Arten von Vorschauen.
const (
	PreviewText  = "text"
	PreviewImage = "image"
	PreviewVideo = "video"
	PreviewAudio = "audio"
	PreviewNone  = "none"
)

const (
	maxPreviewText  = 256 << 10
	maxPreviewImage = 64 << 20
)

// Preview beschreibt, was die Oberfläche von einer Datei zeigen kann.
type Preview struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Size       int64  `json:"size"`
	ModifiedAt string `json:"modifiedAt"`
	// Text ist der Anfang der Datei (nur bei kind=text).
	Text      string `json:"text,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	// Reason sagt, warum es keine Vorschau gibt (kind=none).
	Reason string `json:"reason,omitempty"`
}

// mediaTypes: Formate, die der Browser ohne eigenes Skript darstellt. SVG und
// HTML fehlen mit Absicht: Sie können Skripte enthalten und erscheinen als Text.
var mediaTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".opus": "audio/ogg",
	".wav": "audio/wav", ".flac": "audio/flac",
}

func mediaType(name string) (mime, kind string) {
	mime = mediaTypes[strings.ToLower(path.Ext(name))]
	kind, _, _ = strings.Cut(mime, "/")
	return mime, kind
}

// Preview liefert die Vorschau einer Datei, mit version die eines Snapshots.
func (s *Service) Preview(ctx context.Context, p, version string) (Preview, error) {
	f, fi, err := s.openVersion(ctx, p, version)
	if err != nil {
		return Preview{}, err
	}
	defer f.Close()
	out := Preview{Name: path.Base(p), Kind: PreviewNone, Size: fi.Size(), ModifiedAt: fi.ModTime().UTC().Format(time.RFC3339)}
	if _, kind := mediaType(out.Name); kind != "" {
		if kind == PreviewImage && fi.Size() > maxPreviewImage {
			out.Reason = "Das Bild ist für die Vorschau zu groß."
			return out, nil
		}
		out.Kind = kind
		return out, nil
	}
	head, err := io.ReadAll(io.LimitReader(f, maxPreviewText+1))
	if err != nil {
		return Preview{}, mapErr(err)
	}
	text, cut, ok := asText(head)
	if !ok {
		out.Reason = "Für diesen Dateityp gibt es keine Vorschau."
		return out, nil
	}
	out.Kind, out.Text, out.Truncated = PreviewText, text, cut
	return out, nil
}

// asText nimmt nur gültiges UTF-8 ohne Nullbytes; am Schnitt darf ein Zeichen
// unvollständig sein.
func asText(b []byte) (text string, cut, ok bool) {
	if len(b) > maxPreviewText {
		b, cut = b[:maxPreviewText], true
		for i := 1; i < utf8.UTFMax && i <= len(b); i++ {
			if c := b[len(b)-i]; utf8.RuneStart(c) {
				if !utf8.FullRune(b[len(b)-i:]) {
					b = b[:len(b)-i]
				}
				break
			}
		}
	}
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return "", false, false
	}
	return string(b), cut, true
}

// Media öffnet ein Bild, Video oder eine Tonaufnahme für die Vorschau.
func (s *Service) Media(ctx context.Context, p, version string) (*os.File, fs.FileInfo, string, error) {
	mime, kind := mediaType(p)
	if mime == "" {
		return nil, nil, "", svc.Bad("no_preview", "Für diesen Dateityp gibt es keine Vorschau.")
	}
	f, fi, err := s.openVersion(ctx, p, version)
	if err != nil {
		return nil, nil, "", err
	}
	if kind == PreviewImage && fi.Size() > maxPreviewImage {
		return nil, nil, "", errors.Join(svc.Bad("no_preview", "Das Bild ist für die Vorschau zu groß."), f.Close())
	}
	return f, fi, mime, nil
}

func (s *Service) openVersion(ctx context.Context, p, version string) (*os.File, fs.FileInfo, error) {
	if version == "" {
		return s.Open(ctx, p)
	}
	return s.OpenVersion(ctx, p, version)
}
