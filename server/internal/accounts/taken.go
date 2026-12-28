package accounts

import (
	"net/http"

	"muhasabah/server/internal/platform"
)

// Saying at once that an address has an account. Rizwan chose it for sign-up on 28 December 2026: people were left waiting
// for a code that never came. It also means that a stranger can ask about an address. So it is said only so often
// (askedByNetwork, takenByNetwork, takenByAll), and never by forgot-password or sign-in.

// sayTaken says whether the answer may be "this address has an account", because it has one, the app asked for it, and it
// wasn't said too often today.
func (s *Service) sayTaken(c *call, f *platform.Fields, email string) (bool, error) {
	if !wantsToKnow(f) {
		return false, nil
	}
	return s.tellTaken(c, email)
}

// wantsToKnow: apps from before show an answer that they don't know as a fault of the server.
func wantsToKnow(f *platform.Fields) bool { return f.Value("sayIfTaken") == true }

// tellTaken counts before it looks at the address, and gives back what it didn't use. So once a limit is used up, every
// address gets the same answer after the same work.
func (s *Service) tellTaken(c *call, email string) (bool, error) {
	if s.cfg.SayTakenPerDay == 0 {
		return false, nil
	}
	ctx, network := c.ctx(), platform.AddressKey(c.r)
	hidden := http.Header{} // how many are left is nobody's business
	if _, err := s.limits.Take(ctx, hidden, askedByNetwork, network); err != nil {
		return false, unlessTooMany(err)
	}
	var held []*platform.Count
	giveBack := func() error {
		for _, count := range held {
			if err := count.GiveBack(ctx); err != nil {
				return err
			}
		}
		return nil
	}
	all := takenByAll
	all.Max = s.cfg.SayTakenPerDay
	for _, one := range []struct {
		rule platform.Rule
		who  string
	}{{takenByNetwork, network}, {all, "everybody"}} {
		count, err := s.limits.Take(ctx, hidden, one.rule, one.who)
		if err != nil {
			if back := giveBack(); back != nil {
				return false, back
			}
			return false, unlessTooMany(err)
		}
		held = append(held, count)
	}
	user, err := userByEmail(ctx, s.db, email)
	if err != nil {
		return false, err
	}
	if user != nil && user.IsEmailVerified {
		return true, nil
	}
	return false, giveBack()
}

func unlessTooMany(err error) error {
	if platform.IsTooMany(err) {
		return nil
	}
	return err
}

func errHasAccount() error {
	return platform.Conflict("EMAIL_TAKEN", "You already have an account with this email address. Please sign in")
}
