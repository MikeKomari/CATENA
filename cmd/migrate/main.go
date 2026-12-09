// Command migrate prepares the database. It never starts the API server.
//
//	migrate bootstrap   create/update roles (needs DATABASE_URL_SUPERUSER)
//	migrate up          apply pending migrations as the owner role
//	migrate all         bootstrap (if DATABASE_URL_SUPERUSER is set), then up
//	migrate version     print the current version
//	migrate force N     mark version N as applied (recover from a dirty state)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mikekomari/catena-audit/internal/platform/db"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cmd, args := "all", []string(nil)
	if len(os.Args) > 1 {
		cmd, args = os.Args[1], os.Args[2:]
	}
	if err := run(cmd, args, log); err != nil {
		log.Error("migrate failed", "command", cmd, "err", err)
		os.Exit(1)
	}
}

func run(cmd string, args []string, log *slog.Logger) error {
	owner := os.Getenv("DATABASE_URL_MIGRATE")
	if owner == "" {
		return errors.New("DATABASE_URL_MIGRATE is required")
	}
	switch cmd {
	case "bootstrap":
		return bootstrap(log, owner, true)
	case "up":
		return up(log, owner)
	case "all":
		if err := bootstrap(log, owner, false); err != nil {
			return err
		}
		return up(log, owner)
	case "version":
		v, dirty, err := db.MigrateVersion(owner)
		if err != nil {
			return err
		}
		fmt.Printf("version=%d dirty=%v\n", v, dirty)
		return nil
	case "force":
		if len(args) != 1 {
			return errors.New("usage: migrate force <version>")
		}
		v, err := strconv.Atoi(args[0])
		if err != nil {
			return err
		}
		return db.MigrateForce(owner, v)
	}
	return fmt.Errorf("unknown command %q (bootstrap, up, all, version, force)", cmd)
}

func bootstrap(log *slog.Logger, owner string, required bool) error {
	super := os.Getenv("DATABASE_URL_SUPERUSER")
	app := os.Getenv("DATABASE_URL")
	if super == "" || app == "" {
		if required {
			return errors.New("DATABASE_URL_SUPERUSER and DATABASE_URL are required for bootstrap")
		}
		log.Info("skipping role bootstrap (DATABASE_URL_SUPERUSER not set)")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := waitForDB(ctx, super); err != nil {
		return err
	}
	if err := db.Bootstrap(ctx, super, owner, app); err != nil {
		return err
	}
	log.Info("roles ready")
	return nil
}

func up(log *slog.Logger, owner string) error {
	if err := db.MigrateUp(owner); err != nil {
		return err
	}
	v, dirty, err := db.MigrateVersion(owner)
	if err != nil {
		return err
	}
	log.Info("migrations applied", "version", v, "dirty", dirty)
	return nil
}

// waitForDB retries until PostgreSQL accepts connections (compose start-up order).
func waitForDB(ctx context.Context, dsn string) error {
	for {
		conn, err := pgx.Connect(ctx, dsn)
		if err == nil {
			return conn.Close(ctx)
		}
		// The server answered; bootstrap creates a missing database.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "3D000" {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("database not reachable: %w", err)
		case <-time.After(time.Second):
		}
	}
}
