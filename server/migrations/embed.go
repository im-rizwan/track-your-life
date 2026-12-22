// Package migrations holds the database changes, in the order of their numbers.
// A file that has been released is never edited: add the next number instead.
package migrations

import "embed"

//go:embed *.sql
var Files embed.FS
