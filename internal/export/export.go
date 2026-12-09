// Package export streams an environment's events as NDJSON (verifiable, with
// hashes) or CSV (for people), oldest first, from one consistent snapshot
// (ADR 0011).
package export

import (
	"context"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mikekomari/catena-audit/internal/chain"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
	"github.com/mikekomari/catena-audit/internal/query"
)

// Format is an export format.
type Format string

const (
	NDJSON Format = "ndjson"
	CSV    Format = "csv"
)

// PageSize is how many events are read per query.
const PageSize = 1000

// CSVHeader is the CSV header row, in column order.
var CSVHeader = []string{
	"seq", "event_id", "occurred_at", "received_at",
	"actor_type", "actor_id", "actor_display", "action",
	"target_type", "target_id", "target_display", "outcome",
	"ip", "user_agent", "request_id", "metadata", "hash",
}

// Stream writes every event matching f to w. afterPage runs after each page
// is written (the HTTP handler uses it to flush and extend the write
// deadline); it may be nil. NDJSON ignores f: only a full export verifies.
func Stream(ctx context.Context, pool *pgxpool.Pool, envID uuid.UUID, f query.EventFilter, format Format, w io.Writer, afterPage func() error) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := store.New(tx)

	var cw *csv.Writer
	if format == CSV {
		cw = csv.NewWriter(w)
		if err := cw.Write(CSVHeader); err != nil {
			return err
		}
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)

	var after int64
	for {
		params := store.ExportEventsParams{EnvironmentID: envID, AfterSeq: after, Lim: PageSize}
		if format == CSV {
			params.ActorID, params.Action, params.TargetType = f.ActorID, f.Action, f.TargetType
			params.TargetID, params.Outcome = f.TargetID, f.Outcome
			params.OccurredFrom, params.OccurredTo = f.From, f.To
		}
		rows, err := q.ExportEvents(ctx, params)
		if err != nil {
			return fmt.Errorf("read events: %w", err)
		}
		for _, row := range rows {
			st, err := chain.FromRow(row)
			if err != nil {
				return err
			}
			if format == CSV {
				if err := cw.Write(csvRow(st)); err != nil {
					return err
				}
			} else if err := enc.Encode(chain.ToJSON(st)); err != nil {
				return err
			}
			after = row.Seq
		}
		if cw != nil {
			cw.Flush()
			if err := cw.Error(); err != nil {
				return err
			}
		}
		if afterPage != nil {
			if err := afterPage(); err != nil {
				return err
			}
		}
		if len(rows) < PageSize {
			return nil
		}
	}
}

func csvRow(s chain.Stored) []string {
	var c chain.Context
	if s.Context != nil {
		c = *s.Context
	}
	cells := []string{
		strconv.FormatInt(s.Seq, 10), s.EventID.String(),
		chain.FormatTime(s.OccurredAt), chain.FormatTime(s.ReceivedAt),
		s.Actor.Type, s.Actor.ID, s.Actor.Display, s.Action,
		s.Target.Type, s.Target.ID, s.Target.Display, s.Outcome,
		c.IP, c.UserAgent, c.RequestID, string(s.Metadata), hex.EncodeToString(s.Hash),
	}
	for i := range cells {
		cells[i] = SafeCell(cells[i])
	}
	return cells
}

// SafeCell stops a spreadsheet from running a cell as a formula: event
// fields come from client apps and must be treated as untrusted. A cell that
// starts with = + - @ tab or carriage return gets a leading apostrophe.
func SafeCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}
