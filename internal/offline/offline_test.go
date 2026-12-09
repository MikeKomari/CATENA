package offline_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mikekomari/catena-audit/internal/chain"
	"github.com/mikekomari/catena-audit/internal/checkpoint"
	"github.com/mikekomari/catena-audit/internal/offline"
)

// build makes an n-event chain and returns its NDJSON lines.
func build(t *testing.T, env uuid.UUID, n int) []chain.EventJSON {
	t.Helper()
	prev := chain.Genesis
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	out := make([]chain.EventJSON, 0, n)
	for i := 1; i <= n; i++ {
		r := chain.Record{EnvironmentID: env, Seq: int64(i), ReceivedAt: base.Add(time.Duration(i) * time.Second), Input: chain.Input{
			EventID: uuid.New(), OccurredAt: base, Actor: chain.Actor{Type: "user", ID: "u1"}, Action: "user.login",
			Target: chain.Target{Type: "user", ID: "u1"}, Outcome: "success",
			Context: &chain.Context{IP: "203.0.113.7"}, Metadata: json.RawMessage(`{"a":1}`),
		}}
		h, err := chain.HashRecord(prev, r)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, chain.ToJSON(chain.Stored{Record: r, PrevHash: prev, Hash: h}))
		prev = h
	}
	return out
}

func ndjson(t *testing.T, evs []chain.EventJSON) *bytes.Reader {
	t.Helper()
	var b bytes.Buffer
	for _, e := range evs {
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	return bytes.NewReader(b.Bytes())
}

func TestVerifyChainAndCheckpoints(t *testing.T) {
	env := uuid.New()
	evs := build(t, env, 6)
	s, _ := checkpoint.NewSigner(bytes.Repeat([]byte{3}, ed25519.SeedSize))
	cp4 := mustSign(t, s, env, evs[3])

	rep, err := offline.Verify(ndjson(t, evs), []checkpoint.Checkpoint{cp4}, s.PublicKey())
	if err != nil || !rep.OK() || rep.Chain.Checked != 6 || rep.Chain.HeadSeq != 6 {
		t.Fatalf("clean: %+v %v", rep, err)
	}

	// An edit without recomputing hashes breaks the chain at that seq.
	edited := append([]chain.EventJSON(nil), evs...)
	edited[2].Actor.ID = "mallory"
	rep, _ = offline.Verify(ndjson(t, edited), nil, nil)
	if rep.Chain.OK || rep.Chain.BrokenSeq != 3 || rep.Chain.Reason != chain.ReasonHashMismatch {
		t.Fatalf("edit: %+v", rep.Chain)
	}

	// A missing event is a gap.
	gap := append(append([]chain.EventJSON(nil), evs[:2]...), evs[3:]...)
	rep, _ = offline.Verify(ndjson(t, gap), nil, nil)
	if rep.Chain.OK || rep.Chain.BrokenSeq != 3 || rep.Chain.Reason != chain.ReasonGap {
		t.Fatalf("gap: %+v", rep.Chain)
	}

	// A checkpoint past the end of the export cannot be confirmed.
	rep, _ = offline.Verify(ndjson(t, evs[:3]), []checkpoint.Checkpoint{cp4}, s.PublicKey())
	if rep.OK() || rep.Checkpoints[0].Reason != "not_in_verified_export" {
		t.Fatalf("short export: %+v", rep)
	}

	// A checkpoint for another environment, or forged, fails.
	other := mustSign(t, s, uuid.New(), evs[3])
	forged := cp4
	forged.HeadHash = strings.Repeat("ee", 32)
	rep, _ = offline.Verify(ndjson(t, evs), []checkpoint.Checkpoint{other, forged}, s.PublicKey())
	if rep.Checkpoints[0].Reason != "other_environment" || !strings.HasPrefix(rep.Checkpoints[1].Reason, "bad_signature") {
		t.Fatalf("other/forged: %+v", rep.Checkpoints)
	}
}

func mustSign(t *testing.T, s *checkpoint.Signer, env uuid.UUID, at chain.EventJSON) checkpoint.Checkpoint {
	t.Helper()
	h, err := hex.DecodeString(at.Hash)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := s.Sign(env, at.Seq, h, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return cp
}

func TestVerifyRejectsBadInput(t *testing.T) {
	for name, in := range map[string]string{
		"empty":         "",
		"not json":      "hello\n",
		"unknown field": `{"seq":1,"extra":true}` + "\n",
	} {
		if _, err := offline.Verify(strings.NewReader(in), nil, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestReadCheckpointsAcceptsOneArrayOrListPage(t *testing.T) {
	one := `{"version":1,"seq":3}`
	for name, in := range map[string]string{
		"one": one, "array": "[" + one + "," + one + "]", "page": `{"data":[` + one + `],"next_cursor":null}`,
	} {
		got, err := offline.ReadCheckpoints([]byte(in))
		if err != nil || len(got) == 0 || got[0].Seq != 3 {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}
