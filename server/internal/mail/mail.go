// Package mail sends emails. Two kinds: codes go out during the request and are never stored, and
// notices wait in a list in the database until they are really handed over. Other parts add a notice
// in the same step as the change it is about, so one can't happen without the other.
//
// It decides nothing about who gets what, and it has no requests of its own.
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
	To, Subject, Text string
	Code              string // empty for a notice
	Purpose           string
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
	wake   chan struct{}
}

func New(db *pgxpool.Pool, log *slog.Logger, sender Sender, month int) *Service {
	return &Service{db: db, log: log, sender: sender, month: month, wake: make(chan struct{}, 1)}
}

// The words of the emails with a code, by purpose.
var codeWords = map[string]struct{ subject, text string }{
	"EMAIL_VERIFICATION": {"Verify Your Email - Muhasabah",
		"Welcome to Muhasabah! Please use the following code to verify your email address:"},
	"PASSWORD_RESET": {"Password Reset Request - Muhasabah",
		"You requested to reset your password. Use the following code to continue:"},
	"ACCOUNT_DELETION": {"Account Deletion Confirmation - Muhasabah",
		"You requested to delete your account. Use the following code to confirm deletion:"},
	// These two hold no code. Nobody else learns that the address has an account.
	"SIGN_UP_AGAIN": {"You already have an account - Muhasabah",
		"Someone tried to sign up for Muhasabah with this email address. It already has an account. If this was you, sign in, or choose \"Forgot password\" there. If it wasn't, you don't have to do anything. Nothing was changed."},
	"EMAIL_CHANGE_TAKEN": {"This address already has an account - Muhasabah",
		"Someone wanted to use this email address for another Muhasabah account. It already has one, so nothing was changed. If this was you, sign in with this address, or delete that account first."},
	"EMAIL_CHANGE": {"Email Change Verification - Muhasabah",
		"You requested to change your email address. Use the following code to verify your new email:"},
}

// SendCode sends a code now, and says so when that fails. Take has made room for it.
func (s *Service) SendCode(ctx context.Context, to, code, purpose string) error {
	words, ok := codeWords[purpose]
	if !ok {
		return fmt.Errorf("no words for an email about %s", purpose)
	}
	return s.sender.Send(ctx, Letter{To: to, Subject: words.subject, Text: words.text, Code: code,
		Purpose: strings.Replace(strings.ToLower(purpose), "_", " ", 1)})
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
}

// words gives a notice its text.
func (n notice) words() (subject, text string, err error) {
	switch n.kind {
	case "email_changed":
		return "Your email address was changed - Muhasabah",
			fmt.Sprintf("The email address on your Muhasabah account was changed%s. If this was you, no action is needed. If it wasn't, your account may have been accessed by someone else.", maskedTo(n.present)), nil
	case "account_deleted":
		return "Account Deleted - Muhasabah",
			"Your Muhasabah account has been successfully deleted. All your data has been removed from our system.", nil
	case "account_deletion_waiting":
		return "Your account will be deleted - Muhasabah",
			fmt.Sprintf("Someone signed in to your Muhasabah account asked to delete it, on a device that doesn't have your key. It will be deleted on %s, with everything in it. If this wasn't you, open Muhasabah on a phone or browser that you have used before and stop it there. Then choose a new password for your account and for this mailbox.", n.day()), nil
	case "vault_removal_waiting":
		return "Your history will be erased - Muhasabah",
			fmt.Sprintf("Someone signed in to your Muhasabah account asked to start again, on a device that doesn't have your key. Your locked history will be erased on %s. If this wasn't you, open Muhasabah on a phone or browser that you have used before and stop it there. Then choose a new password for your account and for this mailbox.", n.day()), nil
	case "vault_put_back_waiting":
		return "An earlier history will come back - Muhasabah",
			fmt.Sprintf("Someone wrote to us from this address and asked for your Muhasabah history as it was before your last new key. On %s it takes the place of the present one, and your earlier recovery code works again. If this wasn't you, open Muhasabah on a phone or browser that you use now and stop it there. Then choose a new password for this mailbox.", n.day()), nil
	case "email_change_waiting":
		return "Your account will get another email address - Muhasabah",
			fmt.Sprintf("Someone signed in to your Muhasabah account asked to give it another email address, on a device that doesn't have your key. It will change on %s. If this wasn't you, open Muhasabah on a phone or browser that you have used before and stop it there. Then choose a new password for your account and for this mailbox.", n.day()), nil
	case "removal_stopped":
		return "Stopped, nothing changes - Muhasabah",
			"A device that has your key stopped what was waiting. Your account and your history stay as they are.", nil
	case "key_changed":
		return "Your history has a new key - Muhasabah",
			"Your history was locked with a new key, from a device that had the old one. Your earlier recovery code no longer works. If this wasn't you, someone else is holding a device that can open your history.", nil
	}
	return "", "", fmt.Errorf("no words for a notice about %s", n.kind)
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

const (
	batch     = 20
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
	for {
		sent, err := s.sendSome(ctx)
		if err != nil {
			return 0, err
		}
		if sent < batch {
			break
		}
	}
	var next *time.Time
	if err := s.db.QueryRow(ctx, `SELECT min(next_try_at) FROM mail.outbox`).Scan(&next); err != nil || next == nil {
		return 0, err
	}
	return max(time.Until(*next), time.Second), nil
}

// sendSome holds a lock on the rows it sends, so two copies of the server never send one twice.
func (s *Service) sendSome(ctx context.Context) (int, error) {
	n := 0
	err := platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL idle_in_transaction_session_timeout = '10min'`); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT o.id, o.user_id, o.to_address, o.kind, o.params, o.attempts, u.email
			FROM mail.outbox o LEFT JOIN accounts.account u ON u.id = o.user_id
			WHERE o.next_try_at <= now() ORDER BY o.kind LIKE '%_waiting' DESC, o.next_try_at LIMIT $1 FOR UPDATE OF o SKIP LOCKED`, batch)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (notice, error) {
			var x notice
			return x, row.Scan(&x.id, &x.userID, &x.to, &x.kind, &x.params, &x.attempts, &x.present)
		})
		if err != nil {
			return err
		}
		n = len(list)
		for _, x := range list {
			if err := s.sendOne(ctx, tx, x); err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}

func (s *Service) sendOne(ctx context.Context, tx pgx.Tx, n notice) error {
	to := n.to
	if to == nil {
		to = n.present
	}
	table, waits := waiting[n.kind]
	var problem error
	asked := n.params["due"]
	if to != nil { // otherwise the account is gone and there is nobody to write to
		// The service drops what is above its plan and doesn't say so. So this one stays in the list until
		// there is room, and what waits for it goes on waiting.
		room, err := s.roomForWarning(ctx, tx)
		if err != nil {
			return err
		}
		if !room {
			s.log.Error("a warning waits, because the month's emails are used up", "kind", n.kind)
			_, err := tx.Exec(ctx, `UPDATE mail.outbox SET next_try_at = $2 WHERE id = $1`, n.id, tomorrow().Add(time.Minute))
			return err
		}
		if err := count(ctx, tx, "warnings"); s.month > 0 && err != nil {
			return err
		}
		if day, _ := time.Parse(time.RFC3339, asked); waits && time.Until(day) < waitAfter-time.Hour {
			// It leaves late, and the 14 days count from here. So it names another day, and that day holds.
			n.params["due"] = time.Now().UTC().Add(waitAfter).Truncate(time.Second).Format(time.RFC3339)
		}
		subject, text, err := n.words()
		if err == nil {
			err = s.sender.Send(ctx, Letter{To: *to, Subject: subject, Text: text})
		}
		problem = err
	}
	if problem != nil {
		wait := time.Minute << min(n.attempts, 6) // 1, 2, 4 … 64 minutes
		s.log.Error("a notice could not be sent", "kind", n.kind, "tries", n.attempts+1, "why", platform.SafeError(problem))
		// A waiting removal needs its notice, however long that takes. Others are given up after three days.
		_, err := tx.Exec(ctx, `
			WITH given_up AS (DELETE FROM mail.outbox WHERE id = $1 AND created_at < now() - $3::interval
				AND NOT $4 RETURNING id)
			UPDATE mail.outbox SET attempts = attempts + 1, next_try_at = now() + $2::interval
			WHERE id = $1 AND NOT EXISTS (SELECT 1 FROM given_up)`, n.id, wait, keepTrys, waits)
		return err
	}
	// The wait counts from here. Only for the date that this notice names: another may have taken its place.
	if waits && n.userID != nil {
		if _, err := tx.Exec(ctx, `UPDATE `+table+` SET notified_at = now(), due_at = $3::timestamptz WHERE user_id = $1 AND due_at = $2::timestamptz`, *n.userID, asked, n.params["due"]); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `DELETE FROM mail.outbox WHERE id = $1`, n.id)
	return err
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
