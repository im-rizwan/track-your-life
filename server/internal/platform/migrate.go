package platform

import (
	"context"
	"fmt"
	"io/fs"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Migrate brings the database up to date. It runs as its own step before a release, never while the
// server starts, and only once at a time. It returns the names of the files it ran.
func Migrate(ctx context.Context, conn *pgx.Conn, files fs.FS) ([]string, error) {
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext('muhasabah migrate'))`); err != nil {
		return nil, err
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext('muhasabah migrate'))`)
	if _, err := conn.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS platform;
		CREATE TABLE IF NOT EXISTS platform.migration (name text PRIMARY KEY, ran_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return nil, err
	}
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var ran []string
	for _, name := range names {
		var done bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM platform.migration WHERE name = $1)`, name).Scan(&done); err != nil {
			return ran, err
		}
		if done {
			continue
		}
		text, err := fs.ReadFile(files, name)
		if err != nil {
			return ran, err
		}
		err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(text)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO platform.migration (name) VALUES ($1)`, name)
			return err
		})
		if err != nil {
			return ran, fmt.Errorf("%s: %w", name, err)
		}
		ran = append(ran, name)
	}
	return ran, nil
}

// NotRun is the first of the files that hasn't run in this database, or nothing.
func NotRun(ctx context.Context, db *pgxpool.Pool, files fs.FS) (string, error) {
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return "", err
	}
	sort.Strings(names)
	for _, name := range names {
		var done bool
		if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM platform.migration WHERE name = $1)`, name).Scan(&done); err != nil || !done {
			return name, err
		}
	}
	return "", nil
}

// PartUsers are the database users that the parts sign in with, and the one that makes copies.
var PartUsers = []string{"accounts_app", "vault_app", "catalogue_app", "mail_app", "platform_app", "copies_app"}
