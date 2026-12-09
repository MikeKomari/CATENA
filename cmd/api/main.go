// Command api runs the Catena Audit HTTP server.
//
//	api              serve
//	api healthcheck  exit 0 if the local server answers /healthz (for container health checks)
//	api alert-test   send a test message to ALERT_WEBHOOK_URL (ADR 0013); exit 0 if delivered
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mikekomari/catena-audit/internal/alert"
	"github.com/mikekomari/catena-audit/internal/auth"
	"github.com/mikekomari/catena-audit/internal/config"
	"github.com/mikekomari/catena-audit/internal/httpapi"
	"github.com/mikekomari/catena-audit/internal/platform/db"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if len(os.Args) > 1 && os.Args[1] == "alert-test" {
		os.Exit(alertTest())
	}
	if err := run(); err != nil {
		slog.Error("api stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("invalid configuration", "err", err)
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if n, err := store.New(pool).DeleteExpiredSessions(ctx); err != nil {
		log.Warn("delete expired sessions", "err", err)
	} else if n > 0 {
		log.Info("deleted expired sessions", "count", n)
	}
	if cfg.DevSessionToken != "" {
		if err := auth.EnsureDevSession(ctx, pool, cfg.DevSessionToken); err != nil {
			return err
		}
		log.Warn("DEV_SESSION_TOKEN is set: the dev user is signed in without GitHub (development only, ADR 0009)")
	}
	if !cfg.OAuthEnabled() {
		log.Warn("GitHub OAuth is not configured; /auth/github/* will return 503")
	}

	api, err := httpapi.New(cfg, pool, log)
	if err != nil {
		return err
	}
	if api.Checkpoints.Signer != nil {
		log.Info("signed checkpoints on", "key_id", api.Checkpoints.Signer.KeyID(), "interval", cfg.CheckpointInterval.String())
		if p := api.Checkpoints.Publisher; p != nil {
			log.Info("publishing checkpoints off the VM", "target", p.Target())
		} else {
			log.Warn("CHECKPOINT_PUBLISH_REPO is not set: download checkpoints yourself and keep them off the VM (ADR 0012)")
		}
		go api.Checkpoints.Loop(ctx, cfg.CheckpointInterval)
	} else {
		log.Warn("CHECKPOINT_SIGNING_KEY is not set: signed checkpoints are off (ADR 0011)")
	}
	if api.Alerts != nil {
		log.Info("security alerts on (ALERT_WEBHOOK_URL)", "silence_after", cfg.AlertSilenceAfter.String())
		go api.Silence.Loop(ctx)
	} else {
		log.Warn("ALERT_WEBHOOK_URL is not set: a broken chain is only visible in the dashboard, logs and metrics (ADR 0013)")
	}

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           api.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.HTTPAddr, "app_env", cfg.AppEnv)
		errc <- srv.ListenAndServe()
	}()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
	return nil
}

// healthcheck calls the local /healthz. Distroless images have no curl.
func healthcheck() int {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://" + addr + "/healthz") //nolint:gosec,noctx // own listen address from HTTP_ADDR; one-shot probe
	if err != nil {
		return 1
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

// alertTest sends one test alert and reports whether the webhook accepted it.
func alertTest() int {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		log.Error("invalid configuration", "err", err)
		return 1
	}
	if cfg.AlertWebhookURL == "" {
		log.Error("ALERT_WEBHOOK_URL is not set")
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	w := &alert.Webhook{URL: cfg.AlertWebhookURL}
	if err := w.Deliver(ctx, alert.Alert{
		Key: "test", Title: "test message",
		Fields: [][2]string{{"meaning", "alerts reach this channel; no action needed"}},
		Link:   cfg.PublicWebOrigin,
	}); err != nil {
		log.Error("test alert not delivered", "err", err.Error())
		return 1
	}
	log.Info("test alert delivered")
	return 0
}
