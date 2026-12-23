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

// leftOut are tables whose rows are not in a copy: sessions that could be used, codes, and counts.
// After a restore everyone signs in again, so nobody misses them.
var leftOut = []string{`public."RefreshToken"`, `public."OtpToken"`, `public."FailedLoginAttempt"`, `accounts.unknown_attempt`, `platform.rate_limit`}

// Copy writes the whole database to out, locked for the one who holds the secret half of the key.
func Copy(ctx context.Context, database, publicKey string, out io.Writer) error {
	to, err := age.ParseX25519Recipient(strings.TrimSpace(publicKey))
	if err != nil {
		return errors.New("BACKUP_KEY is not a public key (it starts with age1)")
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
