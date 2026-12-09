package checkpoint_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mikekomari/catena-audit/internal/checkpoint"
	"github.com/mikekomari/catena-audit/internal/testutil"
)

func TestGitHubPublisher(t *testing.T) {
	ctx := context.Background()
	gh := testutil.NewFakeGitHub(t, "tok-123")
	p := &checkpoint.GitHub{APIURL: gh.URL, Repo: "ada/catena-checkpoints", Branch: "main", Token: "tok-123"}
	s := signer(t, 7)
	cp, err := s.Sign(uuid.New(), 9, make([]byte, 32), time.Now())
	if err != nil {
		t.Fatal(err)
	}

	loc, err := p.Publish(ctx, cp)
	if err != nil {
		t.Fatal(err)
	}
	path := checkpoint.CheckpointPath(cp)
	if !strings.HasSuffix(loc, ":"+path) || !strings.Contains(path, "/000000000009-"+cp.KeyID+".json") {
		t.Fatalf("location %q path %q", loc, path)
	}
	stored, _ := gh.File("ada/catena-checkpoints", "main", path)
	want, _ := checkpoint.FileBytes(cp)
	if string(stored) != string(want) {
		t.Fatalf("stored %q", stored)
	}

	// Publishing the same checkpoint again is a no-op success.
	if _, err := p.Publish(ctx, cp); err != nil {
		t.Fatalf("republish: %v", err)
	}
	// A different file at the same path is never overwritten.
	forged := cp
	forged.HeadHash = strings.Repeat("ff", 32)
	if _, err := p.Publish(ctx, forged); !errors.Is(err, checkpoint.ErrConflict) {
		t.Fatalf("want ErrConflict, got %v", err)
	}
	if got, _ := gh.File("ada/catena-checkpoints", "main", path); string(got) != string(want) {
		t.Fatal("conflicting publish overwrote the file")
	}

	if _, err := p.PublishKey(ctx, s.KeyID(), s.PublicKey()); err != nil {
		t.Fatal(err)
	}
	key, _ := gh.File("ada/catena-checkpoints", "main", "keys/"+s.KeyID()+".pub")
	if strings.TrimSpace(string(key)) != base64.StdEncoding.EncodeToString(s.PublicKey()) {
		t.Fatalf("key file %q", key)
	}

	gh.SetFail(http.StatusInternalServerError)
	if _, err := p.Publish(ctx, cp); err == nil || errors.Is(err, checkpoint.ErrConflict) || strings.Contains(err.Error(), "tok-123") {
		t.Fatalf("want a plain error without the token, got %v", err)
	}
	if strings.Contains(p.String(), "tok-123") {
		t.Fatal("String leaks the token")
	}
}
