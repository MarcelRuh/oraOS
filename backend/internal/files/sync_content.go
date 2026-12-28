package files

import (
	"bytes"
	"io"
	"math"
	"slices"
)

// Sample only the first block while hashing. Keep the classification, never
// file contents, in the quick-scan cache. A warning is not a malware verdict.
type syncSample struct {
	io.Writer
	data []byte
}

func (s *syncSample) Write(p []byte) (int, error) {
	s.data = append(s.data, p[:min(len(p), 4096-len(s.data))]...)
	return s.Writer.Write(p)
}

const (
	ordinary uint8 = iota
	structured
	highEntropy
)

func contentProfile(p []byte) uint8 {
	for _, magic := range []string{"%PDF-", "\x89PNG\r\n\x1a\n", "\xff\xd8\xff", "PK\x03\x04", "GIF87a", "GIF89a", "SQLite format 3\x00", "\x1f\x8b", "RIFF", "7z\xbc\xaf\x27\x1c"} {
		if bytes.HasPrefix(p, []byte(magic)) {
			return structured
		}
	}
	if len(p) < 512 {
		return ordinary
	}
	var hist [256]int
	for _, b := range p {
		hist[b]++
	}
	var entropy float64
	for _, n := range hist {
		if n != 0 {
			f := float64(n) / float64(len(p))
			entropy -= f * math.Log2(f)
		}
	}
	switch {
	case entropy < 6.0:
		return structured
	case len(p) >= 1024 && entropy > 7.5:
		return highEntropy
	}
	return ordinary
}

func (b syncBatch) suspicious(trees []syncTree) (int, []string) {
	n := 0
	var examples []string
	for _, o := range b.ops {
		if o.action == "copy" && trees[o.to][o.name].profile == structured && trees[o.from][o.name].profile == highEntropy {
			n++
			if len(examples) < 8 && !slices.Contains(examples, o.name) {
				examples = append(examples, o.name)
			}
		}
	}
	return n, examples
}
