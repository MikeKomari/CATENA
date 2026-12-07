package db_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mikekomari/catena-audit/internal/platform/db"
	"github.com/mikekomari/catena-audit/internal/testutil"
)

func TestMain(m *testing.M) {
	code := m.Run()
	testutil.Stop()
	os.Exit(code)
}

// An existing PostgreSQL server (like the owner's VM) has no catena database yet:
// bootstrap must create it, and running everything twice must be a no-op.
func TestBootstrapCreatesMissingDatabaseAndIsRepeatable(t *testing.T) {
	c, err := testutil.Start()
	if err != nil {
		t.Fatalf("integration database unavailable: %v", err)
	}
	ctx := context.Background()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "vm_" + hex.EncodeToString(b)
	t.Cleanup(func() {
		admin, err := pgx.Connect(ctx, c.URL("postgres", "", ""))
		if err == nil {
			_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
			_ = admin.Close(ctx)
		}
	})

	super := c.URL(name, "", "")
	owner := c.URL(name, "catena_owner", "owner-test-pw")
	app := c.URL(name, "catena_app", "app-test-pw")
	for run := 1; run <= 2; run++ {
		if err := db.Bootstrap(ctx, super, owner, app); err != nil {
			t.Fatalf("run %d: bootstrap: %v", run, err)
		}
		if err := db.MigrateUp(owner); err != nil {
			t.Fatalf("run %d: migrate: %v", run, err)
		}
	}

	conn, err := pgx.Connect(ctx, app)
	if err != nil {
		t.Fatalf("app role cannot connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var n int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM events").Scan(&n); err != nil || n != 0 {
		t.Fatalf("app role reads events: n=%d err=%v", n, err)
	}
	if _, err := conn.Exec(ctx, "UPDATE events SET outcome = 'failure'"); err == nil {
		t.Fatal("app role must not be able to update events")
	}
}
