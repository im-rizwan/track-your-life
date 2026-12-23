package backup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// A database that was brought back goes on from an earlier moment. It has another life from there, and
// another generation. This file is about bringing back a second copy after that: an early one was taken by
// mistake, people went on with it, and now the right one comes.
//
// Then each holds something that the other doesn't. For most accounts that is no problem: the phones read
// everything again and join it. But a device that has once read everything under a new key takes nothing in
// that is locked with an earlier one, or whoever stole that key could slip entries in. So if somebody made a
// new key on the wrong copy, entries that only the right one has would be there and never be shown.

// asOf gives the moment that this database was brought back to. A copy says it itself. After Neon has taken
// a database back in time, somebody has to say it.
func asOf(ctx context.Context, tx pgx.Tx, backTo time.Time) (time.Time, error) {
	var copied *time.Time
	var last time.Time
	if err := tx.QueryRow(ctx, `SELECT copied_at, greatest((SELECT max(created_at) FROM platform.journal), (SELECT max(last_ok_at) FROM platform.job_run), 'epoch') FROM platform.meta`).Scan(&copied, &last); err != nil {
		return last, err
	}
	switch {
	case copied != nil:
		return *copied, nil
	case backTo.IsZero():
		return last, errors.New("set BACK_TO to the moment to which Neon took the database back, such as 2026-12-23T10:30:00Z. " +
			"If this isn't about that, the database has been made ready already, and nothing more is to do")
	case backTo.Before(last) || backTo.After(time.Now()):
		return last, fmt.Errorf("BACK_TO can't be right: something happened in this database at %s", last.UTC().Format(time.RFC3339))
	}
	return backTo, nil
}

// lives gives a database's present generation, and up to when it holds each of its earlier ones.
func lives(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) (generation string, until map[string]time.Time, err error) {
	if err := db.QueryRow(ctx, `SELECT generation::text FROM platform.meta`).Scan(&generation); err != nil {
		return "", nil, err
	}
	rows, err := db.Query(ctx, `SELECT generation::text, until FROM platform.earlier_life`)
	if err != nil {
		return "", nil, err
	}
	until = map[string]time.Time{}
	var g string
	var t time.Time
	_, err = pgx.ForEachRow(rows, []any{&g, &t}, func() error { until[g] = t; return nil })
	return generation, until, err
}

// together gives the last moment that both databases have in common. In an ordinary restore that is the moment
// of the copy.
func together(ctx context.Context, tx pgx.Tx, present *pgx.Conn, copied time.Time) (common time.Time, err error) {
	generation, here, err := lives(ctx, tx)
	if err != nil {
		return common, err
	}
	there, other, err := lives(ctx, present)
	if err != nil {
		return common, err
	}
	var done bool
	if err := tx.QueryRow(ctx, `SELECT coalesce(joined_with = $1::uuid, false) FROM platform.meta`, there).Scan(&done); err != nil {
		return common, err
	}
	if done {
		return common, errors.New("this database has been made ready with that present one already. Again, it would undo what has happened since")
	}
	here[generation], other[there] = copied, time.Now()
	for g, t := range here {
		if u, ok := other[g]; ok {
			if u.Before(t) {
				t = u
			}
			if t.After(common) {
				common = t
			}
		}
	}
	if common.IsZero() {
		return common, errors.New("these two have never been one database. Is PRESENT_DATABASE_URL right?")
	}
	// Until then both journals together say everything. Copies are kept for 7 days, so it can't be longer ago.
	if copied.Sub(common) > platform.JournalKept {
		return common, fmt.Errorf("the present database was brought back from %s, more than 8 days before this copy, and the journal doesn't go back that far. "+
			"Deleted accounts could come back. Stay with the present one, or give the word lost for it", common.Format("2 January"))
	}
	return common, nil
}

// errHidden names whoever has another key or another vault in the present database, made after the two parted.
// Then entries that only this copy has could be lost without a word.
func errHidden(emails []string) error {
	slices.Sort(emails)
	return fmt.Errorf(`stopped, and nothing is changed yet. The present database was itself brought back from an earlier
moment than this copy, and since then %d of its accounts got a new key or another vault:
  %s
What only this copy holds of theirs would be lost, or be there and never be shown. First ask them to open the
app on every phone and browser that they still have. Those send what they hold by themselves. Then either stay
with the present database, or go on with: GO_ON=entries-may-be-lost backup play-back`, len(emails), strings.Join(emails, "\n  "))
}

// compare gives numbers to look at before the server starts.
func compare(ctx context.Context, tx pgx.Tx, present *pgx.Conn) ([]string, error) {
	const counts = `SELECT format('%s accounts, %s vaults, %s boxes', (SELECT count(*) FROM accounts.account), (SELECT count(*) FROM vault.vault), (SELECT count(*) FROM vault.record))`
	var here, there string
	if err := tx.QueryRow(ctx, counts).Scan(&here); err != nil {
		return nil, err
	}
	notes := []string{"In the new database: " + here + "."}
	if present != nil {
		if err := present.QueryRow(ctx, counts).Scan(&there); err != nil {
			return nil, err
		}
		notes = append(notes, "In the present one:  "+there+". If these are far apart, find out why before the server starts.")
	}
	return notes, nil
}
