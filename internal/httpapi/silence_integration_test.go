package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mikekomari/catena-audit/internal/config"
)

func TestSilentLiveEnvironmentAlertsOncePerSilence(t *testing.T) {
	hook := newChatHook(t)
	h := newHarness(t, func(c *config.Config) {
		c.AlertWebhookURL = hook.URL
		c.AlertSilenceAfter = 48 * time.Hour
	})
	ctx := context.Background()
	s := h.signIn(1, "ada") // also writes sign-in events to the system app: never checked
	live := h.createApp(s, "CHROMIQ")
	h.ingest(live.Key.Key, event())
	resp, body := h.do(http.MethodPost, "/v1/apps", s, map[string]any{"name": "LEXI", "environment": map[string]any{"name": "staging", "kind": "test"}})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create test app: %d %s", resp.StatusCode, body)
	}
	test := decode[createdApp](t, body)
	h.ingest(test.Key.Key, event())
	h.createApp(s, "Never sent anything")

	mon := h.api.Silence
	clock := time.Now()
	mon.Now = func() time.Time { return clock }
	if n := mon.RunOnce(ctx); n != 0 {
		t.Fatalf("fresh events alerted %d times", n)
	}

	clock = clock.Add(49 * time.Hour)
	if n := mon.RunOnce(ctx); n != 1 {
		t.Fatalf("want 1 alert for the silent live environment, got %d", n)
	}
	if n := mon.RunOnce(ctx); n != 0 {
		t.Fatalf("same silence alerted again: %d", n)
	}
	h.api.Alerts.Wait()
	texts := hook.all()
	if len(texts) != 1 || !strings.Contains(texts[0], "no events from CHROMIQ / prod for 2 days") ||
		!strings.Contains(texts[0], "/apps/"+live.App.ID+"/env/"+live.Environment.ID+"/events") {
		t.Fatalf("alert text: %q", texts)
	}

	// A new event re-arms it; the next silence is reported again.
	h.ingest(live.Key.Key, event())
	clock = time.Now()
	if n := mon.RunOnce(ctx); n != 0 {
		t.Fatalf("alerted right after a new event: %d", n)
	}
	clock = clock.Add(49 * time.Hour)
	if n := mon.RunOnce(ctx); n != 1 {
		t.Fatalf("second silence not reported: %d", n)
	}
}
