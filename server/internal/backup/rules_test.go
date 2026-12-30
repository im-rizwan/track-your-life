package backup

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"muhasabah/server/internal/platform"
)

// Random people do random things in a database that is only in memory. Copies are made, and brought back in every
// order. Each time the result is held against the rules at the top of rules.go, worked out here in another way: from
// a list of everything that ever happened, and not from the journal.

type life struct {
	*side
	did []deed // everything that happened, also before the copy that this life began with

	lives
	copied time.Time
}

// again is the life that a copy begins when it is brought back.
func (g *game) again(c *life, present *life) *life {
	l := c.copy(c.copied)
	var there *lives
	if present != nil {
		there = &present.lives
	}
	l.lives = lives{g.name("life"), g.now(), c.next(c.copied, there, g.clock)}
	return l
}

func common(old, present *life, now time.Time) time.Time {
	_, deeds := lastCommon(old.all(old.copied), present.all(now))
	return deeds
}

// days lets some pass. The daily job cleans the journal of the database that is in use, and no copy.
func (g *game) days(l *life) {
	if uint64(g.r.IntN(4)) < g.seed%4 { // in some games none pass, in others many
		g.clock = g.clock.Add(time.Duration(g.r.IntN(80)) * time.Hour)
		g.story = append(g.story, g.clock.Format("2 January 15:04"))
	}
	kept := g.clock.Add(-platform.JournalKept)
	l.lines = slices.DeleteFunc(slices.Clone(l.lines), func(x line) bool { return x.CreatedAt.Before(kept) })
}

// refuses is what PlayBack asks before it does anything.
func (g *game) refuses(old, present *life) error {
	err := checkForgotten(old.lives, present.lives, old.copied, g.clock)
	if err != nil {
		g.checkAdvice(err.Error(), old, present)
	}
	return err
}

func (g *game) tooOld(old *life) bool { return g.clock.Sub(old.copied) > platform.JournalKept }

var daysSaid = regexp.MustCompile(`\d+ \w+ at \d\d:\d\d UTC`)

// checkAdvice holds what a refusal says against what people really did. Somebody will follow it.
func (g *game) checkAdvice(text string, old, present *life) {
	var days []time.Time
	for _, d := range daysSaid.FindAllString(text, -1) {
		at, err := time.Parse("2 January at 15:04 UTC 2006", d+" "+g.clock.UTC().Format("2006"))
		if err != nil {
			g.t.Fatal(err)
		}
		if at.After(g.clock) {
			at = at.AddDate(-1, 0, 0)
		}
		days = append(days, at)
	}
	// alone gives the first thing that somebody did in a, and that b doesn't know. Of whoever is gone
	// from b, only their leaving counts, and what settle writes down was nobody's deed.
	alone := func(a, b *life) (at time.Time) {
		for _, d := range a.did {
			if d.what == "leaves" && b.people[d.who] == nil {
				continue
			}
			gone := slices.ContainsFunc(b.did, func(e deed) bool { return e.who == d.who && e.what == "leaves" })
			if d.what != "erases" && !gone && b.people[d.who] != nil && !slices.Contains(b.did, d) && (at.IsZero() || d.at.Before(at)) {
				at = d.at
			}
		}
		return at
	}
	inCopy, inPresent := alone(old, present), alone(present, old)
	choose := strings.Contains(text, "PRESENT_DATABASE_URL=lost")
	advised[choose]++
	switch {
	case !choose && !inCopy.IsZero():
		g.wrong("it says to stay, and only the copy knows of something on %s\n%s", day(inCopy), text)
	case choose && !inCopy.IsZero() && days[0].After(inCopy):
		g.wrong("the present one lacks something from %s on\n%s", day(inCopy), text)
	case choose && !inPresent.IsZero() && days[1].After(inPresent), !choose && !inPresent.IsZero() && days[0].After(inPresent):
		g.wrong("the copy lacks something from %s on\n%s", day(inPresent), text)
	}
	if !choose {
		// Any copy that it names must do.
		for _, c := range append(g.copies, present.copy(g.clock)) {
			if c.copied.After(days[1].Add(time.Minute)) && checkForgotten(c.lives, present.lives, c.copied, g.clock) != nil {
				g.wrong("the copy of %s is refused as well\n%s", day(c.copied), text)
			}
		}
	}
}

var advised = map[bool]int{}

type deed struct {
	at               time.Time
	who, what, thing string
}

type game struct {
	copies []*life // for checkAdvice
	t      *testing.T
	r      *rand.Rand
	seed   uint64
	clock  time.Time
	n      int
	story  []string
}

func (g *game) now() time.Time { g.clock = g.clock.Add(time.Second); return g.clock }
func (g *game) name(kind string) string {
	g.n++
	return fmt.Sprint(kind, g.n)
}

func (l *life) copy(at time.Time) *life {
	c := &life{&side{people: map[string]*person{}, lines: slices.Clone(l.lines), holds: maps.Clone(l.holds), removal: maps.Clone(l.removal), address: maps.Clone(l.address), beside: map[string]*beside{}, kept: maps.Clone(l.kept)}, slices.Clone(l.did), l.lives, at}
	for id, p := range l.people {
		q := *p
		c.people[id] = &q
	}
	for id, b := range l.beside {
		q := *b
		c.beside[id] = &q
	}
	return c
}

// note does what platform.note and accounts.delete_user do.
func (l *life) note(at time.Time, who, kind string, state map[string]any) {
	l.lines = slices.DeleteFunc(l.lines, func(x line) bool {
		if accountOf(x.User) == who && (kind == "account_deleted" || kind == "vault_put" && x.Kind == kind && x.text("vault_id") == state["vault_id"]) {
			return true
		}
		return x.User == who && (kind == "account_deleted" || kind == x.Kind && kind != "vault_removed" || kind == "vault_removed" && x.Kind == "vault_put")
	})
	text, _ := json.Marshal(state)
	l.lines = append(l.lines, line{User: who, Kind: kind, State: text, CreatedAt: at})
}

// besides gives the vaults beside an account's, the earliest first.
func (l *life) besides(account string) (list []*beside) {
	for _, b := range l.beside {
		if b.Account == account {
			list = append(list, b)
		}
	}
	slices.SortFunc(list, func(a, b *beside) int { return cmp.Or(a.Turn-b.Turn, cmp.Compare(a.Place, b.Place)) })
	return list
}

func besideState(vault, token string, number int) map[string]any {
	return map[string]any{"vault_id": vault, "key_number": number, "write_token_hash": []byte(token)}
}

// takePlace does what takePlace in internal/vault/beside.go does.
func (l *life) takePlace(at time.Time, id string) {
	p, list := l.people[id], l.besides(id)
	if p.VaultID != nil || len(list) == 0 {
		return
	}
	b := list[0]
	for _, other := range list { // the first that doesn't wait itself, if there is one
		if l.removal[other.Place].User == "" {
			b = other
			break
		}
	}
	token := tokenIn(b.Keys)
	p.VaultID, p.WriteTokenHash = &b.ID, []byte(token)
	delete(l.beside, b.ID)
	if w, ok := l.removal[b.Place]; ok {
		delete(l.removal, b.Place)
		if w.User = id; !l.holds[id].After(at) {
			l.removal[id] = w
		}
	}
	l.note(at, id, "vault_put", besideState(b.ID, token, 1))
	p.Keys = l.lines[len(l.lines)-1].State
	l.did = append(l.did, deed{at, id, "vault", b.ID + " " + token})
}

func (l *life) ids() []string { return slices.Sorted(maps.Keys(l.people)) }

func (l *life) has(email string) bool {
	for _, p := range l.people {
		if p.Email == email {
			return true
		}
	}
	return false
}

func (g *game) act(l *life) {
	at, r := g.now(), g.r
	did := func(who, what, thing string) {
		l.did = append(l.did, deed{at, who, what, thing})
		g.story = append(g.story, who+" "+what+" "+thing)
	}
	email := fmt.Sprintf("mail%d", r.IntN(12)) // few, so that people want the same
	ids := l.ids()
	if len(ids) == 0 || r.IntN(6) == 0 {
		if l.has(email) {
			return
		}
		p := &person{ID: g.name("person"), Email: email, Password: g.name("password"), Confirmed: r.IntN(8) > 0, Active: true, CreatedAt: at}
		l.people[p.ID] = p
		if p.Confirmed {
			l.note(at, p.ID, "password_changed", map[string]any{"password": p.Password, "verified": true})
			did(p.ID, "password", p.Password)
		}
		did(p.ID, "comes with", p.Email)
		return
	}
	id := ids[r.IntN(len(ids))]
	p := l.people[id]
	if !p.Confirmed {
		if r.IntN(2) == 0 {
			p.Confirmed = true
			l.note(at, id, "password_changed", map[string]any{"password": p.Password, "verified": true})
			did(id, "password", p.Password)
		} else if r.IntN(3) == 0 {
			delete(l.people, id) // the daily job forgets a sign-up. Nothing says so
		}
		return
	}
	put := func(vault string, token string, number int) {
		p.VaultID, p.WriteTokenHash = &vault, []byte(token)
		l.note(at, id, "vault_put", map[string]any{"vault_id": vault, "key_number": number, "write_token_hash": []byte(token)})
		p.Keys = l.lines[len(l.lines)-1].State
		did(id, "vault", vault+" "+token)
	}
	erase := func() {
		l.note(at, id, "vault_removed", map[string]any{"vault_id": *p.VaultID, "on_purpose": true})
		did(id, "erases", *p.VaultID)
		p.VaultID, p.WriteTokenHash = nil, nil
		delete(l.removal, id)
		l.takePlace(at, id)
	}
	list := l.besides(id)
	later := func() { // the account's begins to wait: letAllWait in internal/vault/removal.go
		for _, b := range list {
			if b.Turn < 1000 {
				b.Turn += 1000
			}
		}
	}
	putBeside := func(vault, token string, turn int) {
		l.note(at, id+"+"+vault, "vault_put", besideState(vault, token, turn))
		l.beside[vault] = &beside{ID: vault, Account: id, Place: id + "+" + vault, Turn: turn, Keys: l.lines[len(l.lines)-1].State}
		did(id, "beside", vault+" "+token)
	}
	eraseBeside := func(b *beside) {
		l.note(at, b.Place, "vault_removed", map[string]any{"vault_id": b.ID, "on_purpose": true})
		did(id, "erases", b.ID)
		delete(l.beside, b.ID)
		delete(l.removal, b.Place)
		delete(l.kept, b.Place)
	}
	leave := func() {
		for _, b := range list {
			delete(l.beside, b.ID)
			delete(l.removal, b.Place)
			delete(l.kept, b.Place)
		}
		delete(l.people, id)
		delete(l.holds, id)
		delete(l.removal, id)
		delete(l.address, id)
		l.note(at, id, "account_deleted", nil)
		did(id, "leaves", "")
	}
	move := func(to string) {
		if l.has(to) { // only when the 14 days are over
			delete(l.address, id)
			l.note(at, id, "email_change_dropped", nil)
			did(id, "dropped", "")
			return
		}
		p.Email = to
		delete(l.address, id)
		l.note(at, id, "email_changed", map[string]any{"email": to})
		did(id, "moves to", to)
	}
	held := l.holds[id].After(at)
	switch r.IntN(13) {
	case 0, 1:
		p.Password = g.name("password")
		l.note(at, id, "password_changed", map[string]any{"password": p.Password, "verified": true})
		did(id, "password", p.Password)
	case 2:
		if !l.has(email) {
			move(email)
		}
	case 3:
		if !held && !l.has(email) && p.VaultID != nil && l.address[id].What != email {
			l.address[id] = wish{id, email, at}
			did(id, "wants address", email)
		}
	case 4:
		if p.VaultID == nil {
			put(g.name("vault"), g.name("key"), 1)
		} else {
			put(*p.VaultID, g.name("key"), 2)
		}
	case 5:
		if p.VaultID != nil {
			erase()
		}
	case 6:
		if what := []string{"vault", "account"}[r.IntN(2)]; p.VaultID != nil && !held && l.removal[id].What != what && l.removal[id].What != "account" {
			if l.removal[id].User == "" && what == "vault" {
				later()
			}
			l.removal[id] = wish{id, what, at}
			did(id, "wants to end", what)
		}
	case 7:
		if l.removal[id].User != "" || l.address[id].User != "" {
			delete(l.removal, id)
			delete(l.address, id)
			l.holds[id] = at.Add(30 * 24 * time.Hour)
			did(id, "stops", "")
		}
	case 8:
		if r.IntN(2) == 0 {
			leave()
		}
	case 9: // 14 days later: here at once
		if w, ok := l.removal[id]; ok && w.What == "account" {
			leave()
		} else if ok {
			erase()
		} else if w, ok := l.address[id]; ok {
			move(w.What)
		}
	case 10: // starts again without a key
		if p.VaultID != nil && len(list) < 2 && !held {
			if l.removal[id].User == "" {
				later()
				l.removal[id] = wish{id, "vault", at}
				did(id, "wants to end", "vault")
			}
			turn := 1
			for _, b := range list {
				if b.Turn < 1000 {
					turn = max(turn, b.Turn+1)
				}
			}
			putBeside(g.name("vault"), g.name("key"), turn)
		}
	case 11: // something about one beside
		if len(list) == 0 {
			return
		}
		b := list[r.IntN(len(list))]
		switch r.IntN(3) {
		case 0:
			putBeside(b.ID, g.name("key"), b.Turn)
		case 1:
			if l.removal[b.Place].User == "" && !l.kept[b.Place].After(at) {
				l.removal[b.Place] = wish{b.Place, "vault", at}
				did(b.Place, "wants to end", "vault")
			}
		case 2:
			if l.removal[b.Place].User != "" {
				delete(l.removal, b.Place)
				l.kept[b.Place] = at.Add(30 * 24 * time.Hour)
				did(b.Place, "stops", "")
			}
		}
	case 12: // joined with the account's own, or its 14 days are over
		if len(list) > 0 {
			eraseBeside(list[r.IntN(len(list))])
			if l.removal[id].What == "vault" && l.address[id].User == "" {
				delete(l.removal, id)
				l.holds[id] = at.Add(30 * 24 * time.Hour)
				did(id, "stops", "")
			}
		}
	}
}

// restore does in memory what apply does in a database.
func (g *game) restore(old, present *life) (*life, *result) {
	c := g.again(old, present)
	r := decide(old.side, present.side, common(old, present, g.now()), g.clock)
	for _, id := range r.delete {
		delete(c.people, id)
		delete(c.holds, id)
		for _, b := range c.besides(id) {
			delete(c.beside, b.ID)
		}
	}
	for _, id := range r.besideGone {
		if c.beside[id] == nil {
			g.wrong("%s was no vault beside, and is to go", id)
		}
		delete(c.beside, id)
	}
	for id, p := range r.changed {
		c.people[id].Email, c.people[id].Password, c.people[id].Confirmed = p.Email, p.Password, p.Confirmed
	}
	for _, p := range r.come {
		q := *p
		q.VaultID, q.WriteTokenHash = nil, nil
		c.people[p.ID] = &q
	}
	for _, id := range r.noVault {
		c.people[id].VaultID, c.people[id].WriteTokenHash = nil, nil
	}
	for id, x := range r.vaults {
		var state struct {
			Token []byte `json:"write_token_hash"`
		}
		_ = json.Unmarshal(x.State, &state)
		vault := x.text("vault_id")
		if p := c.people[id]; p.VaultID != nil && *p.VaultID != vault {
			g.wrong("%s has a vault in the place of %s", id, vault)
		}
		c.people[id].VaultID, c.people[id].WriteTokenHash, c.people[id].Keys = &vault, state.Token, x.State
		delete(c.beside, vault)
	}
	for id, b := range r.besidePut {
		for _, p := range c.people {
			if p.VaultID != nil && *p.VaultID == id {
				g.wrong("%s is the account's own, and is to stand beside", id)
			}
		}
		c.beside[id] = &b
	}
	for place, turn := range r.turns {
		if _, id, _ := strings.Cut(place, "+"); c.beside[id] != nil {
			c.beside[id].Turn = turn
		}
	}
	c.kept = map[string]time.Time{}
	for place, until := range r.kept {
		if account, id, _ := strings.Cut(place, "+"); c.beside[id] != nil || c.people[account] != nil && c.people[account].VaultID != nil && *c.people[account].VaultID == id {
			c.kept[place] = until
		}
	}
	for id, b := range c.beside {
		if c.people[b.Account] == nil {
			g.wrong("%s stands beside nobody", id)
		}
	}
	c.removal, c.address = map[string]wish{}, map[string]wish{}
	for _, w := range r.removal {
		if _, id, isBeside := strings.Cut(w.User, "+"); isBeside && c.beside[id] == nil || !isBeside && c.people[w.User].VaultID == nil {
			g.wrong("a wish about a vault that isn't there: %v", w)
		}
		c.removal[w.User] = w
	}
	for _, w := range r.address {
		c.address[w.User] = w
	}
	maps.Copy(c.holds, r.holds)
	c.lines = nil
	for _, x := range r.journal {
		x.present = false
		c.lines = append(c.lines, x)
	}
	// What happened in both, once. Of somebody who isn't taken over nothing stays, not even in the journal.
	for _, d := range present.did {
		if !slices.Contains(c.did, d) && (c.people[d.who] != nil || slices.ContainsFunc(present.did, func(e deed) bool { return e.who == d.who && e.what == "leaves" })) {
			c.did = append(c.did, d)
		}
	}
	slices.SortStableFunc(c.did, func(a, b deed) int { return a.at.Compare(b.at) })
	for _, id := range c.ids() { // takePlaces, when the server starts
		c.takePlace(g.now(), id)
	}
	return c, r
}

// settle writes down what a restore itself has decided between two lives, so that the next one is held against that.
func settle(c, old, present *life) {
	// Where each had another vault, the one that was set up later has ended the other.
	for id, p := range c.people {
		for _, l := range []*life{old, present} {
			q := l.people[id]
			if p.VaultID == nil || q == nil || q.VaultID == nil || *q.VaultID == *p.VaultID {
				continue
			}
			var at time.Time
			for _, d := range c.did {
				if d.who == id && d.thing == *p.VaultID+" "+string(p.WriteTokenHash) {
					at = d.at
				}
			}
			c.did = append(c.did, deed{at, id, "erases", *q.VaultID})
		}
	}
	for id, p := range c.people {
		var move deed
		for _, d := range c.did {
			if d.who == id && (d.what == "comes with" || d.what == "moves to") {
				move = d
			}
		}
		if move.thing != p.Email { // somebody else has it
			c.did = append(c.did, deed{move.at.Add(time.Microsecond), id, "moves to", p.Email}) // as the journal has it
		}
	}
	slices.SortStableFunc(c.did, func(a, b deed) int { return a.at.Compare(b.at) })
}

// picture shows everything that counts, in one text for each account.
func (l *life) picture() map[string]string {
	all := map[string]string{}
	for id, p := range l.people {
		if !p.Confirmed {
			continue
		}
		vault := "none"
		if p.VaultID != nil {
			vault = *p.VaultID + " " + string(p.WriteTokenHash)
		}
		all[id] = fmt.Sprint(p.Email, " ", p.Password, " vault ", vault, " held ", l.holds[id].Unix(), " ends ", l.removal[id].What, " moves ", l.address[id].What)
		for _, b := range l.besides(id) {
			all[id] += fmt.Sprint(" beside ", b.ID, " ", b.Turn, " ", tokenIn(b.Keys), " kept ", l.kept[b.Place].Unix(), " ends ", l.removal[b.Place].What)
		}
	}
	return all
}

func (g *game) wrong(format string, args ...any) {
	g.t.Fatalf("seed %d: %s\n%s", g.seed, fmt.Sprintf(format, args...), strings.Join(g.story, "\n"))
}

func newGame(t *testing.T, seed uint64) (*game, *life) {
	g := &game{t: t, seed: seed, r: rand.New(rand.NewPCG(seed, 1)), clock: time.Now().Add(-24 * time.Hour)}
	return g, &life{side: &side{people: map[string]*person{}, holds: map[string]time.Time{}, removal: map[string]wish{}, address: map[string]wish{}, beside: map[string]*beside{}, kept: map[string]time.Time{}}, lives: lives{"the first", g.clock, map[string]lived{}}}
}

// GAMES=100000 for a long run.
var games = func() int {
	if n, err := strconv.Atoi(os.Getenv("GAMES")); err == nil {
		return n
	}
	return 1500
}()

// An ordinary restore gives everything as it was, whichever copy it begins with, and also after many of them.
func TestAnOrdinaryRestoreChangesNothing(t *testing.T) {
	for seed := range uint64(games) {
		g, l := newGame(t, seed)
		copies := []*life{l.copy(g.now())}
		for range 4 {
			for range 2 + g.r.IntN(4) {
				for range g.r.IntN(12) {
					g.act(l)
				}
				g.days(l)
				copies = append(copies, l.copy(g.now()))
				g.story = append(g.story, fmt.Sprint("copy ", len(copies)-1))
			}
			for range g.r.IntN(12) {
				g.act(l)
			}
			g.days(l)
			g.ordinary(l, copies)
			n := g.r.IntN(len(copies))
			if g.refuses(copies[n], l) != nil {
				continue
			}
			g.story = append(g.story, fmt.Sprint("restore ", n))
			l, _ = g.restore(copies[n], l)
		}
	}
}

// ordinary tries every copy.
func (g *game) ordinary(l *life, copies []*life) {
	want := l.picture()
	for n, c := range copies {
		if err := g.refuses(c, l); err != nil && g.tooOld(c) {
			continue
		} else if err != nil {
			g.wrong("copy %d is refused: %v", n, err)
		}
		back, r := g.restore(c, l)
		if got := back.picture(); !maps.Equal(got, want) {
			g.wrong("copy %d\n got %v\nwant %v\n", n, got, want)
		}
		if notes := strings.Join(r.notes, "\n"); strings.Contains(notes, "CHECK") {
			g.wrong("copy %d: %s", n, notes)
		}
	}
}

// The database is lost, an early copy is brought back, people go on with it, and then a later copy comes.
func TestAfterAWrongCopyTheLastDeedCounts(t *testing.T) {
	named := map[string]int{}
	for seed := range uint64(games) {
		g, l := newGame(t, seed)
		some := func(l *life) {
			for range g.r.IntN(14) {
				g.act(l)
			}
			g.days(l)
		}
		some(l)
		first := l.copy(g.now())
		some(l)
		early := l.copy(g.now())
		g.story = append(g.story, "early copy")
		some(l)
		late := l.copy(g.now())
		g.story = append(g.story, "late copy, and the early one comes back")
		wrong := g.again(early, nil)
		some(wrong)
		g.story = append(g.story, "the late one comes back")
		if err := g.refuses(late, wrong); err != nil {
			if !g.tooOld(late) && late.copied.Sub(early.copied) < platform.JournalKept {
				g.wrong("the right copy is refused: %v", err)
			}
			continue
		}
		right, r := g.restore(late, wrong)
		notes := strings.Join(r.notes, "\n")
		g.check(right, late, wrong, notes)
		for _, word := range []string{"NOT taken over", "keep their address", "don't hold", "stay deleted"} {
			if strings.Contains(notes, word) {
				named[word]++
			}
		}
		// And life goes on. From here every restore is an ordinary one, from a copy of any of the lives before.
		later := right.copy(g.now())
		some(right)
		g.ordinary(right, []*life{later})
		for _, c := range []*life{first, early, late} {
			if g.refuses(c, right) != nil {
				continue
			}
			if back, _ := g.restore(c, right); !maps.Equal(back.picture(), right.picture()) {
				g.wrong("an old copy after it\n got %v\nwant %v", back.picture(), right.picture())
			}
		}
	}
	t.Log("named: ", named)
	if len(named) != 4 {
		t.Error("the games never came to some of the cases")
	}
}

// Copies of any life come back in any order, with the present database or without it.
func TestAnyCopyAfterAnyOther(t *testing.T) {
	taken, refused := 0, map[bool]int{}
	defer func() {
		t.Logf("%d copies were taken, %d were too old, %d refused", taken, refused[true], refused[false])
		t.Logf("%d refusals said to choose, %d to stay", advised[true], advised[false])
	}()
	for seed := range uint64(4 * games) {
		g, l := newGame(t, seed)
		copies := []*life{}
		for range 10 {
			for range g.r.IntN(10) {
				g.act(l)
			}
			copies = append(copies, l.copy(g.now()))
			g.copies = copies
			g.story = append(g.story, fmt.Sprint("copy ", len(copies)-1))
			for range g.r.IntN(5) {
				g.act(l)
			}
			g.days(l)
			n := g.r.IntN(len(copies))
			switch g.r.IntN(3) {
			case 0:
				g.story = append(g.story, fmt.Sprint("lost, and copy ", n))
				l = g.again(copies[n], nil)
			case 1:
				if err := g.refuses(copies[n], l); err != nil {
					refused[g.tooOld(copies[n])]++
					continue
				}
				taken++
				g.story = append(g.story, fmt.Sprint("copy ", n, " comes back"))
				right, r := g.restore(copies[n], l)
				g.check(right, copies[n], l, strings.Join(r.notes, "\n"))
				settle(right, copies[n], l)
				l = right
			}
		}
	}
}

func (g *game) check(right, late, wrong *life, notes string) {
	last := func(who string, what ...string) (d deed) {
		for _, x := range right.did {
			if x.who == who && slices.Contains(what, x.what) {
				d = x
			}
		}
		return d
	}
	emails := map[string]string{}
	everybody := map[string]*person{}
	maps.Copy(everybody, wrong.people)
	maps.Copy(everybody, late.people)
	for id, before := range everybody {
		p := right.people[id]
		isNamed := func(email string) bool { return strings.Contains(notes+"\n", "  "+email) }
		if last(id, "leaves").who != "" {
			if p != nil {
				g.wrong("%s is back", id)
			}
			continue
		}
		if p == nil {
			if last(id, "password").who != "" && (late.people[id] != nil || !isNamed(wrong.people[id].Email)) {
				g.wrong("%s is gone, and nothing says so\n%s", id, notes)
			}
			continue
		}
		if emails[p.Email] != "" {
			g.wrong("two have %s", p.Email)
		}
		if emails[p.Email] = id; !before.Confirmed && !p.Confirmed {
			continue
		}
		if want := last(id, "password").thing; p.Password != want {
			g.wrong("%s has %s and not %s", id, p.Password, want)
		}
		if want := last(id, "comes with", "moves to").thing; p.Email != want && !(p.Email == late.people[id].Email && isNamed(p.Email)) {
			g.wrong("%s has %s and not %s\n%s", id, p.Email, want, notes)
		}
		// The last vault that they set up or gave new keys, unless they erased it after that. One beside is looked at
		// further down, if it has never been their own.
		want, own := "", map[string]bool{}
		for _, d := range right.did {
			if vault, _, _ := strings.Cut(d.thing, " "); d.who == id && d.what == "vault" {
				own[vault] = true
			}
		}
		for _, d := range right.did {
			if vault, _, _ := strings.Cut(d.thing, " "); d.who == id && (d.what == "vault" || d.what == "beside") && own[vault] {
				if !slices.ContainsFunc(right.did, func(e deed) bool { return e.who == id && e.what == "erases" && e.thing == vault && e.at.After(d.at) }) {
					want = d.thing
				}
			}
		}
		// Every other is still beside, with its newest keys.
		there := map[string]string{}
		for _, d := range right.did {
			vault, _, _ := strings.Cut(d.thing, " ")
			switch {
			case d.who == id && d.what == "beside" && !own[vault]:
				there[vault] = d.thing
			case d.who == id && d.what == "erases":
				delete(there, d.thing)
			}
		}
		have := map[string]string{}
		for _, b := range right.besides(id) {
			have[b.ID] = b.ID + " " + tokenIn(b.Keys)
		}
		if !maps.Equal(have, there) {
			g.wrong("beside %s stand %v and not %v", id, have, there)
		}
		got := ""
		if p.VaultID != nil {
			got = *p.VaultID + " " + string(p.WriteTokenHash)
		}
		if got != want {
			g.wrong("%s has the vault %q and not %q", id, got, want)
		}
		if q := wrong.people[id]; q != nil && q.VaultID == nil && got != "" && last(id, "erases").who != "" && !slices.Contains(late.did, last(id, "erases")) && last(id, "erases").at.After(last(id, "vault").at) && !isNamed(p.Email) {
			g.wrong("%s erased everything, has a vault again, and nothing says so\n%s", id, notes)
		}
		if held := last(id, "stops").who != ""; held && (right.removal[id].User != "" || right.address[id].User != "") {
			g.wrong("%s stopped it, and it waits", id)
		}
		wishes := []struct{ was, is wish }{{wrong.removal[id], right.removal[id]}, {wrong.address[id], right.address[id]}}
		for i, w := range []wish{late.removal[id], late.address[id]} {
			if w.AskedAt.After(common(late, wrong, g.clock)) { // nobody could know of it on the wrong copy
				wishes = append(wishes, struct{ was, is wish }{w, wishes[i].is})
			}
		}
		for i, w := range wishes {
			erased := func(l *life) bool { // what the wish was about
				q := l.people[id]
				return q != nil && l.removal[id] == w.was && q.VaultID != nil && slices.ContainsFunc(right.did, func(d deed) bool { return d.what == "erases" && d.thing == *q.VaultID })
			}
			ended := w.was.What == "vault" && (got == "" || erased(late) || erased(wrong)) || w.was.What == p.Email || i < 2 && last(id, "moves to", "dropped").at.After(w.was.AskedAt) && !slices.Contains([]string{"vault", "account"}, w.was.What)
			if w.was.User != "" && w.is.User == "" && !ended && !isNamed(p.Email) {
				g.wrong("what %s wanted (%s) is dropped, and nothing says so\n%s", id, w.was.What, notes)
			}
		}
		for _, l := range []*life{late, wrong} {
			q := l.people[id]
			if l.removal[id].What == "account" && got != "" && *q.VaultID == *p.VaultID && last(id, "stops").who == "" && right.removal[id].What != "account" {
				g.wrong("%s wanted to leave, and only %q waits", id, right.removal[id].What)
			}
		}
		if w := right.removal[id]; w.User != "" && w != late.removal[id] && w != wrong.removal[id] &&
			w.AskedAt != late.removal[id+"+"+*p.VaultID].AskedAt && w.AskedAt != wrong.removal[id+"+"+*p.VaultID].AskedAt { // or when it stood beside
			g.wrong("nobody wanted this: %v", w)
		}
		if w := right.address[id]; w.User != "" && last(id, "moves to", "dropped").at.After(w.AskedAt) {
			g.wrong("%s called this off: %v", id, w)
		}
	}
}
