// Package account provisions users and their workspace on first sign-in.
package account

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mikekomari/catena-audit/internal/audit"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

// Identity is who signed in: a GitHub user, or the local dev user (ADR 0009).
type Identity struct {
	GitHubID  *int64
	Dev       bool
	Login     string
	Name      string
	AvatarURL string
}

// Result identifies the provisioned user.
type Result struct {
	UserID      uuid.UUID
	WorkspaceID uuid.UUID
	Created     bool
}

// Provision finds or creates the user. On first sign-in it also creates the
// workspace, the Owner membership and the workspace's system app with its
// "prod" environment and empty chain. Runs inside tx.
func Provision(ctx context.Context, tx pgx.Tx, id Identity) (Result, error) {
	if (id.GitHubID == nil) == !id.Dev {
		return Result{}, errors.New("identity must be either a GitHub user or the dev user")
	}
	q := store.New(tx)
	var (
		u   store.User
		err error
	)
	if id.Dev {
		u, err = q.GetDevUser(ctx)
	} else {
		u, err = q.GetUserByGitHubID(ctx, id.GitHubID)
	}
	switch {
	case err == nil:
		if err := q.UpdateUserProfile(ctx, store.UpdateUserProfileParams{
			ID: u.ID, Login: id.Login, Name: optional(id.Name), AvatarUrl: optional(id.AvatarURL),
		}); err != nil {
			return Result{}, fmt.Errorf("update user: %w", err)
		}
		m, err := q.GetMembershipByUser(ctx, u.ID)
		if err != nil {
			return Result{}, fmt.Errorf("load membership: %w", err)
		}
		return Result{UserID: u.ID, WorkspaceID: m.WorkspaceID}, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return Result{}, fmt.Errorf("load user: %w", err)
	}

	u, err = q.InsertUser(ctx, store.InsertUserParams{
		GithubID: id.GitHubID, IsDev: id.Dev, Login: id.Login, Name: optional(id.Name), AvatarUrl: optional(id.AvatarURL),
	})
	if err != nil {
		return Result{}, fmt.Errorf("insert user: %w", err)
	}
	ws, err := q.InsertWorkspace(ctx, id.Login)
	if err != nil {
		return Result{}, fmt.Errorf("insert workspace: %w", err)
	}
	if err := q.InsertMember(ctx, store.InsertMemberParams{WorkspaceID: ws.ID, UserID: u.ID, Role: "owner"}); err != nil {
		return Result{}, fmt.Errorf("insert membership: %w", err)
	}
	app, err := q.InsertApp(ctx, store.InsertAppParams{
		WorkspaceID: ws.ID, Name: audit.SystemAppName, Slug: audit.SystemAppSlug, IsSystem: true, CreatedBy: u.ID,
	})
	if err != nil {
		return Result{}, fmt.Errorf("insert system app: %w", err)
	}
	env, err := q.InsertEnvironment(ctx, store.InsertEnvironmentParams{AppID: app.ID, Name: audit.SystemEnvName, Kind: "live"})
	if err != nil {
		return Result{}, fmt.Errorf("insert system environment: %w", err)
	}
	if err := q.InsertChainHead(ctx, env.ID); err != nil {
		return Result{}, fmt.Errorf("insert chain head: %w", err)
	}
	return Result{UserID: u.ID, WorkspaceID: ws.ID, Created: true}, nil
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
