// Package audit records Catena Audit's own actions (sign-in, app and key
// changes) in the workspace's built-in system app, through the same chain
// code as HTTP ingest.
package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/gowebpki/jcs"
	"github.com/jackc/pgx/v5"

	"github.com/mikekomari/catena-audit/internal/chain"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

// System app identity, created with every workspace.
const (
	SystemAppName = "Catena Audit (self-audit)"
	SystemAppSlug = "catena-audit"
	SystemEnvName = "prod"
)

// Actions recorded by the service itself.
const (
	ActionSignedIn     = "user.signed_in"
	ActionAppCreated   = "app.created"
	ActionEnvCreated   = "environment.created"
	ActionKeyCreated   = "api_key.created"
	ActionKeyRevoked   = "api_key.revoked"
	ActionTestEvent    = "catena.test_event"
	DashboardActorID   = "catena-dashboard"
	DashboardActorType = "service"
	EnvironmentTarget  = "environment"
)

// Entry is one self-audit event.
type Entry struct {
	Actor    chain.Actor
	Action   string
	Target   chain.Target
	Metadata map[string]any
}

// Record appends e to the workspace's system chain inside tx.
func Record(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, e Entry) error {
	envID, err := store.New(tx).GetSystemEnvironment(ctx, workspaceID)
	if err != nil {
		return fmt.Errorf("find system environment: %w", err)
	}
	in, err := NewInput(e, time.Now())
	if err != nil {
		return err
	}
	_, err = chain.Append(ctx, tx, envID, []chain.Input{in}, time.Now())
	return err
}

// NewInput builds a normalized chain input with a fresh UUID v7.
func NewInput(e Entry, now time.Time) (chain.Input, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return chain.Input{}, err
	}
	in := chain.Input{
		EventID:    id,
		OccurredAt: chain.NormalizeTime(now),
		Actor:      e.Actor,
		Action:     e.Action,
		Target:     e.Target,
		Outcome:    "success",
	}
	if len(e.Metadata) > 0 {
		raw, err := json.Marshal(e.Metadata)
		if err != nil {
			return chain.Input{}, err
		}
		if in.Metadata, err = jcs.Transform(raw); err != nil {
			return chain.Input{}, err
		}
	}
	return in, nil
}

// UserTarget targets a user.
func UserTarget(userID uuid.UUID, login string) chain.Target {
	return chain.Target{Type: "user", ID: userID.String(), Display: login}
}

// UserActor is the actor for a signed-in user.
func UserActor(userID uuid.UUID, login string) chain.Actor {
	return chain.Actor{Type: "user", ID: userID.String(), Display: login}
}
