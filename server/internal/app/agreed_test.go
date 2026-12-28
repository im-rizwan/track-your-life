package app_test

import (
	"context"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"muhasabah/server/internal/platform"
)

// What somebody agreed to when they signed up. See register in internal/accounts/signin.go.

const oldTerms, terms = "2027-01-15", "2027-03-01"

func (w *world) signUpAgreeing(email string, agreed any) *answer {
	w.t.Helper()
	return w.auth("register", object{"email": email, "password": goodPassword, "agreed": agreed})
}

// agreedBy is what stands on the account, or "nothing".
func (w *world) agreedBy(email string) string {
	w.t.Helper()
	return one[string](w, `SELECT coalesce(agreed, 'nothing') FROM accounts.account WHERE email = $1`, email)
}

// confirms takes the code from the last email.
func (w *world) confirms(email string, registered *answer) {
	w.t.Helper()
	list := w.mail.to(email)
	w.confirm(email, registered.is(201).data()["signUp"].(string), list[len(list)-1].Code).is(200)
}

func TestNobodySignsUpWithoutAgreeing(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.TermsVersions = []string{oldTerms, terms} })
	known, unknown := w.person().email, "nobody_"+short()+"@example.com"
	said := map[string]bool{}
	for _, email := range []string{known, unknown} {
		said[w.auth("register", object{"email": email, "password": goodPassword}).is(403, "TERMS_NOT_AGREED").raw] = true
		for _, agreed := range []any{"2026-01-01", "2027-01-16"} { // days, but of no page that counts
			said[w.signUpAgreeing(email, agreed).is(403, "TERMS_NOT_AGREED").raw] = true
		}
		for _, agreed := range []any{"", "yes", true, 20270301, nil, "2027-02-30", terms + " ", []string{terms}} {
			w.signUpAgreeing(email, agreed).is(422)
		}
	}
	if len(said) != 1 {
		t.Error("it tells who has an account", said)
	}
	if n := one[int](w, `SELECT count(*) FROM accounts.newcomer`) + len(w.mail.to(known)) + len(w.mail.to(unknown)); n != 0 {
		t.Error("something was written down, or somebody got an email")
	}
	if n := one[int](w, `SELECT count(*) FROM mail.sent`); n != 0 {
		t.Error("it used up an email of the day")
	}

	// Either version counts, and it goes on the account.
	other := "other_" + short() + "@example.com"
	w.confirms(unknown, w.signUpAgreeing(unknown, terms))
	w.confirms(other, w.signUpAgreeing(other, oldTerms))
	if w.agreedBy(unknown) != terms || w.agreedBy(other) != oldTerms {
		t.Error("not what they agreed to:", w.agreedBy(unknown), w.agreedBy(other))
	}
	// Whoever had an account before goes on as ever.
	w.login(known, goodPassword).is(200)
	if w.agreedBy(known) != "nothing" {
		t.Error("nobody asked them")
	}
}

// Until the pages are there the server asks nobody. An app that asks already is believed, and one that doesn't can sign up.
func TestBeforeThereAreTerms(t *testing.T) {
	w := start(t)
	old, early, waits := "old_"+short()+"@example.com", "early_"+short()+"@example.com", "waits_"+short()+"@example.com"
	w.confirms(old, w.auth("register", object{"email": old, "password": goodPassword}))
	w.confirms(early, w.signUpAgreeing(early, terms))
	if w.agreedBy(old) != "nothing" || w.agreedBy(early) != terms {
		t.Error(w.agreedBy(old), w.agreedBy(early))
	}
	// Who is in the middle of it when the pages come may finish.
	number, code := w.signUp(waits, goodPassword)
	w.stop()
	w.run(func(c *platform.Config) { c.TermsVersions = []string{terms} })
	w.confirm(waits, number, code).is(200)
	w.auth("register", object{"email": "late_" + waits, "password": goodPassword}).is(403, "TERMS_NOT_AGREED")
}

// Somebody else can sign up with your address too. What they ticked is not what you agreed to.
func TestAnotherPersonCannotAgreeForYou(t *testing.T) {
	w := start(t)
	email := "owner_" + short() + "@example.com"
	before := w.signUpAgreeing(email, oldTerms).is(201)
	own := w.signUpAgreeing(email, terms).is(201)
	code := w.mail.to(email)[1].Code
	w.signUpAgreeing(email, oldTerms).is(201)
	w.confirm(email, before.data()["signUp"].(string), code).is(422)
	w.confirm(email, own.data()["signUp"].(string), code).is(200)
	if got := w.agreedBy(email); got != terms {
		t.Error("the account says", got)
	}
}

// A restore keeps what people agreed to, whether they signed up before the copy or after it, and it also works with a
// copy from before there was anything to agree to.
func TestARestoreKeepsWhatWasAgreed(t *testing.T) {
	for name, older := range map[string]bool{"a copy of today": false, "a copy from before": true} {
		t.Run(name, func(t *testing.T) {
			w := start(t)
			pair, err := age.GenerateX25519Identity()
			must(t, err)
			before, after := "before_"+short()+"@example.com", "after_"+short()+"@example.com"
			w.confirms(before, w.signUpAgreeing(before, oldTerms))
			copied := w.openCopy(pair)
			w.confirms(after, w.signUpAgreeing(after, terms))

			r := putInto(t, copied)
			if older {
				r.isFromBefore()
			}
			notes, err := r.playBack(w, false)
			must(t, err)
			r.begin()
			if !strings.Contains(strings.Join(notes, "\n"), "1 accounts signed up since") {
				t.Error(notes)
			}
			if r.agreedBy(after) != terms || !older && r.agreedBy(before) != oldTerms {
				t.Error("lost what they agreed to")
			}
		})
	}
	// The other way round: the present database is from before.
	t.Run("a present database from before", func(t *testing.T) {
		w := start(t)
		pair, err := age.GenerateX25519Identity()
		must(t, err)
		copied, email := w.openCopy(pair), "late_"+short()+"@example.com"
		w.confirms(email, w.auth("register", object{"email": email, "password": goodPassword}))
		w.isFromBefore()
		r := putInto(t, copied)
		_, err = r.playBack(w, false)
		must(t, err)
		r.begin()
		if r.agreedBy(email) != "nothing" {
			t.Error("nobody asked them")
		}
	})
}

// isFromBefore takes the column of migration 009 away, over a connection of its own: a restore wants no other open.
func (w *world) isFromBefore() {
	w.t.Helper()
	ctx := context.Background()
	db, err := pgx.Connect(ctx, databaseURL(w.name))
	must(w.t, err)
	defer db.Close(ctx)
	_, err = db.Exec(ctx, `ALTER TABLE accounts.account DROP COLUMN agreed`)
	must(w.t, err)
}

func TestTheTermsSetting(t *testing.T) {
	// Not Parallel, because settings belong to the whole program.
	for value, want := range map[string]string{"": "", " ": "", terms: terms, " " + oldTerms + " , " + terms + ",": oldTerms + " " + terms} {
		t.Setenv("TERMS_VERSIONS", value)
		if c, err := platform.LoadConfig(); strings.Join(c.TermsVersions, " ") != want || err != nil && strings.Contains(err.Error(), "TERMS_VERSIONS") {
			t.Errorf("%q gives %q, %v", value, c.TermsVersions, err)
		}
	}
	for _, value := range []string{"yes", "2027-1-5", "2027-02-30", terms + " " + oldTerms} {
		t.Setenv("TERMS_VERSIONS", value)
		if _, err := platform.LoadConfig(); err == nil || !strings.Contains(err.Error(), "TERMS_VERSIONS") {
			t.Errorf("%q is accepted: %v", value, err)
		}
	}
}
