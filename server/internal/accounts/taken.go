package accounts

import (
	"net/http"

	"muhasabah/server/internal/platform"
)

// Saying at once that an address has an account. Rizwan chose it for sign-up on 28 December 2026: people were left waiting
// for a code that never came. It also means that a stranger can ask about an address, and an account here says something
// about a person's religion. So only so many questions a day are answered, and never by forgot-password or sign-in.
//
// A question that finds no account counts as much as one that does: "no" is an answer too, and a long list is nearly all
// "no". It is never given back. Of the questions a day, with SAY_TAKEN_PER_DAY at 50:
//
//	one network (a home, a mosque)               20
//	the range around it (IPv6 /48, IPv4 /24)     40    one customer can have 256 networks
//	a whole company's (IPv6 /32)                100
//	everybody together                          200
//
// And "it has one" is said 10 times to one network and 50 times to everybody. When any of these is used up, the answer is
// the same for every address, until midnight UTC. Somebody can use them all up on purpose. Then people get an email instead.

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

// tellTaken counts before it looks at the address. So once a limit is used up, every address gets the same answer after the
// same work.
func (s *Service) tellTaken(c *call, email string) (bool, error) {
	told := s.cfg.SayTakenPerDay
	if told == 0 {
		return false, nil
	}
	ctx, network := c.ctx(), platform.AddressKey(c.r)
	wide, company := platform.RangesAround(network)
	hidden := http.Header{} // how many are left is nobody's business
	// From the smallest up, and no further when one is used up: one network can't use up what everybody has.
	for _, one := range []limit{
		{askedByNetwork, askedByNetwork.Max, network}, {askedByRange, max(1, told*4/5), wide}, {askedByCompany, told * 2, company},
		{askedByAll, told * 4, everybody},
	} {
		if one.who == "" { // there is no such range
			continue
		}
		if _, err := s.limits.Take(ctx, hidden, one.with(), one.who); err != nil {
			return false, unlessTooMany(err)
		}
	}
	// These count only what was said. They are taken first and given back, or many questions at one moment would slip through.
	var held []*platform.Count
	giveBack := func() error {
		for _, count := range held {
			if err := count.GiveBack(ctx); err != nil {
				return err
			}
		}
		return nil
	}
	for _, one := range []limit{{takenByNetwork, takenByNetwork.Max, network}, {takenByAll, told, everybody}} {
		count, err := s.limits.Take(ctx, hidden, one.with(), one.who)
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

const everybody = "everybody"

type limit struct {
	rule platform.Rule
	most int
	who  string
}

func (l limit) with() platform.Rule {
	l.rule.Max = l.most
	return l.rule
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
