// Package migrations embeds the SQL migration files (golang-migrate format:
// NNNN_name.up.sql / NNNN_name.down.sql).
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS

// CoreVersion is the last migration that needs nothing beyond stock PostgreSQL.
// Migrations after it (the knowledge graph) need the pgvector extension. Test
// databases without pgvector stop here; see internal/testdb.
const CoreVersion = 3
