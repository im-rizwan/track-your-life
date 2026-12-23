package backup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// PutBack is for a mistake in the app. When a new key takes the place of a vault, the old one is set aside
// for 7 days, and this brings its entries back. Nobody can check here whether they are the right ones: they
// are locked. So nothing is deleted, and it is only done when the person has asked for it.
//
// Usually the old records come back beside the present ones, as after a restore. A device that is set up
// anew with the present code opens them through the key before, and joins them with the rest. There is no
// such way after a new key from a browser, or when another key came in between. Then the whole old vault
// takes the present one's place, and is opened with the code of that time. The present one is set aside.
//
// n is 1 for the first vault of the last 7 days, and 2 for the newest, if there are two.
func PutBack(ctx context.Context, db *pgx.Conn, email string, n int) (note string, err error) {
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var user string
		var last int64
		var beside bool // the present key leads to the one that is asked for
		err := tx.QueryRow(ctx, `SELECT v.user_id, v.last_revision, v.previous_wrap IS NOT NULL AND $2 = (SELECT max(n) FROM vault.aside x WHERE x.user_id = v.user_id)
			FROM vault.vault v JOIN accounts.account a ON a.id = v.user_id WHERE a.email = $1 FOR UPDATE OF v`, strings.ToLower(email), n).Scan(&user, &last, &beside)
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("nobody with this address has a vault")
		}
		if err != nil {
			return err
		}
		var since time.Time
		var hasCode bool
		var records int
		err = tx.QueryRow(ctx, `SELECT since, recovery_wrap IS NOT NULL, (SELECT count(*) FROM vault.aside_record r WHERE r.user_id = a.user_id AND r.n = a.n AND id IS NOT NULL)
			FROM vault.aside a WHERE user_id = $1 AND n = $2`, user, n).Scan(&since, &hasCode, &records)
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("nothing is set aside for them under this number")
		}
		if err != nil {
			return err
		}
		do := func(sql string, args ...any) {
			if err == nil {
				_, err = tx.Exec(ctx, sql, args...)
			}
		}
		// As in replaceVault, internal/vault/next.go: a round number, and no more than 1 MB for each.
		first := (last/1000 + 1) * 1000
		const back = `INSERT INTO vault.record (user_id, id, revision, key_number, box)
			SELECT user_id, id, $2 + (sum(octet_length(box)) OVER (ORDER BY id) - 1) / 983040, key_number, box FROM old_record WHERE user_id = $1 AND id IS NOT NULL ORDER BY id
			ON CONFLICT DO NOTHING`
		do(`CREATE TEMP TABLE old_vault ON COMMIT DROP AS TABLE vault.aside WITH NO DATA`)
		do(`CREATE TEMP TABLE old_record ON COMMIT DROP AS TABLE vault.aside_record WITH NO DATA`)
		do(`INSERT INTO old_vault SELECT * FROM vault.aside WHERE user_id = $1 AND n = $2`, user, n)
		do(`INSERT INTO old_record SELECT * FROM vault.aside_record WHERE user_id = $1 AND n = $2`, user, n)
		if beside {
			note = fmt.Sprintf("%d records from before %s are back beside the present ones. Now they have to install the app again and use their present code.", records, since.Format("2 January"))
		} else {
			if !hasCode {
				return errors.New("this was set aside after a restore and has no code of its own")
			}
			note = fmt.Sprintf("The vault from before %s is back with its %d records, and the present one is set aside in its place. "+
				"Now they have to install the app again and use the code they had then.", since.Format("2 January"), records)
			do(`DELETE FROM vault.aside WHERE user_id = $1 AND n = $2`, user, n)
			do(`INSERT INTO vault.aside (user_id, n, key_number, recovery_wrap, previous_wrap, write_token_hash)
				SELECT user_id, $2::smallint, key_number, recovery_wrap, previous_wrap, write_token_hash FROM vault.vault WHERE user_id = $1`, user, n)
			do(`INSERT INTO vault.aside_record (user_id, n, id, key_number, box) SELECT user_id, $2::smallint, id, key_number, box FROM vault.record WHERE user_id = $1
				UNION ALL SELECT user_id, $2::smallint, NULL::bytea, key_number, box FROM vault.now WHERE user_id = $1`, user, n)
			for _, table := range []string{`record`, `now`, `now_older`, `next`, `transfer`} {
				do(`DELETE FROM vault.`+table+` WHERE user_id = $1`, user)
			}
			do(`UPDATE vault.vault v SET version = version + 1, key_number = o.key_number, recovery_wrap = o.recovery_wrap, previous_wrap = o.previous_wrap,
				write_token_hash = o.write_token_hash, previous_token_hash = NULL FROM old_vault o WHERE v.user_id = $1`, user)
			do(`INSERT INTO vault.now (user_id, tag, key_number, box) SELECT user_id, uuid_send(gen_random_uuid()), key_number, box FROM old_record WHERE user_id = $1 AND id IS NULL LIMIT 1`, user)
			// What a restore would put back is this vault from now on.
			do(`SELECT platform.note(user_id, 'vault_put', jsonb_build_object('vault_id', vault_id, 'version', version, 'key_number', key_number,
				'recovery_wrap', translate(encode(recovery_wrap, 'base64'), E'\n', ''), 'previous_wrap', translate(encode(previous_wrap, 'base64'), E'\n', ''),
				'write_token_hash', translate(encode(write_token_hash, 'base64'), E'\n', ''), 'previous_token_hash', NULL)) FROM vault.vault WHERE user_id = $1`, user)
		}
		do(back, user, first)
		do(`UPDATE vault.vault SET last_revision = greatest($2, (SELECT max(revision) FROM vault.record WHERE user_id = $1)) WHERE user_id = $1`, user, first)
		return err
	})
	return note, err
}
