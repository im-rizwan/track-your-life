package app_test

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"muhasabah/server/internal/platform"
)

// An account here says something about a person's religion. So a stranger must not be able to find out
// who has one, by any request. taken_test.go has the one exception, and that it ends in this same silence.
func TestAStrangerLearnsNothing(t *testing.T) {
	w := start(t, neverSays)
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
		known, unfinished, unknown := w.person().email, "somebody_"+short()+"@example.com", "nobody_"+short()+"@example.com"
		w.signUp(unfinished, goodPassword)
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

// What a stranger is told may not depend on what is behind an address, nor on what its owner does meanwhile. A random
// stranger tries everything that needs no mailbox, in any order, with every number they were ever given. The same is
// done with one address of each kind, and all have to hear the same, word for word.
func TestAStrangerWithPatience(t *testing.T) {
	w := start(t, neverSays)
	stranger := w.person()
	reset := func(email string) {
		w.auth("forgot-password", object{"email": email}).is(200)
		w.app.Settle()
		list := w.mail.to(email)
		w.auth("reset-password", object{"email": email, "otp": list[len(list)-1].Code, "newPassword": "Newer@12345"}).is(200)
	}
	kinds := []struct {
		name    string
		account bool
		owner   func(email string, step int) // before each of the stranger's steps
	}{
		{"nobody", false, func(string, int) {}},
		{"an account", true, func(string, int) {}},
		{"an account whose owner signs in all the time", true, func(e string, step int) {
			if w.sql(`DELETE FROM platform.rate_limit`); step < 3 { // later the stranger may have locked it
				w.login(e, goodPassword).is(200)
			}
		}},
		{"an account that gets a new password", true, func(e string, step int) {
			if step == 7 {
				reset(e)
			}
		}},
		{"an account that is deleted", true, func(e string, step int) {
			if step == 7 {
				w.sql(`SELECT accounts.delete_user(id) FROM accounts.account WHERE email = $1`, e)
			}
		}},
		{"somebody else's sign-up", false, func(e string, step int) {
			if step == 0 {
				w.signUp(e, goodPassword)
			}
		}},
		{"somebody who joins", false, func(e string, step int) {
			if step == 7 {
				number, code := w.signUp(e, goodPassword)
				w.confirm(e, number, code).is(200)
			}
		}},
		{"an account that moves to this address", false, func(e string, step int) {
			if step == 7 {
				w.sql(`UPDATE accounts.account SET email = $1 WHERE id = $2`, e, w.person().id)
			}
		}},
		{"an account that moves away", true, func(e string, step int) {
			if step == 7 {
				w.sql(`UPDATE accounts.account SET email = 'gone_' || email WHERE email = $1`, e)
			}
		}},
	}
	heard := map[string]int{}                    // which answers came at all
	seeds, _ := strconv.Atoi(os.Getenv("GAMES")) // GAMES=100 for a long run
	for seed := range uint64(max(seeds, 3)) {
		var first []string
		for _, kind := range kinds {
			r := rand.New(rand.NewPCG(seed, 1)) // the same steps for each
			email := "e" + short() + "@example.com"
			if kind.account {
				w.sql(`UPDATE accounts.account SET email = $1 WHERE id = $2`, email, w.person().id)
			}
			numbers, told := []string{"unknown"}, []string{}
			for step := range 16 {
				kind.owner(email, step)
				number, password := numbers[r.IntN(len(numbers))], []string{strangers, "Another@123", "Third@12345"}[r.IntN(3)]
				var a *answer
				var what string
				switch n := r.IntN(12); n {
				case 0, 1, 2:
					what, a = "register "+password, w.auth("register", object{"email": email, "password": password})
				case 3, 4, 5, 6:
					what, a = "login "+password, w.auth("login", object{"email": email, "password": password})
				case 7:
					what, a = "verify-email", w.confirm(email, number, "123456")
				case 8:
					what, a = "resend-verification", w.auth("resend-verification", object{"email": email, "signUp": number})
				case 9:
					what, a = "forgot-password", w.auth("forgot-password", object{"email": email})
				case 10:
					what, a = "reset-password", w.auth("reset-password", object{"email": email, "otp": "123456", "newPassword": password})
				case 11:
					w.sql(`DELETE FROM platform.rate_limit`)
					what, a = "email/request", stranger.send("POST", "/api/v1/users/email/request", object{"newEmail": email, "password": goodPassword})
				}
				for _, facts := range []object{a.data(), a.facts()} {
					if n, ok := facts["signUp"].(string); ok {
						a.raw = strings.ReplaceAll(a.raw, n, "NUMBER")
						numbers = append(numbers, n)
					}
				}
				heard[fmt.Sprint(what, " ", a.status, " ", a.code())]++
				told = append(told, fmt.Sprint(what, " ", a.status, " ", strings.ReplaceAll(a.raw, email, "EMAIL"), " ", a.header["Content-Length"]))
			}
			w.app.Settle()
			if first == nil {
				first = told
			}
			for i := range told {
				if told[i] != first[i] {
					t.Fatalf("seed %d: %s is told something else than %s, after\n%s\n%s\n%s", seed, kind.name, kinds[0].name, strings.Join(told[:i], "\n"), first[i], told[i])
				}
			}
		}
	}
	for _, answer := range []string{"register " + strangers + " 201 ", "login " + strangers + " 401 EMAIL_NOT_VERIFIED", "login " + strangers + " 401 INVALID_CREDENTIALS", "login " + strangers + " 401 PASSWORD_RESET_REQUIRED"} {
		if heard[answer] == 0 {
			t.Error("this never happened: ", answer, heard)
		}
	}
}

// The time an answer takes may tell no more than its words. Here every row that is written costs 80 ms, except those
// that count requests, so that one more or less shows. With a database across a network it does. Checking a password takes
// so long that 80 ms could get lost in it, so for those only the rows count. They are counted for all, also those that are
// written after the answer: the stranger's next request could feel them.
func TestAStrangerWithAWatch(t *testing.T) {
	w := start(t, neverSays)
	stranger := w.person()
	w.sql(`CREATE SEQUENCE public.written; GRANT USAGE ON SEQUENCE public.written TO PUBLIC`)
	w.sql(`CREATE FUNCTION public.slow() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM nextval('public.written'), pg_sleep(0.08); RETURN NULL; END $$`)
	w.sql(`DO $$ DECLARE x regclass; BEGIN
		FOR x IN SELECT oid FROM pg_class WHERE relkind = 'r' AND relname <> 'rate_limit' AND relnamespace IN ('accounts'::regnamespace, 'mail'::regnamespace, 'platform'::regnamespace, 'vault'::regnamespace) LOOP
			EXECUTE format('CREATE TRIGGER slow AFTER INSERT OR UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION public.slow()', x);
		END LOOP; END $$`)
	quickly := func(text string, args ...any) { // without the waiting
		w.sql(`SET session_replication_role = replica`)
		w.sql(text, args...)
		w.sql(`SET session_replication_role = DEFAULT`)
	}
	post := func(path string, body object) func() *answer {
		return func() *answer { return w.send("POST", "/api/v1/auth/"+path, body, nil) }
	}
	change := func(email string) func() *answer {
		return func() *answer {
			return stranger.send("POST", "/api/v1/users/email/request", object{"newEmail": email, "password": goodPassword})
		}
	}
	number := func(email string) string {
		n, _ := w.signUp(email, strangers)
		return n
	}
	change("first@example.com")().is(200) // every later one ends the code of the one before
	kinds := []string{"nobody", "an account", "somebody else's sign-up"}
	address := func(kind string) string {
		email := "w" + short() + "@example.com"
		switch kind {
		case "an account":
			quickly(`UPDATE accounts.account SET email = $1 WHERE id = $2`, email, w.person().id)
		case "somebody else's sign-up":
			w.signUp(email, goodPassword)
		}
		return email
	}
	for name, prepare := range map[string]func(email string) func() *answer{
		"forgot-password":  func(e string) func() *answer { return post("forgot-password", object{"email": e}) },
		"resend-reset-otp": func(e string) func() *answer { return post("resend-reset-otp", object{"email": e}) },
		"email/request":    change,
		"register":         func(e string) func() *answer { return post("register", object{"email": e, "password": strangers}) },
		"login":            func(e string) func() *answer { return post("login", object{"email": e, "password": strangers}) },
		"login after signing up": func(e string) func() *answer {
			number(e)
			return post("login", object{"email": e, "password": strangers})
		},
		"the fifth login": func(e string) func() *answer {
			for range 4 {
				w.login(e, "Wrong@12345").is(401, "INVALID_CREDENTIALS")
			}
			return post("login", object{"email": e, "password": strangers})
		},
		"verify-email": func(e string) func() *answer {
			return post("verify-email", object{"email": e, "signUp": number(e), "otp": "123456"})
		},
		"resend-verification": func(e string) func() *answer {
			return post("resend-verification", object{"email": e, "signUp": number(e)})
		},
		"verify-reset-otp": func(e string) func() *answer {
			return post("verify-reset-otp", object{"email": e, "otp": "123456"})
		},
		"reset-password": func(e string) func() *answer {
			return post("reset-password", object{"email": e, "otp": "123456", "newPassword": strangers})
		},
	} {
		took, rows := map[string]time.Duration{}, map[string]int{}
		differs := func() bool {
			for _, kind := range kinds {
				apart := (took[kind] - took["nobody"]).Abs() > 40*time.Millisecond
				if name == "register" || name == "email/request" || strings.Contains(name, "login") {
					apart = false
				}
				if apart || rows[kind] != rows["nobody"] {
					return true
				}
			}
			return false
		}
		// The best of three, and of up to nine where something differs, because a computer sometimes does something else.
		// A row that is written for some addresses only takes its 80 ms every time.
		for round := 0; round < 9 && (round < 3 || differs()); round++ {
			for _, kind := range kinds {
				ask := prepare(address(kind))
				w.app.Settle()
				quickly(`DELETE FROM platform.rate_limit`)
				w.sql(`ALTER SEQUENCE public.written RESTART`)
				began := time.Now()
				a := ask()
				spent := time.Since(began).Round(time.Millisecond)
				if best, before := took[kind]; !before || spent < best {
					took[kind] = spent
				}
				if a.status >= 500 || a.status == 429 {
					t.Fatal(name, a.raw)
				}
				w.app.Settle()
				if n := one[int](w, `SELECT nextval('public.written')::int - 1`); round == 0 || n > rows[kind] {
					rows[kind] = n
				}
			}
		}
		if differs() {
			t.Errorf("%s takes longer or shorter for some: %v, rows %v", name, took, rows)
		}
	}
}

// Every password that is tried counts, for every address: also one that was hidden in a sign-up, where the answer is
// EMAIL_NOT_VERIFIED instead of a sign-in. Otherwise a stranger could try as many as they can sign up with.
func TestEveryGuessCounts(t *testing.T) {
	w := start(t)
	owner := w.person()
	for _, email := range []string{owner.email, "nobody_" + short() + "@example.com"} {
		for i := range 5 {
			guess := fmt.Sprintf("Guess%d@123", i)
			w.signUp(email, guess)
			w.login(email, guess).is(401, "EMAIL_NOT_VERIFIED")
		}
		w.signUp(email, "Guess6@123")
		w.login(email, "Guess6@123").is(401, "PASSWORD_RESET_REQUIRED")
		w.login(email, goodPassword).is(401, "PASSWORD_RESET_REQUIRED")
	}
	// Whoever closed the app while signing up has five tries, and what they were given last still works after the sixth.
	email := "on_" + short() + "@example.com"
	number, code := w.signUp(email, goodPassword)
	for range 5 {
		number = w.login(email, goodPassword).is(401, "EMAIL_NOT_VERIFIED").facts()["signUp"].(string)
	}
	w.login(email, goodPassword).is(401, "PASSWORD_RESET_REQUIRED")
	w.confirm(email, number, code).is(200)

	// Thirty at once, and the right one last. It is compared only after the ones before it were counted.
	for range 5 {
		p := w.person()
		w.sql(`DELETE FROM platform.rate_limit`)
		together(30, func(i int) {
			password := strangers
			if i == 29 {
				time.Sleep(150 * time.Millisecond)
				password = goodPassword
			}
			w.send("POST", "/api/v1/auth/login", object{"email": p.email, "password": password}, nil).is(401)
		})
	}
}

// Asking for one address ends the code for the one before, also when the second has an account. Otherwise the first code,
// which still works or doesn't, tells about the second address.
func TestAskingForTwoAddresses(t *testing.T) {
	w := start(t, neverSays)
	ask := func(p *person, email string) {
		w.sql(`DELETE FROM platform.rate_limit`)
		p.send("POST", "/api/v1/users/email/request", object{"newEmail": email, "password": goodPassword}).is(200)
	}
	known := w.person()
	for _, second := range []string{known.email, "nobody_" + short() + "@example.com"} {
		stranger, own := w.person(), "own_"+short()+"@example.com"
		ask(stranger, own)
		ask(stranger, second)
		stranger.send("POST", "/api/v1/users/email/confirm", object{"otp": w.mail.to(own)[0].Code}).is(422)
	}
	// The address that is taken is told so, without a code.
	if l := w.mail.to(known.email); len(l) != 1 || l[0].Code != "" {
		t.Fatal(l)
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
	if l := w.mail.to(p.email); len(l) != 1 || !strings.Contains(l[0].Subject, "already have a Muhasabah account") || l[0].Code != "" {
		t.Fatal(l)
	}
	w.login(p.email, goodPassword).is(200)
	number = w.login(p.email, strangers).is(401, "EMAIL_NOT_VERIFIED").facts()["signUp"].(string) // as for any address
	w.auth("resend-verification", object{"email": p.email, "signUp": number}).is(200)
	w.app.Settle()
	if l := w.mail.to(p.email); len(l) != 2 || !strings.Contains(l[1].Subject, "already have a Muhasabah account") || l[1].Code != "" {
		t.Fatal("a code for an account that is confirmed")
	}
	p.send("GET", "/api/v2/vault", nil).is(200)
	if one[int](w, `SELECT count(*) FROM accounts.code WHERE user_id = $1`, p.id) != 0 {
		t.Fatal("something was stored with the account")
	}
}

// The locked backups still hold a deleted account for some days, and the email says so.
func TestTheGoodbyeIsTrue(t *testing.T) {
	w := start(t)
	p := w.person()
	p.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": p.askToDelete()}).is(200)
	w.sendMail()
	list := w.mail.to(p.email)
	if text := list[len(list)-1].Text; !strings.Contains(text, "The locked backups go within 8 days") || strings.Contains(text, "All your data") {
		t.Fatal(text)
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
		{
			again := w.login(email, strangers).is(401, "EMAIL_NOT_VERIFIED").facts()["signUp"].(string)
			w.confirm(email, again, code).is(422)
			w.auth("resend-verification", object{"email": email, "signUp": again}).is(200)
		}
		// None of that took the owner's place.
		w.confirm(email, own, code).is(200)
		w.login(email, goodPassword).is(200)
		// Theirs waits on, as if nobody had confirmed the address. It leads nowhere, with the code from the mailbox too.
		again := w.login(email, strangers).is(401, "EMAIL_NOT_VERIFIED").facts()["signUp"].(string)
		w.confirm(email, theirs, theirCode).is(422)
		w.auth("resend-verification", object{"email": email, "signUp": again}).is(200)
		w.confirm(email, again, theirCode).is(422)
		w.login(email, goodPassword).is(200)
		if n := one[int](w, `SELECT count(*) FROM accounts.account WHERE email = $1`, email); n != 1 {
			t.Fatal(name, n, "accounts")
		}
		w.sql(`UPDATE accounts.newcomer SET created_at = created_at - interval '8 days'`)
		w.runJobs()
		if n := one[int](w, `SELECT count(*) FROM accounts.newcomer`); n != 0 {
			t.Fatal(name, "a sign-up is left after a week")
		}
		w.login(email, strangers).is(401, "INVALID_CREDENTIALS")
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

	// After 7 days the sign-up is forgotten, and they sign up again.
	email = "late_" + short() + "@example.com"
	w.signUp(email, goodPassword)
	w.sql(`UPDATE accounts.newcomer SET created_at = created_at - interval '8 days'`)
	w.runJobs()
	w.login(email, goodPassword).is(401, "INVALID_CREDENTIALS")
	number, code = w.signUp(email, goodPassword)
	w.confirm(email, number, code).is(200)

	// Many at once: no error, no account, and none takes another's place.
	email = "many_" + short() + "@example.com"
	first, code := w.signUp(email, goodPassword)
	w.sql(`DELETE FROM platform.rate_limit`)
	together(5, func(int) {
		w.send("POST", "/api/v1/auth/register", object{"email": email, "password": strangers}, nil).is(201)
	})
	if one[int](w, `SELECT count(*) FROM accounts.account WHERE email = $1`, email) != 0 || one[int](w, `SELECT count(*) FROM accounts.newcomer`) != 6 {
		t.Fatal("not six sign-ups without an account")
	}
	w.confirm(email, first, code).is(200)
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
		w.login(email, strangers).is(401, "EMAIL_NOT_VERIFIED")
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
	if n := one[int](w, `SELECT count(*) FROM accounts.newcomer`); n != 23 {
		t.Fatal("a sign-up was written down that can't be confirmed")
	}
	// A new password can still be had by those who are here. A stranger's request counts the same, or the last
	// email of a day would tell which addresses have an account.
	if n := usedUp(func() int { return forgot("nobody@example.com") }); n != 11 {
		t.Fatal(n, "codes on the first day, after 23 sign-ups")
	}
	if forgot(known.email) != 503 || len(w.mail.to(known.email)) != 0 {
		t.Fatal("the answer differs")
	}
	// Whoever is signed in still gets one that is kept, so that strangers can't stop anybody from leaving. Two of the
	// day's five warnings stay, and what an address has asked for is no secret: strangers hear the same as before.
	askToLeave := func(p *person) *answer {
		return p.send("POST", "/api/v1/auth/delete-account/initiate", object{"password": goodPassword})
	}
	askToLeave(known).is(200)
	askToLeave(known).is(503, "EMAIL_LIMIT") // one for each
	if l := w.mail.to(known.email); len(l) != 1 || l[0].Code == "" {
		t.Fatal(len(l), "emails to the one who wants to leave")
	}
	mover := w.person()
	mover.send("POST", "/api/v1/users/email/request", object{"newEmail": "m_" + short() + "@example.com", "password": goodPassword}).is(200)
	askToLeave(w.person()).is(200)
	askToLeave(w.person()).is(503, "EMAIL_LIMIT")
	if n := one[int](w, `SELECT warnings FROM mail.sent`); n != 3 {
		t.Fatal(n, "of the day's 5 warnings are used up")
	}
	if forgot("nobody@example.com") != 503 || forgot(known.email) != 503 || register() != 503 {
		t.Fatal("strangers get some of those that are kept")
	}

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
	// They are signed in now. Other devices wait: were the count taken away, a stranger would see that somebody
	// with an account did something.
	w.login(p.email, "Newer@12345").is(401, "PASSWORD_RESET_REQUIRED")
	w.sql(`UPDATE accounts.failed_sign_in SET attempted_at = attempted_at - interval '16 minutes'`)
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
	w.sql(`INSERT INTO mail.sent (day, warnings, codes) VALUES ((now() AT TIME ZONE 'UTC')::date, 4, 34)`)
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
