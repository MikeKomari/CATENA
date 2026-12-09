package chain

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// EventJSON is a stored event as the API returns it and as each line of an
// NDJSON export holds it. It carries every hashed field, so the offline
// verifier can recompute the chain from it alone.
type EventJSON struct {
	EnvironmentID uuid.UUID       `json:"environment_id"`
	Seq           int64           `json:"seq"`
	EventID       uuid.UUID       `json:"event_id"`
	OccurredAt    string          `json:"occurred_at"`
	ReceivedAt    string          `json:"received_at"`
	Actor         Actor           `json:"actor"`
	Action        string          `json:"action"`
	Target        Target          `json:"target"`
	Outcome       string          `json:"outcome"`
	Context       *Context        `json:"context,omitempty"`
	Metadata      json.RawMessage `json:"metadata,omitempty"`
	PrevHash      string          `json:"prev_hash"`
	Hash          string          `json:"hash"`
}

// ToJSON renders a stored event.
func ToJSON(s Stored) EventJSON {
	return EventJSON{
		EnvironmentID: s.EnvironmentID, Seq: s.Seq, EventID: s.EventID,
		OccurredAt: FormatTime(s.OccurredAt), ReceivedAt: FormatTime(s.ReceivedAt),
		Actor: s.Actor, Action: s.Action, Target: s.Target, Outcome: s.Outcome,
		Context: s.Context, Metadata: s.Metadata,
		PrevHash: hex.EncodeToString(s.PrevHash), Hash: hex.EncodeToString(s.Hash),
	}
}

// Stored parses an EventJSON back into a Stored event. Times must be in
// TimeLayout and hashes 64 hex characters.
func (e EventJSON) Stored() (Stored, error) {
	occurred, err := time.Parse(TimeLayout, e.OccurredAt)
	if err != nil {
		return Stored{}, fmt.Errorf("occurred_at: %w", err)
	}
	received, err := time.Parse(TimeLayout, e.ReceivedAt)
	if err != nil {
		return Stored{}, fmt.Errorf("received_at: %w", err)
	}
	prev, err := hex.DecodeString(e.PrevHash)
	if err != nil || len(prev) != HashSize {
		return Stored{}, fmt.Errorf("prev_hash must be %d hex characters", 2*HashSize)
	}
	hash, err := hex.DecodeString(e.Hash)
	if err != nil || len(hash) != HashSize {
		return Stored{}, fmt.Errorf("hash must be %d hex characters", 2*HashSize)
	}
	var ctx *Context
	if e.Context != nil && !e.Context.IsZero() {
		c := *e.Context
		ctx = &c
	}
	var meta json.RawMessage
	if len(e.Metadata) > 0 && string(e.Metadata) != "null" {
		meta = e.Metadata
	}
	return Stored{
		Record: Record{
			EnvironmentID: e.EnvironmentID, Seq: e.Seq, ReceivedAt: received,
			Input: Input{
				EventID: e.EventID, OccurredAt: occurred, Actor: e.Actor, Action: e.Action,
				Target: e.Target, Outcome: e.Outcome, Context: ctx, Metadata: meta,
			},
		},
		PrevHash: prev,
		Hash:     hash,
	}, nil
}
