package backup

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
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

// entry is one line of the journal that has to be played back.
type entry struct {
	id   int64
	kind string
}

// PlayBack makes a restored database safe to use. A restore on its own can hurt people: it brings
// back someone who deleted their account, makes a stolen old password work again, or erases a history
// whose owner had stopped that. So what the journal has since the copy is done again, in order.
//
// restored is the database that went back in time. present is the one it takes the place of, or the
// branch that Neon keeps of it; nil if it is lost, and then what happened since the copy can't be
// done again. It gives what a person should know about.
//
// It refuses when entries could be lost without a word, see checkLives. goOn is for whoever knows that and
// wants it all the same.
func PlayBack(ctx context.Context, restored, present *pgx.Conn, goOn bool) (notes []string, err error) {
	if err := nobodyConnected(ctx, restored); err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, restored, func(tx pgx.Tx) error {
		copied, exact, err := asOf(ctx, tx)
		if err != nil {
			return err
		}
		if exact {
			notes = append(notes, "This copy was made on "+copied.UTC().Format("2 January 2006 at 15:04")+" UTC.")
			if time.Since(copied) > 26*time.Hour {
				notes = append(notes, "CHECK: it is more than a day old. If there is a newer one, stop here, delete the new database and bring that one back.")
			}
		}
		if present == nil {
			notes = append(notes, "Without the present database, accounts deleted since the copy are back, and earlier passwords work again.")
		} else {
			apart, err := checkLives(ctx, tx, present, copied, goOn)
			if err != nil {
				return err
			}
			if apart {
				notes = append(notes, "The present database had itself been brought back from an earlier copy than this one. What happened in both is joined.")
			}
			if err := copyJournal(ctx, tx, present, copied, apart); err != nil {
				return err
			}
		}
		played, err := playAll(ctx, tx)
		if err != nil {
			return err
		}
		if present != nil {
			if err := copyLines(ctx, tx, present); err != nil {
				return err
			}
		}
		notes = append(notes, played...)
		if err := afterwards(ctx, tx, copied); err != nil {
			return err
		}
		counted, err := compare(ctx, tx, present)
		notes = append(notes, counted...)
		return err
	})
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

// copyJournal brings over the lines that the restored database doesn't have, and remembers which
// they are in a temporary table. apart: both went on by themselves for a while, so each may have given the
// same number to another line. Then those of the present one get new numbers and come last.
func copyJournal(ctx context.Context, tx pgx.Tx, present *pgx.Conn, copied time.Time, apart bool) error {
	if !copied.IsZero() && time.Since(copied) > platform.JournalKept {
		return fmt.Errorf("the copy is from about %s, older than the journal goes back (8 days). Deleted accounts would come back", copied.Format("2 January"))
	}
	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE playing (id bigint PRIMARY KEY) ON COMMIT DROP`); err != nil {
		return err
	}
	rows, err := present.Query(ctx, `SELECT id, user_id, kind, state::text, created_at FROM platform.journal ORDER BY id`)
	if err != nil {
		return err
	}
	type line struct {
		ID         int64
		User, Kind string
		State      string
		CreatedAt  time.Time
	}
	lines, err := pgx.CollectRows(rows, pgx.RowToStructByPos[line])
	if err != nil {
		return err
	}
	for _, x := range lines {
		if apart {
			if _, err := tx.Exec(ctx, `WITH added AS (INSERT INTO platform.journal (id, user_id, kind, state, created_at) OVERRIDING SYSTEM VALUE
				SELECT (SELECT max(id) + 1 FROM platform.journal), $2, $3, $4::text::jsonb, $5
				WHERE NOT EXISTS (SELECT 1 FROM platform.journal WHERE id = $1 AND user_id = $2 AND kind = $3 AND created_at = $5) RETURNING id)
				INSERT INTO playing SELECT id FROM added`, x.ID, x.User, x.Kind, x.State, x.CreatedAt); err != nil {
				return err
			}
			continue
		}
		// Not "newer than the newest one here": of two changes at the same moment, the one with the
		// lower number may have been saved later, and be missing.
		if _, err := tx.Exec(ctx, `WITH added AS (INSERT INTO platform.journal (id, user_id, kind, state, created_at) OVERRIDING SYSTEM VALUE
			VALUES ($1, $2, $3, $4::text::jsonb, $5) ON CONFLICT (id) DO NOTHING RETURNING id) INSERT INTO playing SELECT id FROM added`,
			x.ID, x.User, x.Kind, x.State, x.CreatedAt); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `SELECT setval(pg_get_serial_sequence('platform.journal', 'id'), greatest((SELECT max(id) FROM platform.journal), 1))`)
	return err
}

// again holds what to do for each kind of line. $1 is the line's id.
var again = map[string][]string{
	"account_deleted": {
		`DELETE FROM accounts.account WHERE id = (SELECT user_id FROM platform.journal WHERE id = $1)`,
		`DELETE FROM platform.journal WHERE user_id = (SELECT user_id FROM platform.journal WHERE id = $1) AND id < $1`,
	},
	"vault_removed": {
		`INSERT INTO vault.gone (user_id, vault_id, removed_at) SELECT j.user_id, (j.state->>'vault_id')::uuid, j.created_at FROM platform.journal j
			JOIN accounts.account u ON u.id = j.user_id WHERE j.id = $1 AND (j.state->>'on_purpose')::boolean ON CONFLICT DO NOTHING`,
		`DELETE FROM vault.vault v USING platform.journal j WHERE j.id = $1 AND v.user_id = j.user_id AND v.vault_id = (j.state->>'vault_id')::uuid`,
	},
	"vault_put": {
		`INSERT INTO vault.vault AS v (user_id, vault_id, version, key_number, recovery_wrap, previous_wrap, write_token_hash, previous_token_hash, last_next, earlier_wraps)
			SELECT j.user_id, (s->>'vault_id')::uuid, (s->>'version')::int, (s->>'key_number')::int, decode(s->>'recovery_wrap', 'base64'),
				decode(s->>'previous_wrap', 'base64'), decode(s->>'write_token_hash', 'base64'), decode(s->>'previous_token_hash', 'base64'), decode(s->>'last_next', 'base64'), s->'wraps'
			FROM platform.journal j JOIN accounts.account u ON u.id = j.user_id CROSS JOIN LATERAL (SELECT j.state AS s) x WHERE j.id = $1
			ON CONFLICT (user_id) DO UPDATE SET version = excluded.version, key_number = excluded.key_number, recovery_wrap = excluded.recovery_wrap,
				write_token_hash = excluded.write_token_hash, previous_token_hash = excluded.previous_token_hash,
				previous_wrap = excluded.previous_wrap, last_next = excluded.last_next, earlier_wraps = excluded.earlier_wraps`,
	},
	"password_changed": {
		`UPDATE accounts.account u SET password = j.state->>'password', email_verified = u.email_verified OR coalesce((j.state->>'verified')::boolean, false) FROM platform.journal j WHERE j.id = $1 AND u.id = j.user_id`,
	},
	"email_changed": {
		`UPDATE accounts.account u SET email = j.state->>'email', email_verified = true FROM platform.journal j WHERE j.id = $1 AND u.id = j.user_id`,
	},
	"removal_stopped": {
		`DELETE FROM accounts.email_change e USING platform.journal j WHERE j.id = $1 AND e.user_id = j.user_id`,
		`DELETE FROM vault.removal r USING platform.journal j WHERE j.id = $1 AND r.user_id = j.user_id`,
		`INSERT INTO vault.hold (user_id, until) SELECT j.user_id, (j.state->>'held_until')::timestamptz FROM platform.journal j JOIN accounts.account a ON a.id = j.user_id
			WHERE j.id = $1 ON CONFLICT (user_id) DO UPDATE SET until = excluded.until`,
	},
}

// copyLines takes over the highest line of each vault. After a restore, records of an older key can be
// back beside the newest keys. They are set aside at the first new line, and by then every device should
// have had time to send what it has. So a line that has been must not count as a new one.
func copyLines(ctx context.Context, tx pgx.Tx, present *pgx.Conn) error {
	rows, err := present.Query(ctx, `SELECT vault_id::text, line FROM vault.vault WHERE line > 0`)
	if err != nil {
		return err
	}
	var ids []string
	var lines []int32
	var id string
	var line int32
	if _, err := pgx.ForEachRow(rows, []any{&id, &line}, func() error {
		ids, lines = append(ids, id), append(lines, line)
		return nil
	}); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE vault.vault v SET line = greatest(v.line, p.line)
		FROM unnest($1::text[], $2::int[]) AS p(id, line) WHERE v.vault_id = p.id::uuid`, ids, lines)
	return err
}

func playAll(ctx context.Context, tx pgx.Tx) (notes []string, err error) {
	var playing bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('pg_temp.playing') IS NOT NULL`).Scan(&playing); err != nil || !playing {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT id, kind FROM platform.journal JOIN playing USING (id) ORDER BY id`)
	if err != nil {
		return nil, err
	}
	lines, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (x entry, err error) { return x, row.Scan(&x.id, &x.kind) })
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, x := range lines {
		steps, known := again[x.kind]
		if !known {
			return nil, fmt.Errorf("line %d of the journal is of a kind that can't be played back: %s", x.id, x.kind)
		}
		for _, sql := range steps {
			if _, err := tx.Exec(ctx, sql, x.id); err != nil {
				return nil, fmt.Errorf("line %d of the journal (%s): %w", x.id, x.kind, err)
			}
		}
		counts[x.kind]++
	}
	for _, kind := range slices.Sorted(maps.Keys(counts)) {
		notes = append(notes, fmt.Sprintf("Done again: %s, %d times.", kind, counts[kind]))
	}
	// The wraps lead from key to key, down to these records. A key from a browser has none, and there it ends.
	var stranded int
	if err := tx.QueryRow(ctx, `SELECT count(DISTINCT r.user_id) FROM vault.record r JOIN vault.vault v USING (user_id)
		WHERE r.key_number < v.key_number AND EXISTS (SELECT 1 FROM jsonb_array_elements(v.earlier_wraps) w
			WHERE (w->>'key_number')::int > r.key_number AND w->>'previous_wrap' IS NULL)`).Scan(&stranded); err != nil {
		return nil, err
	}
	if stranded > 0 {
		notes = append(notes, fmt.Sprintf("%d accounts hold records from before a key that was made in a browser. Only a device that still has them can send them again.", stranded))
	}
	return notes, nil
}

// afterwards is needed after every restore, whatever the journal says.
func afterwards(ctx context.Context, tx pgx.Tx, copied time.Time) error {
	// Devices see another generation, read everything again and send what is missing.
	if _, err := tx.Exec(ctx, `INSERT INTO platform.earlier_life (generation, until) SELECT generation, $1 FROM platform.meta
		ON CONFLICT (generation) DO UPDATE SET until = excluded.until`, copied); err != nil {
		return err
	}
	for _, sql := range []string{
		// Of a vault's locked keys, a password and an email, only the newest line stays, as platform.note has it.
		`DELETE FROM platform.journal j WHERE kind IN ('vault_put', 'password_changed', 'email_changed')
			AND EXISTS (SELECT 1 FROM platform.journal n WHERE n.user_id = j.user_id AND n.id > j.id AND (n.kind = j.kind OR j.kind = 'vault_put' AND n.kind = 'vault_removed'))`,
		// Everything that waits starts its 14 days again, with a new notice: its owner may have stopped it.
		`DELETE FROM mail.outbox WHERE kind LIKE '%_waiting'`,
		`UPDATE accounts.email_change SET due_at = date_trunc('second', now()) + interval '14 days', requested_at = now(), notified_at = NULL`,
		`INSERT INTO mail.outbox (user_id, kind, params) SELECT user_id, 'email_change_waiting',
			jsonb_build_object('due', to_char(due_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')) FROM accounts.email_change`,
		// What was getting ready belongs to a time that is gone. And what was set aside isn't in a copy, so it
		// can't be put back.
		`DELETE FROM vault.next`,
		`DELETE FROM vault.removal WHERE put_back IS NOT NULL`,
		`UPDATE vault.removal SET due_at = date_trunc('second', now()) + interval '14 days', requested_at = now(), notified_at = NULL`,
		`INSERT INTO mail.outbox (user_id, kind, params) SELECT user_id, CASE kind WHEN 'account' THEN 'account_deletion_waiting' ELSE 'vault_removal_waiting' END,
			jsonb_build_object('due', to_char(due_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')) FROM vault.removal`,
		// Numbers given out after the copy must not be given out again.
		`UPDATE vault.vault SET last_revision = last_revision + 1000000`,
		`UPDATE platform.meta SET generation = gen_random_uuid(), copied_at = NULL`,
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
