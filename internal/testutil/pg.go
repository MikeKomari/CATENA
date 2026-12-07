// Package testutil starts a real PostgreSQL 17 for integration tests.
//
// By default it runs postgres:17-alpine with testcontainers. Set
// TEST_DATABASE_SUPERUSER_URL (e.g. the compose database) to use an existing
// server instead. Integration tests fail, not skip, when neither works.
package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpg "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/mikekomari/catena-audit/internal/platform/db"
)

const (
	template = "catena_template"
	ownerPW  = "owner-test-pw"
	appPW    = "app-test-pw" //nolint:gosec // throwaway password for a disposable test container
)

// Cluster is a PostgreSQL server with the Catena template database migrated.
type Cluster struct {
	superURL  *url.URL
	terminate func()
}

var (
	once    sync.Once
	cluster *Cluster
	initErr error
)

// Start returns the shared cluster, starting it on first use.
func Start() (*Cluster, error) {
	once.Do(func() { cluster, initErr = start(context.Background()) })
	return cluster, initErr
}

// Stop terminates the container, if this package started one.
func Stop() {
	if cluster != nil && cluster.terminate != nil {
		cluster.terminate()
	}
}

func start(ctx context.Context) (*Cluster, error) {
	c := &Cluster{}
	if raw := os.Getenv("TEST_DATABASE_SUPERUSER_URL"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, err
		}
		c.superURL = u
	} else {
		ctr, err := tcpg.Run(ctx, "postgres:17-alpine",
			tcpg.WithDatabase("postgres"), tcpg.WithUsername("postgres"), tcpg.WithPassword("postgres"),
			testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).WithStartupTimeout(90*time.Second)),
		)
		if err != nil {
			return nil, fmt.Errorf("start postgres container (is Docker running?): %w", err)
		}
		dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
		if err != nil {
			return nil, err
		}
		c.superURL, _ = url.Parse(dsn)
		c.terminate = func() { _ = testcontainers.TerminateContainer(ctr) }
	}
	admin, err := pgx.Connect(ctx, c.url("postgres", "", ""))
	if err != nil {
		return nil, err
	}
	defer func() { _ = admin.Close(ctx) }()
	_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+template+" WITH (FORCE)")
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+template); err != nil {
		return nil, err
	}
	if err := db.Bootstrap(ctx, c.url(template, "", ""), c.url(template, "catena_owner", ownerPW), c.url(template, "catena_app", appPW)); err != nil {
		return nil, err
	}
	if err := db.MigrateUp(c.url(template, "catena_owner", ownerPW)); err != nil {
		return nil, err
	}
	return c, nil
}

// url builds a DSN for dbname as user (superuser when user is empty).
func (c *Cluster) url(dbname, user, pw string) string {
	u := *c.superURL
	u.Path = "/" + dbname
	if user != "" {
		u.User = url.UserPassword(user, pw)
	}
	q := u.Query()
	q.Set("sslmode", "disable")
	u.RawQuery = q.Encode()
	return u.String()
}

// DB is a fresh, migrated database for one test.
type DB struct {
	Name  string
	App   *pgxpool.Pool // catena_app: what the API uses
	Super *pgxpool.Pool // superuser: for tampering in tests
	Owner *pgxpool.Pool // catena_owner: table owner
}

// NewDB clones the migrated template into a new database and opens pools.
func NewDB(t *testing.T) *DB {
	t.Helper()
	c, err := Start()
	if err != nil {
		t.Fatalf("integration database unavailable: %v", err)
	}
	ctx := context.Background()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "t_" + hex.EncodeToString(b)
	admin, err := pgx.Connect(ctx, c.url("postgres", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+template); err != nil {
		t.Fatal(err)
	}
	_ = admin.Close(ctx)
	open := func(user, pw string) *pgxpool.Pool {
		p, err := db.Open(ctx, c.url(name, user, pw))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	d := &DB{Name: name, App: open("catena_app", appPW), Super: open("", ""), Owner: open("catena_owner", ownerPW)}
	t.Cleanup(func() {
		d.App.Close()
		d.Super.Close()
		d.Owner.Close()
		if a, err := pgx.Connect(ctx, c.url("postgres", "", "")); err == nil {
			_, _ = a.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
			_ = a.Close(ctx)
		}
	})
	return d
}

// URL returns a DSN for dbname as user on the shared cluster (superuser when user is empty).
func (c *Cluster) URL(dbname, user, pw string) string { return c.url(dbname, user, pw) }
