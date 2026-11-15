// Package migrations embeds the idempotent initial database schema.
package migrations

import _ "embed"

//go:embed 001_init.sql
var Initial string
