package mail

import (
	"context"
	"net/http"
	"time"

	"muhasabah/server/internal/platform"
)

// The email service's free plan sends 200 emails a month and quietly drops the rest. Anyone can make the
// server send some: by signing up with any address, or by asking for a new password. So the server counts
// for itself, and stops in time:
//
//	sign-ups             a tenth of the month's emails in a day, and three fifths in 31 days
//	all codes together   three twentieths in a day, and four fifths in 31 days
//	notices              no limit here. A waiting removal must not fail for want of an email
//
// With 200 that is 20 and 120, 30 and 160, and 40 left for notices. When it's used up, everyone gets the
// same answer, whether or not an address has an account.

// IsSignUp says whether an email belongs to signing up.
func IsSignUp(purpose string) bool {
	return purpose == "EMAIL_VERIFICATION" || purpose == "SIGN_UP_AGAIN"
}

// Room says whether an email for this purpose may leave now. It is asked before anyone is looked up.
func (s *Service) Room(ctx context.Context, purpose string) error {
	if s.month == 0 {
		return nil
	}
	var signUpsToday, codesToday, signUps, codes int
	err := s.db.QueryRow(ctx, `
		SELECT coalesce(sum(sign_ups) FILTER (WHERE day = today), 0), coalesce(sum(codes + sign_ups) FILTER (WHERE day = today), 0),
			coalesce(sum(sign_ups), 0), coalesce(sum(codes + sign_ups), 0)
		FROM mail.sent, (SELECT (now() AT TIME ZONE 'UTC')::date AS today) t WHERE day > today - 31`).Scan(&signUpsToday, &codesToday, &signUps, &codes)
	if err != nil {
		return err
	}
	switch {
	case codesToday*20 >= s.month*3 || codes*5 >= s.month*4:
	case IsSignUp(purpose) && (signUpsToday*10 >= s.month || signUps*5 >= s.month*3):
	default:
		return nil
	}
	s.log.Warn("no email is left for this today", "sign-ups in 31 days", signUps, "codes in 31 days", codes, "a month allows", s.month)
	now := time.Now().UTC()
	p := platform.NewProblem(http.StatusServiceUnavailable, "EMAIL_LIMIT", "We can't send any more emails today. Please try again tomorrow.")
	p.RetryAfter = now.Truncate(24 * time.Hour).Add(24 * time.Hour).Sub(now)
	return p
}

// count comes before the sending: an email that failed may have been counted by the service too.
func (s *Service) count(ctx context.Context, column string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO mail.sent AS m (day, `+column+`) VALUES ((now() AT TIME ZONE 'UTC')::date, 1)
		ON CONFLICT (day) DO UPDATE SET `+column+` = m.`+column+` + 1`)
	return err
}

// Clean forgets the counts of days that no longer matter. A daily job.
func (s *Service) Clean(ctx context.Context) error {
	_, err := s.db.Exec(ctx, `DELETE FROM mail.sent WHERE day < (now() AT TIME ZONE 'UTC')::date - 40`)
	return err
}
