package backup

import (
	"context"
	"maps"
	"slices"
	"time"

	"muhasabah/server/migrations"

	"github.com/jackc/pgx/v5"
)

// This file reads both databases for rules.go, and writes what it decided.

type reader interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func look(ctx context.Context, db reader) (*side, error) {
	s := &side{people: map[string]*person{}, holds: map[string]time.Time{}, removal: map[string]wish{}, address: map[string]wish{}, beside: map[string]*beside{}, kept: map[string]time.Time{}}
	// each asks, and calls row for every row that it puts into to.
	each := func(sql string, to []any, row func()) error {
		rows, err := db.Query(ctx, sql)
		if err != nil {
			return err
		}
		_, err = pgx.ForEachRow(rows, to, func() error { row(); return nil })
		return err
	}
	const asLine = `jsonb_build_object('vault_id', v.vault_id, 'version', v.version, 'key_number', v.key_number,
					'recovery_wrap', encode(v.recovery_wrap, 'base64'), 'previous_wrap', encode(v.previous_wrap, 'base64'), 'write_token_hash', encode(v.write_token_hash, 'base64'),
					'previous_token_hash', encode(v.previous_token_hash, 'base64'), 'last_next', encode(v.last_next, 'base64'), 'wraps', v.earlier_wraps)::text`
	var p person
	var keys *string
	if err := each(`SELECT a.id, a.email, a.password, a.email_verified, a.active, a.token_version, a.created_at, to_jsonb(a)->>'agreed', v.vault_id::text, v.write_token_hash,
				CASE WHEN v.vault_id IS NOT NULL THEN `+asLine+` END
			FROM accounts.account a LEFT JOIN vault.vault v ON v.user_id = a.id`,
		[]any{&p.ID, &p.Email, &p.Password, &p.Confirmed, &p.Active, &p.TokenVersion, &p.CreatedAt, &p.Agreed, &p.VaultID, &p.WriteTokenHash, &keys},
		func() {
			q := p
			q.WriteTokenHash = slices.Clone(p.WriteTokenHash)
			if keys != nil {
				q.Keys = []byte(*keys)
			}
			s.people[p.ID] = &q
		}); err != nil {
		return nil, err
	}
	// Either database can be from before migration 011, and then it has none beside.
	var b beside
	var besideKeys string
	var kept *time.Time
	if err := each(`SELECT v.vault_id::text, split_part(v.user_id, '+', 1), v.user_id, (to_jsonb(v)->>'turn')::int, (to_jsonb(v)->>'kept_until')::timestamptz, `+asLine+`
			FROM vault.vault v WHERE strpos(v.user_id, '+') > 0 OR to_jsonb(v)->>'kept_until' IS NOT NULL`,
		[]any{&b.ID, &b.Account, &b.Place, &b.Turn, &kept, &besideKeys}, func() {
			if kept != nil {
				s.kept[b.Account+"+"+b.ID] = *kept
			}
			if b.Place == b.Account { // it stood beside once
				return
			}
			c := b
			c.Keys = []byte(besideKeys)
			s.beside[b.ID] = &c
		}); err != nil {
		return nil, err
	}
	var x line
	var state string
	if err := each(`SELECT user_id, kind, state::text, created_at FROM platform.journal ORDER BY created_at, id`,
		[]any{&x.User, &x.Kind, &state, &x.CreatedAt}, func() { y := x; y.State = []byte(state); s.lines = append(s.lines, y) }); err != nil {
		return nil, err
	}
	var id string
	var until time.Time
	if err := each(`SELECT user_id, until FROM vault.hold`, []any{&id, &until}, func() { s.holds[id] = until }); err != nil {
		return nil, err
	}
	// A vault that was to be put back isn't here: what was set aside isn't in a copy.
	var w wish
	to := []any{&w.User, &w.What, &w.AskedAt}
	if err := each(`SELECT user_id, kind, requested_at FROM vault.removal WHERE put_back IS NULL`, to, func() { s.removal[w.User] = w }); err != nil {
		return nil, err
	}
	return s, each(`SELECT user_id, new_email, requested_at FROM accounts.email_change`, to, func() { s.address[w.User] = w })
}

// apply writes the result into the copy.
func (r *result) apply(ctx context.Context, tx pgx.Tx) error {
	// A copy can be from before migration 009, which only comes after this. By itself, because all of a batch is prepared
	// before any of it runs.
	if _, err := tx.Exec(ctx, `ALTER TABLE accounts.account ADD COLUMN IF NOT EXISTS agreed text`); err != nil {
		return err
	}
	// The same for vaults beside. The whole of 011 runs twice without harm.
	besideTables, err := migrations.Files.ReadFile("011_beside.sql")
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, string(besideTables)); err != nil {
		return err
	}
	all := &pgx.Batch{} // sent in one go, because the database may be far away
	do := func(sql string, args ...any) { all.Queue(sql, args...) }
	do(`DELETE FROM accounts.account WHERE id = ANY($1)`, r.delete)
	// Two people may have changed places, so first everybody steps aside.
	do(`UPDATE accounts.account SET email = 'moving ' || id`)
	for _, id := range slices.Sorted(maps.Keys(r.changed)) {
		p := r.changed[id]
		do(`UPDATE accounts.account SET email = $2, password = $3, email_verified = $4, token_version = $5 WHERE id = $1`, id, p.Email, p.Password, p.Confirmed, p.TokenVersion)
	}
	for _, p := range r.come {
		do(`INSERT INTO accounts.account (id, email, email_verified, password, active, token_version, created_at, agreed) VALUES ($1, $2, true, $3, $4, $5, $6, $7)`,
			p.ID, p.Email, p.Password, p.Active, p.TokenVersion, p.CreatedAt, p.Agreed)
	}

	do(`DELETE FROM vault.vault WHERE user_id = ANY($1)`, r.noVault)
	do(`DELETE FROM vault.vault WHERE vault_id = ANY($1::text[]::uuid[]) AND user_id <> account`, r.besideGone)
	for _, x := range r.erased {
		if x.onPurpose() {
			do(`INSERT INTO vault.gone (user_id, vault_id, removed_at) VALUES ($1, $2::uuid, $3) ON CONFLICT DO NOTHING`, accountOf(x.User), x.text("vault_id"), x.CreatedAt)
		}
	}
	put := map[string]string{} // the keys that count, by account, or by the place of a vault beside
	for id, x := range r.vaults {
		put[id] = string(x.State)
		// One that stood beside may have taken its account's place since the copy.
		do(`UPDATE vault.vault SET user_id = $1, turn = 0 WHERE account = $1 AND user_id <> $1 AND vault_id = $2::uuid`, id, x.text("vault_id"))
	}
	for _, b := range r.besidePut {
		put[b.Place] = string(b.Keys)
	}
	for _, id := range slices.Sorted(maps.Keys(put)) {
		state := put[id]
		// A box with the number of the present key, or a higher one, and yet of another key: nothing opens it again.
		for _, table := range []string{"record", "older", "now", "now_older"} {
			do(`DELETE FROM vault.`+table+` b USING vault.vault v, (SELECT $2::text::jsonb AS s) x WHERE v.user_id = $1 AND b.user_id = $1
				AND v.write_token_hash <> decode(s->>'write_token_hash', 'base64') AND b.key_number >= (s->>'key_number')::int`, id, state)
		}
		do(`INSERT INTO vault.vault (user_id, vault_id, version, key_number, recovery_wrap, previous_wrap, write_token_hash, previous_token_hash, last_next, earlier_wraps)
			SELECT $1, (s->>'vault_id')::uuid, (s->>'version')::int, (s->>'key_number')::int, decode(s->>'recovery_wrap', 'base64'),
				decode(s->>'previous_wrap', 'base64'), decode(s->>'write_token_hash', 'base64'), decode(s->>'previous_token_hash', 'base64'), decode(s->>'last_next', 'base64'), s->'wraps'
			FROM (SELECT $2::text::jsonb AS s) x
			ON CONFLICT (user_id) DO UPDATE SET version = excluded.version, key_number = excluded.key_number, recovery_wrap = excluded.recovery_wrap,
				write_token_hash = excluded.write_token_hash, previous_token_hash = excluded.previous_token_hash,
				previous_wrap = excluded.previous_wrap, last_next = excluded.last_next, earlier_wraps = excluded.earlier_wraps`, id, state)
		do(`DELETE FROM vault.gone g USING vault.vault v WHERE v.user_id = $1 AND g.user_id = v.account AND g.vault_id = v.vault_id`, id)
	}
	for _, b := range r.besidePut {
		do(`UPDATE vault.vault SET turn = $2 WHERE user_id = $1`, b.Place, b.Turn)
	}
	for place, until := range r.kept {
		do(`UPDATE vault.vault SET kept_until = $2 WHERE account || '+' || vault_id = $1`, place, until)
	}
	for id, until := range r.holds {
		do(`INSERT INTO vault.hold (user_id, until) VALUES ($1, $2) ON CONFLICT (user_id) DO UPDATE SET until = excluded.until`, id, until)
	}

	// afterwards gives each its 14 days.
	do(`DELETE FROM vault.removal`)
	for _, w := range r.removal {
		do(`INSERT INTO vault.removal (user_id, kind, requested_at, due_at) VALUES ($1, $2, $3, now())`, w.User, w.What, w.AskedAt)
	}
	do(`DELETE FROM accounts.email_change`)
	for _, w := range r.address {
		do(`INSERT INTO accounts.email_change (user_id, new_email, requested_at, due_at) VALUES ($1, $2, $3, now())`, w.User, w.What, w.AskedAt)
	}

	do(`DELETE FROM platform.journal`)
	for _, x := range r.journal {
		do(`INSERT INTO platform.journal (user_id, kind, state, created_at) VALUES ($1, $2, $3::text::jsonb, $4)`, x.User, x.Kind, string(x.State), x.CreatedAt)
	}
	return tx.SendBatch(ctx, all).Close()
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

// copyEmails takes over the notices that still have to go, and how many emails went on each day: the email
// service counts those too, whatever the copy says.
func copyEmails(ctx context.Context, tx pgx.Tx, present *pgx.Conn) error {
	if _, err := tx.Exec(ctx, `DELETE FROM mail.outbox`); err != nil {
		return err
	}
	for _, x := range [][2]string{
		{`SELECT coalesce(jsonb_agg(o ORDER BY id), '[]')::text FROM mail.outbox o`,
			`INSERT INTO mail.outbox (user_id, to_address, kind, params, attempts, next_try_at, created_at)
				SELECT user_id, to_address, kind, params, attempts, next_try_at, created_at FROM jsonb_populate_recordset(NULL::mail.outbox, $1::text::jsonb) o
				WHERE to_address IS NOT NULL OR EXISTS (SELECT 1 FROM accounts.account a WHERE a.id = o.user_id) ORDER BY o.id`},
		{`SELECT coalesce(jsonb_agg(s), '[]')::text FROM mail.sent s`,
			`INSERT INTO mail.sent AS s SELECT * FROM jsonb_populate_recordset(NULL::mail.sent, $1::text::jsonb) ON CONFLICT (day) DO UPDATE
				SET sign_ups = greatest(s.sign_ups, excluded.sign_ups), codes = greatest(s.codes, excluded.codes), warnings = greatest(s.warnings, excluded.warnings)`},
	} {
		var all string
		if err := present.QueryRow(ctx, x[0]).Scan(&all); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, x[1], all); err != nil {
			return err
		}
	}
	return nil
}
