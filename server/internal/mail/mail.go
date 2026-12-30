// Package mail sends emails. Two kinds: codes wait in a line in memory and are never stored, and
// notices wait in a list in the database until they are really handed over. Other parts add a notice
// in the same step as the change it is about, so one can't happen without the other.
//
// No request waits for an email, or hears how the sending went (line.go). It decides nothing about who
// gets what, and it has no requests of its own.
package mail

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Letter is one email, before the email service puts it into its template.
type Letter struct {
	To, Subject, Text string // an empty line in Text begins a new paragraph
	Code              string // empty for a notice, and for the two in codeWords that have none
	Purpose           string
	Minutes           int // that the code still works
}

// Sender hands an email to an email service. To change the service, write another one of these.
type Sender interface {
	Send(ctx context.Context, letter Letter) error
}

// Service sends codes and notices.
type Service struct {
	db     *pgxpool.Pool
	log    *slog.Logger
	sender Sender
	month  int // emails that the plan allows, 0 for no limit
	line   *line
	wake   chan struct{}
}

// New makes the service. every is the time between two emails.
func New(db *pgxpool.Pool, log *slog.Logger, sender Sender, month int, every time.Duration) *Service {
	return &Service{db: db, log: log, sender: sender, month: month, line: newLine(every), wake: make(chan struct{}, 1)}
}

// The words of the emails with a code, by purpose.
var codeWords = map[string]struct{ subject, text string }{
	"EMAIL_VERIFICATION": {"Verify your email - Muhasabah",
		"Welcome to Muhasabah! Type this code in Muhasabah to confirm your email address."},
	"PASSWORD_RESET": {"Choose a new password - Muhasabah",
		"You asked to choose a new password. Type this code in Muhasabah to go on."},
	"ACCOUNT_DELETION": {"Confirm the deletion of your account - Muhasabah",
		"You asked to delete your Muhasabah account. Type this code to confirm it."},
	"EMAIL_CHANGE": {"Confirm your new email address - Muhasabah",
		"You asked to use this email address for your Muhasabah account. Type this code to confirm it."},
	// These two hold no code. Nobody else learns that the address has an account. No link either: anybody can have the
	// first one sent to anybody, and people who press "Sign in" in an email will press it in a false one too.
	"SIGN_UP_AGAIN": {"You already have a Muhasabah account",
		"So you don't need a new one, and there's no code in this email.\n\n" +
			"To get in, open the Muhasabah app and press \"Sign in\". If the app is asking you for a code, go back first. Use this email address and your password.\n\n" +
			"Don't know your password any more? Press \"Forgot password?\" there, and we'll email you a code to choose a new one.\n\n" +
			"If it wasn't you who tried to sign up, you don't have to do anything. Nothing was changed."},
	"EMAIL_CHANGE_TAKEN": {"This address already has an account - Muhasabah",
		"Someone wanted to use this email address for another Muhasabah account. It already has one, so nothing was changed.\n\n" +
			"If this was you, sign in with this address, or delete that account first. If it wasn't, you don't have to do anything."},
}

// Later gives an email with a code the next place in the line. Take has made room for it. When its moment comes, decide
// says what to send: nothing, if there is nobody to send it to. It is asked again before every further try, because
// the code may have been used by then, or a newer one asked for.
func (s *Service) Later(decide func(ctx context.Context) (platform.CodeEmail, error)) {
	place, moment := s.line.join(), int64(first)
	s.line.busy.Go(func() {
		for try := 0; ; try++ {
			if !s.line.wait(context.Background(), place, moment) {
				s.log.Warn("an email with a code was still waiting when the server stopped")
				return
			}
			err := s.sendCode(decide)
			if err == nil {
				return
			}
			s.log.Error("an email with a code could not be sent", "tries", try+1, "of", 1+len(again), "why", platform.SafeError(err))
			if try == len(again) {
				return
			}
			place, moment = s.line.joinSecond(place+again[try]), second
		}
	})
}

func (s *Service) sendCode(decide func(ctx context.Context) (platform.CodeEmail, error)) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e, err := decide(ctx)
	if err != nil || e.To == "" {
		return err
	}
	words, ok := codeWords[e.Purpose]
	if !ok {
		return fmt.Errorf("no words for an email about %s", e.Purpose)
	}
	return s.sender.Send(ctx, Letter{To: e.To, Subject: words.subject, Text: words.text, Code: e.Code,
		Purpose: strings.Replace(strings.ToLower(e.Purpose), "_", " ", 1), Minutes: int(time.Until(e.Until).Round(time.Minute).Minutes())})
}

// Settle waits until the line is empty. For tests.
func (s *Service) Settle() { s.line.busy.Wait() }

// Finish lets the line go on for a moment before the server stops: long enough for an email that didn't have to wait
// for others. Then what is left is given up.
func (s *Service) Finish() {
	timer := time.AfterFunc(5*s.line.every, s.line.stop)
	defer timer.Stop()
	s.line.busy.Wait()
	s.line.stop()
}

// notice is one waiting row.
type notice struct {
	id       int64
	userID   *string
	to       *string
	kind     string
	params   map[string]string
	attempts int
	present  *string // the account's address now
	place    place   // where it was counted
}

// words gives a notice its text.
func (n notice) words() (subject, text string, err error) {
	switch n.kind {
	case "email_changed":
		return "Your email address was changed - Muhasabah",
			fmt.Sprintf("The email address on your Muhasabah account was changed%s.\n\nIf this was you, no action is needed. If it wasn't, your account may have been accessed by someone else.", maskedTo(n.present)), nil
	case "account_deleted":
		return "Your account is deleted - Muhasabah",
			"Your account and entries have been removed. The locked backups go within 8 days.", nil
	case "account_deletion_waiting":
		return "Your account will be deleted - Muhasabah",
			fmt.Sprintf("Someone signed in to your Muhasabah account asked to delete it, on a device that doesn't have your key. It will be deleted on %s, with everything in it.\n\nIf this wasn't you, open Muhasabah on a phone or browser that you have used before and stop it there. Then choose a new password for your account and for this mailbox.", n.day()), nil
	case "vault_removal_waiting":
		return "Your history will be erased - Muhasabah",
			fmt.Sprintf("Someone signed in to your Muhasabah account asked to start again, on a device that doesn't have your key. Your locked history will be erased on %s.\n\nIf you didn't mean this, or it wasn't you, you can keep it. Open Muhasabah on the phone or browser that has your entries, and stop it there before that day.\n\nIf it wasn't you, also choose a new password for your account and for this mailbox. If you meant it, you don't have to do anything.", n.day()), nil
	case "vault_put_back_waiting":
		return "An earlier history will come back - Muhasabah",
			fmt.Sprintf("Someone wrote to us from this address and asked for your Muhasabah history as it was before your last new key. On %s it takes the place of the present one, and your earlier recovery code works again.\n\nIf this wasn't you, open Muhasabah on a phone or browser that you use now and stop it there. Then choose a new password for this mailbox.", n.day()), nil
	case "email_change_waiting":
		return "Your account will get another email address - Muhasabah",
			fmt.Sprintf("Someone signed in to your Muhasabah account asked to give it another email address, on a device that doesn't have your key. It will change on %s.\n\nIf this wasn't you, open Muhasabah on a phone or browser that you have used before and stop it there. Then choose a new password for your account and for this mailbox.", n.day()), nil
	case "began_beside":
		return "A new beginning on your account - Muhasabah",
			"Someone signed in to your Muhasabah account began again with nothing logged, on a device that doesn't have your key. Your history stays as it is, and nobody can read it.\n\nIf that was you, there's nothing to do. If it wasn't, choose a new password for your account and for this mailbox.", nil
	case "removal_stopped":
		return "Stopped, nothing changes - Muhasabah",
			"A device that has your key stopped what was waiting. Your account and your history stay as they are.", nil
	case aboutTheKey: // one text for a first code, another one and a new key: see takeNext in internal/vault/next.go
		return "A new recovery code for your history - Muhasabah",
			fmt.Sprintf("%s If that was you, there's nothing to do. Keep it somewhere safe. If you had a code before, it no longer works.\n\nIf it wasn't you, someone used a phone or browser that can open your history, and knows your password. Choose a new password now. Then open Muhasabah where you still can, and make a new code in Settings with \"Someone may have seen it\".", n.made()), nil
	}
	return "", "", fmt.Errorf("no words for a notice about %s", n.kind)
}

// made says when a recovery code was made, or the last of several that this one notice tells about.
func (n notice) made() string {
	day := ""
	if at, err := time.Parse(time.RFC3339, n.params["on"]); err == nil {
		day = at.UTC().Format(" on 2 January 2006")
	}
	if n.params["codes"] != "" {
		return fmt.Sprintf("%s new recovery codes were made for your Muhasabah history, the last one%s.", n.params["codes"], day)
	}
	return fmt.Sprintf("A recovery code was made for your Muhasabah history%s.", day)
}

func (n notice) day() string {
	if due, err := time.Parse(time.RFC3339, n.params["due"]); err == nil {
		return due.UTC().Format("2 January 2006")
	}
	return "a day in the next week"
}

// maskedTo shows enough of an address to recognise it, and not enough to hand it over.
func maskedTo(address *string) string {
	if address == nil {
		return ""
	}
	name, domain, _ := strings.Cut(*address, "@")
	if name == "" {
		return ""
	}
	return " to " + string([]rune(name)[0]) + "***@" + domain
}

// Wake looks at the list now. It is called when something may have been added.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// aboutTheKey is the kind of a notice about a new recovery code or a new key.
const aboutTheKey = "key_changed"

const (
	keepTrys  = 3 * 24 * time.Hour
	waitAfter = 14 * 24 * time.Hour // as in internal/vault/removal.go
)

// Loop sends notices until ctx ends. It asks the database only when it was woken or when a notice is
// due for another try, so that a quiet server lets the free database sleep.
func (s *Service) Loop(ctx context.Context, wait *sync.WaitGroup) {
	defer wait.Done()
	timer := time.NewTimer(5 * time.Second) // what was left from before the start
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-timer.C:
		}
		next, err := s.SendWaiting(ctx)
		if err != nil {
			s.log.Error("notices could not be sent", "why", platform.SafeError(err))
			next = time.Minute
		}
		timer.Stop()
		if next > 0 {
			timer.Reset(next)
		}
	}
}

// SendWaiting sends everything that is due. It gives the time until the next try, or 0 for none.
func (s *Service) SendWaiting(ctx context.Context) (time.Duration, error) {
	if err := s.tidy(ctx); err != nil {
		return 0, err
	}
	for {
		n, err := s.claim(ctx)
		if err != nil {
			return 0, err
		}
		if n == nil {
			break
		}
		if n.to == nil {
			continue
		}
		if !s.line.wait(ctx, s.line.joinSecond(0), second) {
			return 0, nil // the server stops. It stays in the list
		}
		if err := s.sendOne(ctx, *n); err != nil {
			return 0, err
		}
	}
	var next *time.Time
	if err := s.db.QueryRow(ctx, `SELECT min(next_try_at) FROM mail.outbox`).Scan(&next); err != nil || next == nil {
		return 0, err
	}
	return max(time.Until(*next), time.Second), nil
}

// claim takes the notice that is due and has waited longest, or gives nil. Those that something waits for come first. Nothing is locked while it is on its way: requests that ask for
// an email would wait for it, because they count in the same row. Instead nobody looks at it again for some minutes, so
// two copies of the server don't both send it. One without an address has nobody to go to any more.
func (s *Service) claim(ctx context.Context) (*notice, error) {
	var n *notice
	err := platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		var x notice
		err := tx.QueryRow(ctx, `
			SELECT o.id, o.user_id, coalesce(o.to_address, u.email), o.kind, o.params, o.attempts, u.email
			FROM mail.outbox o LEFT JOIN accounts.account u ON u.id = o.user_id
			WHERE o.next_try_at <= now() ORDER BY o.kind LIKE '%_waiting' DESC, o.created_at, o.id LIMIT 1 FOR UPDATE OF o SKIP LOCKED`).
			Scan(&x.id, &x.userID, &x.to, &x.kind, &x.params, &x.attempts, &x.present)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		n = &x
		if x.to == nil { // the account is gone and there is nobody to write to
			_, err := tx.Exec(ctx, `DELETE FROM mail.outbox WHERE id = $1`, x.id)
			return err
		}
		// The service drops what is above its plan and doesn't say so. So this one stays in the list until
		// there is room, and what waits for it goes on waiting.
		var room bool
		x.place, room, err = s.takeForNotice(ctx, tx, x.kind)
		if err != nil {
			return err
		}
		if !room {
			s.log.Error("a warning waits, because the month's emails are used up", "kind", x.kind)
			x.to = nil
			_, err := tx.Exec(ctx, `UPDATE mail.outbox SET next_try_at = $2 WHERE id = $1`, x.id, tomorrow().Add(time.Minute))
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE mail.outbox SET next_try_at = now() + interval '5 minutes' WHERE id = $1`, x.id)
		return err
	})
	return n, err
}

// tidy leaves one notice for each person and address about all new codes that nobody has told them about yet, so that one
// person's don't pile up. It goes as soon as any of them could, and stands in the list where the oldest stood.
// Notices for accounts that are gone go too: they hold an address.
func (s *Service) tidy(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM mail.outbox o WHERE kind = $1 AND NOT EXISTS (SELECT 1 FROM accounts.account a WHERE a.id = o.user_id)`, aboutTheKey); err != nil {
		return err
	}
	_, err := s.db.Exec(ctx, `
		WITH one AS (
			SELECT user_id, to_address, min(id) AS id, sum(coalesce((params->>'codes')::int, 1)) AS codes, max(params->>'on') AS last,
				min(next_try_at) AS next, min(created_at) AS since
			FROM mail.outbox WHERE kind = $1 GROUP BY user_id, to_address HAVING count(*) > 1),
		others AS (
			DELETE FROM mail.outbox o USING one WHERE o.kind = $1 AND o.user_id = one.user_id AND o.to_address IS NOT DISTINCT FROM one.to_address AND o.id <> one.id)
		UPDATE mail.outbox o SET next_try_at = one.next, created_at = one.since,
			params = o.params || jsonb_strip_nulls(jsonb_build_object('codes', one.codes::text, 'on', one.last))
		FROM one WHERE o.id = one.id`, aboutTheKey)
	return err
}

func (s *Service) sendOne(ctx context.Context, n notice) error {
	table, waits := waiting[n.kind]
	asked := n.params["due"]
	if day, _ := time.Parse(time.RFC3339, asked); waits && time.Until(day) < waitAfter-time.Hour {
		// It leaves late, and the 14 days count from here. So it names another day, and that day holds.
		n.params["due"] = time.Now().UTC().Add(waitAfter).Truncate(time.Second).Format(time.RFC3339)
	}
	subject, text, err := n.words()
	if err == nil {
		err = s.sender.Send(ctx, Letter{To: *n.to, Subject: subject, Text: text})
	}
	if err != nil {
		if err := s.giveBack(ctx, n.place); err != nil {
			return err
		}
		wait := min(time.Minute<<(2*min(n.attempts, 6)), 24*time.Hour) // 1, 4, 16 minutes, 1, 4, 17 hours, then once a day
		s.log.Error("a notice could not be sent", "kind", n.kind, "tries", n.attempts+1, "why", platform.SafeError(err))
		// A waiting removal needs its notice, however long that takes. Others are given up after three days, and one about
		// the key after 14: nothing else tells the owner.
		keep := keepTrys
		if n.kind == aboutTheKey {
			keep = 14 * 24 * time.Hour
		}
		_, err := s.db.Exec(ctx, `
			WITH given_up AS (DELETE FROM mail.outbox WHERE id = $1 AND NOT $4
				AND coalesce((params->>'on')::timestamptz, created_at) < now() - $3::interval RETURNING id)
			UPDATE mail.outbox SET attempts = attempts + 1, next_try_at = now() + $2::interval
			WHERE id = $1 AND NOT EXISTS (SELECT 1 FROM given_up)`, n.id, wait, keep, waits)
		return err
	}
	return platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		// The wait counts from here. Only for the date that this notice names: another may have taken its place.
		// Of one account several vaults can wait for the same day (internal/vault/beside.go), and this notice is about all.
		if waits && n.userID != nil {
			whose := "user_id"
			if table == "vault.removal" {
				whose = "account"
			}
			if _, err := tx.Exec(ctx, `UPDATE `+table+` SET notified_at = now(), due_at = $3::timestamptz WHERE `+whose+` = $1 AND due_at = $2::timestamptz`, *n.userID, asked, n.params["due"]); err != nil {
				return err
			}
		}
		// Not when a newer code joined it meanwhile, from another copy of the server: that one isn't told yet.
		_, err := tx.Exec(ctx, `DELETE FROM mail.outbox WHERE id = $1 AND (kind <> $2 OR params = $3)`, n.id, aboutTheKey, n.params)
		return err
	})
}

// waiting says where it is noted that a notice about something waiting was handed over.
var waiting = map[string]string{
	"account_deletion_waiting": "vault.removal", "vault_removal_waiting": "vault.removal", "email_change_waiting": "accounts.email_change",
	"vault_put_back_waiting": "vault.removal",
}

// Off sends nothing. For tests and for a rehearsal with made-up people.
type Off struct{}

func (Off) Send(context.Context, Letter) error { return nil }

var errRefused = errors.New("the email service refused an email")
