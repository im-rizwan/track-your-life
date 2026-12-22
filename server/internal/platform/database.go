package platform

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// OpenDatabase makes a small pool for one part. Connections are opened when first needed and given
// back when idle, because the free database sleeps after five quiet minutes and is charged by use.
func OpenDatabase(ctx context.Context, address string, most int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(address)
	if err != nil {
		return nil, errors.New("a database address can't be read") // the error would quote its password
	}
	cfg.MaxConns = most
	cfg.MinConns = 0
	cfg.MaxConnIdleTime = 2 * time.Minute
	cfg.ConnConfig.ConnectTimeout = 15 * time.Second
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "20000"
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "10000"
	cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "30000"
	return pgxpool.NewWithConfig(ctx, cfg)
}

// InTransaction runs fn in one step: everything it writes is kept, or nothing.
func InTransaction(ctx context.Context, db *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, db, fn)
}

// IsDuplicate reports whether an insert or update broke a rule that a value must be unique.
func IsDuplicate(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// WaitForDatabase tries for half a minute, so that a sleeping database can wake up.
func WaitForDatabase(ctx context.Context, db *pgxpool.Pool) error {
	var err error
	for wait := time.Second; wait < 20*time.Second; wait *= 2 {
		if err = db.Ping(ctx); err == nil {
			return nil
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return fmt.Errorf("the database does not answer: %w", err)
}
