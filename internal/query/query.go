// Package query holds the dashboard's reads: lists with cursor pagination,
// event search, environment status and chain verification. Every read is
// scoped to the caller's workspace; other workspaces' resources are "not found".
package query

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mikekomari/catena-audit/internal/alert"
	"github.com/mikekomari/catena-audit/internal/chain"
	"github.com/mikekomari/catena-audit/internal/metrics"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

// ErrNotFound covers missing resources and other workspaces' resources.
var ErrNotFound = errors.New("not found")

// ErrBadCursor is a cursor that does not decode.
var ErrBadCursor = errors.New("invalid cursor")

// Service performs dashboard reads.
type Service struct {
	Pool    *pgxpool.Pool
	Metrics *metrics.Metrics
	// Alerts receives a message when verify finds a broken chain (ADR 0013).
	Alerts alert.Sender
	// WebOrigin builds dashboard links in alerts.
	WebOrigin string
}

// Page is a page of items plus the cursor for the next one.
type Page[T any] struct {
	Data       []T
	NextCursor *string
}

type timeCursor struct {
	T  time.Time `json:"t"`
	ID uuid.UUID `json:"id"`
}

func encodeTimeCursor(t time.Time, id uuid.UUID) *string {
	b, _ := json.Marshal(timeCursor{t, id})
	s := base64.RawURLEncoding.EncodeToString(b)
	return &s
}

func decodeTimeCursor(s string) (*time.Time, *uuid.UUID, error) {
	if s == "" {
		return nil, nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, nil, ErrBadCursor
	}
	var c timeCursor
	if json.Unmarshal(b, &c) != nil || c.ID == uuid.Nil {
		return nil, nil, ErrBadCursor
	}
	return &c.T, &c.ID, nil
}

func page[T any](rows []T, limit int, cursor func(T) *string) Page[T] {
	if len(rows) > limit {
		return Page[T]{Data: rows[:limit], NextCursor: cursor(rows[limit-1])}
	}
	if rows == nil {
		rows = []T{}
	}
	return Page[T]{Data: rows}
}

// ListApps lists the workspace's apps, newest first.
func (s *Service) ListApps(ctx context.Context, workspaceID uuid.UUID, cursor string, limit int) (Page[store.App], error) {
	t, id, err := decodeTimeCursor(cursor)
	if err != nil {
		return Page[store.App]{}, err
	}
	rows, err := store.New(s.Pool).ListApps(ctx, store.ListAppsParams{
		WorkspaceID: workspaceID, CursorCreatedAt: t, CursorID: id, Lim: int32(limit + 1), //nolint:gosec // limit is validated to 1-200 by the handler
	})
	if err != nil {
		return Page[store.App]{}, err
	}
	return page(rows, limit, func(a store.App) *string { return encodeTimeCursor(a.CreatedAt, a.ID) }), nil
}

// GetApp returns one app in the workspace.
func (s *Service) GetApp(ctx context.Context, workspaceID, appID uuid.UUID) (store.App, error) {
	a, err := store.New(s.Pool).GetApp(ctx, store.GetAppParams{ID: appID, WorkspaceID: workspaceID})
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// ListEnvironments lists an app's environments, newest first.
func (s *Service) ListEnvironments(ctx context.Context, workspaceID, appID uuid.UUID, cursor string, limit int) (Page[store.Environment], error) {
	if _, err := s.GetApp(ctx, workspaceID, appID); err != nil {
		return Page[store.Environment]{}, err
	}
	t, id, err := decodeTimeCursor(cursor)
	if err != nil {
		return Page[store.Environment]{}, err
	}
	rows, err := store.New(s.Pool).ListEnvironments(ctx, store.ListEnvironmentsParams{
		AppID: appID, CursorCreatedAt: t, CursorID: id, Lim: int32(limit + 1), //nolint:gosec // limit is validated to 1-200 by the handler
	})
	if err != nil {
		return Page[store.Environment]{}, err
	}
	return page(rows, limit, func(e store.Environment) *string { return encodeTimeCursor(e.CreatedAt, e.ID) }), nil
}

// Environment returns an environment in the workspace.
func (s *Service) Environment(ctx context.Context, workspaceID, envID uuid.UUID) (store.GetEnvironmentScopedRow, error) {
	e, err := store.New(s.Pool).GetEnvironmentScoped(ctx, store.GetEnvironmentScopedParams{ID: envID, WorkspaceID: workspaceID})
	if errors.Is(err, pgx.ErrNoRows) {
		return e, ErrNotFound
	}
	return e, err
}

// ListKeys lists an environment's keys, newest first. Never includes the plain key.
func (s *Service) ListKeys(ctx context.Context, workspaceID, envID uuid.UUID, cursor string, limit int) (Page[store.ApiKey], error) {
	if _, err := s.Environment(ctx, workspaceID, envID); err != nil {
		return Page[store.ApiKey]{}, err
	}
	t, id, err := decodeTimeCursor(cursor)
	if err != nil {
		return Page[store.ApiKey]{}, err
	}
	rows, err := store.New(s.Pool).ListAPIKeys(ctx, store.ListAPIKeysParams{
		EnvironmentID: envID, CursorCreatedAt: t, CursorID: id, Lim: int32(limit + 1), //nolint:gosec // limit is validated to 1-200 by the handler
	})
	if err != nil {
		return Page[store.ApiKey]{}, err
	}
	return page(rows, limit, func(k store.ApiKey) *string { return encodeTimeCursor(k.CreatedAt, k.ID) }), nil
}

// EventFilter narrows an event search. Nil fields do not filter.
type EventFilter struct {
	ActorID, Action, TargetType, TargetID, Outcome *string
	From, To                                       *time.Time
}

// ListEvents searches events, newest first.
func (s *Service) ListEvents(ctx context.Context, workspaceID, envID uuid.UUID, f EventFilter, cursor string, limit int) (Page[chain.Stored], error) {
	if _, err := s.Environment(ctx, workspaceID, envID); err != nil {
		return Page[chain.Stored]{}, err
	}
	var before *int64
	if cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return Page[chain.Stored]{}, ErrBadCursor
		}
		n, err := strconv.ParseInt(strings.TrimPrefix(string(b), "seq:"), 10, 64)
		if err != nil || !strings.HasPrefix(string(b), "seq:") || n < 1 {
			return Page[chain.Stored]{}, ErrBadCursor
		}
		before = &n
	}
	rows, err := store.New(s.Pool).ListEvents(ctx, store.ListEventsParams{
		EnvironmentID: envID, ActorID: f.ActorID, Action: f.Action, TargetType: f.TargetType,
		TargetID: f.TargetID, Outcome: f.Outcome, OccurredFrom: f.From, OccurredTo: f.To,
		BeforeSeq: before, Lim: int32(limit + 1), //nolint:gosec // limit is validated to 1-200 by the handler
	})
	if err != nil {
		return Page[chain.Stored]{}, err
	}
	out := make([]chain.Stored, 0, len(rows))
	for _, r := range rows {
		st, err := chain.FromRow(r)
		if err != nil {
			return Page[chain.Stored]{}, err
		}
		out = append(out, st)
	}
	return page(out, limit, func(e chain.Stored) *string {
		c := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("seq:%d", e.Seq)))
		return &c
	}), nil
}

// GetEvent returns one event by its app-generated event_id.
func (s *Service) GetEvent(ctx context.Context, workspaceID, envID, eventID uuid.UUID) (chain.Stored, error) {
	if _, err := s.Environment(ctx, workspaceID, envID); err != nil {
		return chain.Stored{}, err
	}
	row, err := store.New(s.Pool).GetEventByEventID(ctx, store.GetEventByEventIDParams{EnvironmentID: envID, EventID: eventID})
	if errors.Is(err, pgx.ErrNoRows) {
		return chain.Stored{}, ErrNotFound
	}
	if err != nil {
		return chain.Stored{}, err
	}
	return chain.FromRow(row)
}

// Status is what the "waiting for your first event" screen polls.
type Status struct {
	EventCount      int64
	FirstEventAt    *time.Time
	FirstAppEventAt *time.Time
	LastEventAt     *time.Time
}

// EnvironmentStatus reads counts and first/last event times. The count comes
// from the chain head (seq), so it costs no scan.
func (s *Service) EnvironmentStatus(ctx context.Context, workspaceID, envID uuid.UUID) (Status, error) {
	if _, err := s.Environment(ctx, workspaceID, envID); err != nil {
		return Status{}, err
	}
	var st Status
	err := s.Pool.QueryRow(ctx, `
SELECT h.seq,
       (SELECT f.received_at FROM events f WHERE f.environment_id = h.environment_id AND f.seq = 1),
       (SELECT l.received_at FROM events l WHERE l.environment_id = h.environment_id AND l.seq = h.seq),
       (SELECT a.received_at FROM events a
         WHERE a.environment_id = h.environment_id AND a.action <> 'catena.test_event'
         ORDER BY a.seq LIMIT 1)
FROM chain_heads h WHERE h.environment_id = $1`, envID).
		Scan(&st.EventCount, &st.FirstEventAt, &st.LastEventAt, &st.FirstAppEventAt)
	return st, err
}

// Verify walks the environment's chain. Failures increment
// catena_chain_verify_failures_total.
func (s *Service) Verify(ctx context.Context, workspaceID, envID uuid.UUID) (chain.VerifyResult, error) {
	env, err := s.Environment(ctx, workspaceID, envID)
	if err != nil {
		return chain.VerifyResult{}, err
	}
	// One REPEATABLE READ snapshot: events appended while we walk must not
	// look like a head mismatch.
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return chain.VerifyResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	res, err := chain.Verify(ctx, store.New(tx), envID)
	if err == nil && !res.OK {
		if s.Metrics != nil {
			s.Metrics.ChainVerifyFailed.Inc()
		}
		alert.Send(s.Alerts, alert.ChainBroken(envID, res.BrokenSeq, res.Reason, "dashboard verify",
			fmt.Sprintf("%s/apps/%s/env/%s/events", s.WebOrigin, env.AppID, envID)))
	}
	return res, err
}
