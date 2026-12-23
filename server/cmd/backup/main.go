// backup makes a locked copy of the database, and brings one back. README.md has the steps.
//
//	backup key                 makes a new pair of keys. The public half may be anywhere. The secret
//	                           half belongs in a password manager: without it no copy can be opened
//	backup copy FILE           DATABASE_URL (the user copies_app), BACKUP_KEY (the public half), and
//	                           WORK_DATABASE_URL, an empty database on this computer
//	backup wanted TIME         DATABASE_URL. Says yes when the server has asked for a copy since the last one,
//	                           which was made at TIME (2027-01-31T02:00:00Z), else no
//	backup restore FILE        TO_DATABASE_URL (new and empty), PRESENT_DATABASE_URL, BACKUP_SECRET_KEY
//	backup play-back           TO_DATABASE_URL, PRESENT_DATABASE_URL: after Neon itself took the database
//	                           back in time. PRESENT_DATABASE_URL is the branch that it keeps of before
//	backup put-back EMAIL 1|2  DATABASE_URL: brings back what a new key took the place of in the last 7 days.
//	                           1 is the first, 2 the newest. Only when the person asks for it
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
	case len(args) == 2 && args[0] == "wanted":
		last, err := time.Parse(time.RFC3339, args[1])
		if err != nil {
			return err
		}
		wanted, err := backup.Wanted(ctx, os.Getenv("DATABASE_URL"), last)
		if err == nil {
			fmt.Println(map[bool]string{true: "yes", false: "no"}[wanted])
		}
		return err
	case len(args) == 3 && args[0] == "put-back" && (args[2] == "1" || args[2] == "2"):
		return putBack(ctx, args[1], int(args[2][0]-'0'))
	case len(args) == 2 && args[0] == "restore":
		return restore(ctx, args[1])
	case len(args) == 1 && args[0] == "play-back":
		return playBack(ctx)
	}
	return errors.New("use: backup key | copy FILE | wanted TIME | restore FILE | play-back | put-back EMAIL 1|2")
}

// makeCopy writes beside the file first, so that a copy that failed halfway never looks like one.
func makeCopy(ctx context.Context, name string) error {
	out, err := os.OpenFile(name+".part", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(name + ".part")
	if err := backup.Copy(ctx, os.Getenv("DATABASE_URL"), os.Getenv("WORK_DATABASE_URL"), os.Getenv("BACKUP_KEY"), out); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(name+".part", name)
}

func putBack(ctx context.Context, email string, n int) error {
	db, err := pgx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	note, err := backup.PutBack(ctx, db, email, n)
	if err == nil {
		fmt.Println(note)
	}
	return err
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
	fmt.Println("Ready. Run migrate next, for the passwords of the six users, and then start the server on it.")
	return nil
}
