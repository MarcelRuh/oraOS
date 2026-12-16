package api

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// limiter ist ein einfacher Token-Bucket je Schlüssel (IP oder Sitzung),
// nur im Speicher. Er ergänzt die dauerhafte Login-Sperre in der Datenbank
// und bremst Massenanfragen, bevor teure Arbeit (Argon2id, Scans) beginnt.
type limiter struct {
	mu      sync.Mutex
	rate    float64 // Marken pro Sekunde
	burst   float64
	now     func() time.Time
	buckets map[string]*bucket
	sweep   time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

// newLimiter erlaubt n Anfragen je Zeitraum per (Burst ebenfalls n).
func newLimiter(n int, per time.Duration, now func() time.Time) *limiter {
	return &limiter{
		rate: float64(n) / per.Seconds(), burst: float64(n), now: now,
		buckets: map[string]*bucket{}, sweep: now(),
	}
}

// allow verbraucht eine Marke. Ist keine frei, kommt die Wartezeit in
// Sekunden (aufgerundet, ≥ 1) zurück.
func (l *limiter) allow(key string) (bool, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.cleanup(now)
	b := l.buckets[key]
	if b == nil {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	if el := now.Sub(b.last).Seconds(); el > 0 {
		b.tokens = math.Min(l.burst, b.tokens+el*l.rate)
	}
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	wait := int64(math.Ceil((1 - b.tokens) / l.rate))
	return false, max(wait, 1)
}

// cleanup entfernt volle (also unbenutzte) Eimer, höchstens einmal je Minute.
func (l *limiter) cleanup(now time.Time) {
	if now.Sub(l.sweep) < time.Minute {
		return
	}
	l.sweep = now
	for k, b := range l.buckets {
		if b.tokens+now.Sub(b.last).Seconds()*l.rate >= l.burst {
			delete(l.buckets, k)
		}
	}
}

func writeRateLimited(w http.ResponseWriter, wait int64) {
	w.Header().Set("Retry-After", strconv.FormatInt(wait, 10))
	writeError(w, http.StatusTooManyRequests, codeRateLimited,
		"Zu viele Anfragen – bitte einen Moment warten.")
}

// limited begrenzt einen Handler je Sitzung (nach authed/admin verwenden).
func (s *Server) limited(l *limiter, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := clientIP(r)
		if sess, ok := sessionFrom(r.Context()); ok {
			key = "s:" + strconv.FormatInt(sess.ID, 10)
		}
		if ok, wait := l.allow(key); !ok {
			writeRateLimited(w, wait)
			return
		}
		next(w, r)
	}
}
