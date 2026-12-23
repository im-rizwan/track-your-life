package backup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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

// together gives the last moment that both databases have in common. apart: this one has lived on after it.
func together(ctx context.Context, tx pgx.Tx, present *pgx.Conn, copied time.Time) (common time.Time, apart bool, err error) {
	generation, here, err := lives(ctx, tx)
	if err != nil {
		return common, false, err
	}
	there, other, err := lives(ctx, present)
	if err != nil {
		return common, false, err
	}
	var done bool
	if err := tx.QueryRow(ctx, `SELECT coalesce(joined_with = $1::uuid, false) FROM platform.meta`, there).Scan(&done); err != nil {
		return common, false, err
	}
	if done {
		return common, false, errors.New("this database has been made ready with that present one already. Again, it would undo what has happened since")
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
	return common, common.Before(copied), nil
}

// checkVaults stops when the present database has another key or another vault for somebody, made after the
// two parted. Then entries that only this copy has could be lost without a word.
func checkVaults(ctx context.Context, tx pgx.Tx, lines []line, goOn bool) error {
	emails := []string{}
	for _, x := range lines {
		if x.Kind != "vault_put" || goOn {
			continue
		}
		rows, err := tx.Query(ctx, `SELECT a.email FROM vault.vault v JOIN accounts.account a ON a.id = v.user_id CROSS JOIN (SELECT $2::text::jsonb AS s) x
			WHERE v.user_id = $1 AND (v.vault_id <> (s->>'vault_id')::uuid OR v.write_token_hash <> decode(s->>'write_token_hash', 'base64'))`, x.User, x.State)
		if err != nil {
			return err
		}
		found, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		emails = append(emails, found...)
	}
	if len(emails) == 0 {
		return nil
	}
	return fmt.Errorf(`stopped, and nothing is changed yet. The present database was itself brought back from an earlier
moment than this copy, and since then %d of its accounts got a new key or another vault:
  %s
What only this copy holds of theirs would be lost, or be there and never be shown. First ask them to open the
app on every phone and browser that they still have. Those send what they hold by themselves. Then either stay
with the present database, or go on with: GO_ON=entries-may-be-lost backup play-back`, len(emails), strings.Join(emails, "\n  "))
}

// makeRoom is for whoever went on all the same. The present vault counts. What this copy has of another vault,
// or locked with a key that isn't the present one's though it has its number, could never be opened again.
func makeRoom(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM vault.vault v USING platform.journal j WHERE j.id = $1 AND v.user_id = j.user_id AND v.vault_id <> (j.state->>'vault_id')::uuid`, id); err != nil {
		return err
	}
	for _, table := range []string{"record", "older", "now", "now_older"} {
		if _, err := tx.Exec(ctx, `DELETE FROM vault.`+table+` b USING platform.journal j, vault.vault v WHERE j.id = $1 AND v.user_id = j.user_id AND b.user_id = j.user_id
			AND v.write_token_hash <> decode(j.state->>'write_token_hash', 'base64') AND b.key_number >= (j.state->>'key_number')::int`, id); err != nil {
			return err
		}
	}
	return nil
}

// copyNewcomers takes over who has signed up since. Their vault comes with the journal, and their phones send
// the entries again.
func copyNewcomers(ctx context.Context, tx pgx.Tx, present *pgx.Conn, common time.Time, apart bool) (notes []string, err error) {
	if !apart {
		common = time.Time{} // whoever isn't in the copy is new
	}
	rows, err := present.Query(ctx, `SELECT id, email, password, active, created_at FROM accounts.account WHERE email_verified AND created_at > $1`, common)
	if err != nil {
		return nil, err
	}
	type account struct {
		ID, Email, Password string
		Active              bool
		CreatedAt           time.Time
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[account])
	if err != nil {
		return nil, err
	}
	came, left := 0, 0
	for _, x := range list {
		var known, taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM accounts.account WHERE id = $1), EXISTS (SELECT 1 FROM accounts.account WHERE email = $2)`, x.ID, x.Email).Scan(&known, &taken); err != nil {
			return nil, err
		}
		if known {
			continue
		}
		if taken {
			left++
			continue
		}
		came++
		if _, err := tx.Exec(ctx, `INSERT INTO accounts.account (id, email, email_verified, password, active, created_at) VALUES ($1, $2, true, $3, $4, $5)`,
			x.ID, x.Email, x.Password, x.Active, x.CreatedAt); err != nil {
			return nil, err
		}
	}
	if came > 0 {
		notes = append(notes, fmt.Sprintf("%d accounts signed up since, and are taken over. Their entries come back from their phones.", came))
	}
	if left > 0 {
		notes = append(notes, fmt.Sprintf("%d accounts signed up since with an address that another account has here. They are NOT taken over.", left))
	}
	return notes, nil
}

// copyWaiting takes over what has been asked for since and waits 14 days. The wait begins again, with a new
// notice (afterwards), so nobody loses the time in which it can be stopped.
func copyWaiting(ctx context.Context, tx pgx.Tx, present *pgx.Conn, common time.Time, apart bool) (notes []string, err error) {
	if !apart {
		common = time.Time{}
	}
	type wish struct{ User, Kind, What string }
	rows, err := present.Query(ctx, `SELECT r.user_id, r.kind, v.vault_id::text FROM vault.removal r JOIN vault.vault v USING (user_id) WHERE r.put_back IS NULL AND r.requested_at > $1
		UNION ALL SELECT user_id, 'address', new_email FROM accounts.email_change WHERE requested_at > $1`, common)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[wish])
	if err != nil {
		return nil, err
	}
	n := 0
	for _, x := range list {
		// The first restore began every wait again, so it can look newer than it is. If a device stopped it
		// here since the two parted, it stays stopped.
		if apart {
			var stopped bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM platform.journal WHERE user_id = $1 AND kind = 'removal_stopped' AND created_at > $2)`, x.User, common).Scan(&stopped); err != nil {
				return nil, err
			}
			if stopped {
				continue
			}
		}
		sql := `INSERT INTO vault.removal AS r (user_id, kind, due_at) SELECT user_id, $2, now() FROM vault.vault WHERE user_id = $1 AND vault_id = $3::uuid
			ON CONFLICT (user_id) DO UPDATE SET kind = excluded.kind, put_back = NULL WHERE r.kind <> excluded.kind AND r.kind <> 'account'`
		if x.Kind == "address" {
			sql = `INSERT INTO accounts.email_change AS e (user_id, new_email, due_at) SELECT id, $3, now() FROM accounts.account WHERE id = $1 AND $2 = 'address' AND email <> $3
				ON CONFLICT (user_id) DO UPDATE SET new_email = excluded.new_email WHERE e.new_email <> excluded.new_email`
		}
		tag, err := tx.Exec(ctx, sql, x.User, x.Kind, x.What)
		if err != nil {
			return nil, err
		}
		n += int(tag.RowsAffected())
	}
	if n > 0 {
		notes = append(notes, fmt.Sprintf("%d wishes to erase, to delete or to change an address were waiting, and are taken over. Their 14 days begin again.", n))
	}
	return notes, nil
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
