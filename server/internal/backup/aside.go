package backup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// When a new key takes the place of a vault, the old one is set aside for 7 days. This is for a mistake in the
// app. Nobody can check here whether the right entries are in it: they are locked. So nothing is deleted, and
// it is only done when the person has asked for it.

// Aside is one vault that was set aside.
type Aside struct {
	Key     int // the number of its key, and the name by which it is asked for
	Since   time.Time
	Records int
	hasCode bool
}

func asides(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, email string) ([]Aside, error) {
	rows, err := db.Query(ctx, `SELECT key_number, since, (SELECT count(*) FROM vault.aside_record r WHERE r.user_id = x.user_id AND vault_key = x.key_number AND r.id IS NOT NULL), recovery_wrap IS NOT NULL
		FROM vault.aside x JOIN accounts.account a ON a.id = x.user_id WHERE a.email = $1 ORDER BY since, key_number`, strings.ToLower(email))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (x Aside, err error) {
		return x, row.Scan(&x.Key, &x.Since, &x.Records, &x.hasCode)
	})
}

// ListAside says what is there for somebody, the oldest first.
func ListAside(ctx context.Context, db *pgx.Conn, email string) ([]Aside, error) {
	return asides(ctx, db, email)
}

// PutBack brings back what was set aside under this key.
//
// If the present key is the very next one, it leads to the old one. Then the old records come back at once,
// beside the present ones, as after a restore. A device that is set up anew with the present code opens them
// and joins them with the rest.
//
// Otherwise the whole old vault has to take the present one's place, and its old code counts again. Somebody
// who saw that code, or has the lost phone, may be the one who asks. So this waits 14 days like a removal, an
// email tells the person, and any device with the present key can stop it. The running server does the rest.
func PutBack(ctx context.Context, db *pgx.Conn, email string, key int) (note string, err error) {
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var user string
		var last int64
		var present int
		var leads, waits, held bool
		err := tx.QueryRow(ctx, `SELECT v.user_id, v.last_revision, v.key_number, v.previous_wrap IS NOT NULL, EXISTS (SELECT 1 FROM vault.removal r WHERE r.user_id = v.user_id),
				EXISTS (SELECT 1 FROM vault.hold h WHERE h.user_id = v.user_id AND until > now())
			FROM vault.vault v JOIN accounts.account a ON a.id = v.user_id WHERE a.email = $1 FOR UPDATE OF v`, strings.ToLower(email)).Scan(&user, &last, &present, &leads, &waits, &held)
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("nobody with this address has a vault")
		}
		if err != nil {
			return err
		}
		list, err := asides(ctx, tx, email)
		if err != nil {
			return err
		}
		var x *Aside
		for i := range list {
			if list[i].Key == key {
				x = &list[i]
			}
		}
		if x == nil {
			return errors.New("nothing is set aside for them under this key")
		}
		if leads && key == present-1 {
			note = fmt.Sprintf("%d records with key %d, set aside on %s, are back beside the present ones. Now they have to install the app again and use their present code.",
				x.Records, key, x.Since.Format("2 January"))
			// As in replaceVault, internal/vault/next.go: from a round number on, and no more than 1 MB for each.
			_, err := tx.Exec(ctx, `WITH back AS (INSERT INTO vault.record (user_id, id, revision, key_number, box)
					SELECT user_id, id, $3 + (sum(octet_length(box)) OVER (ORDER BY id) - 1) / 983040, key_number, box
					FROM vault.aside_record WHERE user_id = $1 AND vault_key = $2 AND id IS NOT NULL ORDER BY id ON CONFLICT DO NOTHING RETURNING revision)
				UPDATE vault.vault SET last_revision = greatest($3, (SELECT max(revision) FROM back)) WHERE user_id = $1`, user, key, (last/1000+1)*1000)
			return err
		}
		switch {
		case !x.hasCode:
			return errors.New("this was set aside after a restore, so it has no code of its own, and the present key doesn't lead to it")
		case waits:
			return errors.New("something else of theirs is waiting already")
		case held:
			return errors.New("one of their devices stopped something like this in the last 30 days")
		}
		due := time.Now().UTC().Add(14 * 24 * time.Hour).Truncate(time.Second)
		if _, err := tx.Exec(ctx, `INSERT INTO vault.removal (user_id, kind, put_back, due_at) VALUES ($1, 'put_back', $2, $3)`, user, key, due); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mail.outbox (user_id, kind, params) VALUES ($1, 'vault_put_back_waiting', $2)`, user, map[string]string{"due": due.Format(time.RFC3339)}); err != nil {
			return err
		}
		note = fmt.Sprintf("The vault with key %d, set aside on %s, takes the place of the present one (key %d) 14 days after an email has told them, unless one of their devices stops it. "+
			"Then every device is signed out, and they have to install the app again and use the code they had then. The server sends the email within an hour, if it is awake.",
			key, x.Since.Format("2 January"), present)
		return nil
	})
	return note, err
}
