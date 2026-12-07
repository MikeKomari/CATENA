package chain

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

// Status is the outcome of appending one event.
type Status string

const (
	Created   Status = "created"
	Duplicate Status = "duplicate"
	Conflict  Status = "conflict"
)

// Result is the outcome for one Input, in input order.
type Result struct {
	Status Status
	Seq    int64
	// Stored is set for Created events.
	Stored *Stored
}

// Stored is a record with its hashes, as persisted.
type Stored struct {
	Record
	PrevHash []byte
	Hash     []byte
}

// Append adds inputs to the environment's chain inside tx. It locks the
// chain head row for the environment (SELECT … FOR UPDATE), so concurrent
// appends to one environment are serialized and the chain cannot fork.
// Callers own the transaction; nothing is visible until they commit.
func Append(ctx context.Context, tx pgx.Tx, envID uuid.UUID, inputs []Input, receivedAt time.Time) ([]Result, error) {
	q := store.New(tx)
	head, err := q.LockChainHead(ctx, envID)
	if err != nil {
		return nil, fmt.Errorf("lock chain head: %w", err)
	}
	if len(inputs) == 0 {
		return nil, nil
	}

	ids := make([]uuid.UUID, len(inputs))
	reqHashes := make([][]byte, len(inputs))
	for i, in := range inputs {
		ids[i] = in.EventID
		if reqHashes[i], err = in.RequestHash(); err != nil {
			return nil, err
		}
	}
	existing, err := q.FindEventsByIDs(ctx, store.FindEventsByIDsParams{EnvironmentID: envID, EventIds: ids})
	if err != nil {
		return nil, fmt.Errorf("find existing events: %w", err)
	}
	type seen struct {
		seq         int64
		requestHash []byte
	}
	known := make(map[uuid.UUID]seen, len(existing)+len(inputs))
	for _, e := range existing {
		known[e.EventID] = seen{e.Seq, e.RequestHash}
	}

	receivedAt = NormalizeTime(receivedAt)
	seq, prev := head.Seq, head.HeadHash
	results := make([]Result, len(inputs))
	for i, in := range inputs {
		if k, ok := known[in.EventID]; ok {
			if string(k.requestHash) == string(reqHashes[i]) {
				results[i] = Result{Status: Duplicate, Seq: k.seq}
			} else {
				results[i] = Result{Status: Conflict, Seq: k.seq}
			}
			continue
		}
		seq++
		rec := Record{EnvironmentID: envID, Seq: seq, ReceivedAt: receivedAt, Input: in}
		hash, err := HashRecord(prev, rec)
		if err != nil {
			return nil, err
		}
		if err := q.InsertEvent(ctx, insertParams(rec, reqHashes[i], prev, hash)); err != nil {
			return nil, fmt.Errorf("insert event: %w", err)
		}
		results[i] = Result{Status: Created, Seq: seq, Stored: &Stored{Record: rec, PrevHash: prev, Hash: hash}}
		known[in.EventID] = seen{seq, reqHashes[i]}
		prev = hash
	}
	if seq != head.Seq {
		if err := q.UpdateChainHead(ctx, store.UpdateChainHeadParams{EnvironmentID: envID, Seq: seq, HeadHash: prev}); err != nil {
			return nil, fmt.Errorf("update chain head: %w", err)
		}
	}
	return results, nil
}

func insertParams(r Record, reqHash, prev, hash []byte) store.InsertEventParams {
	var ctxJSON []byte
	if r.Context != nil {
		ctxJSON, _ = json.Marshal(r.Context) // plain struct of strings; cannot fail
	}
	return store.InsertEventParams{
		EnvironmentID: r.EnvironmentID,
		Seq:           r.Seq,
		EventID:       r.EventID,
		OccurredAt:    r.OccurredAt,
		ReceivedAt:    r.ReceivedAt,
		ActorType:     r.Actor.Type,
		ActorID:       r.Actor.ID,
		ActorDisplay:  optional(r.Actor.Display),
		Action:        r.Action,
		TargetType:    r.Target.Type,
		TargetID:      r.Target.ID,
		TargetDisplay: optional(r.Target.Display),
		Outcome:       r.Outcome,
		Context:       ctxJSON,
		Metadata:      []byte(r.Metadata),
		RequestHash:   reqHash,
		PrevHash:      prev,
		Hash:          hash,
	}
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// FromRow rebuilds a stored record from a database row.
func FromRow(e store.Event) (Stored, error) {
	in := Input{
		EventID:    e.EventID,
		OccurredAt: NormalizeTime(e.OccurredAt),
		Actor:      Actor{Type: e.ActorType, ID: e.ActorID, Display: deref(e.ActorDisplay)},
		Action:     e.Action,
		Target:     Target{Type: e.TargetType, ID: e.TargetID, Display: deref(e.TargetDisplay)},
		Outcome:    e.Outcome,
	}
	if len(e.Context) > 0 {
		var c Context
		if err := json.Unmarshal(e.Context, &c); err != nil {
			return Stored{}, fmt.Errorf("decode context at seq %d: %w", e.Seq, err)
		}
		in.Context = &c
	}
	if len(e.Metadata) > 0 {
		in.Metadata = json.RawMessage(e.Metadata)
	}
	return Stored{
		Record:   Record{EnvironmentID: e.EnvironmentID, Seq: e.Seq, ReceivedAt: NormalizeTime(e.ReceivedAt), Input: in},
		PrevHash: e.PrevHash,
		Hash:     e.Hash,
	}, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
