package app_test

import (
	"fmt"
	"strings"
	"testing"

	"muhasabah/server/internal/platform"
)

// An account here says something about a person's religion. So a stranger must not be able to find out
// who has one, by any request.
func TestAStrangerLearnsNothing(t *testing.T) {
	w := start(t)
	open := func(path string, body object) *answer {
		w.sql(`DELETE FROM platform.rate_limit`)
		return w.send("POST", "/api/v1/auth"+path, body, nil)
	}
	stranger := w.person()
	for name, ask := range map[string]func(email string) *answer{
		"register":            func(e string) *answer { return open("/register", object{"email": e, "password": "Stranger@123"}) },
		"verify-email":        func(e string) *answer { return open("/verify-email", object{"email": e, "otp": "123456"}) },
		"verify-reset-otp":    func(e string) *answer { return open("/verify-reset-otp", object{"email": e, "otp": "123456"}) },
		"resend-verification": func(e string) *answer { return open("/resend-verification", object{"email": e}) },
		"forgot-password":     func(e string) *answer { return open("/forgot-password", object{"email": e}) },
		"resend-reset-otp":    func(e string) *answer { return open("/resend-reset-otp", object{"email": e}) },
		"login":               func(e string) *answer { return open("/login", object{"email": e, "password": "Stranger@123"}) },
		"reset-password": func(e string) *answer {
			return open("/reset-password", object{"email": e, "otp": "123456", "newPassword": "Stranger@123"})
		},
		"email/request": func(e string) *answer {
			w.sql(`DELETE FROM platform.rate_limit`)
			return stranger.send("POST", "/api/v1/users/email/request", object{"newEmail": e, "password": goodPassword})
		},
	} {
		known, unfinished, unknown := w.person().email, w.person().email, "nobody_"+short()+"@example.com"
		w.sql(`UPDATE accounts.account SET email_verified = false WHERE email = $1`, unfinished)
		said := map[string]string{}
		for _, email := range []string{known, unfinished, unknown} {
			a := ask(email)
			head := fmt.Sprint(a.header["Ratelimit-Limit"], a.header["Ratelimit-Remaining"], a.header["Content-Length"], a.header["Retry-After"])
			said[email] = fmt.Sprint(a.status, " ", strings.ReplaceAll(a.raw, email, "EMAIL"), " ", strings.ReplaceAll(head, fmt.Sprint(len(a.raw)), "LENGTH"))
		}
		if said[known] != said[unknown] || said[unfinished] != said[unknown] {
			t.Errorf("%s tells who has an account:\n%s\n%s\n%s", name, said[known], said[unfinished], said[unknown])
		}
	}
}

func TestSigningUpAgain(t *testing.T) {
	w := start(t)
	register := func(email, password string) {
		t.Helper()
		w.send("POST", "/api/v1/auth/register", object{"email": email, "password": password}, nil).is(201)
	}
	login := func(email, password string) *answer {
		return w.send("POST", "/api/v1/auth/login", object{"email": email, "password": password}, nil)
	}
	last := func(email string) (n int, subject, code string) {
		list := w.mail.to(email)
		return len(list), list[len(list)-1].Subject, list[len(list)-1].Code
	}
	// Someone who has an account is told by email, and nothing changes.
	p, _, _ := w.withVault()
	register(p.email, "Stranger@123")
	if n, subject, code := last(p.email); n != 1 || !strings.Contains(subject, "already have an account") || code != "" {
		t.Fatal(n, subject, code)
	}
	login(p.email, goodPassword).is(200)
	login(p.email, "Stranger@123").is(401, "INVALID_CREDENTIALS")
	p.send("GET", "/api/v2/vault", nil).is(200)
	if one[int](w, `SELECT count(*) FROM accounts.code WHERE user_id = $1`, p.id) != 0 {
		t.Fatal("a code was stored")
	}

	// Somebody began with this address and never confirmed it. The one who can read the mailbox decides.
	email := "late_" + short() + "@example.com"
	register(email, "Stranger@123")
	_, _, old := last(email)
	register(email, goodPassword)
	n, _, code := last(email)
	if n != 2 || code == old {
		t.Fatal(n, "emails")
	}
	w.send("POST", "/api/v1/auth/verify-email", object{"email": email, "otp": old}, nil).is(422)
	w.send("POST", "/api/v1/auth/verify-email", object{"email": email, "otp": code}, nil).is(200)
	login(email, "Stranger@123").is(401, "INVALID_CREDENTIALS")
	login(email, goodPassword).is(200)
	if one[int](w, `SELECT count(*) FROM accounts.account WHERE email = $1`, email) != 1 {
		t.Fatal("two accounts")
	}

	// Many at once: one account, and nobody sees an error.
	email = "many_" + short() + "@example.com"
	together(5, func(int) { register(email, goodPassword) })
	if one[int](w, `SELECT count(*) FROM accounts.account WHERE email = $1`, email) != 1 {
		t.Fatal("not one account")
	}
}

// Confirming an address and signing up again with it at the same moment. Whoever confirmed it must never
// end up with the other one's password.
func TestSigningUpAgainWhileConfirming(t *testing.T) {
	w := start(t)
	for range 10 {
		w.sql(`DELETE FROM platform.rate_limit`)
		email := "race_" + short() + "@example.com"
		w.send("POST", "/api/v1/auth/register", object{"email": email, "password": goodPassword}, nil).is(201)
		code := w.mail.to(email)[0].Code
		var confirmed int
		together(2, func(i int) {
			if i == 0 {
				confirmed = w.send("POST", "/api/v1/auth/verify-email", object{"email": email, "otp": code}, nil).status
			} else {
				w.send("POST", "/api/v1/auth/register", object{"email": email, "password": "Stranger@123"}, nil).is(201)
			}
		})
		status := w.send("POST", "/api/v1/auth/login", object{"email": email, "password": goodPassword}, nil).status
		if confirmed != 200 && confirmed != 422 || confirmed == 200 && status != 200 {
			t.Fatal(confirmed, status)
		}
	}
}

// The email service sends 200 a month and drops the rest. Strangers must not be able to use them up.
func TestEmailsLastTheMonth(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailsPerMonth = 40 }) // 4 sign-ups and 6 codes a day, 24 and 32 in 31 days
	register := func() *answer {
		w.sql(`DELETE FROM platform.rate_limit`)
		return w.send("POST", "/api/v1/auth/register", object{"email": "x_" + short() + "@example.com", "password": goodPassword}, nil)
	}
	known := w.person()
	forgot := func(email string) *answer {
		w.sql(`DELETE FROM platform.rate_limit`)
		a := w.send("POST", "/api/v1/auth/forgot-password", object{"email": email}, nil)
		w.app.Settle()
		return a
	}
	aDayLater := func() { w.sql(`UPDATE mail.sent SET day = day - 1`) }
	for range 4 {
		register().is(201)
	}
	if a := register().is(503, "EMAIL_LIMIT"); a.header.Get("Retry-After") == "" {
		t.Fatal("no word on when")
	}
	if one[int](w, `SELECT count(*) FROM accounts.account`) != 5 {
		t.Fatal("an account was made that can't be confirmed")
	}
	// Someone who has an account can still get a new password.
	forgot(known.email).is(200)
	forgot("nobody@example.com").is(200) // costs nothing
	forgot(known.email).is(200)
	forgot(known.email).is(503, "EMAIL_LIMIT")
	forgot("nobody@example.com").is(503, "EMAIL_LIMIT") // the same for both
	if len(w.mail.to(known.email)) != 2 {
		t.Fatal(len(w.mail.to(known.email)))
	}
	known.send("POST", "/api/v1/auth/delete-account/initiate", object{"password": goodPassword}).is(503, "EMAIL_LIMIT")
	// A day later they go on, until three fifths of the month are gone.
	signUps := 4
	for range 10 {
		aDayLater()
		for register().status == 201 {
			signUps++
		}
	}
	if signUps != 24 {
		t.Fatal(signUps, "sign-ups in a month of 40 emails")
	}
	aDayLater()
	forgot(known.email).is(200)
	// Notices always leave.
	w.sql(`UPDATE mail.sent SET codes = 100`)
	p, _, _ := w.withVault()
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.sendMail()
	if len(w.mail.to(p.email)) != 1 {
		t.Fatal("the notice about an erasing was held back")
	}
	w.sql(`UPDATE mail.sent SET day = day - 31`)
	register().is(201)
	// One network alone gets no more than 15 emails a day.
	w.run(func(c *platform.Config) { c.EmailsPerMonth = 10000 })
	awayFromTheQuarter()
	sent := 0
	for range 20 {
		w.sql(`DELETE FROM platform.rate_limit WHERE window_start <> date_trunc('day', now(), 'UTC')`)
		if w.send("POST", "/api/v1/auth/resend-verification", object{"email": "y_" + short() + "@example.com"}, nil).status == 200 {
			sent++
		}
	}
	if sent > 15 {
		t.Fatal(sent)
	}
	w.sql(`UPDATE mail.sent SET day = day - 50`)
	w.runJobs()
	if one[int](w, `SELECT count(*) FROM mail.sent`) != 0 {
		t.Fatal("old counts stay")
	}
}
