package backup

import (
	"context"
	"errors"
	"fmt"
	"maps"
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

// lives is a database's present generation, and what it knows of the ones before.
type lives struct {
	name    string
	began   time.Time
	earlier map[string]lived
}

// lived is one of them. until and joined may be zero, but never both.
type lived struct {
	began  time.Time
	until  time.Time // everything up to then is here, the entries too
	joined time.Time // and what people did up to then. A restore took that over from the other database
}

func (x lived) known() time.Time {
	if x.joined.After(x.until) {
		return x.joined
	}
	return x.until
}

func livesOf(ctx context.Context, db interface {
	reader
	QueryRow(context.Context, string, ...any) pgx.Row
}) (l lives, err error) {
	l.earlier = map[string]lived{}
	if err := db.QueryRow(ctx, `SELECT generation::text, began FROM platform.meta`).Scan(&l.name, &l.began); err != nil {
		return l, err
	}
	rows, err := db.Query(ctx, `SELECT generation::text, began, coalesce(until, '0001-01-01Z'), coalesce(joined, '0001-01-01Z') FROM platform.earlier_life`)
	if err != nil {
		return l, err
	}
	var name string
	var x lived
	_, err = pgx.ForEachRow(rows, []any{&name, &x.began, &x.until, &x.joined}, func() error { l.earlier[name] = x; return nil })
	return l, err
}

// all also has the present generation, as it was at that moment.
func (l lives) all(at time.Time) map[string]lived {
	m := maps.Clone(l.earlier)
	m[l.name] = lived{began: l.began, until: at}
	return m
}

// next gives what the restored database knows of its earlier lives. there is nil if the present one is lost.
func (l lives) next(copied time.Time, there *lives, now time.Time) map[string]lived {
	m := l.all(copied)
	if there == nil {
		return m
	}
	for name, x := range there.all(now) {
		y, ok := m[name]
		if !ok {
			y.began = x.began
		}
		if x.known().After(y.known()) {
			y.joined = x.known()
		}
		m[name] = y
	}
	return m
}

// lastCommon gives the last moment up to which both hold the entries, and the last up to which both know what
// people did. In an ordinary restore each is the moment of the copy.
func lastCommon(here, there map[string]lived) (entries, deeds time.Time) {
	earlier := func(a, b time.Time) time.Time {
		if a.Before(b) {
			return a
		}
		return b
	}
	for name, x := range here {
		if y, ok := there[name]; ok {
			if t := earlier(x.until, y.until); t.After(entries) {
				entries = t
			}
			if t := earlier(x.known(), y.known()); t.After(deeds) {
				deeds = t
			}
		}
	}
	return entries, deeds
}

// forgotten looks for something that one database knows, that the other doesn't, and that is older than the
// journal goes back. Then nothing says any more that somebody deleted their account, and a restore would bring it
// back. kept is the first day that the journal of `knows` still has. It gives the moment from which something is missing.
func forgotten(knows, other map[string]lived, kept time.Time) (from time.Time, is bool) {
	for name, x := range knows {
		since := x.began // it knows nothing at all of that life
		if y, ok := other[name]; ok {
			if !x.known().After(y.known()) {
				continue
			}
			since = y.known()
		}
		if since.Before(kept) && (!is || since.Before(from)) {
			from, is = since, true
		}
	}
	return from, is
}

// together compares the two databases' lives. It refuses when the journals can't say everything that is needed.
func together(ctx context.Context, tx pgx.Tx, here, there lives, copied time.Time) (entries, deeds time.Time, err error) {
	var done bool
	if err := tx.QueryRow(ctx, `SELECT coalesce(joined_with = $1::uuid, false) FROM platform.meta`, there.name).Scan(&done); err != nil {
		return entries, deeds, err
	}
	if done {
		return entries, deeds, errors.New("this database has been made ready with that present one already. Again, it would undo what has happened since")
	}
	now := time.Now()
	entries, deeds = lastCommon(here.all(copied), there.all(now))
	if entries.IsZero() {
		return entries, deeds, errors.New("these two have never been one database. Is PRESENT_DATABASE_URL right?")
	}
	return entries, deeds, checkForgotten(here, there, copied, now)
}

// checkForgotten refuses a copy that is older than the journal goes back, and one of the two databases if it lacks
// something older than that. The words matter: whoever reads them may follow them on a bad day.
func checkForgotten(here, there lives, copied, now time.Time) error {
	kept := now.Add(-platform.JournalKept)
	_, copyLacks := forgotten(there.all(now), here.all(copied), kept)
	_, presentLacks := forgotten(here.all(copied), there.all(now), copied.Add(-platform.JournalKept))
	if !copied.Before(kept) && !copyLacks && !presentLacks {
		return nil
	}

	// Now everything that either doesn't know, however new it is.
	undone, is := forgotten(there.all(now), here.all(copied), now)
	if !is || copied.Before(undone) {
		undone = copied
	}
	if missing, is := forgotten(here.all(copied), there.all(now), copied); is {
		// Each knows something of its own. Which one is right, only a person can say.
		return fmt.Errorf(`stopped, and nothing is changed. This copy and the present database went separate ways too long ago to be
joined: the journal goes back only 8 days, and deleted accounts could come back without a word.
  The present database doesn't know what people did from %s on.
  This copy doesn't know what they did from %s on.
So one of the two has to be chosen:
- If the present one is there by mistake, because a wrong copy was brought back, begin again with an empty database and
  PRESENT_DATABASE_URL=lost. Then only this copy counts. What people did from %s on is undone,
  deleted accounts and new passwords too, and you should tell them.
- If not, stay with the present database`, day(missing), day(undone), day(undone))
	}
	// The present one knows everything that people did and the copy knows of, and more. That isn't about entries. A copy of it from its own time can always be joined.
	after := there.began
	if after.Before(kept) {
		after = kept
	}
	return fmt.Errorf(`stopped, and nothing is changed. This copy doesn't know what people did from %s on, and that is
longer ago than the journal goes back (8 days). Deleted accounts and old passwords could come back without a word.
The present database knows all deletions, passwords and keys that this copy knows. Entries may be only in the copy, if
somebody's phone is gone: see the README. Stay with the present one, or take a copy that was made after %s`, day(undone), day(after))
}

func day(t time.Time) string { return t.UTC().Format("2 January at 15:04 UTC") }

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
