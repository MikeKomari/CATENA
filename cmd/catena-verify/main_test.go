package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mikekomari/catena-audit/internal/chain"
	"github.com/mikekomari/catena-audit/internal/checkpoint"
)

func TestRunExitCodes(t *testing.T) {
	dir := t.TempDir()
	env := uuid.New()
	r := chain.Record{EnvironmentID: env, Seq: 1, ReceivedAt: time.Unix(1, 0).UTC(), Input: chain.Input{
		EventID: uuid.New(), OccurredAt: time.Unix(0, 0).UTC(), Actor: chain.Actor{Type: "user", ID: "u1"},
		Action: "user.login", Target: chain.Target{Type: "user", ID: "u1"}, Outcome: "success",
	}}
	h, err := chain.HashRecord(chain.Genesis, r)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(chain.ToJSON(chain.Stored{Record: r, PrevHash: chain.Genesis, Hash: h}))
	exportPath := filepath.Join(dir, "events.ndjson")
	write(t, exportPath, append(line, '\n'))

	s, _ := checkpoint.NewSigner(bytes.Repeat([]byte{5}, ed25519.SeedSize))
	cp, _ := s.Sign(env, 1, h, time.Now())
	raw, _ := json.Marshal(cp)
	cpPath := filepath.Join(dir, "cp.json")
	write(t, cpPath, raw)
	pub := base64.StdEncoding.EncodeToString(s.PublicKey())

	other, _ := checkpoint.NewSigner(bytes.Repeat([]byte{6}, ed25519.SeedSize))
	otherPub := base64.StdEncoding.EncodeToString(other.PublicKey())

	// A clone of the publish repository (ADR 0012): this environment's
	// checkpoint, another environment's, a key file and a .git folder.
	repo := filepath.Join(dir, "repo")
	cpOther, _ := s.Sign(uuid.New(), 1, h, time.Now())
	rawOther, _ := json.Marshal(cpOther)
	for path, data := range map[string][]byte{
		filepath.Join("checkpoints", env.String(), "000000000001-"+cp.KeyID+".json"):        raw,
		filepath.Join("checkpoints", cpOther.EnvironmentID.String(), "000000000001-x.json"): rawOther,
		filepath.Join("keys", cp.KeyID+".pub"):                                              []byte(pub),
		filepath.Join(".git", "junk.json"):                                                  []byte("not json"),
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(repo, path)), 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(repo, path), data)
	}

	cases := []struct {
		name string
		args []string
		code int
		out  string
	}{
		{"ok with checkpoint", []string{"-export", exportPath, "-checkpoint", cpPath, "-public-key", pub}, 0, "checkpoint seq 1 ok"},
		{"ok without checkpoint warns", []string{"-export", exportPath}, 0, "only shows the export is self-consistent"},
		{"wrong key fails", []string{"-export", exportPath, "-checkpoint", cpPath, "-public-key", otherPub}, 1, "FAILED"},
		{"folder checks matching checkpoints", []string{"-export", exportPath, "-checkpoint", repo, "-public-key", pub}, 0, "skipped 1 checkpoints"},
		{"folder with other key matches nothing", []string{"-export", exportPath, "-checkpoint", repo, "-public-key", otherPub}, 1, ""},
		{"folder without key", []string{"-export", exportPath, "-checkpoint", repo}, 2, ""},
		{"no export", []string{}, 2, ""},
		{"checkpoint without key", []string{"-export", exportPath, "-checkpoint", cpPath}, 2, ""},
		{"missing file", []string{"-export", filepath.Join(dir, "nope")}, 2, ""},
	}
	for _, c := range cases {
		var out, errb bytes.Buffer
		if got := run(c.args, &out, &errb); got != c.code || !strings.Contains(out.String(), c.out) {
			t.Errorf("%s: code %d (want %d)\nstdout: %s\nstderr: %s", c.name, got, c.code, out.String(), errb.String())
		}
	}
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
