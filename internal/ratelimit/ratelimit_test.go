package ratelimit

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestBurstThenLimited(t *testing.T) {
	l := New(1, 3)
	fixed := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return fixed }
	k := uuid.New()
	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow(k); !ok {
			t.Fatalf("request %d limited", i)
		}
	}
	ok, retry := l.Allow(k)
	if ok || retry != 1 {
		t.Fatalf("expected limit with Retry-After 1, got %v %d", ok, retry)
	}
	// A different key has its own bucket.
	if ok, _ := l.Allow(uuid.New()); !ok {
		t.Fatal("other key limited")
	}
	// Refills over time.
	fixed = fixed.Add(1100 * time.Millisecond)
	if ok, _ := l.Allow(k); !ok {
		t.Fatal("not refilled")
	}
}

func TestRetryAfterRoundsUp(t *testing.T) {
	l := New(0.2, 1) // one token every 5 s
	fixed := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return fixed }
	k := uuid.New()
	l.Allow(k)
	if ok, retry := l.Allow(k); ok || retry != 5 {
		t.Fatalf("got %v %d", ok, retry)
	}
}
