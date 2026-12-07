package chain

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

type fakeChain struct {
	events []store.Event
	head   store.GetChainHeadRow
}

func (f *fakeChain) ListEventsAfterSeq(_ context.Context, p store.ListEventsAfterSeqParams) ([]store.Event, error) {
	var out []store.Event
	for _, e := range f.events {
		if e.Seq > p.Seq && len(out) < int(p.Limit) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeChain) GetChainHead(context.Context, uuid.UUID) (store.GetChainHeadRow, error) {
	return f.head, nil
}

// buildChain hand-builds a valid chain of n events using the insert path's
// row mapping, so the test exercises FromRow as verify does.
func buildChain(t *testing.T, n int) *fakeChain {
	t.Helper()
	f := &fakeChain{}
	prev := Genesis
	for i := 1; i <= n; i++ {
		r := vectorRecord(int64(i))
		r.EventID = uuid.New()
		r.Metadata = json.RawMessage(`{"a":1,"b":[true,null],"z":"€"}`) // canonical, as ingest stores it
		h, err := HashRecord(prev, r)
		if err != nil {
			t.Fatal(err)
		}
		reqHash, _ := r.RequestHash()
		p := insertParams(r, reqHash, prev, h)
		f.events = append(f.events, store.Event{
			EnvironmentID: p.EnvironmentID, Seq: p.Seq, EventID: p.EventID,
			OccurredAt: p.OccurredAt, ReceivedAt: p.ReceivedAt,
			ActorType: p.ActorType, ActorID: p.ActorID, ActorDisplay: p.ActorDisplay,
			Action: p.Action, TargetType: p.TargetType, TargetID: p.TargetID, TargetDisplay: p.TargetDisplay,
			Outcome: p.Outcome, Context: p.Context, Metadata: p.Metadata,
			RequestHash: p.RequestHash, PrevHash: p.PrevHash, Hash: p.Hash,
		})
		prev = h
	}
	f.head = store.GetChainHeadRow{Seq: int64(n), HeadHash: prev}
	return f
}

func TestVerifyValidChain(t *testing.T) {
	f := buildChain(t, 2500) // spans three pages
	res, err := Verify(context.Background(), f, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Checked != 2500 {
		t.Fatalf("got %+v", res)
	}
}

func TestVerifyEmptyChain(t *testing.T) {
	f := &fakeChain{head: store.GetChainHeadRow{Seq: 0, HeadHash: Genesis}}
	res, err := Verify(context.Background(), f, uuid.Nil)
	if err != nil || !res.OK || res.Checked != 0 {
		t.Fatalf("got %+v, %v", res, err)
	}
}

func TestVerifyDetectsBreaks(t *testing.T) {
	cases := []struct {
		name   string
		tamper func(f *fakeChain)
		seq    int64
		reason string
	}{
		{"edited field", func(f *fakeChain) { f.events[41].ActorID = "mallory" }, 42, ReasonHashMismatch},
		{"edited metadata", func(f *fakeChain) { f.events[9].Metadata = []byte(`{"a":2}`) }, 10, ReasonHashMismatch},
		{"rewritten hash", func(f *fakeChain) { f.events[4].Hash[0] ^= 0xff }, 5, ReasonHashMismatch},
		{"broken link", func(f *fakeChain) { f.events[6].PrevHash = make([]byte, 32) }, 7, ReasonPrevHashMismatch},
		{"deleted middle", func(f *fakeChain) { f.events = append(f.events[:19], f.events[20:]...) }, 20, ReasonGap},
		{"deleted tail", func(f *fakeChain) { f.events = f.events[:98] }, 99, ReasonHeadMismatch},
		{"head moved", func(f *fakeChain) { f.head.HeadHash = make([]byte, 32) }, 101, ReasonHeadMismatch},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := buildChain(t, 100)
			tc.tamper(f)
			res, err := Verify(context.Background(), f, uuid.Nil)
			if err != nil {
				t.Fatal(err)
			}
			if res.OK || res.BrokenSeq != tc.seq || res.Reason != tc.reason {
				t.Fatalf("got %+v, want seq %d reason %s", res, tc.seq, tc.reason)
			}
		})
	}
}
