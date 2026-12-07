package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Bootstrap creates (or updates) the owner and runtime roles, as a superuser,
// and creates the database named in superDSN if it does not exist yet (for an
// existing PostgreSQL server). Role names and passwords are read from the
// owner and app connection URLs, so there is one source of truth for
// credentials. Safe to run repeatedly.
func Bootstrap(ctx context.Context, superDSN, ownerDSN, appDSN string) error {
	owner, err := pgx.ParseConfig(ownerDSN)
	if err != nil {
		return fmt.Errorf("parse owner url: %w", err)
	}
	app, err := pgx.ParseConfig(appDSN)
	if err != nil {
		return fmt.Errorf("parse app url: %w", err)
	}
	if err := ensureDatabase(ctx, superDSN); err != nil {
		return err
	}
	conn, err := pgx.Connect(ctx, superDSN)
	if err != nil {
		return fmt.Errorf("connect as superuser: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	var dbName string
	if err := conn.QueryRow(ctx, "SELECT current_database()").Scan(&dbName); err != nil {
		return err
	}

	// format() with %I/%L quotes identifiers and literals server-side, because
	// utility statements (CREATE ROLE, GRANT) cannot take bind parameters.
	stmts := []struct {
		tmpl string
		args []any
	}{
		{`SELECT CASE WHEN EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)
		         THEN format('ALTER ROLE %I WITH LOGIN NOSUPERUSER NOCREATEROLE NOCREATEDB PASSWORD %L', $1::text, $2::text)
		         ELSE format('CREATE ROLE %I WITH LOGIN NOSUPERUSER NOCREATEROLE NOCREATEDB PASSWORD %L', $1::text, $2::text) END`,
			[]any{owner.User, owner.Password}},
		{`SELECT CASE WHEN EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)
		         THEN format('ALTER ROLE %I WITH LOGIN NOSUPERUSER NOCREATEROLE NOCREATEDB PASSWORD %L', $1::text, $2::text)
		         ELSE format('CREATE ROLE %I WITH LOGIN NOSUPERUSER NOCREATEROLE NOCREATEDB PASSWORD %L', $1::text, $2::text) END`,
			[]any{app.User, app.Password}},
		{`SELECT format('GRANT CONNECT ON DATABASE %I TO %I, %I', $1::text, $2::text, $3::text)`, []any{dbName, owner.User, app.User}},
		{`SELECT format('GRANT USAGE, CREATE ON SCHEMA public TO %I', $1::text)`, []any{owner.User}},
		{`SELECT format('GRANT USAGE ON SCHEMA public TO %I', $1::text)`, []any{app.User}},
	}
	for _, s := range stmts {
		var stmt string
		if err := conn.QueryRow(ctx, s.tmpl, s.args...).Scan(&stmt); err != nil {
			return fmt.Errorf("build bootstrap statement: %w", err)
		}
		if _, err := conn.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("bootstrap roles: %w", err)
		}
	}
	return nil
}

// ensureDatabase creates the database named in dsn when connecting to it fails
// with "database does not exist" (SQLSTATE 3D000). It connects to the server's
// "postgres" maintenance database to do so.
func ensureDatabase(ctx context.Context, dsn string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err == nil {
		return conn.Close(ctx)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "3D000" {
		return fmt.Errorf("connect as superuser: %w", err)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("parse superuser url: %w", err)
	}
	name := cfg.Database
	cfg.Database = "postgres"
	admin, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("connect to postgres database: %w", err)
	}
	defer func() { _ = admin.Close(ctx) }()
	var stmt string
	if err := admin.QueryRow(ctx, `SELECT format('CREATE DATABASE %I', $1::text)`, name).Scan(&stmt); err != nil {
		return fmt.Errorf("build create database: %w", err)
	}
	if _, err := admin.Exec(ctx, stmt); err != nil {
		return fmt.Errorf("create database %s: %w", name, err)
	}
	return nil
}
