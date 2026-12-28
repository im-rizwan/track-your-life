package app_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"muhasabah/server/internal/mail"
	"muhasabah/server/internal/platform"
)

// How emails with a code leave: internal/mail/line.go.

// oneAtATime is an email service like EmailJS, only quicker: it takes one email in a while, and refuses more.
type oneAtATime struct {
	mu      sync.Mutex
	while   time.Duration
	last    time.Time
	refused int
	came    map[string][]time.Time
}

func (o *oneAtATime) take(l mail.Letter) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	early := time.Since(o.last) < o.while
	o.last = time.Now()
	if early {
		o.refused++
		return errors.New("too many requests")
	}
	o.came[l.To] = append(o.came[l.To], o.last)
	return nil
}

// A stranger asks for a new password for somebody's address, and then for emails of their own. Neither a refusal, nor the
// answer, nor the moment at which their own emails come may show whether the first one was really sent.
func TestAnEmailTellsNothingAboutAnother(t *testing.T) {
	const every = 100 * time.Millisecond // long enough for a busy computer
	const place = 2 * every
	w := start(t, func(c *platform.Config) { c.EmailEvery = every })
	service := &oneAtATime{while: every / 2, came: map[string][]time.Time{}}
	w.mail.service = service.take
	known, nobody := w.person().email, "nobody_"+short()+"@example.com"
	came := map[string]int{}
	for range 4 {
		for _, email := range []string{known, nobody} {
			w.app.Settle()
			w.sql(`DELETE FROM platform.rate_limit`)
			began := time.Now()
			w.auth("forgot-password", object{"email": email}).is(200)
			own := []string{"own1_" + short() + "@example.com", "own2_" + short() + "@example.com"}
			answered := [2]time.Time{}
			for i, e := range own {
				w.auth("register", object{"email": e, "password": strangers}).is(201)
				answered[i] = time.Now()
			}
			w.app.Settle()
			for i, e := range own {
				list := service.came[e]
				if len(list) != 1 {
					t.Fatal("an email of the stranger's own was refused or lost")
				}
				// Never before the place after the first request's, and soon after its own answer. A further try comes 8 places later.
				if list[0].Sub(began) < place*time.Duration(i+1) || list[0].Sub(answered[i]) > place*4 {
					t.Errorf("the stranger's email %d came %v after the first request and %v after its own, with places of %v", i+1, list[0].Sub(began), list[0].Sub(answered[i]), place)
				}
			}
			if gap := service.came[own[1]][0].Sub(service.came[own[0]][0]); gap < place-every/2 {
				t.Errorf("only %v between two emails of the stranger", gap)
			}
			came[email] = len(service.came[email])
		}
	}
	if service.refused != 0 || came[known] != 4 || came[nobody] != 0 {
		t.Fatal(service.refused, "were refused.", came)
	}
	// Twenty people in the same moment: each gets their code.
	w.sql(`DELETE FROM platform.rate_limit`)
	many := make([]string, 20)
	for i := range many {
		many[i] = fmt.Sprintf("many%d_%s@example.com", i, short())
	}
	w.run(func(c *platform.Config) { c.EmailEvery, c.StrictLimits = every, false })
	together(len(many), func(i int) {
		w.send("POST", "/api/v1/auth/register", object{"email": many[i], "password": goodPassword}, nil).is(201)
	})
	for _, e := range many {
		if len(w.mail.to(e)) != 1 {
			t.Error("somebody got no code")
		}
	}
	if service.refused != 0 {
		t.Error(service.refused, "were refused")
	}
}

// An email that is refused is tried again. Nobody hears of it, and nobody else's email moves because of it.
func TestARefusedEmailIsTriedAgain(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailEvery = 5 * time.Millisecond })
	var mu sync.Mutex
	refuse, tries := map[string]int{}, map[string]int{}
	w.mail.service = func(l mail.Letter) error {
		mu.Lock()
		defer mu.Unlock()
		tries[l.To]++
		if refuse[l.To] > 0 {
			refuse[l.To]--
			return errors.New("not now")
		}
		return nil
	}
	set := func(email string, n int) { mu.Lock(); refuse[email], tries[email] = n, 0; mu.Unlock() }
	p, other := w.person(), w.person()
	newcomer, moved := "late_"+short()+"@example.com", "moved_"+short()+"@example.com"
	for _, e := range []string{p.email, other.email, newcomer, moved} {
		set(e, 3)
	}
	number, code := w.signUp(newcomer, goodPassword)
	w.confirm(newcomer, number, code).is(200)
	p.send("POST", "/api/v1/users/email/request", object{"newEmail": moved, "password": goodPassword}).is(200)
	p.send("POST", "/api/v1/users/email/confirm", object{"otp": w.mail.to(moved)[0].Code}).is(200)
	other.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": other.askToDelete()}).is(200)
	q := w.person()
	set(q.email, 3)
	w.auth("forgot-password", object{"email": q.email}).is(200)
	w.auth("reset-password", object{"email": q.email, "otp": w.mail.to(q.email)[0].Code, "newPassword": "Newer@12345"}).is(200)

	// Given up after four. The person asks again, and it works.
	never := "never_" + short() + "@example.com"
	set(never, 4)
	a := w.auth("register", object{"email": never, "password": goodPassword}).is(201)
	if len(w.mail.to(never)) != 0 || tries[never] != 4 {
		t.Fatal(tries[never], "tries")
	}
	number = a.data()["signUp"].(string)
	w.auth("resend-verification", object{"email": never, "signUp": number}).is(200)
	w.confirm(never, number, w.mail.to(never)[0].Code).is(200)

	// Somebody asked for a newer code while the first was still being tried: only the newer one comes.
	w.run(func(c *platform.Config) { c.EmailEvery = 100 * time.Millisecond }) // so that the second is asked for in time, also on a busy computer
	set(q.email, 1)
	w.auth("forgot-password", object{"email": q.email}).is(200)
	w.auth("forgot-password", object{"email": q.email}).is(200)
	if l := w.mail.to(q.email); len(l) != 2 {
		t.Fatal(len(l)-1, "codes, and only the newest works")
	}
	set("two@example.com", 1)
	number = w.auth("register", object{"email": "two@example.com", "password": goodPassword}).is(201).data()["signUp"].(string)
	w.auth("resend-verification", object{"email": "two@example.com", "signUp": number}).is(200)
	if l := w.mail.to("two@example.com"); len(l) != 1 {
		t.Fatal(len(l), "codes")
	} else {
		w.confirm("two@example.com", number, l[0].Code).is(200)
	}
	if !strings.Contains(w.logs.text(), "an email with a code could not be sent") || strings.Contains(w.logs.text(), "@example.com") {
		t.Fatal("not in the log, or with an address")
	}
}

// The email service hangs. Nobody waits for it, also not while a notice is on its way.
func TestNoAnswerWaitsForAnEmail(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailsPerMonth = 10000 })
	p, _, _ := w.withVault()
	number, _ := w.signUp("waiting@example.com", goodPassword)
	release := make(chan struct{})
	on := make(chan struct{}, 100)
	w.mail.service = func(mail.Letter) error { on <- struct{}{}; <-release; return nil }
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	sent := make(chan struct{})
	go func() { w.sendMail(); close(sent) }()
	<-on // the notice is with the service
	for what, ask := range map[string]func() *answer{
		"register": func() *answer {
			return w.auth("register", object{"email": "a_" + short() + "@example.com", "password": goodPassword})
		},
		"resend-verification": func() *answer {
			return w.auth("resend-verification", object{"email": "waiting@example.com", "signUp": number})
		},
		"forgot-password": func() *answer { return w.auth("forgot-password", object{"email": p.email}) },
		"email/request": func() *answer {
			return p.send("POST", "/api/v1/users/email/request", object{"newEmail": "b_" + short() + "@example.com", "password": goodPassword})
		},
		"delete-account": func() *answer {
			return p.send("POST", "/api/v1/auth/delete-account/initiate", object{"password": goodPassword})
		},
	} {
		began := time.Now()
		if a := ask(); a.status >= 300 {
			t.Error(what, a.raw)
		}
		if took := time.Since(began); took > 2*time.Second {
			t.Error(what, "waited for an email:", took)
		}
	}
	close(release)
	<-sent
	w.app.Settle()
}

// A code is being made while its account is deleted. Neither may end in an error.
func TestACodeForAnAccountThatIsDeleted(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.StrictLimits = false })
	for range 25 {
		p := w.person()
		w.auth("forgot-password", object{"email": p.email}).is(200) // an earlier code, which the next one ends
		code := p.askToDelete()
		together(6, func(i int) {
			if i == 0 {
				p.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": code}).is(200)
			} else {
				w.send("POST", "/api/v1/auth/forgot-password", object{"email": p.email}, nil).is(200)
			}
		})
	}
	w.app.Settle()
	if text := w.logs.text(); strings.Contains(text, "ERROR") || strings.Contains(text, "deadlock") {
		t.Fatal(text)
	}
}

// The server stops while emails wait. Their codes are lost, and nobody is locked out.
func TestAStopWhileEmailsWait(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailEvery = 200 * time.Millisecond })
	p := w.person()
	for range 5 { // they stand in front
		w.auth("forgot-password", object{"email": "nobody_" + short() + "@example.com"}).is(200)
	}
	email := "new_" + short() + "@example.com"
	number := w.auth("register", object{"email": email, "password": goodPassword}).is(201).data()["signUp"].(string)
	w.auth("forgot-password", object{"email": p.email}).is(200)
	began := time.Now()
	w.stop()
	if took := time.Since(began); took > 5*time.Second {
		t.Fatal("stopping took", took)
	}
	w.run()
	if len(w.mail.to(email)) != 0 || !strings.Contains(w.logs.text(), "still waiting when the server stopped") {
		t.Fatal("this test tests nothing")
	}
	w.auth("resend-verification", object{"email": email, "signUp": number}).is(200)
	if len(w.mail.to(email)) != 1 {
		t.Fatal("no second code")
	}
	// Or the app was closed too.
	number = w.login(email, goodPassword).is(401, "EMAIL_NOT_VERIFIED").facts()["signUp"].(string)
	w.confirm(email, number, w.mail.to(email)[0].Code).is(200)
	w.auth("forgot-password", object{"email": p.email}).is(200)
	w.auth("reset-password", object{"email": p.email, "otp": w.mail.to(p.email)[0].Code, "newPassword": "Newer@12345"}).is(200)
}

// The line has an end: a code that waits too long would be old when it comes. Everybody hears the same.
func TestTheLineIsFull(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailEvery, c.StrictLimits = time.Second, false })
	p := w.person()
	full := 0
	for i := range 80 {
		email := p.email
		if i%2 == 0 {
			email = "nobody@example.com"
		}
		if a := w.send("POST", "/api/v1/auth/forgot-password", object{"email": email}, nil); a.status == 503 {
			a.is(503, "TRY_AGAIN")
			full++
		} else {
			a.is(200)
		}
	}
	if full < 5 || full > 20 {
		t.Fatal(full, "of 80 were told to come back")
	}
	// Whoever is signed in still gets a place: there are 15 more. Those have an end too.
	leave := func(p *person) *answer {
		return p.send("POST", "/api/v1/auth/delete-account/initiate", object{"password": goodPassword})
	}
	leave(p).is(200)
	got := 1
	for range 25 {
		if a := leave(p); a.status == 200 {
			got++
		} else {
			a.is(503, "TRY_AGAIN")
		}
	}
	if got < 14 || got > 22 {
		t.Fatal(got, "places for people who are signed in")
	}
	w.auth("forgot-password", object{"email": "nobody@example.com"}).is(503, "TRY_AGAIN")
}

// Each email makes its own connection, and names the minutes that are left.
func TestTheRoadToTheEmailServiceIsNeverWarm(t *testing.T) {
	from, minutes := map[string]bool{}, ""
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var body struct {
			Fields map[string]any `json:"template_params"`
		}
		must(t, json.NewDecoder(r.Body).Decode(&body))
		from[r.RemoteAddr], minutes = true, body.Fields["expiry_minutes"].(string)
	}))
	defer server.Close()
	service := mail.NewEmailJS(platform.EmailJS{})
	service.Address = server.URL
	for range 3 {
		must(t, service.Send(t.Context(), mail.Letter{To: "a@example.com", Code: "123456", Minutes: 7}))
	}
	if len(from) != 3 || minutes != "7" {
		t.Fatal(len(from), "connections for 3 emails, and", minutes, "minutes")
	}
}
