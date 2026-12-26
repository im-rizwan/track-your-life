package mail

import (
	"context"
	"net/http"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// The email service's free plan sends 200 emails a month and quietly drops the rest. Anyone can make the
// server send some: by signing up with any address, or by asking for a new password. So the server counts
// for itself, and stops in time. Of the month's emails
//
//	sign-ups             may use three fifths     with 200: 120
//	all codes together   may use four fifths               160
//	warnings             have the last fifth                40
//
// A few of them are kept back for every day to come. Of the rest, a part may go in one day: with 200 a month,
// 23 sign-ups, 34 of the first two together and 5 warnings on a day after a quiet month. So a stranger who
// uses up one day after the other makes it slow, and never closes it: there is always a tomorrow.
//
// Every request that is let through counts, also when no email goes out because the address has no account.
// Otherwise the last email of a day would tell which addresses have one.

const recently = 31 // days that count, today included: any month of the service lies within them

// IsSignUp says whether an email belongs to signing up.
func IsSignUp(purpose string) bool {
	return purpose == "EMAIL_VERIFICATION" || purpose == "SIGN_UP_AGAIN"
}

// share is how many of a kind may go in one day, when left is what the month still has. least is what is kept
// back for each day to come.
func share(left, least, part int) int {
	return min(max(left, 0), least+max(left-least*recently, 0)/part)
}

// Take takes the place of one email, or gives the answer when none is left. It is asked before anyone is
// looked up, so everyone gets the same answer. It counts in the same step: many requests at one moment
// can't all find the last place free.
func (s *Service) Take(ctx context.Context, purpose string) error {
	if s.line.isFull() { // its code would be old before it left
		return platform.TryAgain("TRY_AGAIN", "Many emails are waiting to be sent right now. Please try again in a moment.", time.Minute)
	}
	if s.month == 0 {
		return nil
	}
	free := false
	err := platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		n, err := s.counted(ctx, tx)
		if err != nil {
			return err
		}
		column := "codes"
		free = n.signUpsToday+n.codesToday < share(s.month*4/5-n.signUps-n.codes, 2, 3)
		if IsSignUp(purpose) {
			column = "sign_ups"
			free = free && n.signUpsToday < share(s.month*3/5-n.signUps, 1, 4)
		}
		if !free {
			s.log.Warn("no email is left for this today", "sign-ups lately", n.signUps+n.signUpsToday, "codes lately", n.codes+n.codesToday, "a month allows", s.month)
			return nil
		}
		return count(ctx, tx, column)
	})
	if err != nil || free {
		return err
	}
	p := platform.NewProblem(http.StatusServiceUnavailable, "EMAIL_LIMIT", "We can't send any more emails today. Please try again tomorrow.")
	p.RetryAfter = time.Until(tomorrow())
	return p
}

func tomorrow() time.Time { return time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour) }

// roomForWarning says whether a warning may leave now.
func (s *Service) roomForWarning(ctx context.Context, tx pgx.Tx) (bool, error) {
	if s.month == 0 {
		return true, nil
	}
	n, err := s.counted(ctx, tx)
	return err == nil && n.warningsToday < share(s.month/5-n.warnings, 1, 2), err
}

type numbers struct{ signUps, codes, warnings, signUpsToday, codesToday, warningsToday int }

// counted reads what went lately, and holds today's row until the transaction ends.
func (s *Service) counted(ctx context.Context, tx pgx.Tx) (n numbers, err error) {
	if _, err := tx.Exec(ctx, `INSERT INTO mail.sent (day) VALUES ((now() AT TIME ZONE 'UTC')::date) ON CONFLICT DO NOTHING`); err != nil {
		return n, err
	}
	err = tx.QueryRow(ctx, `SELECT sign_ups, codes, warnings FROM mail.sent WHERE day = (now() AT TIME ZONE 'UTC')::date FOR UPDATE`).
		Scan(&n.signUpsToday, &n.codesToday, &n.warningsToday)
	if err != nil {
		return n, err
	}
	err = tx.QueryRow(ctx, `SELECT coalesce(sum(sign_ups), 0), coalesce(sum(codes), 0), coalesce(sum(warnings), 0) FROM mail.sent
		WHERE day < (now() AT TIME ZONE 'UTC')::date AND day > (now() AT TIME ZONE 'UTC')::date - $1::int`, recently).Scan(&n.signUps, &n.codes, &n.warnings)
	return n, err
}

func count(ctx context.Context, tx pgx.Tx, column string) error {
	_, err := tx.Exec(ctx, `UPDATE mail.sent SET `+column+` = `+column+` + 1 WHERE day = (now() AT TIME ZONE 'UTC')::date`)
	return err
}

// Clean forgets the counts of days that no longer matter. A daily job.
func (s *Service) Clean(ctx context.Context) error {
	_, err := s.db.Exec(ctx, `DELETE FROM mail.sent WHERE day < (now() AT TIME ZONE 'UTC')::date - 40`)
	return err
}
