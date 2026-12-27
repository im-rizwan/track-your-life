package app_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"muhasabah/server/internal/mail"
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

// newCode makes another code with the same key, as a phone does.
func (p *person) newCode(k key) {
	p.w.t.Helper()
	id := newID()
	p.typesPassword()
	p.send("POST", "/api/v2/next", nextBody(id, k, nil), k.header()).is(200)
	p.send("POST", "/api/v2/next/take", object{"next": id}, k.header()).is(200)
}

// counts is what was counted today: the emails with codes, and the warnings.
func (w *world) counts() [2]int {
	return [2]int{one[int](w, `SELECT coalesce(sum(codes), 0)::int FROM mail.sent WHERE day = (now() AT TIME ZONE 'UTC')::date`),
		one[int](w, `SELECT coalesce(sum(warnings), 0)::int FROM mail.sent WHERE day = (now() AT TIME ZONE 'UTC')::date`)}
}

// The email about a new code takes one of the codes' places first, so that many new people don't use up what the
// warnings need. When neither has room, it waits.
func TestWhereTheEmailAboutACodeComesFrom(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailsPerMonth = 200 })
	another := func(codes, warnings int) *person {
		t.Helper()
		p, _, k := w.withVault()
		p.newCode(k)
		w.sendMail()
		if got := w.counts(); got != [2]int{codes, warnings} {
			t.Fatal(got, "were counted, not", codes, warnings)
		}
		return p
	}
	for n := range 7 {
		another(n+1, 0)
	}
	w.sql(`UPDATE mail.sent SET codes = 33`)
	another(34, 0)
	another(34, 1)
	w.sql(`UPDATE mail.sent SET warnings = 5`)
	late := another(34, 5)
	if len(w.mail.to(late.email)) != 0 {
		t.Fatal("above the plan")
	}
	w.sql(`UPDATE mail.sent SET day = day - 1`)
	w.sql(`UPDATE mail.outbox SET next_try_at = now()`)
	if w.sendMail(); len(w.mail.to(late.email)) != 1 {
		t.Fatal("it was forgotten")
	}
}

// One mailbox that takes no more emails must not use up everybody's: its place is given back after each try. And after
// the first tries there is one a day.
func TestAClosedMailboxCostsNobodyAnEmail(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailsPerMonth = 200 })
	closed := map[string]bool{}
	w.mail.service = func(l mail.Letter) error {
		if closed[l.To] {
			return errors.New("this mailbox is closed")
		}
		return nil
	}
	code, _, k := w.withVault()
	wait, _, _ := w.withVault()
	closed[code.email], closed[wait.email] = true, true
	code.newCode(k)
	wait.send("POST", "/api/v2/vault/removal", nil).is(202)
	pauses := []time.Duration{}
	for range 9 {
		w.sendMail()
		if got := w.counts(); got != [2]int{0, 0} {
			t.Fatal(got, "were counted, and none has left")
		}
		if n := one[int](w, `SELECT count(*) FROM mail.outbox`); n != 2 {
			t.Fatal(n, "are left")
		}
		seconds := one[int](w, `SELECT round(extract(epoch FROM max(next_try_at) - now()))::int FROM mail.outbox`)
		pauses = append(pauses, (time.Duration(seconds) * time.Second).Round(time.Minute))
		w.sql(`UPDATE mail.outbox SET next_try_at = now()`)
	}
	minutes := []int{1, 4, 16, 64, 256, 1024, 1440, 1440, 1440}
	for i, m := range minutes {
		if pauses[i] != time.Duration(m)*time.Minute {
			t.Fatal(pauses)
		}
	}
	// A place that was taken yesterday is given back to yesterday.
	w.sql(`INSERT INTO mail.sent (day, codes) SELECT day - 1, 3 FROM mail.sent`)
	w.sendMail()
	if n := one[int](w, `SELECT codes FROM mail.sent WHERE codes > 0`); n != 3 {
		t.Fatal(n)
	}
	other, _, k := w.withVault()
	other.newCode(k)
	other.send("POST", "/api/v2/vault/removal", nil).is(202)
	if w.sendMail(); len(w.mail.to(other.email)) != 2 {
		t.Fatal("somebody else's have to wait")
	}
	if got := w.counts(); got != [2]int{1, 1} {
		t.Fatal(got)
	}
	// The mailbox opens again.
	clear(closed)
	w.sql(`UPDATE mail.outbox SET next_try_at = now()`)
	if w.sendMail(); len(w.mail.to(code.email)) != 1 || len(w.mail.to(wait.email)) != 1 {
		t.Fatal("they were given up")
	}
}

// A place for a code isn't given back: a stranger could count the day's, and would see that an email really was tried.
func TestARefusedCodeStaysCounted(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailsPerMonth = 200 })
	known := w.person()
	w.mail.breakIt(true)
	for _, e := range []string{known.email, "nobody@example.com"} {
		before := w.counts()[0]
		w.auth("forgot-password", object{"email": e}).is(200)
		if w.app.Settle(); w.counts()[0] != before+1 {
			t.Fatal(e)
		}
	}
}

// Two emails a day about somebody's codes are enough to warn them. What comes after that is told the next day, all in one.
func TestOneEmailForSeveralCodes(t *testing.T) {
	awayFromMidnight()
	w := start(t, func(c *platform.Config) { c.EmailsPerMonth = 200 })
	p, _, k := w.withVault()
	for range 5 {
		p.newCode(k)
		w.sendMail()
	}
	if n := len(w.mail.to(p.email)); n != 2 || w.counts() != [2]int{2, 0} {
		t.Fatal(n, "emails on the first day,", w.counts())
	}
	if n := one[int](w, `SELECT count(*) FROM mail.outbox WHERE params->>'codes' = '3' AND next_try_at = date_trunc('day', now(), 'UTC') + interval '1 day 1 minute'`); n != 1 {
		t.Fatal(n, "notices about three codes wait until tomorrow")
	}
	w.sql(`UPDATE mail.outbox SET next_try_at = next_try_at - interval '1 day'`)
	w.sendMail()
	list := w.mail.to(p.email)
	if len(list) != 3 || !strings.HasPrefix(list[2].Text, "3 new recovery codes were made for your Muhasabah history, the last one on ") || !strings.HasPrefix(list[1].Text, "A recovery code was made") {
		t.Fatal(len(list), list[len(list)-1].Text)
	}
	if one[int](w, `SELECT count(*) FROM mail.outbox`) != 0 {
		t.Fatal("some are left")
	}
	// Several that couldn't leave become one too, and it stays one when it is tried again.
	q, _, k := w.withVault()
	w.mail.breakIt(true)
	for range 2 {
		q.newCode(k)
		w.sendMail()
	}
	w.sql(`UPDATE mail.outbox SET next_try_at = now()`)
	w.sendMail()
	w.mail.breakIt(false)
	w.sql(`UPDATE mail.outbox SET next_try_at = now()`)
	w.sendMail()
	if l := w.mail.to(q.email); len(l) != 1 || !strings.HasPrefix(l[0].Text, "2 new recovery codes") {
		t.Fatal(len(l), l[0].Text)
	}
}

// The notice goes to the address that the account had when the code was made. Whoever made the code for themselves could
// change the address before the notice leaves.
func TestAWaitingNoticeKeepsItsAddress(t *testing.T) {
	awayFromMidnight()
	w := start(t, func(c *platform.Config) { c.EmailsPerMonth = 200 })
	p, _, k := w.withVault()
	owner, thief := p.email, "thief_"+short()+"@example.com"
	for range 3 {
		p.newCode(k)
		w.sendMail()
	}
	p.send("POST", "/api/v1/users/email/request", object{"newEmail": thief, "password": goodPassword}).is(200)
	p.send("POST", "/api/v1/users/email/confirm", object{"otp": w.mail.to(thief)[0].Code}, k.header()).is(200)
	p.newCode(k) // this one belongs to the new address
	w.sendMail()
	w.sql(`UPDATE mail.outbox SET next_try_at = now()`)
	w.sendMail()
	about := func(address string) (n int) {
		for _, l := range w.mail.to(address) {
			if strings.Contains(l.Subject, "recovery code") {
				n++
				if !strings.HasPrefix(l.Text, "A recovery code was made") {
					t.Error("two addresses in one notice:", l.Text)
				}
			}
		}
		return n
	}
	if a, b := about(owner), about(thief); a != 3 || b != 1 {
		t.Fatal(a, "to the owner's address and", b, "to the other")
	}
	// Nothing stays when the account is deleted, and nobody is told about a history that is gone.
	p.newCode(k)
	w.sendMail()
	if one[int](w, `SELECT count(*) FROM mail.outbox`) != 1 {
		t.Fatal("this test tests nothing")
	}
	w.sql(`SELECT accounts.delete_user($1)`, p.id)
	w.sendMail()
	if one[int](w, `SELECT count(*) FROM mail.outbox`) != 0 {
		t.Fatal("an address is left")
	}
}

// Somebody at the open phone, who knows the password, begins six and finishes none. The owner can still lock them out.
func TestTheOwnerCanAlwaysMakeANewKey(t *testing.T) {
	awayFromMidnight()
	w := start(t)
	begin := func(p *person, k, to key) *answer {
		p.typesPassword()
		return p.send("POST", "/api/v2/next", nextBody(newID(), to, nil), k.header())
	}
	for _, how := range []string{"changed", "forgotten"} {
		p, _, k := w.withVault()
		for range 6 {
			begin(p, k, k).is(200)
		}
		begin(p, k, k).is(429)
		for range 6 { // codes don't count against keys
			begin(p, k, newKey(2)).is(200)
		}
		begin(p, k, newKey(2)).is(429)
		// A new password starts both numbers again, because it signs everybody else out.
		if how == "changed" {
			p.send("PUT", "/api/v1/auth/password", object{"currentPassword": goodPassword, "newPassword": "Newer@12345"}).is(200)
		} else {
			w.auth("forgot-password", object{"email": p.email}).is(200)
			w.auth("reset-password", object{"email": p.email, "otp": w.mail.to(p.email)[0].Code, "newPassword": "Newer@12345"}).is(200)
		}
		p.signIn()
		begin(p, k, newKey(2)).is(200)
		begin(p, k, k).is(200)
	}
}

// Among those that wait, who has waited longest goes first, and one person takes one place however many codes they make.
func TestTheListOfNoticesIsFair(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailsPerMonth = 200 })
	full := func() {
		w.sql(`INSERT INTO mail.sent (day, warnings, codes) VALUES ((now() AT TIME ZONE 'UTC')::date, 5, 34) ON CONFLICT (day) DO UPDATE SET warnings = 5, codes = 34`)
	}
	full()
	type member struct {
		*person
		k key
	}
	people := []member{}
	for range 6 {
		p, _, k := w.withVault()
		people = append(people, member{p, k})
	}
	for range 3 {
		for _, p := range people {
			p.newCode(p.k)
			w.sendMail()
		}
	}
	if n := one[int](w, `SELECT count(*) FROM mail.outbox`); n != 6 {
		t.Fatal(n, "wait for 6 people")
	}
	for i := range people {
		// Room for one. The last one makes more codes meanwhile, and gets no other place by it.
		w.sql(`UPDATE mail.sent SET codes = 33`)
		w.sql(`UPDATE mail.outbox SET next_try_at = date_trunc('second', now())`)
		w.sendMail()
		for j, p := range people {
			if got := len(w.mail.to(p.email)); got != 0 && j > i || got != 1 && j <= i {
				t.Fatal("round", i, "person", j, got)
			}
		}
		full()
		if i < 3 {
			people[5].newCode(people[5].k)
			w.sendMail()
		}
	}
}

// awayFromMidnight waits when a day is about to end, because some limits are for a day.
func awayFromMidnight() {
	now := time.Now()
	if left := now.Truncate(24 * time.Hour).Add(24 * time.Hour).Sub(now); left < 20*time.Second {
		time.Sleep(left + time.Second)
	}
}

// Nothing else tells the owner, so this one is tried for two weeks when the email service is down.
func TestTheEmailAboutACodeIsTriedForTwoWeeks(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	w.mail.breakIt(true)
	p.newCode(k)
	for _, days := range []int{0, 5, 13, 15} {
		w.sql(`UPDATE mail.outbox SET created_at = now() - interval '30 days', next_try_at = now(),
			params = jsonb_build_object('on', to_char(now() - make_interval(days => $1), 'YYYY-MM-DD"T"HH24:MI:SS"Z"'))`, days)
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
