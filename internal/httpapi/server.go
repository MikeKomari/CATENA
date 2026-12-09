// Package httpapi wires the HTTP routes in api/openapi.yaml to their handlers.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/mikekomari/catena-audit/internal/alert"
	"github.com/mikekomari/catena-audit/internal/auth"
	"github.com/mikekomari/catena-audit/internal/checkpoint"
	"github.com/mikekomari/catena-audit/internal/config"
	"github.com/mikekomari/catena-audit/internal/httpx"
	"github.com/mikekomari/catena-audit/internal/ingest"
	"github.com/mikekomari/catena-audit/internal/manage"
	"github.com/mikekomari/catena-audit/internal/metrics"
	"github.com/mikekomari/catena-audit/internal/monitor"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
	"github.com/mikekomari/catena-audit/internal/query"
	"github.com/mikekomari/catena-audit/internal/ratelimit"
)

// Server holds the API's dependencies.
type Server struct {
	Config  config.Config
	Pool    *pgxpool.Pool
	Log     *slog.Logger
	Metrics *metrics.Metrics
	Limiter *ratelimit.Limiter
	Manage  *manage.Service
	Query   *query.Service
	OAuth   *OAuth
	// Checkpoints is never nil; its Signer is nil when checkpoints are off.
	Checkpoints *checkpoint.Service
	// Alerts is nil when ALERT_WEBHOOK_URL is not set (ADR 0013).
	Alerts *alert.Webhook
	// Silence is never nil; it does nothing without alerts (ADR 0014).
	Silence *monitor.Silence
}

// New builds a Server with default services.
func New(cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) (*Server, error) {
	m := metrics.New()
	var alerts *alert.Webhook
	var sender alert.Sender // stays a nil interface when alerts are off
	if cfg.AlertWebhookURL != "" {
		alerts = &alert.Webhook{URL: cfg.AlertWebhookURL, Log: log, Metrics: m}
		sender = alerts
	}
	cps := &checkpoint.Service{Pool: pool, Log: log, Metrics: m, Alerts: sender}
	if cfg.CheckpointsEnabled() {
		signer, err := checkpoint.NewSigner(cfg.CheckpointSeed)
		if err != nil {
			return nil, err
		}
		cps.Signer = signer
		if cfg.PublishEnabled() {
			cps.Publisher = &checkpoint.GitHub{
				APIURL: cfg.GitHubAPIURL, Repo: cfg.PublishRepo,
				Branch: cfg.PublishBranch, Token: cfg.PublishToken,
			}
		}
	}
	return &Server{
		Config:  cfg,
		Pool:    pool,
		Log:     log,
		Metrics: m,
		Limiter: ratelimit.New(cfg.RateLimitRPS, cfg.RateLimitBurst),
		Manage:  &manage.Service{Pool: pool},
		Query:   &query.Service{Pool: pool, Metrics: m, Alerts: sender, WebOrigin: cfg.PublicWebOrigin},
		OAuth:   NewOAuth(cfg, pool, log),

		Checkpoints: cps,
		Alerts:      alerts,
		Silence: &monitor.Silence{
			Pool: pool, Alerts: sender, Log: log,
			After: cfg.AlertSilenceAfter, WebOrigin: cfg.PublicWebOrigin,
		},
	}, nil
}

// Routes returns the HTTP handler.
func (s *Server) Routes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID, s.requestIDHeader, s.accessLog, middleware.Recoverer)
	r.NotFound(func(w http.ResponseWriter, r *http.Request) { httpx.NotFound(w, r) })
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		httpx.Error(w, r, http.StatusMethodNotAllowed, httpx.TypeBadRequest, "Method not allowed", "")
	})

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", s.readyz)
	r.Handle("/metrics", promhttp.HandlerFor(s.Metrics.Registry, promhttp.HandlerOpts{}))

	q := store.New(s.Pool)

	// Ingest: API key only.
	r.With(auth.KeyAuth(q, s.Metrics, s.Log), auth.RateLimit(s.Limiter, s.Metrics)).
		Post("/v1/events", (&ingest.Handler{Pool: s.Pool, Metrics: s.Metrics, Log: s.Log}).ServeHTTP)

	// GitHub sign-in.
	r.Get("/auth/github/login", s.OAuth.Login)
	r.Get("/auth/github/callback", s.OAuth.Callback)
	r.With(auth.RequireOrigin(s.Config.PublicWebOrigin)).Post("/auth/logout", s.logout)

	// Dashboard: session cookie only.
	r.Group(func(r chi.Router) {
		r.Use(auth.SessionAuth(q, s.Log), auth.RequireOrigin(s.Config.PublicWebOrigin))
		r.Get("/v1/me", s.getMe)
		r.Post("/v1/apps", s.createApp)
		r.Get("/v1/apps", s.listApps)
		r.Get("/v1/apps/{app_id}", s.getApp)
		r.Post("/v1/apps/{app_id}/environments", s.createEnvironment)
		r.Get("/v1/apps/{app_id}/environments", s.listEnvironments)
		r.Post("/v1/environments/{env_id}/keys", s.createKey)
		r.Get("/v1/environments/{env_id}/keys", s.listKeys)
		r.Post("/v1/keys/{key_id}/revoke", s.revokeKey)
		r.Post("/v1/environments/{env_id}/test-event", s.sendTestEvent)
		r.Get("/v1/environments/{env_id}/status", s.getStatus)
		r.Get("/v1/environments/{env_id}/events", s.listEvents)
		r.Get("/v1/environments/{env_id}/events/{event_id}", s.getEvent)
		r.Get("/v1/environments/{env_id}/chain/verify", s.verifyChain)
		r.Get("/v1/environments/{env_id}/events/export", s.exportEvents)
		r.Get("/v1/environments/{env_id}/checkpoints", s.listCheckpoints)
		r.Post("/v1/environments/{env_id}/checkpoints", s.createCheckpoint)
		r.Get("/v1/checkpoint-key", s.getCheckpointKey)
	})
	return r
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Pool.Ping(ctx); err != nil {
		s.Log.WarnContext(r.Context(), "readiness check failed", "err", err)
		httpx.Error(w, r, http.StatusServiceUnavailable, httpx.TypeUnavailable, "Database unavailable", "")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) requestIDHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", middleware.GetReqID(r.Context()))
		next.ServeHTTP(w, r)
	})
}

// accessLog writes one JSON line per request. It logs the route pattern, not
// the raw URL, and never headers or bodies, so keys, session tokens and event
// metadata cannot leak into logs.
func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		route := chi.RouteContext(r.Context()).RoutePattern()
		if route == "" {
			route = "unmatched"
		}
		s.Log.LogAttrs(r.Context(), slog.LevelInfo, "http_request",
			slog.String("method", r.Method),
			slog.String("route", route),
			slog.Int("status", ww.Status()),
			slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
			slog.String("request_id", middleware.GetReqID(r.Context())),
		)
	})
}
