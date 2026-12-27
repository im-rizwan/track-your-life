package app_test

import (
	"strings"
	"testing"
	"time"

	"muhasabah/server/internal/platform"
)

// A new recovery code, with the key as it is: that is how a phone does it. Whoever holds the unlocked phone and knows
// the password could make one for themselves, so the owner hears of it.
func TestANewCodeTellsTheOwner(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	id := newID()
	p.typesPassword()
	p.send("POST", "/api/v2/next", nextBody(id, k, nil), k.header()).is(200)
	w.sendMail()
	if len(w.mail.to(p.email)) != 0 {
		t.Fatal("an email before anything has changed")
	}
	for range 2 { // the second is sent again after a lost answer
		p.send("POST", "/api/v2/next/take", object{"next": id}, k.header()).is(200)
	}
	w.sendMail()
	if l := w.mail.to(p.email); len(l) != 1 || !strings.Contains(l[0].Subject, "new recovery code") {
		t.Fatal(len(l), "emails about the new code")
	}
}

// A first code, another one and a new key are told in the same words. Otherwise somebody at another's open browser would
// choose the way with the calmer email.
func TestOneTextForEveryNewCode(t *testing.T) {
	w := start(t)
	texts := map[string]int{}
	for _, how := range []string{"code", "code from another device", "key", "key and all others signed out", "key without the one before"} {
		p, _, k := w.withVault()
		id, to := newID(), newKey(2)
		body := nextBody(id, to, wrap())
		switch how {
		case "code":
			body = nextBody(id, k, nil)
		case "code from another device":
			body = nextBody(id, k, nil)
			p.signIn()
		case "key and all others signed out":
			body["signOutOthers"] = true
		case "key without the one before": // as a browser makes it
			body = nextBody(id, to, nil)
		}
		p.typesPassword()
		p.send("POST", "/api/v2/next", body, k.header()).is(200)
		taken := object{"next": id}
		if strings.HasPrefix(how, "key") {
			taken = p.take(id, nil)
		}
		p.send("POST", "/api/v2/next/take", taken, k.header()).is(200)
		w.sendMail()
		list := w.mail.to(p.email)
		if len(list) != 1 {
			t.Fatal(how, len(list), "emails")
		}
		texts[list[0].Subject+list[0].Text]++
		if !strings.Contains(list[0].Text, time.Now().UTC().Format("on 2 January 2006")) {
			t.Error("the day is missing:", list[0].Text)
		}
	}
	if len(texts) != 1 {
		t.Fatal(texts)
	}
}

// The email about a new code takes one of the codes' places first, so that many new people don't use up what the
// warnings need. When neither has room, it waits.
func TestWhereTheEmailAboutACodeComesFrom(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailsPerMonth = 200 })
	another := func() *person {
		p, _, k := w.withVault()
		id := newID()
		p.typesPassword()
		p.send("POST", "/api/v2/next", nextBody(id, k, nil), k.header()).is(200)
		p.send("POST", "/api/v2/next/take", object{"next": id}, k.header()).is(200)
		w.sendMail()
		return p
	}
	sent := func(codes, warnings int) {
		t.Helper()
		if a, b := one[int](w, `SELECT codes FROM mail.sent`), one[int](w, `SELECT warnings FROM mail.sent`); a != codes || b != warnings {
			t.Fatal(a, "codes and", b, "warnings, not", codes, "and", warnings)
		}
	}
	for range 7 {
		another()
	}
	sent(7, 0)
	w.sql(`UPDATE mail.sent SET codes = 33`)
	another()
	another()
	sent(34, 1)
	w.sql(`UPDATE mail.sent SET warnings = 5`)
	late := another()
	if sent(34, 5); len(w.mail.to(late.email)) != 0 {
		t.Fatal("above the plan")
	}
	w.sql(`UPDATE mail.sent SET day = day - 1`)
	w.sql(`UPDATE mail.outbox SET next_try_at = now()`)
	if w.sendMail(); len(w.mail.to(late.email)) != 1 {
		t.Fatal("it was forgotten")
	}
}

// Nothing else tells the owner, so this one is tried for two weeks when the email service is down.
func TestTheEmailAboutACodeIsTriedForTwoWeeks(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	id := newID()
	p.typesPassword()
	w.mail.breakIt(true)
	p.send("POST", "/api/v2/next", nextBody(id, k, nil), k.header()).is(200)
	p.send("POST", "/api/v2/next/take", object{"next": id}, k.header()).is(200)
	for _, days := range []int{0, 5, 13, 15} {
		w.sql(`UPDATE mail.outbox SET created_at = now() - make_interval(days => $1), next_try_at = now()`, days)
		w.sendMail()
		if left := one[int](w, `SELECT count(*) FROM mail.outbox`); (left == 1) != (days < 14) {
			t.Fatal(left, "are left after", days, "days")
		}
	}
}

// Whoever uses a code goes on to change the account, and others take the account first and then the codes. In different
// orders they would wait for each other, and somebody would get an error. Writing takes 10 ms here, so that they meet.
func TestNobodyWaitsForEachOther(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.StrictLimits = false })
	people := []*person{}
	for range 40 {
		people = append(people, w.person())
	}
	w.sql(`CREATE FUNCTION public.slow() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(0.01); RETURN NULL; END $$`)
	for _, table := range []string{"accounts.account", "accounts.code", "accounts.email_change"} {
		w.sql(`CREATE TRIGGER slow AFTER INSERT OR UPDATE OR DELETE ON ` + table + ` FOR EACH ROW EXECUTE FUNCTION public.slow()`)
	}
	fine := func(what string, a *answer) {
		if a.status >= 500 {
			t.Error(what, a.raw)
		}
	}
	askToMove := func(p *person, to string) *answer {
		return p.send("POST", "/api/v1/users/email/request", object{"newEmail": to, "password": goodPassword})
	}
	for i, p := range people {
		to := "to_" + short() + "@example.com"
		askToMove(p, to).is(200)
		code := w.mail.to(to)[0].Code
		w.auth("forgot-password", object{"email": p.email}).is(200)
		reset := w.mail.to(p.email)[0].Code
		w.sql(`INSERT INTO accounts.email_change (user_id, new_email, requested_at, due_at, notified_at) VALUES ($1, $2, now() - interval '20 days', now() - interval '1 day', now() - interval '20 days')`, p.id, "late_"+short()+"@example.com")
		wait := func() { time.Sleep(time.Duration(i%8) * 2 * time.Millisecond) }
		together(4, func(n int) {
			switch n {
			case 0:
				fine("a new address", p.send("POST", "/api/v1/users/email/confirm", object{"otp": code}))
			case 1:
				wait()
				fine("another code for it", askToMove(p, "other_"+short()+"@example.com"))
			case 2:
				wait()
				if i%2 == 0 {
					w.runJobs()
				} else {
					w.sql(`SELECT accounts.delete_user($1)`, p.id)
				}
			case 3:
				if i%4 > 1 {
					fine("a new password", w.auth("reset-password", object{"email": p.email, "otp": reset, "newPassword": "Newer@12345"}))
				}
			}
		})
	}
	w.app.Settle()
	if text := w.logs.text(); strings.Contains(text, "deadlock") || strings.Contains(text, `"level":"ERROR"`) {
		t.Fatal(text[strings.LastIndex(text, "ERROR"):])
	}
}
