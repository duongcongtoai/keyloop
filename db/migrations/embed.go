// Package migrations embeds the SQL migrations applied by db/migrate.
package migrations

import "embed"

// FS contains every migration in this directory.
//
//go:embed *.sql
var FS embed.FS
