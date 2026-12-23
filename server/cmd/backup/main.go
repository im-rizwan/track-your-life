// backup makes a locked copy of the database, and brings one back. README.md has the steps.
//
//	backup key                 makes a new pair of keys. The public half may be anywhere. The secret
//	                           half belongs in a password manager: without it no copy can be opened
//	backup copy FILE           DATABASE_URL, BACKUP_KEY (the public half)
//	backup restore FILE        TO_DATABASE_URL (new and empty), PRESENT_DATABASE_URL, BACKUP_SECRET_KEY
//	backup play-back           TO_DATABASE_URL, PRESENT_DATABASE_URL: after Neon itself took the database
//	                           back in time. PRESENT_DATABASE_URL is the branch that it keeps of before
//
// PRESENT_DATABASE_URL is where the changes since the copy are read, such as deleted accounts. If that
// database is gone, set it to the word lost.
//
// pg_dump and pg_restore have to be installed, at least as new as the server's Postgres.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"muhasabah/server/internal/backup"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "backup:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	switch {
	case len(args) == 1 && args[0] == "key":
		pair, err := age.GenerateX25519Identity()
		if err != nil {
			return err
		}
		fmt.Printf("public, for BACKUP_KEY:\n%s\n\nsecret, for a password manager:\n%s\n", pair.Recipient(), pair)
		return nil
	case len(args) == 2 && args[0] == "copy":
		return makeCopy(ctx, args[1])
	case len(args) == 2 && args[0] == "restore":
		return restore(ctx, args[1])
	case len(args) == 1 && args[0] == "play-back":
		return playBack(ctx)
	}
	return errors.New("use: backup key | copy FILE | restore FILE | play-back")
}

// makeCopy writes beside the file first, so that a copy that failed halfway never looks like one.
func makeCopy(ctx context.Context, name string) error {
	out, err := os.OpenFile(name+".part", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(name + ".part")
	if err := backup.Copy(ctx, os.Getenv("DATABASE_URL"), os.Getenv("BACKUP_KEY"), out); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(name+".part", name)
}

func restore(ctx context.Context, name string) error {
	in, err := os.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	open, err := os.CreateTemp("", "copy")
	if err != nil {
		return err
	}
	defer os.Remove(open.Name()) // it can be read by anyone who gets it
	if err := backup.Unlock(in, os.Getenv("BACKUP_SECRET_KEY"), open); err != nil {
		return err
	}
	if err := open.Close(); err != nil {
		return err
	}
	if err := backup.Restore(ctx, os.Getenv("TO_DATABASE_URL"), open.Name()); err != nil {
		return err
	}
	fmt.Println("The copy is in the new database.")
	return playBack(ctx)
}

func playBack(ctx context.Context) error {
	from := os.Getenv("PRESENT_DATABASE_URL")
	if from == "" {
		return errors.New("PRESENT_DATABASE_URL is missing: the database as it is now, or the word lost")
	}
	restored, err := pgx.Connect(ctx, os.Getenv("TO_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer restored.Close(ctx)
	var present *pgx.Conn
	if from != "lost" {
		if present, err = pgx.Connect(ctx, from); err != nil {
			return err
		}
		defer present.Close(ctx)
	}
	notes, err := backup.PlayBack(ctx, restored, present)
	if err != nil {
		return err
	}
	for _, note := range notes {
		fmt.Println(note)
	}
	fmt.Println("Ready. Run migrate next, for the passwords of the five users, and then start the server on it.")
	return nil
}
