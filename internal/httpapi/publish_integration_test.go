package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mikekomari/catena-audit/internal/checkpoint"
	"github.com/mikekomari/catena-audit/internal/config"
	"github.com/mikekomari/catena-audit/internal/testutil"
)

const repo = "ada/catena-checkpoints"

func withPublish(gh *testutil.FakeGitHub) func(*config.Config) {
	return func(c *config.Config) {
		c.CheckpointSeed = testSeed
		c.GitHubAPIURL, c.PublishRepo, c.PublishBranch, c.PublishToken = gh.URL, repo, "main", "tok-abc"
	}
}

func (h *harness) publications() int {
	h.t.Helper()
	var n int
	if err := h.db.Super.QueryRow(context.Background(), "SELECT count(*) FROM checkpoint_publications").Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func TestCheckpointsArePublishedOnceAndRetried(t *testing.T) {
	ctx := context.Background()
	gh := testutil.NewFakeGitHub(t, "tok-abc")
	h := newHarness(t, withPublish(gh))
	s := h.signIn(1, "ada")
	app := h.createApp(s, "LEXI")
	env := app.Environment.ID
	h.ingest(app.Key.Key, event())

	resp, body := h.do(http.MethodGet, "/v1/checkpoint-key", s, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"publishing":true`) || strings.Contains(string(body), repo) {
		t.Fatalf("checkpoint key: %d %s", resp.StatusCode, body)
	}

	// GitHub is down: the checkpoint is still created, nothing is recorded as published.
	gh.SetFail(http.StatusServiceUnavailable)
	cp1 := h.checkpoint(s, env, http.StatusCreated)
	h.api.Checkpoints.PublishPending(ctx)
	if h.publications() != 0 {
		t.Fatal("recorded a publication while GitHub was down")
	}

	// GitHub is back: key and checkpoint are published.
	gh.SetFail(0)
	h.ingest(app.Key.Key, event())
	cp2 := h.checkpoint(s, env, http.StatusCreated)
	h.api.Checkpoints.PublishPending(ctx)
	if h.publications() != 2 {
		t.Fatalf("want 2 publications, got %d", h.publications())
	}
	for _, cp := range []checkpoint.Checkpoint{cp1, cp2} {
		got, ok := gh.File(repo, "main", checkpoint.CheckpointPath(cp))
		want, _ := checkpoint.FileBytes(cp)
		if !ok || string(got) != string(want) {
			t.Fatalf("checkpoint seq %d not in the repository as signed", cp.Seq)
		}
	}
	if _, ok := gh.File(repo, "main", "keys/"+cp1.KeyID+".pub"); !ok {
		t.Fatal("public key not published")
	}

	// Nothing is sent twice.
	puts := gh.Puts
	h.api.Checkpoints.PublishPending(ctx)
	if gh.Puts != puts {
		t.Fatalf("republished: %d extra PUTs", gh.Puts-puts)
	}
}

func TestOnDemandCheckpointIsPublishedWithoutWaitingForTheTimer(t *testing.T) {
	gh := testutil.NewFakeGitHub(t, "tok-abc")
	h := newHarness(t, withPublish(gh))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.api.Checkpoints.Loop(ctx, 0) // no timer: only the kick can publish

	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	h.ingest(app.Key.Key, event())
	cp := h.checkpoint(s, app.Environment.ID, http.StatusCreated)

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := gh.File(repo, "main", checkpoint.CheckpointPath(cp)); ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("checkpoint not published within 5s of creation")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPublishingAlertsAfterThreeFailedRunsAndOnConflict(t *testing.T) {
	ctx := context.Background()
	gh := testutil.NewFakeGitHub(t, "tok-abc")
	hook := newChatHook(t)
	h := newHarness(t, withPublish(gh), func(c *config.Config) { c.AlertWebhookURL = hook.URL })
	s := h.signIn(1, "ada")
	app := h.createApp(s, "LEXI")
	h.ingest(app.Key.Key, event())
	cp := h.checkpoint(s, app.Environment.ID, http.StatusCreated)

	gh.SetFail(http.StatusUnauthorized) // token revoked
	for i := 0; i < 2; i++ {
		h.api.Checkpoints.PublishPending(ctx)
	}
	h.api.Alerts.Wait()
	if n := len(hook.all()); n != 0 {
		t.Fatalf("alerted after 2 failed runs: %d", n)
	}
	h.api.Checkpoints.PublishPending(ctx)
	h.api.Alerts.Wait()
	if texts := hook.all(); len(texts) != 1 || !strings.Contains(texts[0], "not reaching GitHub") || strings.Contains(texts[0], "tok-abc") {
		t.Fatalf("want one failing alert without the token, got %q", texts)
	}

	// Someone else already wrote a different file at the checkpoint's path.
	gh.SetFail(0)
	gh.Files[repo+"@main:"+checkpoint.CheckpointPath(cp)] = []byte(`{"forged":true}`)
	h.api.Checkpoints.PublishPending(ctx)
	h.api.Alerts.Wait()
	texts := hook.all()
	if len(texts) != 2 || !strings.Contains(texts[1], "different file") || !strings.Contains(texts[1], checkpoint.CheckpointPath(cp)) {
		t.Fatalf("want a conflict alert, got %q", texts)
	}
	if h.publications() != 0 {
		t.Fatal("a conflicting checkpoint was recorded as published")
	}
}
