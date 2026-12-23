// Package backup makes locked copies of the whole database and brings one back.
//
// It is used by hand or once a night by the command in cmd/backup, never by the running server. It
// signs in as the owner of the database, because a copy holds the tables of every part.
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
func Copy(ctx context.Context, database, publicKey string, out io.Writer) error {
	to, err := age.ParseX25519Recipient(strings.TrimSpace(publicKey))
	if err != nil {
		return errors.New("BACKUP_KEY is not a public key (it starts with age1)")
	}
	// Before the copy, so that a wish that comes while it is made isn't lost.
	if err := wantCopy(ctx, database, false); err != nil {
		return err
	}
	if err := copyAll(ctx, database, to, out); err != nil {
		return errors.Join(err, wantCopy(context.WithoutCancel(ctx), database, true))
	}
	return nil
}

func wantCopy(ctx context.Context, database string, wanted bool) error {
	db, err := pgx.Connect(ctx, database)
	if err != nil {
		return err
	}
	defer db.Close(context.WithoutCancel(ctx))
	_, err = db.Exec(ctx, `UPDATE platform.meta SET copy_wanted = $1`, wanted)
	return err
}

// Wanted says whether a copy should be made now, without waiting for the night. The server asks for one
// after somebody made a new key in a browser: earlier copies can't be opened with their new code.
func Wanted(ctx context.Context, database string) (wanted bool, err error) {
	db, err := pgx.Connect(ctx, database)
	if err != nil {
		return false, err
	}
	defer db.Close(ctx)
	err = db.QueryRow(ctx, `SELECT copy_wanted FROM platform.meta`).Scan(&wanted)
	return wanted, err
}

func copyAll(ctx context.Context, database string, to age.Recipient, out io.Writer) error {
	if err := putInOrder(ctx, database); err != nil {
		return fmt.Errorf("the tables could not be put in order: %w", err)
	}
	locked, err := age.Encrypt(out, to)
	if err != nil {
		return err
	}
	args := []string{"--format=custom", "--no-owner", "--lock-wait-timeout=30s"}
	for _, table := range leftOut {
		args = append(args, "--exclude-table-data="+table)
	}
	if err := tool(ctx, database, nil, locked, "pg_dump", args...); err != nil {
		return err
	}
	return locked.Close() // writes the last piece; without it the copy can't be opened
}

// putInOrder rewrites the tables, one after the other. Meanwhile nobody can read or save in that one, and
// it needs as much room again. On the free database that is a moment and little room, because a copy a
// night allows it no more than about 150 MB anyway (README.md).
func putInOrder(ctx context.Context, database string) error {
	db, err := pgx.Connect(ctx, database)
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	if _, err := db.Exec(ctx, `SET lock_timeout = '30s'`); err != nil {
		return err
	}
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
