package app_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
		"register": func(e string) *answer { return open("/register", object{"email": e, "password": "Stranger@123"}) },
		"verify-email": func(e string) *answer {
			return open("/verify-email", object{"email": e, "otp": "123456", "signUp": "x"})
		},
		"verify-reset-otp":    func(e string) *answer { return open("/verify-reset-otp", object{"email": e, "otp": "123456"}) },
		"resend-verification": func(e string) *answer { return open("/resend-verification", object{"email": e, "signUp": "x"}) },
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
			if number, ok := a.data()["signUp"].(string); ok { // a random one, for everybody
				a.raw = strings.ReplaceAll(a.raw, number, strings.Repeat("N", len(number)))
			}
			said[email] = fmt.Sprint(a.status, " ", strings.ReplaceAll(a.raw, email, "EMAIL"), " ", strings.ReplaceAll(head, fmt.Sprint(len(a.raw)), "LENGTH"))
		}
		if said[known] != said[unknown] || said[unfinished] != said[unknown] {
			t.Errorf("%s tells who has an account:\n%s\n%s\n%s", name, said[known], said[unfinished], said[unknown])
		}
	}
}

func (w *world) auth(path string, body object) *answer {
	w.t.Helper()
	w.sql(`DELETE FROM platform.rate_limit`)
	return w.send("POST", "/api/v1/auth/"+path, body, nil)
}

// signUp gives the number of the sign-up and the code from its email.
func (w *world) signUp(email, password string) (number, code string) {
	w.t.Helper()
	number = w.auth("register", object{"email": email, "password": password}).is(201).data()["signUp"].(string)
	list := w.mail.to(email)
	return number, list[len(list)-1].Code
}

func (w *world) login(email, password string) *answer {
	w.t.Helper()
	return w.auth("login", object{"email": email, "password": password})
}

func (w *world) confirm(email, number, code string) *answer {
	w.t.Helper()
	return w.auth("verify-email", object{"email": email, "signUp": number, "otp": code})
}

const strangers = "Stranger@123"

// Someone who has an account is told by email, and nothing changes.
func TestSigningUpWithAnAddressThatHasAnAccount(t *testing.T) {
	w := start(t)
	p, _, _ := w.withVault()
	number, _ := w.signUp(p.email, strangers)
	if l := w.mail.to(p.email); len(l) != 1 || !strings.Contains(l[0].Subject, "already have an account") || l[0].Code != "" {
		t.Fatal(l)
	}
	w.login(p.email, goodPassword).is(200)
	w.login(p.email, strangers).is(401, "INVALID_CREDENTIALS")
	w.auth("resend-verification", object{"email": p.email, "signUp": number}).is(200)
	w.app.Settle()
	if len(w.mail.to(p.email)) != 1 {
		t.Fatal("a code for an account that is confirmed")
	}
	p.send("GET", "/api/v2/vault", nil).is(200)
	if one[int](w, `SELECT (SELECT count(*) FROM accounts.code WHERE user_id = $1) + (SELECT count(*) FROM accounts.sign_up WHERE user_id = $1)`, p.id) != 0 {
		t.Fatal("something was stored")
	}
}

// Two people sign up with one address, and only one of them has the mailbox. Whoever comes first, the owner
// ends up with their own password, and the stranger with nothing.
func TestTwoSignUpsWithOneAddress(t *testing.T) {
	w := start(t)
	for name, strangerFirst := range map[string]bool{"the stranger first": true, "the owner first": false} {
		email := "two_" + short() + "@example.com"
		var theirs, own, code, theirCode string
		if strangerFirst {
			theirs, theirCode = w.signUp(email, strangers)
			own, code = w.signUp(email, goodPassword)
		} else {
			own, code = w.signUp(email, goodPassword)
			theirs, theirCode = w.signUp(email, strangers)
		}
		// The owner sees two codes. The app sends its own number with whichever they type.
		w.confirm(email, own, theirCode).is(422)
		w.confirm(email, theirs, code).is(422) // the stranger got hold of the owner's code, but not of its number
		w.confirm(email, "", code).is(422)
		w.confirm(email, "unknown", code).is(422)
		// The stranger can sign in only with their own password, and gets a number that is only good for that.
		if !strangerFirst {
			again := w.login(email, strangers).is(401, "EMAIL_NOT_VERIFIED").facts()["signUp"].(string)
			w.confirm(email, again, code).is(422)
			w.auth("resend-verification", object{"email": email, "signUp": again}).is(200)
		}
		// None of that took the owner's place.
		w.confirm(email, own, code).is(200)
		w.login(email, goodPassword).is(200)
		w.login(email, strangers).is(401, "INVALID_CREDENTIALS")
		w.confirm(email, theirs, theirCode).is(422)
		if n := one[int](w, `SELECT count(*) FROM accounts.account WHERE email = $1`, email); n != 1 {
			t.Fatal(name, n, "accounts")
		}
		if n := one[int](w, `SELECT count(*) FROM accounts.sign_up`); n != 0 {
			t.Fatal(name, "a sign-up is left")
		}
	}
}

// Someone closed the app before they typed the code. With their password they get a number again, and the code
// in their mailbox still works.
func TestGoingOnWithASignUp(t *testing.T) {
	w := start(t)
	email := "on_" + short() + "@example.com"
	old, code := w.signUp(email, goodPassword)
	w.login(email, strangers).is(401, "INVALID_CREDENTIALS")
	number := w.login(email, goodPassword).is(401, "EMAIL_NOT_VERIFIED").facts()["signUp"].(string)
	if len(w.mail.to(email)) != 1 {
		t.Fatal("signing in sent an email: with that, anybody could use up the month's")
	}
	if number == old || strings.Contains(strings.Join(slices.Collect(maps.Values(w.everything())), ""), number) {
		t.Fatal("the number itself is stored")
	}
	w.auth("resend-verification", object{"email": email, "signUp": old}).is(200)
	w.app.Settle()
	if len(w.mail.to(email)) != 1 {
		t.Fatal("the old number still counts")
	}
	w.auth("resend-verification", object{"email": email}).is(422)
	w.auth("resend-verification", object{"email": email, "signUp": number}).is(200)
	w.app.Settle()
	second := w.mail.to(email)[1].Code
	w.confirm(email, number, code).is(422) // a new code takes the place of the one before
	w.confirm(email, number, second).is(200)
	w.login(email, goodPassword).is(200)

	// After 7 days the sign-up is forgotten, and signing in begins another.
	email = "late_" + short() + "@example.com"
	old, _ = w.signUp(email, goodPassword)
	w.sql(`UPDATE accounts.sign_up SET created_at = created_at - interval '8 days'`)
	w.runJobs()
	number = w.login(email, goodPassword).is(401, "EMAIL_NOT_VERIFIED").facts()["signUp"].(string)
	w.auth("resend-verification", object{"email": email, "signUp": old}).is(200)
	w.auth("resend-verification", object{"email": email, "signUp": number}).is(200)
	w.app.Settle()
	list := w.mail.to(email)
	if len(list) != 2 {
		t.Fatal(len(list), "emails")
	}
	w.confirm(email, number, list[1].Code).is(200)

	// Many at once: one account, no error, and no more than five sign-ups are kept.
	email = "many_" + short() + "@example.com"
	w.sql(`DELETE FROM platform.rate_limit`)
	together(5, func(int) {
		w.send("POST", "/api/v1/auth/register", object{"email": email, "password": goodPassword}, nil).is(201)
	})
	w.signUp(email, goodPassword)
	if one[int](w, `SELECT count(*) FROM accounts.account WHERE email = $1`, email) != 1 || one[int](w, `SELECT count(*) FROM accounts.sign_up`) != 5 {
		t.Fatal("not one account with five sign-ups")
	}
}

// Confirming an address and signing up again with it at the same moment. Whoever confirmed it must never
// end up with the other one's password.
func TestSigningUpAgainWhileConfirming(t *testing.T) {
	w := start(t)
	for range 10 {
		email := "race_" + short() + "@example.com"
		number, code := w.signUp(email, goodPassword)
		w.sql(`DELETE FROM platform.rate_limit`)
		together(2, func(i int) {
			if i == 0 {
				w.send("POST", "/api/v1/auth/verify-email", object{"email": email, "signUp": number, "otp": code}, nil).is(200)
			} else {
				w.send("POST", "/api/v1/auth/register", object{"email": email, "password": strangers}, nil).is(201)
			}
		})
		w.login(email, goodPassword).is(200)
		w.login(email, strangers).is(401, "INVALID_CREDENTIALS")
	}
}

// --- The emails of a month ---

// The email service sends 200 a month and drops the rest. Strangers must not be able to use them up.
func TestEmailsLastTheMonth(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailsPerMonth = 200 })
	known := w.person()
	register := func() int {
		return w.auth("register", object{"email": "x_" + short() + "@example.com", "password": goodPassword}).status
	}
	forgot := func(email string) int {
		a := w.auth("forgot-password", object{"email": email})
		w.app.Settle()
		return a.status
	}
	usedUp := func(ask func() int) (n int) {
		for ask() < 300 {
			n++
		}
		return n
	}
	day := func(d int) {
		w.sql(`UPDATE mail.sent SET day = day - 100000`) // in two steps, or two days are the same for a moment
		w.sql(`UPDATE mail.sent SET day = day + 100000 - $1::int`, d)
	}

	if n := usedUp(register); n != 23 {
		t.Fatal(n, "sign-ups on the first day")
	}
	if a := w.auth("register", object{"email": known.email, "password": goodPassword}).is(503, "EMAIL_LIMIT"); a.header.Get("Retry-After") == "" {
		t.Fatal("no word on when")
	}
	if n := one[int](w, `SELECT count(*) FROM accounts.account`); n != 24 {
		t.Fatal("an account was made that can't be confirmed")
	}
	// A new password can still be had by those who are here. A stranger's request counts the same, or the last
	// email of a day would tell which addresses have an account.
	if n := usedUp(func() int { return forgot("nobody@example.com") }); n != 11 {
		t.Fatal(n, "codes on the first day, after 23 sign-ups")
	}
	if forgot(known.email) != 503 || len(w.mail.to(known.email)) != 0 {
		t.Fatal("the answer differs")
	}
	known.send("POST", "/api/v1/auth/delete-account/initiate", object{"password": goodPassword}).is(503, "EMAIL_LIMIT")

	// Somebody uses up every day. It gets less each day, but there is always a tomorrow, as the answer says.
	signUps := 23
	for d := range 29 {
		day(1)
		n := usedUp(register)
		signUps += n
		if n == 0 {
			t.Fatal("closed on day", d+2)
		}
		if d < 5 && forgot(known.email) != 200 {
			t.Fatal("no new password on day", d+2)
		}
	}
	if signUps > 120 {
		t.Fatal(signUps, "sign-ups in a month")
	}
	day(31)
	if n := usedUp(register); n != 23 {
		t.Fatal(n, "sign-ups a month later")
	}
	day(41)
	if w.runJobs(); one[int](w, `SELECT count(*) FROM mail.sent`) != 0 {
		t.Fatal("old counts stay")
	}

	// Many at one moment don't all find the last place free.
	awayFromTheQuarter()
	var sent atomic.Int32
	w.run(func(c *platform.Config) { c.EmailsPerMonth, c.TrustedProxies = 200, 1 })
	together(80, func(i int) {
		a := w.send("POST", "/api/v1/auth/resend-verification", object{"email": fmt.Sprintf("y%d@example.com", i), "signUp": "x"}, header{"X-Forwarded-For": fmt.Sprintf("203.0.113.%d", i)})
		if a.status == 200 {
			sent.Add(1)
		} else {
			a.is(503, "EMAIL_LIMIT")
		}
	})
	if n := sent.Load(); n != 23 {
		t.Fatal(n, "of 80 at once were let through")
	}
	// One network alone gets no more than 15 emails a day.
	w.run(func(c *platform.Config) { c.EmailsPerMonth = 10000 })
	w.sql(`DELETE FROM platform.rate_limit`)
	n := 0
	for range 20 {
		w.sql(`DELETE FROM platform.rate_limit WHERE window_start <> date_trunc('day', now(), 'UTC')`)
		if w.send("POST", "/api/v1/auth/resend-verification", object{"email": "y_" + short() + "@example.com", "signUp": "x"}, nil).status == 200 {
			n++
		}
	}
	if n != 15 {
		t.Fatal(n)
	}
}

// Wrong passwords send no email. Otherwise anybody could use up the month's with a list of addresses.
func TestWrongPasswordsSendNothing(t *testing.T) {
	w := start(t)
	p := w.person()
	for range 5 {
		w.login(p.email, strangers).is(401)
	}
	w.login(p.email, goodPassword).is(401, "PASSWORD_RESET_REQUIRED")
	w.app.Settle()
	if len(w.mail.to(p.email)) != 0 {
		t.Fatal("an email went out")
	}
	w.auth("forgot-password", object{"email": p.email}).is(200)
	w.app.Settle()
	code := w.mail.to(p.email)[0].Code
	w.auth("reset-password", object{"email": p.email, "otp": code, "newPassword": "Newer@12345"}).is(200)
	w.login(p.email, "Newer@12345").is(200)
	// Whoever waits needs no email.
	for range 5 {
		w.login(p.email, strangers).is(401)
	}
	w.sql(`UPDATE accounts.failed_sign_in SET attempted_at = attempted_at - interval '16 minutes'`)
	w.login(p.email, "Newer@12345").is(200)
}

// The service says nothing when it drops an email. So what waits 14 days for its warning must not run while
// the month's emails are used up.
func TestNoWarningNoRemoval(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailsPerMonth = 200 })
	p, _, _ := w.withVault()
	w.sql(`INSERT INTO mail.sent (day, warnings) VALUES ((now() AT TIME ZONE 'UTC')::date, 4)`)
	other, _, k := w.withVault()
	_, a := other.changeKey(k, newKey(2), wrap(), nil)
	a.is(200)
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.sendMail()
	// The one that starts a wait goes first, and has the last place. The other only tells what has happened.
	if len(w.mail.to(p.email)) != 1 || len(w.mail.to(other.email)) != 0 {
		t.Fatal(len(w.mail.to(p.email)), len(w.mail.to(other.email)))
	}
	late, _, _ := w.withVault()
	late.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.sendMail()
	if len(w.mail.to(late.email)) != 0 || one[int](w, `SELECT count(*) FROM mail.outbox`) != 2 {
		t.Fatal("an email above the plan went out, or was forgotten")
	}
	// Weeks go by without room: nothing is removed.
	w.sql(`UPDATE vault.removal SET due_at = due_at - interval '40 days', requested_at = requested_at - interval '40 days' WHERE user_id = $1`, late.id)
	w.sql(`UPDATE mail.outbox SET params = jsonb_build_object('due', to_char((SELECT due_at FROM vault.removal WHERE user_id = $1) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')) WHERE user_id = $1`, late.id)
	w.runJobs()
	late.send("GET", "/api/v2/vault", nil).is(200)
	// Tomorrow there is room, and both go.
	w.sql(`UPDATE mail.sent SET day = day - 1`)
	w.sql(`UPDATE mail.outbox SET next_try_at = now()`)
	w.sendMail()
	if len(w.mail.to(late.email)) != 1 || len(w.mail.to(other.email)) != 1 {
		t.Fatal("they were forgotten")
	}
	w.runJobs()
	// The 14 days begin now, and the email names the right day.
	due, err := time.Parse(time.RFC3339, late.send("GET", "/api/v2/vault", nil).is(200).data()["removalDue"].(string))
	if must(t, err); time.Until(due) < 14*24*time.Hour-time.Minute || !strings.Contains(w.mail.to(late.email)[0].Text, due.Format("2 January 2006")) {
		t.Fatal(due, w.mail.to(late.email)[0].Text)
	}
}
