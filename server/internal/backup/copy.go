// Package backup makes locked copies of the whole database and brings one back.
//
// It is used once a night, or by hand, through the command in cmd/backup, never by the running server.
package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
)

// leftOut are tables whose rows are not in a copy: sessions that could be used, codes, keys on their
// way to another device, counts, keys that are only getting ready, and vaults that were set aside.
// After a restore everyone signs in again, so nobody misses them.
var leftOut = []string{`accounts.session`, `accounts.code`, `accounts.failed_sign_in`, `platform.rate_limit`, `vault.transfer`,
	`vault.next`, `vault.next_record`, `vault.aside`, `vault.aside_record`}

// inOrder are tables that are put in the order of an index before they are copied. pg_dump writes rows
// as they lie in the file, and there the one that was saved last lies last. So a copy would show who saved
// before whom, though it holds no date.
var inOrder = [][2]string{
	{`vault.vault`, `vault_pkey`}, {`vault.record`, `record_pkey`}, {`vault.older`, `older_in_order`}, {`vault.now`, `now_pkey`}, {`vault.now_older`, `now_older_in_order`},
}

// Copy writes the whole database to out, locked for the one who holds the secret half of the key.
//
// database needs only the user copies_app, who can change nothing. work is an empty database on the computer
// where this runs. The tables are put in order there, so the real one is never held up.
func Copy(ctx context.Context, database, work, publicKey string, out io.Writer) error {
	to, err := age.ParseX25519Recipient(strings.TrimSpace(publicKey))
	if err != nil {
		return errors.New("BACKUP_KEY is not a public key (it starts with age1)")
	}
	open, err := os.CreateTemp("", "copy")
	if err != nil {
		return err
	}
	defer os.Remove(open.Name())
	defer open.Close()
	args := []string{"--format=custom", "--compress=none", "--no-owner", "--lock-wait-timeout=30s"}
	for _, table := range leftOut {
		args = append(args, "--exclude-table-data="+table)
	}
	if err := tool(ctx, database, nil, open, "pg_dump", args...); err != nil {
		return err
	}
	if err := Restore(ctx, work, open.Name()); err != nil {
		return fmt.Errorf("the work database: %w", err)
	}
	if err := putInOrder(ctx, work); err != nil {
		return fmt.Errorf("the tables could not be put in order: %w", err)
	}
	locked, err := age.Encrypt(out, to)
	if err != nil {
		return err
	}
	if err := tool(ctx, work, nil, locked, "pg_dump", "--format=custom", "--no-owner"); err != nil {
		return err
	}
	return locked.Close() // writes the last piece; without it the copy can't be opened
}

// Wanted says whether the server has asked for a copy since the last one. It does that after somebody made
// a new key in a browser: earlier copies can't be opened with their new code.
func Wanted(ctx context.Context, database string, last time.Time) (wanted bool, err error) {
	db, err := pgx.Connect(ctx, database)
	if err != nil {
		return false, err
	}
	defer db.Close(ctx)
	err = db.QueryRow(ctx, `SELECT coalesce(copy_wanted_at > $1, false) FROM platform.meta`, last).Scan(&wanted)
	return wanted, err
}

func putInOrder(ctx context.Context, database string) error {
	db, err := pgx.Connect(ctx, database)
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	for _, x := range inOrder {
		if _, err := db.Exec(ctx, `CLUSTER `+x[0]+` USING `+x[1]); err != nil {
			return err
		}
	}
	return nil
}

// Unlock opens a copy into a file. A copy that was cut short or changed is refused.
func Unlock(in io.Reader, secretKey string, out io.Writer) error {
	mine, err := age.ParseX25519Identity(strings.TrimSpace(secretKey))
	if err != nil {
		return errors.New("this is not a secret key (it starts with AGE-SECRET-KEY-)")
	}
	open, err := age.Decrypt(in, mine)
	if err != nil {
		return fmt.Errorf("the copy doesn't open with this key: %w", err)
	}
	if _, err = io.Copy(out, open); err != nil {
		return fmt.Errorf("the copy is damaged: %w", err)
	}
	return nil
}

// tool runs one of Postgres's own programs. The address goes in through the environment, because
// everyone on a computer can see the words a program was started with.
func tool(ctx context.Context, database string, in io.Reader, out io.Writer, name string, args ...string) error {
	cfg, err := pgx.ParseConfig(database)
	if err != nil {
		return errors.New("the database's address can't be read")
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "PGHOST="+cfg.Host, fmt.Sprintf("PGPORT=%d", cfg.Port), "PGUSER="+cfg.User,
		"PGPASSWORD="+cfg.Password, "PGDATABASE="+cfg.Database)
	if cfg.Host != "localhost" && cfg.Host != "127.0.0.1" {
		cmd.Env = append(cmd.Env, "PGSSLMODE=require") // never readable on the way
	}
	var said bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, &said
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w\n%s", name, err, strings.TrimSpace(said.String()))
	}
	return nil
}
