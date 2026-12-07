// Package manage holds the dashboard's write operations: apps, environments,
// keys and test events. Every operation is scoped to the caller's workspace
// and records a self-audit event in the same transaction.
package manage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mikekomari/catena-audit/internal/audit"
	"github.com/mikekomari/catena-audit/internal/auth"
	"github.com/mikekomari/catena-audit/internal/chain"
	"github.com/mikekomari/catena-audit/internal/httpx"
	"github.com/mikekomari/catena-audit/internal/keys"
	"github.com/mikekomari/catena-audit/internal/platform/db"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

// Errors mapped to HTTP statuses by the handlers.
var (
	ErrNotFound = errors.New("not found")
	ErrKeyLimit = errors.New("this environment already has 2 active keys; revoke one first")
)

// ConflictError is a uniqueness conflict (409).
type ConflictError struct{ Msg string }

func (e ConflictError) Error() string { return e.Msg }

// InvalidError lists field errors (422).
type InvalidError struct{ Errors []httpx.FieldError }

func (e InvalidError) Error() string { return "invalid input" }

var (
	slugPattern    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
	envNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)
	nonSlug        = regexp.MustCompile(`[^a-z0-9]+`)
)

// Service performs dashboard writes.
type Service struct {
	Pool *pgxpool.Pool
	Now  func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// CreatedKey is key metadata plus the plain key, returned once.
type CreatedKey struct {
	store.ApiKey
	Plain string
}

// AppInput is the body of POST /v1/apps.
type AppInput struct {
	Name        string
	Slug        *string
	Environment EnvironmentInput
}

// EnvironmentInput is an environment name and kind; empty values take defaults.
type EnvironmentInput struct {
	Name *string
	Kind *string
}

// Slugify derives a slug from a name.
func Slugify(name string) string {
	s := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	if s == "" {
		s = "app"
	}
	return s
}

func (in EnvironmentInput) resolve(errs *[]httpx.FieldError, prefix string) (string, string) {
	name, kind := "prod", "live"
	if in.Name != nil {
		name = *in.Name
		if !envNamePattern.MatchString(name) {
			*errs = append(*errs, httpx.FieldError{Field: prefix + "/name", Message: "must be 1-32 lower-case letters, digits or hyphens, starting and ending with a letter or digit"})
		}
	}
	if in.Kind != nil {
		kind = *in.Kind
		if kind != "live" && kind != "test" {
			*errs = append(*errs, httpx.FieldError{Field: prefix + "/kind", Message: "must be live or test"})
		}
	}
	return name, kind
}

// CreateApp creates an app, its first environment and chain, and its first key.
func (s *Service) CreateApp(ctx context.Context, p auth.UserPrincipal, in AppInput) (store.App, store.Environment, CreatedKey, error) {
	var errs []httpx.FieldError
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 100 || strings.ContainsRune(name, 0) {
		errs = append(errs, httpx.FieldError{Field: "/name", Message: "must be 1-100 characters"})
	}
	slug := Slugify(name)
	if in.Slug != nil {
		slug = *in.Slug
		if !slugPattern.MatchString(slug) {
			errs = append(errs, httpx.FieldError{Field: "/slug", Message: "must be 1-40 lower-case letters, digits or hyphens"})
		}
	}
	envName, kind := in.Environment.resolve(&errs, "/environment")
	if len(errs) > 0 {
		return store.App{}, store.Environment{}, CreatedKey{}, InvalidError{errs}
	}

	var (
		app store.App
		env store.Environment
		key CreatedKey
	)
	err := db.InTx(ctx, s.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		app, err = q.InsertApp(ctx, store.InsertAppParams{WorkspaceID: p.WorkspaceID, Name: name, Slug: slug, CreatedBy: p.UserID})
		if db.IsUniqueViolation(err, "") {
			return ConflictError{fmt.Sprintf("an app with slug %q already exists in this workspace", slug)}
		}
		if err != nil {
			return fmt.Errorf("insert app: %w", err)
		}
		if env, err = createEnv(ctx, q, app.ID, envName, kind); err != nil {
			return err
		}
		if key, err = insertKey(ctx, q, env.ID, kind, p.UserID); err != nil {
			return err
		}
		actor := audit.UserActor(p.UserID, p.Login)
		if err := audit.Record(ctx, tx, p.WorkspaceID, audit.Entry{
			Actor: actor, Action: audit.ActionAppCreated,
			Target:   chain.Target{Type: "app", ID: app.ID.String(), Display: app.Name},
			Metadata: map[string]any{"slug": app.Slug, "environment": env.Name, "environment_kind": env.Kind},
		}); err != nil {
			return err
		}
		return recordKeyEvent(ctx, tx, p, audit.ActionKeyCreated, key.ApiKey, app.ID)
	})
	return app, env, key, err
}

// CreateEnvironment adds an environment (and its empty chain) to an app.
func (s *Service) CreateEnvironment(ctx context.Context, p auth.UserPrincipal, appID uuid.UUID, in EnvironmentInput) (store.Environment, error) {
	var errs []httpx.FieldError
	if in.Name == nil {
		errs = append(errs, httpx.FieldError{Field: "/name", Message: "is required"})
	}
	name, kind := in.resolve(&errs, "")
	if len(errs) > 0 {
		return store.Environment{}, InvalidError{errs}
	}
	var env store.Environment
	err := db.InTx(ctx, s.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		app, err := q.GetApp(ctx, store.GetAppParams{ID: appID, WorkspaceID: p.WorkspaceID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if app.IsSystem {
			return InvalidError{[]httpx.FieldError{{Field: "", Message: "the self-audit system app cannot have more environments"}}}
		}
		if env, err = createEnv(ctx, q, app.ID, name, kind); err != nil {
			return err
		}
		return audit.Record(ctx, tx, p.WorkspaceID, audit.Entry{
			Actor: audit.UserActor(p.UserID, p.Login), Action: audit.ActionEnvCreated,
			Target:   chain.Target{Type: "environment", ID: env.ID.String(), Display: env.Name},
			Metadata: map[string]any{"app_id": app.ID.String(), "kind": env.Kind},
		})
	})
	return env, err
}

func createEnv(ctx context.Context, q *store.Queries, appID uuid.UUID, name, kind string) (store.Environment, error) {
	env, err := q.InsertEnvironment(ctx, store.InsertEnvironmentParams{AppID: appID, Name: name, Kind: kind})
	if db.IsUniqueViolation(err, "") {
		return env, ConflictError{fmt.Sprintf("this app already has an environment named %q", name)}
	}
	if err != nil {
		return env, fmt.Errorf("insert environment: %w", err)
	}
	if err := q.InsertChainHead(ctx, env.ID); err != nil {
		return env, fmt.Errorf("insert chain head: %w", err)
	}
	return env, nil
}

func insertKey(ctx context.Context, q *store.Queries, envID uuid.UUID, kind string, by uuid.UUID) (CreatedKey, error) {
	g, err := keys.Generate(kind)
	if err != nil {
		return CreatedKey{}, err
	}
	row, err := q.InsertAPIKey(ctx, store.InsertAPIKeyParams{
		EnvironmentID: envID, KeyHash: g.Hash, Prefix: g.Prefix, Last4: g.Last4, CreatedBy: by,
	})
	if err != nil {
		return CreatedKey{}, fmt.Errorf("insert key: %w", err)
	}
	return CreatedKey{ApiKey: row, Plain: g.Plain}, nil
}

func recordKeyEvent(ctx context.Context, tx pgx.Tx, p auth.UserPrincipal, action string, k store.ApiKey, appID uuid.UUID) error {
	md := map[string]any{"environment_id": k.EnvironmentID.String()}
	if appID != uuid.Nil {
		md["app_id"] = appID.String()
	}
	return audit.Record(ctx, tx, p.WorkspaceID, audit.Entry{
		Actor:    audit.UserActor(p.UserID, p.Login),
		Action:   action,
		Target:   chain.Target{Type: "api_key", ID: k.ID.String(), Display: k.Prefix + "…" + k.Last4},
		Metadata: md,
	})
}

// CreateKey adds a key to an environment, allowing at most 2 active keys.
func (s *Service) CreateKey(ctx context.Context, p auth.UserPrincipal, envID uuid.UUID) (CreatedKey, error) {
	var key CreatedKey
	err := db.InTx(ctx, s.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		// Lock the environment row so two concurrent creates cannot both see one active key.
		env, err := q.LockEnvironmentScoped(ctx, store.LockEnvironmentScopedParams{ID: envID, WorkspaceID: p.WorkspaceID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if env.IsSystem {
			return InvalidError{[]httpx.FieldError{{Field: "", Message: "keys cannot be created for the self-audit system app"}}}
		}
		n, err := q.CountActiveKeys(ctx, envID)
		if err != nil {
			return err
		}
		if n >= keys.MaxActivePerEnvironment {
			return ErrKeyLimit
		}
		if key, err = insertKey(ctx, q, envID, env.Kind, p.UserID); err != nil {
			return err
		}
		return recordKeyEvent(ctx, tx, p, audit.ActionKeyCreated, key.ApiKey, uuid.Nil)
	})
	return key, err
}

// RevokeKey revokes a key. Idempotent: an already revoked key is returned unchanged.
func (s *Service) RevokeKey(ctx context.Context, p auth.UserPrincipal, keyID uuid.UUID) (store.ApiKey, error) {
	var key store.ApiKey
	err := db.InTx(ctx, s.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		key, err = q.LockAPIKeyScoped(ctx, store.LockAPIKeyScopedParams{ID: keyID, WorkspaceID: p.WorkspaceID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if key.RevokedAt != nil {
			return nil
		}
		if key, err = q.RevokeAPIKey(ctx, keyID); err != nil {
			return fmt.Errorf("revoke key: %w", err)
		}
		return recordKeyEvent(ctx, tx, p, audit.ActionKeyRevoked, key, uuid.Nil)
	})
	return key, err
}

// SendTestEvent appends a dashboard test event to the environment's chain.
func (s *Service) SendTestEvent(ctx context.Context, p auth.UserPrincipal, envID uuid.UUID) (chain.Stored, error) {
	var stored chain.Stored
	err := db.InTx(ctx, s.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if _, err := q.GetEnvironmentScoped(ctx, store.GetEnvironmentScopedParams{ID: envID, WorkspaceID: p.WorkspaceID}); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		in, err := audit.NewInput(audit.Entry{
			Actor:    chain.Actor{Type: audit.DashboardActorType, ID: audit.DashboardActorID, Display: "Catena dashboard"},
			Action:   audit.ActionTestEvent,
			Target:   chain.Target{Type: audit.EnvironmentTarget, ID: envID.String()},
			Metadata: map[string]any{"sent_by": p.Login, "note": "Test event sent from the dashboard"},
		}, s.now())
		if err != nil {
			return err
		}
		res, err := chain.Append(ctx, tx, envID, []chain.Input{in}, s.now())
		if err != nil {
			return err
		}
		stored = *res[0].Stored
		return nil
	})
	return stored, err
}
