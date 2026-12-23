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
// Then both hold something that the other doesn't. For most accounts that is no problem: the phones read
// everything again and join it. But a device that has once read everything under a new key takes nothing in
// that is locked with an earlier one, or whoever stole that key could slip entries in. So if somebody made a
// new key in between, entries that only the later copy has would be there and never be shown.

// asOf gives the moment that a database was brought back to. Only a copy says it exactly. After Neon has taken
// the database back in time, it is the last thing that is known to have happened, so rather too early.
func asOf(ctx context.Context, tx pgx.Tx) (t time.Time, exact bool, err error) {
	err = tx.QueryRow(ctx, `SELECT coalesce(copied_at, greatest((SELECT max(created_at) FROM platform.journal), (SELECT max(last_ok_at) FROM platform.job_run)), 'epoch'),
		copied_at IS NOT NULL FROM platform.meta`).Scan(&t, &exact)
	return t, exact, err
}

// checkLives says whether the two went on apart from each other, and refuses if entries could be lost by it.
func checkLives(ctx context.Context, tx pgx.Tx, present *pgx.Conn, copied time.Time, goOn bool) (apart bool, err error) {
	var generation string
	if err := tx.QueryRow(ctx, `SELECT generation::text FROM platform.meta`).Scan(&generation); err != nil {
		return false, err
	}
	// The present one holds everything of this copy if it is the same life, or grew out of it at that moment or later.
	var holds bool
	if err := present.QueryRow(ctx, `SELECT generation = $1::uuid OR EXISTS (SELECT 1 FROM platform.earlier_life WHERE generation = $1::uuid AND until >= $2)
		FROM platform.meta`, generation, copied).Scan(&holds); err != nil || holds {
		return false, err
	}
	rows, err := present.Query(ctx, `SELECT vault_id::text, write_token_hash, a.email FROM vault.vault v JOIN accounts.account a ON a.id = v.user_id`)
	if err != nil {
		return true, err
	}
	type vault struct {
		ID    string
		Token []byte
		Email string
	}
	vaults, err := pgx.CollectRows(rows, pgx.RowToStructByPos[vault])
	if err != nil {
		return true, err
	}
	emails := []string{}
	for _, v := range vaults {
		var another bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vault.vault WHERE vault_id = $1::uuid AND write_token_hash <> $2)`, v.ID, v.Token).Scan(&another); err != nil {
			return true, err
		}
		if another {
			emails = append(emails, v.Email)
		}
	}
	if len(emails) == 0 || goOn {
		return true, nil
	}
	return true, errors.New(fmt.Sprintf("stopped, and nothing is changed yet. The present database was itself brought back from an earlier copy than this one, "+
		"and since then %d of its accounts got a new key:\n  %s\n", len(emails), strings.Join(emails, "\n  ")) +
		"What only this copy holds of theirs would be in the new database, and their devices would never show it. " +
		"First ask them to open the app on every phone and browser that they still have. Those send what they hold by themselves. " +
		"Then either stay with the present database, or go on with: GO_ON=entries-may-be-lost backup play-back")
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
