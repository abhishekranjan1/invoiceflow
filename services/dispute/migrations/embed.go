// Package migrations embeds the dispute service's SQL files for the migration runner.
package migrations

import "embed"

// FS holds every NNNN_name.up.sql and NNNN_name.down.sql pair.
//
//go:embed *.sql
var FS embed.FS
