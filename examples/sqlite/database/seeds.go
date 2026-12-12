package database

import "embed"

//go:embed users.sql editor_users.sql
var Seeds embed.FS
