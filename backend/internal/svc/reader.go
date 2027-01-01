package svc

import (
	"context"
	"io"
)

// ContextReader prüft vor jedem Lesen den Auftrag. Nur Read durchreichen,
// damit io.Copy die Prüfung nicht über eine WriterTo-Methode umgeht.
// Ein bereits laufender Systemaufruf kann noch zu Ende laufen.
func ContextReader(ctx context.Context, r io.Reader) io.Reader {
	return contextReader{ctx, r}
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
