// migrate brings the database up to date and sets the passwords of the six database users.
// It is its own step before a release. The server itself never changes the shape of the database.
//
//	DATABASE_URL    the owner of the database (not one of the six users)
//	PASSWORD_ACCOUNTS, PASSWORD_VAULT, PASSWORD_CATALOGUE, PASSWORD_MAIL, PASSWORD_PLATFORM,
//	PASSWORD_COPIES
//	                their passwords. Leave one out to keep the present one
//	MODE=test       gives all six the password in DATABASE_URL
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"muhasabah/server/internal/platform"
	"muhasabah/server/migrations"

	"github.com/jackc/pgx/v5"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cfg, err := pgx.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		return fmt.Errorf("DATABASE_URL can't be read")
	}
	test := os.Getenv("MODE") == "test"
	if test && !strings.HasSuffix(cfg.Database, "_test") {
		return fmt.Errorf("in test mode the name of the database must end in _test")
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)

	ran, err := platform.Migrate(ctx, conn, migrations.Files)
	for _, name := range ran {
		fmt.Println("ran", name)
	}
	if err != nil {
		return err
	}
	for _, user := range platform.PartUsers {
		password := os.Getenv("PASSWORD_" + strings.ToUpper(strings.TrimSuffix(user, "_app")))
		if test {
			password = cfg.Password
		}
		if password == "" {
			continue
		}
		if err := setPassword(ctx, conn, user, password); err != nil {
			return err
		}
	}
	fmt.Println("the database is up to date")
	return nil
}

// setPassword can't use $1: Postgres takes no parameters here. format() with %L quotes safely.
func setPassword(ctx context.Context, conn *pgx.Conn, user, password string) error {
	var sql string
	if err := conn.QueryRow(ctx, `SELECT format('ALTER ROLE %I PASSWORD %L', $1::text, $2::text)`, user, password).Scan(&sql); err != nil {
		return err
	}
	_, err := conn.Exec(ctx, sql)
	return err
}
