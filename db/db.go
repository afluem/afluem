// Package db holds the SQL that defines and queries the database: goose
// migrations in migrations/ and sqlc queries in queries/.
package db

import "embed"

// Migrations are the goose migrations, embedded in the binary.
//
//go:embed migrations/*.sql
var Migrations embed.FS
