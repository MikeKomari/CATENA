package checkpoint_test

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mikekomari/catena-audit/internal/checkpoint"
)

func signer(t *testing.T, b byte) *checkpoint.Signer {
	t.Helper()
	s, err := checkpoint.NewSigner(bytes.Repeat([]byte{b}, ed25519.SeedSize))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSignAndCheck(t *testing.T) {
	s := signer(t, 1)
	env := uuid.New()
	head := bytes.Repeat([]byte{0xab}, 32)
	cp, err := s.Sign(env, 42, head, time.Date(2026, 12, 9, 10, 0, 0, 123456789, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if cp.IssuedAt != "2026-12-09T10:00:00.123456Z" || cp.KeyID != s.KeyID() || len(cp.KeyID) != 16 {
		t.Fatalf("checkpoint %+v", cp)
	}
	if err := checkpoint.Check(cp, s.PublicKey()); err != nil {
		t.Fatalf("valid checkpoint rejected: %v", err)
	}

	tampered := map[string]func(*checkpoint.Checkpoint){
		"seq":         func(c *checkpoint.Checkpoint) { c.Seq++ },
		"head_hash":   func(c *checkpoint.Checkpoint) { c.HeadHash = strings.Repeat("cd", 32) },
		"environment": func(c *checkpoint.Checkpoint) { c.EnvironmentID = uuid.New() },
		"issued_at":   func(c *checkpoint.Checkpoint) { c.IssuedAt = "2026-12-09T11:00:00.123456Z" },
	}
	for name, mut := range tampered {
		c := cp
		mut(&c)
		if err := checkpoint.Check(c, s.PublicKey()); !errors.Is(err, checkpoint.ErrSignature) {
			t.Errorf("%s changed: want ErrSignature, got %v", name, err)
		}
	}
	if err := checkpoint.Check(cp, signer(t, 2).PublicKey()); !errors.Is(err, checkpoint.ErrKeyID) {
		t.Errorf("other key: %v", err)
	}
	bad := cp
	bad.Version = 2
	if err := checkpoint.Check(bad, s.PublicKey()); !errors.Is(err, checkpoint.ErrVersion) {
		t.Errorf("version: %v", err)
	}
	bad = cp
	bad.HeadHash = "xyz"
	if err := checkpoint.Check(bad, s.PublicKey()); !errors.Is(err, checkpoint.ErrMalformed) {
		t.Errorf("malformed hash: %v", err)
	}
}

func TestSignedBytesAreDomainSeparatedAndCanonical(t *testing.T) {
	cp, err := signer(t, 1).Sign(uuid.MustParse("0193a6f2-6c1e-7b4a-9d2e-3f5a7c9e1b20"), 7, make([]byte, 32), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := cp.SignedBytes()
	if err != nil {
		t.Fatal(err)
	}
	want := checkpoint.Domain + `{"environment_id":"0193a6f2-6c1e-7b4a-9d2e-3f5a7c9e1b20","head_hash":"` +
		strings.Repeat("0", 64) + `","issued_at":"1970-01-01T00:00:00.000000Z","key_id":"` + cp.KeyID + `","seq":7,"version":1}`
	if string(msg) != want {
		t.Fatalf("signed bytes:\n%s\nwant\n%s", msg, want)
	}
}

func TestSignerNeverPrintsItsKey(t *testing.T) {
	s := signer(t, 9)
	if got := s.String(); strings.Contains(got, "0909") || !strings.Contains(got, s.KeyID()) {
		t.Fatalf("String() = %q", got)
	}
	if _, err := checkpoint.NewSigner([]byte("short")); err == nil {
		t.Fatal("short seed accepted")
	}
}
