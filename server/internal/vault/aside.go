package vault

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// What a new key took the place of is set aside for 7 days, as a net under a mistake in the app. No request
// gives it out. Whoever runs the server can have it put back with `backup put-back`, when the person asks.

// setAside keeps the vault under its present key, or, after a restore, what is still there under older ones.
// At most two are kept, the first and the newest: the first is from before whatever went wrong. One that
// somebody has asked for stays too.
func setAside(ctx context.Context, tx pgx.Tx, v *vaultRow, number int) error {
	recoveryWrap, previousWrap, tokenHash := v.recoveryWrap, v.previousWrap, v.tokenHash
	if number != v.keyNumber { // a restore brought those records back without their vault
		recoveryWrap, previousWrap, tokenHash = nil, nil, nil
	}
	for _, step := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM vault.aside WHERE user_id = $1 AND key_number = $2`, []any{number}},
		{`DELETE FROM vault.aside a WHERE user_id = $1 AND NOT ` + asked + ` AND (` + tooOld + ` OR key_number IN
			(SELECT key_number FROM vault.aside WHERE user_id = $1 AND since >= (now() AT TIME ZONE 'UTC')::date - 7 ORDER BY since, key_number OFFSET 1))`, nil},
		{`INSERT INTO vault.aside (user_id, key_number, recovery_wrap, previous_wrap, write_token_hash) VALUES ($1, $2, $3, $4, $5)`,
			[]any{number, recoveryWrap, previousWrap, tokenHash}},
		{`INSERT INTO vault.aside_record (user_id, vault_key, id, key_number, box)
			SELECT user_id, $2::int, id, key_number, box FROM vault.record WHERE user_id = $1 AND key_number <= $2 ORDER BY id`, []any{number}},
		{`INSERT INTO vault.aside_record (user_id, vault_key, id, key_number, box)
			SELECT user_id, $2::int, NULL::bytea, key_number, box FROM vault.now WHERE user_id = $1 AND key_number <= $2
			UNION ALL SELECT user_id, $2::int, NULL::bytea, key_number, box FROM vault.now_older WHERE user_id = $1 AND kind = 4 AND key_number <= $2`, []any{number}},
	} {
		if _, err := tx.Exec(ctx, step.sql, append([]any{v.user}, step.args...)...); err != nil {
			return err
		}
	}
	return nil
}

const (
	asked  = `EXISTS (SELECT 1 FROM vault.removal r WHERE r.user_id = a.user_id AND r.put_back = a.key_number)`
	tooOld = `a.since < (now() AT TIME ZONE 'UTC')::date - 7`
)

// putBack lets the vault that was set aside take the present one's place, after its 14 days of waiting. Its
// code and its key count again, so every device is signed out: one of them may be the reason for the new key.
func putBack(ctx context.Context, tx pgx.Tx, v *vaultRow, number int) error {
	var there bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vault.aside WHERE user_id = $1 AND key_number = $2 AND recovery_wrap IS NOT NULL)`, v.user, number).Scan(&there); err != nil {
		return err
	} else if !there {
		_, err := tx.Exec(ctx, `DELETE FROM vault.removal WHERE user_id = $1`, v.user)
		return err
	}
	if err := setAside(ctx, tx, v, v.keyNumber); err != nil {
		return err
	}
	first := nextThousand(v.lastRevision)
	for _, step := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM vault.record WHERE user_id = $1`, nil},
		{`DELETE FROM vault.now WHERE user_id = $1`, nil},
		{`DELETE FROM vault.now_older WHERE user_id = $1`, nil},
		{`DELETE FROM vault.next WHERE user_id = $1`, nil},
		{`DELETE FROM vault.transfer WHERE user_id = $1`, nil},
		{`DELETE FROM vault.removal WHERE user_id = $1`, nil},
		{`INSERT INTO vault.record (user_id, id, revision, key_number, box) SELECT user_id, id, $3 + ` + pageOf + `, key_number, box
			FROM vault.aside_record WHERE user_id = $1 AND vault_key = $2 AND id IS NOT NULL ORDER BY id`, []any{number, first}},
		{`INSERT INTO vault.now (user_id, tag, key_number, box) SELECT user_id, uuid_send(gen_random_uuid()), key_number, box
			FROM vault.aside_record WHERE user_id = $1 AND vault_key = $2 AND id IS NULL LIMIT 1`, []any{number}},
		{`UPDATE vault.vault v SET version = version + 1, key_number = a.key_number, recovery_wrap = a.recovery_wrap, previous_wrap = a.previous_wrap,
			write_token_hash = a.write_token_hash, previous_token_hash = NULL, last_next = NULL, earlier_wraps = NULL,
			last_revision = greatest($3, (SELECT max(revision) FROM vault.record WHERE user_id = $1))
			FROM vault.aside a WHERE v.user_id = $1 AND a.user_id = $1 AND a.key_number = $2`, []any{number, first}},
		{`DELETE FROM vault.aside WHERE user_id = $1 AND key_number = $2`, []any{number}},
		{`SELECT accounts.sign_out_others($1, '')`, nil},
	} {
		if _, err := tx.Exec(ctx, step.sql, append([]any{v.user}, step.args...)...); err != nil {
			return err
		}
	}
	if _, err := noteKeys(ctx, tx, v.user); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE platform.meta SET copy_wanted_at = now()`) // as after every new key
	return err
}
