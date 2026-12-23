package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// Restore puts an unlocked copy into a new, empty database. PlayBack has to follow.
func Restore(ctx context.Context, database, copyFile string) error {
	db, err := pgx.Connect(ctx, database)
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	var tables int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')`).Scan(&tables); err != nil {
		return err
	}
	if tables > 0 {
		return errors.New("this database isn't empty. A copy goes only into a new one")
	}
	// The six users belong to the whole Postgres, not to the copy. Run migrate afterwards to set their passwords.
	for _, user := range platform.PartUsers {
		var exists bool
		if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, user).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if _, err := db.Exec(ctx, `CREATE ROLE `+pgx.Identifier{user}.Sanitize()+` LOGIN`); err != nil {
				return err
			}
		}
	}
	// Neon's own default rights are in the copy too. They name users that only Neon may change.
	var contents strings.Builder
	if err := tool(ctx, database, nil, &contents, "pg_restore", "--list", copyFile); err != nil {
		return err
	}
	var wanted strings.Builder
	for line := range strings.Lines(contents.String()) {
		if !strings.Contains(line, " DEFAULT ACL ") {
			wanted.WriteString(line)
		}
	}
	list, err := os.CreateTemp("", "contents")
	if err != nil {
		return err
	}
	defer os.Remove(list.Name())
	if _, err := list.WriteString(wanted.String()); err != nil {
		return err
	}
	if err := list.Close(); err != nil {
		return err
	}
	return tool(ctx, database, nil, nil, "pg_restore", "--no-owner", "--exit-on-error", "--single-transaction",
		"--use-list="+list.Name(), "--dbname="+databaseName(database), copyFile)
}

func databaseName(database string) string {
	cfg, err := pgx.ParseConfig(database)
	if err != nil {
		return ""
	}
	return cfg.Database
}

// Options are for the two cases in which PlayBack stops and asks.
type Options struct {
	GoOn   bool      // entries may be lost, see errHidden
	BackTo time.Time // the moment to which Neon took the database back. A copy knows it by itself
}

// PlayBack makes a restored database safe to use. A restore on its own can hurt people: it brings
// back someone who deleted their account, makes a stolen old password work again, or erases a history
// whose owner had stopped that. So what people did since the copy is taken over. rules.go says what
// counts, for every kind of record.
//
// restored is the database that went back in time. present is the one it takes the place of, or the
// branch that Neon keeps of it; nil if it is lost, and then what happened since the copy can't be
// done again. It gives what a person should know about.
//
// It refuses when entries could be lost without a word, see lives.go.
func PlayBack(ctx context.Context, restored, present *pgx.Conn, o Options) (notes []string, err error) {
	if err := nobodyConnected(ctx, restored); err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, restored, func(tx pgx.Tx) error {
		copied, err := asOf(ctx, tx, o.BackTo)
		if err != nil {
			return err
		}
		notes = append(notes, "The new database is as it was on "+copied.UTC().Format("2 January 2006 at 15:04")+" UTC.")
		if time.Since(copied) > 26*time.Hour {
			notes = append(notes, "CHECK: that is more than a day ago. If there is a newer copy, stop here, delete the new database and bring that one back.")
		}
		if time.Since(copied) > platform.JournalKept && present != nil {
			return fmt.Errorf("this is from %s, older than the journal goes back (8 days). Deleted accounts would come back", copied.Format("2 January"))
		}
		here, err := livesOf(ctx, tx)
		if err != nil {
			return err
		}
		earlier := here.next(copied, nil, time.Now())
		if present == nil {
			notes = append(notes, "Without the present database, accounts deleted since the copy are back, and earlier passwords work again.")
		} else {
			there, err := livesOf(ctx, present)
			if err != nil {
				return err
			}
			said, err := join(ctx, tx, present, here, there, copied, o.GoOn)
			if err != nil {
				return err
			}
			earlier = here.next(copied, &there, time.Now())
			notes = append(notes, said...)
		}
		if err := afterwards(ctx, tx, earlier); err != nil {
			return err
		}
		counted, err := compare(ctx, tx, present)
		notes = append(notes, counted...)
		return err
	})
	return notes, err
}

// join takes over from the present database what a restore must not undo.
func join(ctx context.Context, tx pgx.Tx, present *pgx.Conn, here, there lives, copied time.Time, goOn bool) (notes []string, err error) {
	entries, deeds, err := together(ctx, tx, here, there, copied)
	if err != nil {
		return nil, err
	}
	old, err := look(ctx, tx)
	if err != nil {
		return nil, err
	}
	now, err := look(ctx, present)
	if err != nil {
		return nil, err
	}
	r := decide(old, now, deeds, time.Now())
	if entries.Before(copied) { // this one lived on after they parted
		if len(r.hidden) > 0 && !goOn {
			return nil, errHidden(r.hidden)
		}
		notes = append(notes, "The present database had itself been brought back, from an earlier moment than this copy. Of each password, address and vault the newest counts. Entries that only the present one has come back from the phones that hold them.")
	}
	if err := r.apply(ctx, tx); err != nil {
		return nil, err
	}
	if err := copyLines(ctx, tx, present); err != nil {
		return nil, err
	}
	if err := copyEmails(ctx, tx, present); err != nil {
		return nil, err
	}
	notes = append(notes, r.notes...)

	// The wraps lead from key to key, down to these records. One is needed for each key in between. A key from a browser
	// has none, and there it ends.
	var stranded int
	if err := tx.QueryRow(ctx, `SELECT count(DISTINCT r.user_id) FROM vault.record r JOIN vault.vault v USING (user_id)
		WHERE r.key_number < v.key_number AND v.key_number - r.key_number > (SELECT count(*) FROM jsonb_array_elements(coalesce(v.earlier_wraps, '[]')) w
			WHERE (w->>'key_number')::int > r.key_number AND w->>'previous_wrap' IS NOT NULL)`).Scan(&stranded); err != nil {
		return nil, err
	}
	if stranded > 0 {
		notes = append(notes, fmt.Sprintf("%d accounts hold records that their present key doesn't lead to, mostly from before a key that was made in a browser. Only a device that still has them can send them again.", stranded))
	}
	_, err = tx.Exec(ctx, `UPDATE platform.meta SET joined_with = $1::uuid`, there.name)
	return notes, err
}

// nobodyConnected: a server that is still running would write into the past.
func nobodyConnected(ctx context.Context, db *pgx.Conn) error {
	var n int
	err := db.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid() AND backend_type = 'client backend'`).Scan(&n)
	if err == nil && n > 0 {
		return fmt.Errorf("%d other connections are open. Stop both servers first", n)
	}
	return err
}

// afterwards is needed after every restore, whatever the journal says.
func afterwards(ctx context.Context, tx pgx.Tx, earlier map[string]lived) error {
	if _, err := tx.Exec(ctx, `DELETE FROM platform.earlier_life`); err != nil {
		return err
	}
	for name, x := range earlier {
		if _, err := tx.Exec(ctx, `INSERT INTO platform.earlier_life (generation, began, until, joined)
			VALUES ($1::uuid, $2, nullif($3::timestamptz, '0001-01-01Z'), nullif($4::timestamptz, '0001-01-01Z'))`, name, x.began, x.until, x.joined); err != nil {
			return err
		}
	}
	for _, sql := range []string{
		// Everything that waits starts its 14 days again, with a new notice: its owner may have stopped it.
		`DELETE FROM mail.outbox WHERE kind LIKE '%_waiting'`,
		`UPDATE accounts.email_change SET due_at = date_trunc('second', now()) + interval '14 days', notified_at = NULL`,
		`INSERT INTO mail.outbox (user_id, kind, params) SELECT user_id, 'email_change_waiting',
			jsonb_build_object('due', to_char(due_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')) FROM accounts.email_change`,
		// What was getting ready belongs to a time that is gone. And what was set aside isn't in a copy, so it
		// can't be put back.
		`DELETE FROM vault.next`,
		`DELETE FROM vault.removal WHERE put_back IS NOT NULL`,
		`UPDATE vault.removal SET due_at = date_trunc('second', now()) + interval '14 days', notified_at = NULL`,
		`INSERT INTO mail.outbox (user_id, kind, params) SELECT user_id, CASE kind WHEN 'account' THEN 'account_deletion_waiting' ELSE 'vault_removal_waiting' END,
			jsonb_build_object('due', to_char(due_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')) FROM vault.removal`,
		// Numbers given out after the copy must not be given out again.
		`UPDATE vault.vault SET last_revision = last_revision + 1000000`,
		// Devices see another generation, read everything again and send what is missing.
		`UPDATE platform.meta SET generation = gen_random_uuid(), began = now(), copied_at = NULL`,
		// Everyone signs in again.
		`UPDATE accounts.account SET token_version = token_version + 1`,
		`DELETE FROM accounts.session`,
		`DELETE FROM accounts.code`,
	} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}
