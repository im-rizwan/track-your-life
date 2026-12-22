package platform

import (
	"errors"
	"io"
	"log/slog"
	"regexp"

	"github.com/jackc/pgx/v5/pgconn"
)

// NewLogger writes one JSON line for each event. What may never be in a log: an email, an internet
// address, an entry, a key, an id of a record or a vault, a token or a code. So requests are logged
// by their pattern ("GET /api/v2/records/{id}/older"), and errors only through SafeError.
func NewLogger(out io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(out, nil))
}

var private = regexp.MustCompile(`[^\s"'=(]+@[^\s"')]+|\b\d{1,3}(\.\d{1,3}){3}\b|[0-9a-fA-F]*:[0-9a-fA-F:]*:[0-9a-fA-F:]+|[A-Za-z0-9_+/=-]{20,}`)

// SafeError describes an error for the log without the values that caused it. Postgres likes to
// quote them ("Key (email)=(someone@…) already exists"), so only its code and names are kept.
func SafeError(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return "database error " + pg.Code + " table=" + pg.TableName + " constraint=" + pg.ConstraintName
	}
	return private.ReplaceAllString(err.Error(), "[removed]")
}
