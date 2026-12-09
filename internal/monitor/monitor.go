// Package monitor raises alerts about conditions no request reveals, such as
// a live environment that stopped sending events (ADR 0014).
package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mikekomari/catena-audit/internal/alert"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

// Interval is how often the silence check runs.
const Interval = time.Hour

// Silence alerts once per silence: per environment, at the head seq it last
// reported. A new event (a higher seq) re-arms it.
type Silence struct {
	Pool      *pgxpool.Pool
	Alerts    alert.Sender
	Log       *slog.Logger
	After     time.Duration
	WebOrigin string
	Now       func() time.Time

	mu       sync.Mutex
	reported map[uuid.UUID]int64
}

func (s *Silence) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// RunOnce checks every live environment and returns how many alerts it raised.
func (s *Silence) RunOnce(ctx context.Context) int {
	if s.Alerts == nil || s.After <= 0 {
		return 0
	}
	rows, err := store.New(s.Pool).SilentEnvironments(ctx, s.now().Add(-s.After))
	if err != nil {
		s.Log.ErrorContext(ctx, "silence check failed", "err", err)
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reported == nil {
		s.reported = map[uuid.UUID]int64{}
	}
	sent := 0
	for _, r := range rows {
		if seq, ok := s.reported[r.EnvironmentID]; ok && seq == r.HeadSeq {
			continue
		}
		s.reported[r.EnvironmentID] = r.HeadSeq
		quiet := s.now().Sub(r.LastReceivedAt).Truncate(time.Hour)
		alert.Send(s.Alerts, alert.Alert{
			// The seq in the key keeps the 6 h de-duplication from hiding a new silence.
			Key:   fmt.Sprintf("silent:%s:%d", r.EnvironmentID, r.HeadSeq),
			Title: fmt.Sprintf("no events from %s / %s for %s", r.AppName, r.EnvironmentName, hours(quiet)),
			Fields: [][2]string{
				{"last event", r.LastReceivedAt.UTC().Format(time.RFC3339)},
				{"environment", r.EnvironmentID.String()},
				{"next step", "check the app's CATENA_API_KEY and its logs; runbook: No events from an app"},
			},
			Link: fmt.Sprintf("%s/apps/%s/env/%s/events", s.WebOrigin, r.AppID, r.EnvironmentID),
		})
		sent++
	}
	return sent
}

func hours(d time.Duration) string {
	h := int(d.Hours())
	if h >= 48 {
		return fmt.Sprintf("%d days", h/24)
	}
	return fmt.Sprintf("%d hours", h)
}

// Loop runs RunOnce every Interval until ctx ends.
func (s *Silence) Loop(ctx context.Context) {
	if s.Alerts == nil || s.After <= 0 {
		return
	}
	t := time.NewTicker(Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.RunOnce(ctx)
		}
	}
}
