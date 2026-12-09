package chain

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"

	"github.com/google/uuid"

	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

// Reasons a chain fails verification.
const (
	ReasonGap              = "gap"
	ReasonPrevHashMismatch = "prev_hash_mismatch"
	ReasonHashMismatch     = "hash_mismatch"
	ReasonHeadMismatch     = "head_mismatch"
)

// VerifyResult reports whether a chain is intact.
type VerifyResult struct {
	OK        bool
	Checked   int64
	HeadSeq   int64
	HeadHash  string
	BrokenSeq int64
	Reason    string
}

// Verifier walks events in seq order. The interface lets unit tests feed a
// hand-built chain without a database.
type Verifier interface {
	ListEventsAfterSeq(ctx context.Context, arg store.ListEventsAfterSeqParams) ([]store.Event, error)
	GetChainHead(ctx context.Context, environmentID uuid.UUID) (store.GetChainHeadRow, error)
}

// PageSize is how many events Verify reads per query.
const PageSize = 1000

// Verify recomputes every hash in the environment's chain, then checks the
// last event against chain_heads. Full scan: O(events).
func Verify(ctx context.Context, q Verifier, envID uuid.UUID) (VerifyResult, error) {
	return VerifyFrom(ctx, q, envID, 0, Genesis)
}

// VerifyFrom recomputes the hashes of every event after afterSeq, trusting
// afterHash as the hash of event afterSeq (Genesis for 0), then checks the
// last event against chain_heads. Checked counts only the events walked.
// Used to re-check just the events added since a signed checkpoint.
func VerifyFrom(ctx context.Context, q Verifier, envID uuid.UUID, afterSeq int64, afterHash []byte) (VerifyResult, error) {
	head, err := q.GetChainHead(ctx, envID)
	if err != nil {
		return VerifyResult{}, fmt.Errorf("read chain head: %w", err)
	}
	res := VerifyResult{HeadSeq: head.Seq, HeadHash: hex.EncodeToString(head.HeadHash)}
	prev := afterHash
	last := afterSeq
	for {
		rows, err := q.ListEventsAfterSeq(ctx, store.ListEventsAfterSeqParams{EnvironmentID: envID, Seq: last, Limit: PageSize})
		if err != nil {
			return VerifyResult{}, fmt.Errorf("read events: %w", err)
		}
		for _, row := range rows {
			if reason := checkNext(row, last, prev); reason != "" {
				res.BrokenSeq, res.Reason = last+1, reason
				return res, nil
			}
			prev, last = row.Hash, row.Seq
			res.Checked++
		}
		if len(rows) < PageSize {
			break
		}
	}
	if last != head.Seq || !bytes.Equal(prev, head.HeadHash) {
		res.BrokenSeq, res.Reason = last+1, ReasonHeadMismatch
		if last > head.Seq {
			res.BrokenSeq = head.Seq + 1
		}
		return res, nil
	}
	res.OK = true
	return res, nil
}

// checkNext reports why row cannot follow the event (last, prev), or "".
func checkNext(row store.Event, last int64, prev []byte) string {
	if row.Seq != last+1 {
		return ReasonGap
	}
	if !bytes.Equal(row.PrevHash, prev) {
		return ReasonPrevHashMismatch
	}
	s, err := FromRow(row)
	if err != nil {
		return ReasonHashMismatch
	}
	want, err := HashRecord(prev, s.Record)
	if err != nil || !bytes.Equal(want, row.Hash) {
		return ReasonHashMismatch
	}
	return ""
}
