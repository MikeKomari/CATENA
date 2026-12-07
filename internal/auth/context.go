// Package auth authenticates requests: API keys for ingest, session cookies
// for the dashboard, GitHub OAuth sign-in and the local dev session token.
package auth

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// KeyPrincipal is an authenticated API key. Environment, app and workspace
// come from the key, never from the request body.
type KeyPrincipal struct {
	KeyID         uuid.UUID
	EnvironmentID uuid.UUID
	AppID         uuid.UUID
	WorkspaceID   uuid.UUID
	LastUsedAt    *time.Time
}

// UserPrincipal is a signed-in dashboard user.
type UserPrincipal struct {
	UserID        uuid.UUID
	Login         string
	Name          *string
	AvatarURL     *string
	WorkspaceID   uuid.UUID
	WorkspaceName string
	Role          string
	TokenHash     []byte
}

type ctxKey int

const (
	keyPrincipal ctxKey = iota
	userPrincipal
)

// WithKey stores a key principal.
func WithKey(ctx context.Context, p KeyPrincipal) context.Context {
	return context.WithValue(ctx, keyPrincipal, p)
}

// Key returns the key principal set by KeyAuth.
func Key(ctx context.Context) (KeyPrincipal, bool) {
	p, ok := ctx.Value(keyPrincipal).(KeyPrincipal)
	return p, ok
}

// WithUser stores a user principal.
func WithUser(ctx context.Context, p UserPrincipal) context.Context {
	return context.WithValue(ctx, userPrincipal, p)
}

// User returns the user principal set by SessionAuth.
func User(ctx context.Context) (UserPrincipal, bool) {
	p, ok := ctx.Value(userPrincipal).(UserPrincipal)
	return p, ok
}
