// Package migrations holds the notification service's SQL migrations, embedded in the binary.
package migrations

import "embed"

// Files holds every *.sql migration, in golang-migrate's NNNN_name.up/down.sql naming.
//
//go:embed *.sql
var Files embed.FS
