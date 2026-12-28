package app_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"muhasabah/server/internal/app"
	"muhasabah/server/internal/platform"
)

// An app that asks for it is told at once that an address has an account. See internal/accounts/taken.go.

func neverSays(c *platform.Config) { c.SayTakenPerDay = 0 }

func (w *world) from(network, path string, body object) *answer {
	w.t.Helper()
	return w.send("POST", "/api/v1/auth/"+path, body, header{"X-Forwarded-For": network})
}

func telling(email string) object {
	return object{"email": email, "password": strangers, "sayIfTaken": true}
}

func TestSignUpSaysThatThereIsAnAccount(t *testing.T) {
	w := start(t)
	known, begun, unknown := w.person().email, "begun_"+short()+"@example.com", "nobody_"+short()+"@example.com"
	w.signUp(begun, goodPassword)
	w.sql(`DELETE FROM mail.sent; DELETE FROM accounts.newcomer`)
	before := len(w.mail.to(known))
	w.auth("register", telling(known)).is(409, "EMAIL_TAKEN")
	w.app.Settle()
	if len(w.mail.to(known)) != before || one[int](w, `SELECT count(*) FROM accounts.newcomer`) != 0 || one[int](w, `SELECT count(*) FROM mail.sent`) != 0 {
		t.Error("an email went out, or something was written down")
	}
	// A sign-up that nobody confirmed isn't an account.
	w.signUp(begun, goodPassword)
	w.auth("register", telling(begun)).is(201)
	w.auth("register", telling(unknown)).is(201)
	// The apps from before show an answer that they don't know as a fault. They get what they always got.
	for _, old := range []object{{}, {"sayIfTaken": false}, {"sayIfTaken": "true"}, {"sayIfTaken": nil}} {
		old["email"], old["password"] = known, strangers
		w.auth("register", old).is(201)
	}
	w.app.Settle()
	if len(w.mail.to(known)) != before+4 {
		t.Error("the address wasn't told")
	}
	// These two never say it.
	for _, email := range []string{known, unknown} {
		w.auth("forgot-password", object{"email": email, "sayIfTaken": true}).is(200)
		w.auth("login", object{"email": email, "password": "Wrong@12345", "sayIfTaken": true}).is(401, "INVALID_CREDENTIALS")
	}
}

// Typing the code and asking for another one, by somebody who began a sign-up with that address.
func TestTheCodePageSaysThatThereIsAnAccount(t *testing.T) {
	w := start(t)
	with := func(email, number string, more object) object {
		b := object{"email": email, "signUp": number, "sayIfTaken": true}
		for k, v := range more {
			b[k] = v
		}
		return b
	}
	otp := object{"otp": "123456"}

	// The right code makes the account, and its answer is lost on the way.
	email := "lost_" + short() + "@example.com"
	number, code := w.signUp(email, goodPassword)
	w.auth("verify-email", with(email, number, otp)).is(422) // a wrong code is a wrong code
	w.auth("resend-verification", with(email, number, nil)).is(200)
	w.app.Settle()
	list := w.mail.to(email)
	code = list[len(list)-1].Code
	w.confirm(email, number, code).is(200)
	w.auth("verify-email", with(email, number, object{"otp": code})).is(409, "EMAIL_TAKEN")
	w.auth("resend-verification", with(email, number, nil)).is(409, "EMAIL_TAKEN")
	w.confirm(email, number, code).is(422) // apps from before
	w.auth("resend-verification", object{"email": email, "signUp": number}).is(200)

	// Without a number that was given for this very address, nobody is told anything. So nobody can ask here for free.
	other := "other_" + short() + "@example.com"
	theirs, _ := w.signUp(other, strangers)
	for _, address := range []string{email, "nobody_" + short() + "@example.com"} {
		for _, made := range []string{theirs, "x", strings.Repeat("A", 44), number[:22], number[:22] + theirs[22:], theirs[:22] + number[22:], number[:43] + "_"} {
			w.auth("verify-email", with(address, made, otp)).is(422)
			w.auth("resend-verification", with(address, made, nil)).is(404, "SIGN_UP_NOT_FOUND")
		}
	}

	// Two sign-ups with one address: the second one hears that it is confirmed, also with a code that is right.
	twice := "twice_" + short() + "@example.com"
	first, _ := w.signUp(twice, strangers)
	w.app.Settle()
	firstCode := w.mail.to(twice)[0].Code
	second, secondCode := w.signUp(twice, goodPassword)
	w.confirm(twice, second, secondCode).is(200)
	w.auth("resend-verification", with(twice, first, nil)).is(409, "EMAIL_TAKEN")
	w.auth("verify-email", with(twice, first, object{"otp": firstCode})).is(409, "EMAIL_TAKEN")
	w.login(twice, goodPassword).is(200)

	// One that has run out.
	w.sql(`DELETE FROM accounts.newcomer`)
	w.auth("resend-verification", with(other, theirs, nil)).is(404, "SIGN_UP_NOT_FOUND")
	w.auth("resend-verification", object{"email": other, "signUp": theirs}).is(200)
}

func TestANewAddressThatIsTaken(t *testing.T) {
	w := start(t)
	p, known := w.person(), w.person().email
	ask := func(email string) *answer {
		return p.send("POST", "/api/v1/users/email/request", object{"newEmail": email, "password": goodPassword})
	}
	ask("free_" + short() + "@example.com").is(200)
	w.app.Settle()
	stored, sent := one[string](w, `SELECT code_hash FROM accounts.code WHERE user_id = $1`, p.id), len(w.mail.to(known))
	ask(known).is(409, "EMAIL_TAKEN")
	w.app.Settle()
	if one[string](w, `SELECT code_hash FROM accounts.code WHERE user_id = $1`, p.id) != stored || len(w.mail.to(known)) != sent {
		t.Error("the code from before is gone, or an email went out")
	}
	ask(p.email).is(409, "EMAIL_TAKEN")
}

// One network hears it ten times a day, for the first twenty it asks about, and all of them together only so often. After
// that nobody is refused, and nothing tells
// an account from none: not the answer, not its headers, not what is written.
func TestNobodyChecksALongList(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.SayTakenPerDay, c.TrustedProxies = 14, 1 })
	clean := func() { // the limits from before: ten sign-ups in fifteen minutes
		w.sql(`DELETE FROM platform.rate_limit WHERE used < 0 OR window_start > now() - interval '15 minutes' AND window_start <> date_trunc('day', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'`)
	}
	ask := func(network, email string) *answer { clean(); return w.from(network, "register", telling(email)) }
	told := func(network string, tries int) (n int) {
		for range tries {
			if a := ask(network, w.person().email); a.status == 409 {
				n++
			} else {
				a.is(201)
			}
		}
		return n
	}
	if n := told("198.51.1.1", 14); n != 10 {
		t.Error("one network hears it", n, "times")
	}
	// A day of new people from one network uses up nothing but its own twenty.
	for range 20 {
		ask("198.51.2.1", "new_"+short()+"@example.com").is(201)
	}
	if n := told("198.51.2.1", 2); n != 0 {
		t.Error("a long list can be checked")
	}
	if n := told("198.51.3.1", 6); n != 4 {
		t.Error("everybody together hears it", 10+n, "times")
	}
	// Now nobody hears it any more.
	stranger := w.person()
	for name, request := range map[string]func(email string) *answer{
		"register": func(e string) *answer { return ask("198.51.4.1", e) },
		"resend-verification": func(e string) *answer {
			number := ask("198.51.5.1", e).is(201).data()["signUp"].(string)
			clean()
			return w.from("198.51.5.1", "resend-verification", object{"email": e, "signUp": number, "sayIfTaken": true})
		},
		"verify-email": func(e string) *answer {
			number := ask("198.51.6.1", e).is(201).data()["signUp"].(string)
			clean()
			return w.from("198.51.6.1", "verify-email", object{"email": e, "signUp": number, "otp": "123456", "sayIfTaken": true})
		},
		"email/request": func(e string) *answer {
			clean()
			return stranger.send("POST", "/api/v1/users/email/request", object{"newEmail": e, "password": goodPassword})
		},
	} {
		said := map[string]bool{}
		for _, email := range []string{w.person().email, "nobody_" + short() + "@example.com", w.person().email, "nobody_" + short() + "@example.com"} {
			a := request(email)
			if number, ok := a.data()["signUp"].(string); ok {
				a.raw = strings.ReplaceAll(a.raw, number, "N")
			}
			said[fmt.Sprint(a.status, strings.ReplaceAll(a.raw, email, "EMAIL"), a.header["Ratelimit-Limit"], a.header["Ratelimit-Policy"], a.header["Retry-After"])] = true
		}
		if len(said) != 1 {
			t.Errorf("%s tells who has an account: %v", name, said)
		}
	}
	// The numbers that a stranger was given in that silence are no way round it later: what they lead to counts too.
	w.stop()
	w.run(func(c *platform.Config) { c.SayTakenPerDay, c.TrustedProxies = 0, 1 })
	var numbers []object
	for range 4 {
		w.sql(`DELETE FROM platform.rate_limit`)
		email := w.person().email
		numbers = append(numbers, object{"email": email, "sayIfTaken": true, "otp": "123456",
			"signUp": w.from("198.51.7.1", "register", telling(email)).is(201).data()["signUp"]})
	}
	w.stop()
	w.run(func(c *platform.Config) { c.SayTakenPerDay, c.TrustedProxies = 3, 1 })
	w.sql(`DELETE FROM platform.rate_limit`)
	w.from("198.51.7.1", "resend-verification", numbers[0]).is(409, "EMAIL_TAKEN")
	w.sql(`UPDATE accounts.newcomer SET created_at = now() - interval '8 days'`) // run out, and then verify-email may say it
	w.runJobs()
	w.from("198.51.8.1", "verify-email", numbers[1]).is(409, "EMAIL_TAKEN")
	w.from("198.51.9.1", "resend-verification", numbers[2]).is(409, "EMAIL_TAKEN")
	w.from("198.51.10.1", "verify-email", numbers[3]).is(422)
	w.from("198.51.10.1", "resend-verification", numbers[3]).is(404, "SIGN_UP_NOT_FOUND")
	w.from("198.51.10.1", "register", telling(numbers[3]["email"].(string))).is(201)

	// Many at one moment can't slip through together.
	w.sql(`DELETE FROM platform.rate_limit`)
	emails := make([]string, 9)
	for i := range emails {
		emails[i] = w.person().email
	}
	w.sql(`DELETE FROM platform.rate_limit`)
	w.stop()
	w.run(func(c *platform.Config) { c.SayTakenPerDay, c.TrustedProxies = 3, 1 })
	var heard atomic.Int32
	together(len(emails), func(i int) {
		if w.from(fmt.Sprintf("198.51.%d.1", 20+i), "register", telling(emails[i])).status == 409 {
			heard.Add(1)
		}
	})
	if heard.Load() != 3 {
		t.Error("at one moment it was said", heard.Load(), "times")
	}
}

// The reviewer's list: one customer with a whole range of networks, and one stranger with networks all over the world. Most
// addresses have no account, and that is an answer too. It is the same once no more emails can go out: then a new address
// gets another answer than one with an account, for as long as anything is said.
func TestNobodyChecksALongListFromManyNetworks(t *testing.T) {
	for name, c := range map[string]struct {
		network func(i int) string
		most    int // answers that say something
	}{
		"one home":        {func(i int) string { return fmt.Sprintf("2001:db8:77:1%02x::1", i%256) }, 20},
		"one customer":    {func(i int) string { return fmt.Sprintf("2001:db8:77:%x00::1", i%256) }, 40},
		"a whole company": {func(i int) string { return fmt.Sprintf("2001:db8:%x::1", i) }, 100},
		"a small company": {func(i int) string { return fmt.Sprintf("198.51.100.%d", i%250) }, 40},
		"all the world":   {func(i int) string { return fmt.Sprintf("2001:%x::1", 0x1000+i) }, 200},
	} {
		for _, emails := range []string{"emails left", "no emails left"} {
			t.Run(name+", "+emails, func(t *testing.T) {
				w := start(t, func(c *platform.Config) {
					c.TrustedProxies = 1
					if emails == "no emails left" {
						c.EmailsPerMonth = 200
					}
				})
				known := make([]string, 60)
				for i := range known {
					w.sql(`DELETE FROM mail.sent`)
					known[i] = w.person().email
				}
				if emails == "no emails left" {
					w.sql(`DELETE FROM mail.sent; INSERT INTO mail.sent (day, sign_ups) VALUES ((now() AT TIME ZONE 'UTC')::date, 200)`)
				}
				w.sql(`DELETE FROM platform.rate_limit`)
				// The first of every five has an account, so all fifty could be heard. What is looked for is how many questions are
				// answered at all: a "no" shows only while a "yes" would still be said.
				taken, last := 0, 0
				for i := range 300 {
					email := "nobody_" + short() + "@example.com"
					if i%5 == 0 {
						email = known[i/5]
					}
					a := w.from(c.network(i), "register", telling(email))
					if a.status == 429 && name == "one home" { // ten sign-ups in fifteen minutes, as ever: later, then
						w.sql(`DELETE FROM platform.rate_limit WHERE window_start <> date_trunc('day', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'`)
						a = w.from(c.network(i), "register", telling(email))
					}
					switch {
					case a.status == 409:
						taken, last = taken+1, i+1
					case a.status == 429 && name == "one home": // fifteen emails a day for one network, as ever
					case emails == "no emails left":
						a.is(503, "EMAIL_LIMIT")
					default:
						a.is(201)
					}
				}
				if last > c.most || last < c.most/2 || taken > last/5+1 {
					t.Errorf("heard %d times, the last at question %d", taken, last)
				}
			})
		}
	}
}

// A server on tables that are too old doesn't start. Before, it said that it was fine, and every sign-up failed.
func TestTheTablesHaveToBeThere(t *testing.T) {
	w := start(t)
	w.stop()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	for name, change := range map[string]string{"009_agreed.sql": `DELETE FROM platform.migration WHERE name = '009_agreed.sql'`, "010_newest.sql": `REVOKE SELECT ON platform.migration FROM platform_app`} {
		w.sql(`GRANT SELECT ON platform.migration TO platform_app; INSERT INTO platform.migration (name) VALUES ('009_agreed.sql') ON CONFLICT DO NOTHING`)
		w.sql(change)
		if a, err := app.New(context.Background(), w.cfg, quiet, w.mail); err == nil || !strings.Contains(err.Error(), name+" hasn't run") {
			t.Error("it starts:", err)
			if a != nil {
				a.Close()
			}
		}
	}
	w.sql(`GRANT SELECT ON platform.migration TO platform_app; INSERT INTO platform.migration (name) VALUES ('009_agreed.sql') ON CONFLICT DO NOTHING`)
	w.run()
}
