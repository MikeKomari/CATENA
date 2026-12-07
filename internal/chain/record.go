// Package chain builds the canonical form of an audit event, hashes it, and
// appends events to (and verifies) an environment's hash chain.
//
// hash = SHA-256(prev_hash || JCS(record)), where JCS is RFC 8785 JSON
// Canonicalization. Genesis prev_hash is 32 zero bytes.
package chain

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/gowebpki/jcs"
)

// TimeLayout is the only timestamp format used in hashed records: UTC with
// exactly six fractional digits, because PostgreSQL stores microseconds.
const TimeLayout = "2006-01-02T15:04:05.000000Z"

// HashSize is the length of every hash in the chain.
const HashSize = sha256.Size

// Genesis is the prev_hash of the first event in every chain.
var Genesis = make([]byte, HashSize)

// FormatTime renders t in TimeLayout.
func FormatTime(t time.Time) string { return t.UTC().Format(TimeLayout) }

// NormalizeTime truncates to microseconds and converts to UTC.
func NormalizeTime(t time.Time) time.Time { return t.Truncate(time.Microsecond).UTC() }

// Actor is who performed the action.
type Actor struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Display string `json:"display,omitempty"`
}

// Target is what the action was performed on.
type Target struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Display string `json:"display,omitempty"`
}

// Context is optional request context.
type Context struct {
	IP        string `json:"ip,omitempty"`
	UserAgent string `json:"user_agent,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

// IsZero reports whether no context field is set.
func (c Context) IsZero() bool { return c == Context{} }

// Input is a validated, normalized event as sent by a client. Normalization
// (done by the ingest package) guarantees: OccurredAt is UTC microseconds,
// Context is nil when empty, Metadata is nil or JCS-canonical JSON object bytes.
type Input struct {
	EventID    uuid.UUID
	OccurredAt time.Time
	Actor      Actor
	Action     string
	Target     Target
	Outcome    string
	Context    *Context
	Metadata   json.RawMessage
}

// Record is an Input placed in a chain.
type Record struct {
	EnvironmentID uuid.UUID
	Seq           int64
	ReceivedAt    time.Time
	Input
}

// clientView is the client-supplied part, used for the idempotency hash.
type clientView struct {
	EventID    string          `json:"event_id"`
	OccurredAt string          `json:"occurred_at"`
	Actor      Actor           `json:"actor"`
	Action     string          `json:"action"`
	Target     Target          `json:"target"`
	Outcome    string          `json:"outcome"`
	Context    *Context        `json:"context,omitempty"`
	Metadata   json.RawMessage `json:"metadata,omitempty"`
}

// recordView is the full hashed record.
type recordView struct {
	EnvironmentID string `json:"environment_id"`
	Seq           int64  `json:"seq"`
	ReceivedAt    string `json:"received_at"`
	clientView
}

func (in Input) view() clientView {
	return clientView{
		EventID:    in.EventID.String(),
		OccurredAt: FormatTime(in.OccurredAt),
		Actor:      in.Actor,
		Action:     in.Action,
		Target:     in.Target,
		Outcome:    in.Outcome,
		Context:    in.Context,
		Metadata:   in.Metadata,
	}
}

func canonicalize(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal record: %w", err)
	}
	out, err := jcs.Transform(raw)
	if err != nil {
		return nil, fmt.Errorf("canonicalize record: %w", err)
	}
	return out, nil
}

// RequestHash identifies the client-supplied body for idempotency:
// SHA-256(JCS(client fields)).
func (in Input) RequestHash() ([]byte, error) {
	c, err := canonicalize(in.view())
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(c)
	return h[:], nil
}

// Canonical returns JCS(record).
func (r Record) Canonical() ([]byte, error) {
	return canonicalize(recordView{
		EnvironmentID: r.EnvironmentID.String(),
		Seq:           r.Seq,
		ReceivedAt:    FormatTime(r.ReceivedAt),
		clientView:    r.view(),
	})
}

// Hash computes SHA-256(prev || canonical).
func Hash(prev, canonical []byte) []byte {
	h := sha256.New()
	h.Write(prev)
	h.Write(canonical)
	return h.Sum(nil)
}

// HashRecord computes the record's chain hash given prev.
func HashRecord(prev []byte, r Record) ([]byte, error) {
	c, err := r.Canonical()
	if err != nil {
		return nil, err
	}
	return Hash(prev, c), nil
}
