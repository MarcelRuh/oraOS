package svc

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestContextReaderStopsBeforeNextRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	src := strings.NewReader("abc")
	r := ContextReader(ctx, src)
	var buf [1]byte
	if n, err := r.Read(buf[:]); n != 1 || err != nil || buf[0] != 'a' {
		t.Fatalf("erstes Byte: %q, %d, %v", buf, n, err)
	}
	cancel()
	if n, err := io.Copy(io.Discard, r); n != 0 || !errors.Is(err, context.Canceled) || src.Len() != 2 {
		t.Fatalf("nach Abbruch: %d Bytes, Fehler %v, Rest %d", n, err, src.Len())
	}
}
