// Package db embeds the SQL migrations so the migrate binary and tests
// apply exactly the same files.
package db

import "embed"

// Migrations holds db/migrations/*.sql.
//
//go:embed migrations/*.sql
var Migrations embed.FS
