package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mikekomari/catena-audit/internal/account"
	"github.com/mikekomari/catena-audit/internal/audit"
	"github.com/mikekomari/catena-audit/internal/httpx"
	"github.com/mikekomari/catena-audit/internal/platform/db"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

// Session settings.
const (
	SessionCookie = "catena_session"
	SessionTTL    = 7 * 24 * time.Hour
)

// NewSessionToken returns a random token for the cookie and its SHA-256 for storage.
func NewSessionToken() (plain string, hash []byte, err error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", nil, err
	}
	plain = base64.RawURLEncoding.EncodeToString(b[:])
	return plain, HashToken(plain), nil
}

// HashToken is how session tokens are stored.
func HashToken(plain string) []byte {
	h := sha256.Sum256([]byte(plain))
	return h[:]
}

// SessionAuth authenticates the dashboard's session cookie. Requests that
// carry an Authorization header are rejected, so an API key can never reach
// a dashboard endpoint.
func SessionAuth(q store.Querier, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" {
				httpx.Error(w, r, http.StatusUnauthorized, httpx.TypeUnauthorized, "Unauthorized",
					"API keys are write-only and accepted only by POST /v1/events. Dashboard endpoints use the session cookie.")
				return
			}
			c, err := r.Cookie(SessionCookie)
			if err != nil || c.Value == "" {
				httpx.Error(w, r, http.StatusUnauthorized, httpx.TypeUnauthorized, "Unauthorized", "Sign in first.")
				return
			}
			hash := HashToken(c.Value)
			row, err := q.GetSessionPrincipal(r.Context(), hash)
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.Error(w, r, http.StatusUnauthorized, httpx.TypeUnauthorized, "Unauthorized", "Session expired; sign in again.")
				return
			}
			if err != nil {
				httpx.Internal(w, r, log, err)
				return
			}
			if row.LastSeenAt == nil || time.Since(*row.LastSeenAt) > 5*time.Minute {
				if err := q.TouchSession(r.Context(), hash); err != nil {
					log.WarnContext(r.Context(), "touch session", "err", err)
				}
			}
			next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), UserPrincipal{
				UserID: row.UserID, Login: row.Login, Name: row.Name, AvatarURL: row.AvatarUrl,
				WorkspaceID: row.WorkspaceID, WorkspaceName: row.WorkspaceName, Role: row.Role, TokenHash: hash,
			})))
		})
	}
}

// RequireOrigin rejects state-changing requests whose Origin is not the dashboard's.
func RequireOrigin(origin string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
			default:
				if r.Header.Get("Origin") != origin {
					httpx.Error(w, r, http.StatusForbidden, httpx.TypeForbidden, "Forbidden",
						"State-changing requests must come from the dashboard origin.")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// SetSessionCookie writes the session cookie.
func SetSessionCookie(w http.ResponseWriter, token string, secure bool) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is off only for http://localhost (ADR 0007)
		Name: SessionCookie, Value: token, Path: "/", MaxAge: int(SessionTTL.Seconds()),
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
	})
}

// ClearSessionCookie expires the session cookie.
func ClearSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is off only for http://localhost (ADR 0007)
		Name: SessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
	})
}

// SignIn provisions the identity, stores a session for tokenHash and records
// a user.signed_in self-audit event, in one transaction.
func SignIn(ctx context.Context, pool *pgxpool.Pool, id account.Identity, tokenHash []byte, method string) (account.Result, error) {
	var res account.Result
	err := db.InTx(ctx, pool, func(tx pgx.Tx) error {
		var err error
		if res, err = account.Provision(ctx, tx, id); err != nil {
			return err
		}
		if err := store.New(tx).UpsertSession(ctx, store.UpsertSessionParams{
			TokenHash: tokenHash, UserID: res.UserID, ExpiresAt: time.Now().Add(SessionTTL),
		}); err != nil {
			return fmt.Errorf("store session: %w", err)
		}
		return audit.Record(ctx, tx, res.WorkspaceID, audit.Entry{
			Actor:    audit.UserActor(res.UserID, id.Login),
			Action:   audit.ActionSignedIn,
			Target:   audit.UserTarget(res.UserID, id.Login),
			Metadata: map[string]any{"method": method},
		})
	})
	return res, err
}

// EnsureDevSession provisions the dev user and a session for the static
// DEV_SESSION_TOKEN (ADR 0009). Config refuses this in production.
func EnsureDevSession(ctx context.Context, pool *pgxpool.Pool, token string) error {
	_, err := SignIn(ctx, pool, account.Identity{Dev: true, Login: "dev", Name: "Local developer"}, HashToken(token), "dev_token")
	return err
}
