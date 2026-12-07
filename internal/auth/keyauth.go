package auth

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mikekomari/catena-audit/internal/httpx"
	"github.com/mikekomari/catena-audit/internal/keys"
	"github.com/mikekomari/catena-audit/internal/metrics"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
	"github.com/mikekomari/catena-audit/internal/ratelimit"
)

// KeyAuth authenticates "Authorization: Bearer ctn_…" against non-revoked
// keys. There is no cache, so a revoked key fails on its next request.
func KeyAuth(q store.Querier, m *metrics.Metrics, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			plain, ok := bearer(r)
			if !ok || !keys.WellFormed(plain) {
				m.EventsRejected.WithLabelValues("unauthorized").Inc()
				unauthorized(w, r, "Send a valid API key as Authorization: Bearer ctn_…")
				return
			}
			row, err := q.GetActiveKeyByHash(r.Context(), keys.Hash(plain))
			if errors.Is(err, pgx.ErrNoRows) {
				m.EventsRejected.WithLabelValues("unauthorized").Inc()
				unauthorized(w, r, "The API key is unknown or revoked.")
				return
			}
			if err != nil {
				httpx.Internal(w, r, log, err)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithKey(r.Context(), KeyPrincipal{
				KeyID: row.ID, EnvironmentID: row.EnvironmentID, AppID: row.AppID,
				WorkspaceID: row.WorkspaceID, LastUsedAt: row.LastUsedAt,
			})))
		})
	}
}

// RateLimit applies the per-key token bucket. Must run after KeyAuth.
func RateLimit(l *ratelimit.Limiter, m *metrics.Metrics) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, _ := Key(r.Context())
			if ok, retry := l.Allow(p.KeyID); !ok {
				m.RateLimited.Inc()
				m.EventsRejected.WithLabelValues("rate_limited").Inc()
				w.Header().Set("Retry-After", strconv.Itoa(retry))
				httpx.Error(w, r, http.StatusTooManyRequests, httpx.TypeRateLimited, "Too many requests",
					"Rate limit for this API key exceeded; retry after "+strconv.Itoa(retry)+" s.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func bearer(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	const p = "Bearer "
	if len(h) <= len(p) || !strings.EqualFold(h[:len(p)], p) {
		return "", false
	}
	return strings.TrimSpace(h[len(p):]), true
}

func unauthorized(w http.ResponseWriter, r *http.Request, detail string) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="catena"`)
	httpx.Error(w, r, http.StatusUnauthorized, httpx.TypeUnauthorized, "Unauthorized", detail)
}
