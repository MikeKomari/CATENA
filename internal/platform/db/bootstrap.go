package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Bootstrap creates (or updates) the owner and runtime roles, as a superuser.
// Role names and passwords are read from the owner and app connection URLs,
// so there is one source of truth for credentials. Safe to run repeatedly.
func Bootstrap(ctx context.Context, superDSN, ownerDSN, appDSN string) error {
	owner, err := pgx.ParseConfig(ownerDSN)
	if err != nil {
		return fmt.Errorf("parse owner url: %w", err)
	}
	app, err := pgx.ParseConfig(appDSN)
	if err != nil {
		return fmt.Errorf("parse app url: %w", err)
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
