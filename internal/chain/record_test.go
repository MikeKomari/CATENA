package chain

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Vectors computed independently with Python's hashlib over the canonical
// string below (see TestHashVectors).
const (
	vectorCanonical = `{"action":"user.login","actor":{"display":"Ada","id":"user_42","type":"user"},"context":{"ip":"203.0.113.7"},"environment_id":"11111111-1111-4111-8111-111111111111","event_id":"01938f5e-7a1c-7b2e-9c4d-2f6a8b0c1d3e","metadata":{"a":1,"b":[true,null],"z":"€"},"occurred_at":"2026-12-07T10:15:30.123456Z","outcome":"success","received_at":"2026-12-07T10:15:31.000001Z","seq":1,"target":{"id":"sess_9","type":"session"}}`
	vectorHash1     = "601b4c8a195bd33d6e29b5fe2a55b4eedfa85ed713ea7fee3b117fed50e8a3a1"
	vectorHash2     = "287cac41a0223baecdf77cb4a93482612a1f6884191c680afc3af4b700dc58de"
)

func vectorRecord(seq int64) Record {
	return Record{
		EnvironmentID: uuid.MustParse("11111111-1111-4111-8111-111111111111"),
		Seq:           seq,
		ReceivedAt:    time.Date(2026, 12, 7, 10, 15, 31, 1000, time.UTC),
		Input: Input{
			EventID:    uuid.MustParse("01938f5e-7a1c-7b2e-9c4d-2f6a8b0c1d3e"),
			OccurredAt: time.Date(2026, 12, 7, 10, 15, 30, 123456000, time.UTC),
			Actor:      Actor{Type: "user", ID: "user_42", Display: "Ada"},
			Action:     "user.login",
			Target:     Target{Type: "session", ID: "sess_9"},
			Outcome:    "success",
			Context:    &Context{IP: "203.0.113.7"},
			// Deliberately non-canonical input: key order and escapes differ.
			Metadata: json.RawMessage(strings.ReplaceAll(`{"z":"%u20ac","b":[true,null],"a":1.0}`, "%u", "\\u")),
		},
	}
}

func TestCanonicalMatchesVector(t *testing.T) {
	got, err := vectorRecord(1).Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != vectorCanonical {
		t.Fatalf("canonical mismatch\n got: %s\nwant: %s", got, vectorCanonical)
	}
}

func TestHashVectors(t *testing.T) {
	h1, err := HashRecord(Genesis, vectorRecord(1))
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(h1) != vectorHash1 {
		t.Fatalf("hash1 = %x", h1)
	}
	h2, err := HashRecord(h1, vectorRecord(2))
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(h2) != vectorHash2 {
		t.Fatalf("hash2 = %x", h2)
	}
}

func TestHashChangesWithEveryField(t *testing.T) {
	base, _ := HashRecord(Genesis, vectorRecord(1))
	mutations := map[string]func(*Record){
		"seq":         func(r *Record) { r.Seq = 9 },
		"env":         func(r *Record) { r.EnvironmentID = uuid.New() },
		"received_at": func(r *Record) { r.ReceivedAt = r.ReceivedAt.Add(time.Microsecond) },
		"occurred_at": func(r *Record) { r.OccurredAt = r.OccurredAt.Add(time.Microsecond) },
		"actor":       func(r *Record) { r.Actor.ID = "user_43" },
		"display":     func(r *Record) { r.Actor.Display = "" },
		"action":      func(r *Record) { r.Action = "user.logout" },
		"target":      func(r *Record) { r.Target.ID = "x" },
		"outcome":     func(r *Record) { r.Outcome = "failure" },
		"context":     func(r *Record) { r.Context = nil },
		"metadata":    func(r *Record) { r.Metadata = json.RawMessage(`{"a":2}`) },
	}
	for name, mut := range mutations {
		r := vectorRecord(1)
		mut(&r)
		h, err := HashRecord(Genesis, r)
		if err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(h) == hex.EncodeToString(base) {
			t.Errorf("%s: hash did not change", name)
		}
	}
	other, _ := HashRecord(make([]byte, 32), vectorRecord(1))
	prev := make([]byte, 32)
	prev[0] = 1
	changed, _ := HashRecord(prev, vectorRecord(1))
	if hex.EncodeToString(other) == hex.EncodeToString(changed) {
		t.Error("prev_hash does not affect hash")
	}
}

func TestRequestHashIgnoresServerFields(t *testing.T) {
	a, b := vectorRecord(1), vectorRecord(7)
	b.ReceivedAt = b.ReceivedAt.Add(time.Hour)
	ha, _ := a.RequestHash()
	hb, _ := b.RequestHash()
	if hex.EncodeToString(ha) != hex.EncodeToString(hb) {
		t.Fatal("request hash depends on server fields")
	}
	b.Outcome = "failure"
	hc, _ := b.RequestHash()
	if hex.EncodeToString(ha) == hex.EncodeToString(hc) {
		t.Fatal("request hash ignores client field")
	}
}

func TestTimeFormatAlwaysSixDigits(t *testing.T) {
	cases := map[time.Time]string{
		time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC):         "2026-01-02T03:04:05.000000Z",
		time.Date(2026, 1, 2, 3, 4, 5, 999999999, time.UTC): "2026-01-02T03:04:05.999999Z",
	}
	for in, want := range cases {
		if got := FormatTime(NormalizeTime(in)); got != want {
			t.Errorf("%v: got %s want %s", in, got, want)
		}
	}
	loc := time.FixedZone("x", 7*3600)
	if got := FormatTime(time.Date(2026, 1, 2, 10, 0, 0, 0, loc)); got != "2026-01-02T03:00:00.000000Z" {
		t.Errorf("zone conversion: %s", got)
	}
}
