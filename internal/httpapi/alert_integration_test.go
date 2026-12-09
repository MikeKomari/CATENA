package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mikekomari/catena-audit/internal/config"
)

type chatHook struct {
	*httptest.Server
	mu    sync.Mutex
	texts []string
}

func newChatHook(t *testing.T) *chatHook {
	c := &chatHook{}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		c.mu.Lock()
		c.texts = append(c.texts, b["text"])
		c.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(c.Close)
	return c
}

func (c *chatHook) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.texts...)
}

func TestBrokenChainAlertsOnceAcrossVerifyAndCheckpoint(t *testing.T) {
	hook := newChatHook(t)
	h := newHarness(t, withCheckpoints, func(c *config.Config) { c.AlertWebhookURL = hook.URL })
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	env := app.Environment.ID
	for i := 0; i < 3; i++ {
		h.ingest(app.Key.Key, event())
	}
	h.verify(s, env)
	h.api.Alerts.Wait()
	if n := len(hook.all()); n != 0 {
		t.Fatalf("healthy chain sent %d alerts", n)
	}

	if _, err := h.db.Super.Exec(context.Background(), `
		ALTER TABLE events DISABLE TRIGGER events_no_update_delete;
		UPDATE events SET actor_id = 'mallory' WHERE environment_id = '`+env+`' AND seq = 2;
		ALTER TABLE events ENABLE TRIGGER events_no_update_delete;`); err != nil {
		t.Fatal(err)
	}
	h.verify(s, env)
	h.verify(s, env)                          // repeat: suppressed
	h.checkpoint(s, env, http.StatusConflict) // same break found by the checkpoint run: suppressed
	h.api.Alerts.Wait()

	texts := hook.all()
	if len(texts) != 1 {
		t.Fatalf("want exactly 1 alert, got %d: %q", len(texts), texts)
	}
	for _, want := range []string{"chain broken", env, "seq: 2", "hash_mismatch", "/apps/" + app.App.ID + "/env/" + env + "/events"} {
		if !strings.Contains(texts[0], want) {
			t.Errorf("alert lacks %q: %s", want, texts[0])
		}
	}
	if strings.Contains(texts[0], "mallory") {
		t.Error("alert must not carry event contents")
	}
}
