package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mikekomari/catena-audit/internal/config"
)

func TestIdempotentIngest(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")

	e := event()
	resp, r := h.ingest(app.Key.Key, e)
	if resp.StatusCode != 200 || r.Results[0].Status != "created" || r.Results[0].Seq != 1 {
		t.Fatalf("first: %d %+v", resp.StatusCode, r)
	}
	// Same body again, plus the same event twice in one batch: duplicates, no new chain entries.
	_, r = h.ingest(app.Key.Key, e, e)
	for _, res := range r.Results {
		if res.Status != "duplicate" || res.Seq != 1 {
			t.Fatalf("expected duplicate seq 1: %+v", r)
		}
	}
	// Same event_id, different body: conflict (409), nothing stored.
	changed := event(func(m map[string]any) { m["event_id"] = e["event_id"]; m["outcome"] = "failure" })
	_, r = h.ingest(app.Key.Key, changed)
	if r.Results[0].Status != "conflict" || r.Results[0].Error == nil || r.Results[0].Error.Status != 409 {
		t.Fatalf("expected conflict: %+v", r)
	}
	if v := h.verify(s, app.Environment.ID); !v.OK || v.Checked != 1 {
		t.Fatalf("verify: %+v", v)
	}
}

func TestMixedBatchStoresOnlyValidEvents(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "LEXI")
	bad := event(func(m map[string]any) { m["action"] = "NotAnAction" })
	unknown := event(func(m map[string]any) { m["environment_id"] = "someone-else" })
	_, r := h.ingest(app.Key.Key, event(), bad, unknown, event())
	if r.Summary["created"] != 2 || r.Summary["invalid"] != 2 {
		t.Fatalf("summary: %+v", r.Summary)
	}
	if r.Results[1].Error.Status != 422 || r.Results[3].Seq != 2 {
		t.Fatalf("results: %+v", r.Results)
	}
}

func TestConcurrentIngestsKeepChainValid(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")

	const writers, perBatch = 50, 4
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	seqs := make(chan int64, writers*perBatch)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			batch := make([]map[string]any, perBatch)
			for j := range batch {
				batch[j] = event()
			}
			resp, r := h.ingest(app.Key.Key, batch...)
			if resp.StatusCode != 200 || r.Summary["created"] != perBatch {
				errs <- fmt.Errorf("status %d summary %+v", resp.StatusCode, r.Summary)
				return
			}
			for _, res := range r.Results {
				seqs <- res.Seq
			}
		}()
	}
	wg.Wait()
	close(errs)
	close(seqs)
	for err := range errs {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for s := range seqs {
		if seen[s] {
			t.Fatalf("seq %d assigned twice", s)
		}
		seen[s] = true
	}
	if len(seen) != writers*perBatch {
		t.Fatalf("got %d seqs", len(seen))
	}
	v := h.verify(s, app.Environment.ID)
	if !v.OK || v.Checked != writers*perBatch || v.HeadSeq != writers*perBatch {
		t.Fatalf("verify: %+v", v)
	}
}

func TestTamperingIsDetectedAtExactSeq(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	for i := 0; i < 10; i++ {
		h.ingest(app.Key.Key, event())
	}
	if v := h.verify(s, app.Environment.ID); !v.OK {
		t.Fatalf("before tamper: %+v", v)
	}
	ctx := context.Background()
	// A superuser must disable the append-only trigger first.
	_, err := h.db.Super.Exec(ctx, `
		ALTER TABLE events DISABLE TRIGGER events_no_update_delete;
		UPDATE events SET actor_id = 'mallory' WHERE environment_id = '`+app.Environment.ID+`' AND seq = 7;
		ALTER TABLE events ENABLE TRIGGER events_no_update_delete;`)
	if err != nil {
		t.Fatal(err)
	}
	v := h.verify(s, app.Environment.ID)
	if v.OK || v.BrokenSeq != 7 || v.Reason != "hash_mismatch" {
		t.Fatalf("expected break at 7: %+v", v)
	}
}

func TestEventsAreAppendOnly(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	h.ingest(app.Key.Key, event())
	ctx := context.Background()

	// Layer 1: the API role has no UPDATE/DELETE grant.
	for _, stmt := range []string{
		"UPDATE events SET outcome = 'failure'",
		"DELETE FROM events",
		"TRUNCATE events",
	} {
		_, err := h.db.App.Exec(ctx, stmt)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("catena_app %q: expected permission denied, got %v", stmt, err)
		}
	}
	// Layer 2: the trigger blocks the table owner and superusers too.
	for name, pool := range map[string]interface {
		Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	}{"owner": h.db.Owner, "superuser": h.db.Super} {
		for _, stmt := range []string{"UPDATE events SET outcome = 'failure'", "DELETE FROM events", "TRUNCATE events"} {
			_, err := pool.Exec(ctx, stmt)
			if err == nil || !strings.Contains(err.Error(), "append-only") {
				t.Errorf("%s %q: expected trigger error, got %v", name, stmt, err)
			}
		}
	}
	if v := h.verify(s, app.Environment.ID); !v.OK || v.Checked != 1 {
		t.Fatalf("verify: %+v", v)
	}
}

func TestRevokedKeyGets401(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	if resp, _ := h.ingest(app.Key.Key, event()); resp.StatusCode != 200 {
		t.Fatalf("before revoke: %d", resp.StatusCode)
	}
	resp, body := h.do(http.MethodPost, "/v1/keys/"+app.Key.ID+"/revoke", s, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"revoked_at":"`) {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}
	if resp, _ := h.ingest(app.Key.Key, event()); resp.StatusCode != 401 {
		t.Fatalf("after revoke: %d", resp.StatusCode)
	}
	// Revoking again is idempotent.
	if resp, _ := h.do(http.MethodPost, "/v1/keys/"+app.Key.ID+"/revoke", s, nil); resp.StatusCode != 200 {
		t.Fatalf("second revoke: %d", resp.StatusCode)
	}
}

func TestKeyNeverReachesDashboard(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	bearer := withHeader("Authorization", "Bearer "+app.Key.Key)
	paths := []string{
		"/v1/me", "/v1/apps", "/v1/apps/" + app.App.ID,
		"/v1/environments/" + app.Environment.ID + "/events",
		"/v1/environments/" + app.Environment.ID + "/chain/verify",
	}
	for _, p := range paths {
		// Key alone, and key alongside a valid session: both refused.
		for _, sess := range []string{"", s} {
			if resp, _ := h.do(http.MethodGet, p, sess, nil, bearer); resp.StatusCode != 401 {
				t.Errorf("GET %s (session=%v): %d", p, sess != "", resp.StatusCode)
			}
		}
	}
	if resp, _ := h.do(http.MethodPost, "/v1/environments/"+app.Environment.ID+"/keys", "", nil, bearer); resp.StatusCode != 401 {
		t.Errorf("key creation with a key: %d", resp.StatusCode)
	}
}

func TestIngestAuthAndEnvelopeErrors(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	auth := withHeader("Authorization", "Bearer "+app.Key.Key)
	cases := []struct {
		name   string
		body   any
		opts   []reqOpt
		status int
	}{
		{"no key", `{"events":[]}`, nil, 401},
		{"malformed key", `{"events":[]}`, []reqOpt{withHeader("Authorization", "Bearer nope")}, 401},
		{"unknown key", `{"events":[]}`, []reqOpt{withHeader("Authorization", "Bearer ctn_live_"+strings.Repeat("A", 43))}, 401},
		{"empty batch", `{"events":[]}`, []reqOpt{auth}, 400},
		{"top-level unknown", `{"events":[{}],"environment_id":"x"}`, []reqOpt{auth}, 400},
		{"wrong media type", `{"events":[{}]}`, []reqOpt{auth, withHeader("Content-Type", "text/plain")}, 415},
		{"too large", `{"events":["` + strings.Repeat("x", 4<<20) + `"]}`, []reqOpt{auth}, 413},
	}
	for _, tc := range cases {
		if resp, body := h.do(http.MethodPost, "/v1/events", "", tc.body, tc.opts...); resp.StatusCode != tc.status {
			t.Errorf("%s: got %d want %d (%s)", tc.name, resp.StatusCode, tc.status, body)
		} else if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/problem+json") {
			t.Errorf("%s: content type %s", tc.name, resp.Header.Get("Content-Type"))
		}
	}
}

func TestRateLimitReturns429(t *testing.T) {
	h := newHarness(t, func(c *config.Config) { c.RateLimitRPS, c.RateLimitBurst = 0.5, 2 })
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	for i := 0; i < 2; i++ {
		if resp, _ := h.ingest(app.Key.Key, event()); resp.StatusCode != 200 {
			t.Fatalf("request %d: %d", i, resp.StatusCode)
		}
	}
	resp, _ := h.ingest(app.Key.Key, event())
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After, got %d %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
}

func TestMetadataRoundTripVerifies(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	// %u is turned into a JSON \u escape at runtime, so the escapes reach the server.
	tricky := []string{
		`{"z":1,"a":{"y":[1.50,2e3,-0.0,1e21],"b":"line\nbreak \"quoted\" <tag> & emoji %ud83d%ude00"}}`,
		`{"unicode":"caf%u00e9 %u4e2d%u6587","big":12345678901234567890,"neg":-1.25e-7}`,
		`{"nested":{"deep":{"deeper":{"deepest":[null,true,false,{"k":"v"}]}}}}`,
		`{"control":"%u0001%u001f","slash":"a\/b"}`,
	}
	for _, md := range tricky {
		md = strings.ReplaceAll(md, "%u", "\\u")
		body := fmt.Sprintf(`{"events":[{"event_id":"%s","occurred_at":"2026-01-01T00:00:00.123456789Z","actor":{"type":"agent","id":"bot"},"action":"doc.update","target":{"type":"doc","id":"d1"},"outcome":"success","metadata":%s}]}`,
			event()["event_id"], md)
		resp, raw := h.do(http.MethodPost, "/v1/events", "", body, withHeader("Authorization", "Bearer "+app.Key.Key))
		r := decode[ingestResp](t, raw)
		if resp.StatusCode != 200 || r.Results[0].Status != "created" {
			t.Fatalf("ingest %s: %d %s", md, resp.StatusCode, raw)
		}
		// Re-sending the identical body is a duplicate, proving the request hash is stable.
		_, raw = h.do(http.MethodPost, "/v1/events", "", body, withHeader("Authorization", "Bearer "+app.Key.Key))
		if r := decode[ingestResp](t, raw); r.Results[0].Status != "duplicate" {
			t.Fatalf("resend %s: %s", md, raw)
		}
	}
	// A lone surrogate is either canonicalized or rejected per event, never a 5xx.
	lone := fmt.Sprintf(`{"events":[{"event_id":"%s","occurred_at":"2026-01-01T00:00:00Z","actor":{"type":"user","id":"u"},"action":"doc.update","target":{"type":"doc","id":"d1"},"outcome":"success","metadata":{"s":"%sd800"}}]}`,
		event()["event_id"], "\\u")
	resp, raw := h.do(http.MethodPost, "/v1/events", "", lone, withHeader("Authorization", "Bearer "+app.Key.Key))
	if resp.StatusCode != 200 {
		t.Fatalf("lone surrogate: %d %s", resp.StatusCode, raw)
	}
	created := int64(len(tricky))
	if decode[ingestResp](t, raw).Results[0].Status == "created" {
		created++
	}
	if v := h.verify(s, app.Environment.ID); !v.OK || v.Checked != created {
		t.Fatalf("verify: %+v", v)
	}
}
