// Package ratelimit keeps one token bucket per API key, in memory.
//
// Accepting per-instance limits because v1 runs one API instance.
package ratelimit

import (
	"math"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/time/rate"
)

// Limiter holds a token bucket per key id.
type Limiter struct {
	mu      sync.Mutex
	rps     rate.Limit
	burst   int
	buckets map[uuid.UUID]*rate.Limiter
	now     func() time.Time
}

// New creates a limiter allowing rps requests per second with the given burst, per key.
func New(rps float64, burst int) *Limiter {
	return &Limiter{rps: rate.Limit(rps), burst: burst, buckets: map[uuid.UUID]*rate.Limiter{}, now: time.Now}
}

// Allow takes one token for key. When it returns false, retryAfter is the
// whole number of seconds (at least 1) until a token is available.
func (l *Limiter) Allow(key uuid.UUID) (ok bool, retryAfter int) {
	l.mu.Lock()
	b, found := l.buckets[key]
	if !found {
		b = rate.NewLimiter(l.rps, l.burst)
		l.buckets[key] = b
	}
	l.mu.Unlock()

	now := l.now()
	r := b.ReserveN(now, 1)
	if !r.OK() {
		return false, 1
	}
	delay := r.DelayFrom(now)
	if delay == 0 {
		return true, 0
	}
	r.CancelAt(now) // do not consume a token we are not using
	return false, int(math.Max(1, math.Ceil(delay.Seconds())))
}
