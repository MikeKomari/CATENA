package httpapi_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/csv"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/mikekomari/catena-audit/internal/chain"
	"github.com/mikekomari/catena-audit/internal/checkpoint"
	"github.com/mikekomari/catena-audit/internal/config"
	"github.com/mikekomari/catena-audit/internal/offline"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

var testSeed = bytes.Repeat([]byte{7}, ed25519.SeedSize)

func withCheckpoints(c *config.Config) { c.CheckpointSeed = testSeed }

func (h *harness) checkpoint(session, envID string, wantStatus int) checkpoint.Checkpoint {
	h.t.Helper()
	resp, body := h.do(http.MethodPost, "/v1/environments/"+envID+"/checkpoints", session, nil)
	if resp.StatusCode != wantStatus {
		h.t.Fatalf("checkpoint: want %d, got %d %s", wantStatus, resp.StatusCode, body)
	}
	return decode[checkpoint.Checkpoint](h.t, body)
}

func (h *harness) publicKey(session string) ed25519.PublicKey {
	h.t.Helper()
	resp, body := h.do(http.MethodGet, "/v1/checkpoint-key", session, nil)
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("checkpoint key: %d %s", resp.StatusCode, body)
	}
	k := decode[struct {
		Algorithm  string `json:"algorithm"`
		KeyID      string `json:"key_id"`
		PublicKey  string `json:"public_key"`
		Publishing *bool  `json:"publishing"`
	}](h.t, body)
	raw, err := base64.StdEncoding.DecodeString(k.PublicKey)
	if err != nil || k.Algorithm != "ed25519" || k.KeyID != checkpoint.KeyID(raw) || k.Publishing == nil || *k.Publishing {
		h.t.Fatalf("bad key response %s", body)
	}
	return raw
}

func (h *harness) exportNDJSON(session, envID string) []byte {
	h.t.Helper()
	resp, body := h.do(http.MethodGet, "/v1/environments/"+envID+"/events/export?format=ndjson", session, nil)
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("export: %d %s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		h.t.Fatalf("content type %q", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="catena-prod-`) {
		h.t.Fatalf("content disposition %q", cd)
	}
	return body
}

func TestCheckpointsAreOffWithoutAKey(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	h.ingest(app.Key.Key, event())
	if resp, _ := h.do(http.MethodGet, "/v1/checkpoint-key", s, nil); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("key: %d", resp.StatusCode)
	}
	h.checkpoint(s, app.Environment.ID, http.StatusServiceUnavailable)
}

func TestCheckpointIsSignedIdempotentAndListed(t *testing.T) {
	h := newHarness(t, withCheckpoints)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	env := app.Environment.ID

	h.checkpoint(s, env, http.StatusConflict) // empty chain

	for i := 0; i < 5; i++ {
		h.ingest(app.Key.Key, event())
	}
	cp := h.checkpoint(s, env, http.StatusCreated)
	if cp.Seq != 5 || cp.EnvironmentID.String() != env {
		t.Fatalf("checkpoint %+v", cp)
	}
	again := h.checkpoint(s, env, http.StatusOK)
	if again != cp {
		t.Fatalf("second call should return the same checkpoint:\n%+v\n%+v", again, cp)
	}
	if err := checkpoint.Check(cp, h.publicKey(s)); err != nil {
		t.Fatalf("signature: %v", err)
	}

	h.ingest(app.Key.Key, event())
	h.checkpoint(s, env, http.StatusCreated)
	resp, body := h.do(http.MethodGet, "/v1/environments/"+env+"/checkpoints?limit=1", s, nil)
	list := decode[struct {
		Data       []checkpoint.Checkpoint `json:"data"`
		NextCursor *string                 `json:"next_cursor"`
	}](t, body)
	if resp.StatusCode != http.StatusOK || len(list.Data) != 1 || list.Data[0].Seq != 6 || list.NextCursor == nil {
		t.Fatalf("page 1: %d %s", resp.StatusCode, body)
	}
	_, body = h.do(http.MethodGet, "/v1/environments/"+env+"/checkpoints?limit=1&cursor="+*list.NextCursor, s, nil)
	list.Data, list.NextCursor = nil, nil
	list = decode[struct {
		Data       []checkpoint.Checkpoint `json:"data"`
		NextCursor *string                 `json:"next_cursor"`
	}](t, body)
	if len(list.Data) != 1 || list.Data[0] != cp || list.NextCursor != nil {
		t.Fatalf("page 2: %s", body)
	}

	// Stored checkpoints are append-only like events.
	ctx := context.Background()
	if _, err := h.db.App.Exec(ctx, "DELETE FROM checkpoints"); err == nil {
		t.Fatal("catena_app could delete checkpoints")
	}
	if _, err := h.db.Super.Exec(ctx, "UPDATE checkpoints SET seq = 1"); err == nil {
		t.Fatal("the trigger let a superuser update checkpoints")
	}
}

func TestCheckpointAndExportAreWorkspaceScoped(t *testing.T) {
	h := newHarness(t, withCheckpoints)
	ada := h.signIn(1, "ada")
	app := h.createApp(ada, "CHROMIQ")
	h.ingest(app.Key.Key, event())
	eve := h.signIn(2, "eve")
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/v1/environments/" + app.Environment.ID + "/checkpoints"},
		{http.MethodGet, "/v1/environments/" + app.Environment.ID + "/checkpoints"},
		{http.MethodGet, "/v1/environments/" + app.Environment.ID + "/events/export?format=ndjson"},
	} {
		if resp, _ := h.do(c.method, c.path, eve, nil); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s as another workspace: %d", c.method, c.path, resp.StatusCode)
		}
	}
}

// rewriteFrom changes the actor of event seq and recomputes every later hash
// and the chain head, as an attacker with superuser access could.
func rewriteFrom(t *testing.T, h *harness, envID string, seq int64) {
	t.Helper()
	ctx := context.Background()
	id := uuid.MustParse(envID)
	q := store.New(h.db.Super)
	rows, err := q.ListEventsAfterSeq(ctx, store.ListEventsAfterSeqParams{EnvironmentID: id, Seq: seq - 1, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	prev := rows[0].PrevHash
	if _, err := h.db.Super.Exec(ctx, "ALTER TABLE events DISABLE TRIGGER events_no_update_delete"); err != nil {
		t.Fatal(err)
	}
	for i, row := range rows {
		st, err := chain.FromRow(row)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			st.Actor.ID = "mallory"
		}
		hash, err := chain.HashRecord(prev, st.Record)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.db.Super.Exec(ctx, `UPDATE events SET actor_id = $1, prev_hash = $2, hash = $3
			WHERE environment_id = $4 AND seq = $5`, st.Actor.ID, prev, hash, id, row.Seq); err != nil {
			t.Fatal(err)
		}
		prev = hash
	}
	if _, err := h.db.Super.Exec(ctx, "ALTER TABLE events ENABLE TRIGGER events_no_update_delete"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Super.Exec(ctx, "UPDATE chain_heads SET head_hash = $1 WHERE environment_id = $2", prev, id); err != nil {
		t.Fatal(err)
	}
}

func TestOfflineVerifyCatchesARewriteThatFoolsServerVerify(t *testing.T) {
	h := newHarness(t, withCheckpoints)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	env := app.Environment.ID
	for i := 0; i < 5; i++ {
		h.ingest(app.Key.Key, event())
	}
	saved := h.checkpoint(s, env, http.StatusCreated) // the owner keeps this off the VM
	pub := h.publicKey(s)
	for i := 0; i < 3; i++ {
		h.ingest(app.Key.Key, event())
	}

	rep, err := offline.Verify(bytes.NewReader(h.exportNDJSON(s, env)), []checkpoint.Checkpoint{saved}, pub)
	if err != nil || !rep.OK() || rep.Chain.Checked != 8 {
		t.Fatalf("before rewrite: %+v %v", rep, err)
	}

	rewriteFrom(t, h, env, 3)

	// The threat ADR 0011 addresses: the server's own check is fooled.
	if v := h.verify(s, env); !v.OK {
		t.Fatalf("expected the full rewrite to pass server-side verify: %+v", v)
	}
	// The export is self-consistent, but the saved checkpoint no longer matches.
	rep, err = offline.Verify(bytes.NewReader(h.exportNDJSON(s, env)), []checkpoint.Checkpoint{saved}, pub)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Chain.OK || rep.OK() || len(rep.Checkpoints) != 1 || rep.Checkpoints[0].Reason != "hash_mismatch" {
		t.Fatalf("offline verify should catch the rewrite: %+v", rep)
	}
	// And the server refuses to sign over it.
	h.checkpoint(s, env, http.StatusConflict)
}

func TestCheckpointRefusesABrokenChain(t *testing.T) {
	h := newHarness(t, withCheckpoints)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	for i := 0; i < 4; i++ {
		h.ingest(app.Key.Key, event())
	}
	if _, err := h.db.Super.Exec(context.Background(), `
		ALTER TABLE events DISABLE TRIGGER events_no_update_delete;
		UPDATE events SET actor_id = 'mallory' WHERE environment_id = '`+app.Environment.ID+`' AND seq = 2;
		ALTER TABLE events ENABLE TRIGGER events_no_update_delete;`); err != nil {
		t.Fatal(err)
	}
	resp, body := h.do(http.MethodPost, "/v1/environments/"+app.Environment.ID+"/checkpoints", s, nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), "seq 2") {
		t.Fatalf("want 409 naming seq 2: %d %s", resp.StatusCode, body)
	}
}

func TestCSVExportFiltersAndDefusesFormulas(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	env := app.Environment.ID
	h.ingest(app.Key.Key, event(func(e map[string]any) {
		e["actor"] = map[string]any{"type": "user", "id": "u1", "display": `=HYPERLINK("http://evil","x")`}
		e["outcome"] = "failure"
	}))
	h.ingest(app.Key.Key, event())

	resp, body := h.do(http.MethodGet, "/v1/environments/"+env+"/events/export?format=csv&outcome=failure", s, nil)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/csv") {
		t.Fatalf("csv: %d %s", resp.StatusCode, body)
	}
	rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0][0] != "seq" || rows[1][11] != "failure" {
		t.Fatalf("rows %q", rows)
	}
	if got := rows[1][6]; got != `'=HYPERLINK("http://evil","x")` {
		t.Fatalf("actor_display not defused: %q", got)
	}

	if resp, _ := h.do(http.MethodGet, "/v1/environments/"+env+"/events/export?format=ndjson&outcome=failure", s, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("filtered ndjson: %d", resp.StatusCode)
	}
	if resp, _ := h.do(http.MethodGet, "/v1/environments/"+env+"/events/export?format=xml", s, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad format: %d", resp.StatusCode)
	}
}

func TestScheduledRunCheckpointsOnlyMovedHeads(t *testing.T) {
	h := newHarness(t, withCheckpoints)
	s := h.signIn(1, "ada")
	busy := h.createApp(s, "CHROMIQ")
	h.createApp(s, "LEXI") // no events: nothing to sign
	for i := 0; i < 3; i++ {
		h.ingest(busy.Key.Key, event())
	}
	ctx := context.Background()
	count := func() (n int) {
		if err := h.db.Super.QueryRow(ctx, "SELECT count(*) FROM checkpoints").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	h.api.Checkpoints.RunAll(ctx)
	// The busy app's environment, plus the workspace's self-audit chain
	// (sign-in and app creation events), which is checkpointed the same way.
	first := count()
	if first != 2 {
		t.Fatalf("after first run: %d checkpoints", first)
	}
	h.api.Checkpoints.RunAll(ctx)
	if count() != first {
		t.Fatal("a run with no new events must not add checkpoints")
	}
	h.ingest(busy.Key.Key, event())
	h.api.Checkpoints.RunAll(ctx)
	if count() != first+1 {
		t.Fatalf("after new event: %d", count())
	}
}
