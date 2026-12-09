// Command api runs the Catena Audit HTTP server.
//
//	api              serve
//	api healthcheck  exit 0 if the local server answers /healthz (for container health checks)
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
