package alert_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mikekomari/catena-audit/internal/alert"
)

type hook struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []map[string]string
	status []int // answered in order; then 204
}

func newHook(t *testing.T, status ...int) *hook {
	h := &hook{status: status}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		h.bodies = append(h.bodies, b)
		code := http.StatusNoContent
		if len(h.status) > 0 {
			code, h.status = h.status[0], h.status[1:]
		}
		w.WriteHeader(code)
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *hook) calls() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.bodies)
}

func TestSendDeduplicatesAndFormats(t *testing.T) {
	h := newHook(t)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	w := &alert.Webhook{URL: h.URL + "/secret-path", Now: func() time.Time { return now }}
	env := uuid.New()
	a := alert.ChainBroken(env, 7, "hash_mismatch", "dashboard verify", "https://audit.example/x")

	w.Send(a)
	w.Send(a) // same key within 6 h: suppressed
	w.Wait()
	if h.calls() != 1 {
		t.Fatalf("want 1 delivery, got %d", h.calls())
	}
	b := h.bodies[0]
	if b["text"] == "" || b["text"] != b["content"] {
		t.Fatalf("body must carry the same text for Slack and Discord: %v", b)
	}
	for _, want := range []string{"chain broken", env.String(), "seq: 7", "hash_mismatch", "https://audit.example/x"} {
		if !strings.Contains(b["text"], want) {
			t.Errorf("text lacks %q: %s", want, b["text"])
		}
	}

	now = now.Add(alert.RepeatAfter)
	w.Send(a)
	w.Send(alert.ChainBroken(env, 8, "gap", "checkpoint run", "")) // different key
	w.Wait()
	if h.calls() != 3 {
		t.Fatalf("want 3 deliveries after the quiet period, got %d", h.calls())
	}
}

func TestDeliverRetriesServerErrorsOnly(t *testing.T) {
	h := newHook(t, 500, 502)
	w := &alert.Webhook{URL: h.URL, Backoff: time.Millisecond}
	if err := w.Deliver(context.Background(), alert.Alert{Key: "k", Title: "t"}); err != nil || h.calls() != 3 {
		t.Fatalf("want success on the third attempt, got %v after %d calls", err, h.calls())
	}

	h4 := newHook(t, 404, 404, 404)
	w = &alert.Webhook{URL: h4.URL + "/T000/B000/s3cr3t", Backoff: time.Millisecond}
	err := w.Deliver(context.Background(), alert.Alert{Key: "k", Title: "t"})
	if err == nil || h4.calls() != 1 {
		t.Fatalf("a 4xx must not be retried: %v after %d calls", err, h4.calls())
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("error leaks the URL: %v", err)
	}

	w = &alert.Webhook{URL: "http://127.0.0.1:1/T000/s3cr3t", Backoff: time.Millisecond}
	if err := w.Deliver(context.Background(), alert.Alert{Key: "k", Title: "t"}); err == nil || strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("network error must not leak the URL: %v", err)
	}
}
