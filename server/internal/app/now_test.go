package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
)

// The box Now, and that nothing here shows how often or when somebody saves.

func TestNow(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	read := func(known string) any {
		t.Helper()
		return p.send("GET", "/api/v2/records", nil, header{"Vault-Now": known}).is(200).data()["now"]
	}
	first, second := box(16384), box(16384)
	tag := p.putNow(k, nil, first).tag()
	if again := p.putNow(k, nil, first).tag(); again != tag { // the same box again, as after a lost answer
		t.Fatal("a retry was saved twice")
	}
	if n := read("").(object); n["tag"] != tag || n["box"] != first || n["keyNumber"] != 1.0 {
		t.Fatal(n["tag"])
	}
	if n := read(tag).(object); len(n) != 1 || n["tag"] != tag {
		t.Fatal("what the app has already was sent again", len(n))
	}
	next := p.putNow(k, tag, second).tag()
	if next == tag {
		t.Fatal("the same tag twice")
	}
	if n := read(tag).(object); n["tag"] != next || n["box"] != second {
		t.Fatal(n["tag"])
	}
	// Out of date, or as if there were none.
	for _, base := range []any{tag, nil, newID()} {
		if d := p.putNow(k, base, box(4096)).is(200).data(); d["status"] != "conflict" || d["tag"] != nil || d["generation"] == nil {
			t.Fatal(d)
		}
	}
	// It is no record: no revision, and nothing in the list.
	if list, cursor := p.all("0"); len(list) != 0 || cursor != "0" {
		t.Fatal(len(list), cursor)
	}
	// A restore lost it: the app's base is unknown, and it is saved.
	w.sql(`DELETE FROM vault.now`)
	if read(next) != nil {
		t.Fatal("must say that there is none")
	}
	p.putNow(k, next, box(65536)).tag()

	// Of many devices at once, one wins.
	tag = read("").(object)["tag"].(string)
	var saved atomic.Int32
	together(12, func(int) {
		if p.putNow(k, tag, box(4096)).data()["status"] == "saved" {
			saved.Add(1)
		}
	})
	if saved.Load() != 1 {
		t.Fatal(saved.Load(), "saved")
	}
	// Nobody else's.
	other, _, otherKey := w.withVault()
	if other.send("GET", "/api/v2/records", nil).is(200).data()["now"] != nil {
		t.Fatal("somebody else's Now")
	}
	other.putNow(k, nil, box(4096)).is(403, "WRITE_TOKEN_WRONG")
	other.send("PUT", "/api/v2/now", object{"base": nil, "keyNumber": 1, "box": box(4096)}).is(403, "WRITE_TOKEN_REQUIRED")
	other.putNow(otherKey, nil, box(4096)).tag()
	w.person().putNow(k, nil, box(4096)).is(404, "VAULT_NOT_FOUND")

	for _, bad := range []object{
		{"keyNumber": 1}, {"box": box(4096)}, {"keyNumber": 1, "box": box(5000)}, {"keyNumber": 0, "box": box(4096)},
		{"base": 5, "keyNumber": 1, "box": box(4096)}, {"base": "x", "keyNumber": 1, "box": box(4096)}, {"keyNumber": 1, "box": box(4096), "at": "12:00"},
	} {
		p.send("PUT", "/api/v2/now", bad, k.header()).is(422)
	}
}

func TestOlderCopiesOfNow(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	copies := func() (boxes []string) {
		for _, c := range p.send("POST", "/api/v2/records/older", object{"now": true}).is(200).data()["copies"].([]any) {
			boxes = append(boxes, c.(object)["box"].(string))
		}
		return boxes
	}
	if len(copies()) != 0 {
		t.Fatal("no copies yet")
	}
	var tag any
	id, base := newID(), 0
	theDaysRequest := func() { base = p.save(k, change(id, base, k, box(4096))).saved() }
	theDaysRequest()
	ended := []string{}
	for range 6 {
		var last string
		for range 4 {
			last = box(16384)
			tag = p.putNow(k, tag, last).tag()
		}
		ended = append(ended, last)
		w.aDayLater()
		theDaysRequest()
	}
	for range 30 { // an app stuck in a loop
		tag = p.putNow(k, tag, box(4096)).tag()
		theDaysRequest()
	}
	slices.Reverse(ended)
	if got := copies(); !slices.Equal(got, ended[:3]) {
		t.Fatal("what Now was at the end of the last three days isn't what is kept", len(got))
	}
	p.send("POST", "/api/v2/records/older", object{"now": true, "id": newID()}).is(422)
	p.send("POST", "/api/v2/records/older", object{"now": false}).is(422)
	w.sql(`UPDATE vault.now_older SET week = week - 35`)
	w.runJobs()
	if one[int](w, `SELECT count(*) FROM vault.now_older`) != 0 {
		t.Fatal("still stored after 30 days")
	}
}

// Once a day the app moves what is in Now to the records, in two requests. Whoever reads in between
// sees it in one of the two, or in both, but never in neither.
func TestNothingIsMissedBetweenNowAndTheRecords(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	const rounds = 150
	// boxes[i] is entry number i, and empty[i] is Now without it.
	place := map[string]int{}
	boxes, empties := make([]string, rounds+1), make([]string, rounds+1)
	for i := range boxes {
		boxes[i], empties[i] = box(4096), box(4096)
		place[boxes[i]], place[empties[i]] = i, i
	}
	id := newID()
	base := p.save(k, change(id, 0, k, boxes[0])).saved()
	tag := p.putNow(k, nil, empties[0]).tag()
	done := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for {
				d := p.send("GET", "/api/v2/records", nil).data()
				stored := place[d["records"].([]any)[0].(object)["box"].(string)]
				now := d["now"].(object)["box"].(string)
				if i := place[now]; now == empties[i] && stored < i {
					t.Errorf("entry %d is nowhere", i)
				}
				select {
				case <-done:
					return
				default:
				}
			}
		})
	}
	for i := 1; i <= rounds; i++ {
		tag = p.putNow(k, tag, boxes[i]).tag()
		base = p.save(k, change(id, base, k, boxes[i])).saved()
		tag = p.putNow(k, tag, empties[i]).tag()
	}
	close(done)
	readers.Wait()
}

// The heart of it. One person logs once and another two hundred times on the same day. Afterwards
// nothing in the whole database tells the two apart, except what is random anyway.
func TestNothingShowsHowOftenSomebodySaves(t *testing.T) {
	w := start(t)
	quiet, _, quietKey := w.withVault()
	busy, _, busyKey := w.withVault()
	day := func(p *person, k key, saves int) {
		// What was there from yesterday.
		id := newID()
		base := p.save(k, change(id, 0, k, box(4096))).saved()
		tag := p.putNow(k, nil, box(16384)).tag()
		// Today: every entry goes to Now, and the day's one request to the records.
		for range saves {
			tag = p.putNow(k, tag, box(16384)).tag()
			p.putNow(k, nil, box(16384)).is(200) // some of them conflict
			p.send("GET", "/api/v2/records", nil, header{"Vault-After": "1", "Vault-Now": tag}).is(200)
		}
		p.save(k, change(id, base, k, box(4096)), change(newID(), 0, k, box(4096))).saved()
	}
	day(quiet, quietKey, 1)
	day(busy, busyKey, 200)
	w.runJobs()

	ctx := context.Background()
	rows, err := w.db.Query(ctx, `SELECT format('%I.%I', table_schema, table_name) FROM information_schema.columns WHERE column_name = 'user_id' AND table_schema NOT IN ('pg_catalog', 'information_schema') ORDER BY 1`)
	must(t, err)
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(t, err)
	if len(tables) < 12 {
		t.Fatal("only", len(tables), "tables were compared")
	}
	// Random, or when this device signed in: set apart by hand, so that a new column has to be thought about.
	random := []string{"user_id", "id", "vault_id", "tag", "box", "token_hash", "recovery_wrap", "write_token_hash", "created_at", "state"}
	seen := func(p *person) string {
		all := []string{}
		for _, table := range tables {
			rows, err := w.db.Query(ctx, `SELECT to_jsonb(x)::text FROM `+table+` x WHERE user_id = $1`, p.id)
			must(t, err)
			lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
			must(t, err)
			for i, line := range lines {
				var row object
				must(t, json.Unmarshal([]byte(line), &row))
				for _, name := range random {
					if v, there := row[name]; there {
						row[name] = len(fmt.Sprint(v)) // its length still counts
						if name == "created_at" {      // Postgres leaves out zeros at the end
							row[name] = "a time"
						}
					}
				}
				text, _ := json.Marshal(row)
				lines[i] = table + " " + string(text)
			}
			slices.Sort(lines)
			all = append(all, lines...)
		}
		return strings.Join(all, "\n")
	}
	if a, b := seen(quiet), seen(busy); a != b || strings.Count(a, "\n") < 6 {
		t.Errorf("a quiet day looks different from a busy one:\n%s\n\n%s", a, b)
	}
	// Tables without an account's name in them: counts under a keyed hash, and jobs.
	if n := one[int](w, `SELECT count(*) FROM platform.rate_limit`); n != 0 {
		t.Error("saving is counted in the database")
	}
}

// Beside what is locked stands neither a time nor a date. And of the device list, only a day is known.
func TestNoTimesBesideTheRecords(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	id := newID()
	p.save(k, change(id, 0, k, box(4096))).saved()
	p.save(k, change(id, 1, k, box(4096))).saved()
	if got := one[[]string](w, `SELECT array_agg(table_name || '.' || column_name ORDER BY table_name, column_name) FROM information_schema.columns
		WHERE table_schema = 'vault' AND (data_type LIKE '%time%' OR data_type = 'date')`); !slices.Equal(got, []string{
		"gone.removed_at", "now_older.week", "older.week", "removal.due_at", "removal.notified_at", "removal.requested_at", "transfer.expires_at", "vault.removal_held_until"}) {
		t.Fatal("a time or a date was added: ", got)
	}
	if one[int](w, `SELECT extract(isodow FROM week)::int FROM vault.older`) != 1 {
		t.Fatal("not a Monday")
	}
	// A device renews its sign-in every quarter of an hour while it is used.
	d := w.send("POST", "/api/v1/auth/login", object{"email": p.email, "password": goodPassword}, nil).is(200).data()
	w.send("POST", "/api/v1/auth/refresh", object{"refreshToken": d["tokens"].(object)["refreshToken"]}, nil).is(200)
	if !one[bool](w, `SELECT bool_and(expires_at AT TIME ZONE 'UTC' = date_trunc('day', expires_at AT TIME ZONE 'UTC')) FROM accounts.session WHERE user_agent IS NOT NULL`) {
		t.Error("the end of a session shows when it was last renewed")
	}
}

// Ids must not be in an address: the hosting company logs those.
func TestNoIdsInAddresses(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	id := newID()
	p.save(k, change(id, 0, k, box(4096))).saved()
	p.send("GET", "/api/v2/records?id="+id, nil).is(422)
	p.send("GET", "/api/v2/records/"+id+"/older", nil).is(404)
	for _, pattern := range w.app.Patterns() {
		if strings.Contains(pattern, "/v2/") && strings.Contains(pattern, "{") {
			t.Error(pattern)
		}
	}
}

// Someone who picked up an unlocked phone has the session and the key, but not the password.
func TestABorrowedPhone(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	p.save(k, change(newID(), 0, k, box(4096))).saved()
	next := newKey(2)
	newKeyBody := setup(vault, next)
	newKeyBody["replaces"], newKeyBody["previousWrap"] = 1, wrap()
	newCode := setup(vault, k)
	newCode["replaces"] = 1
	all := func(code string) {
		t.Helper()
		p.send("PUT", "/api/v2/vault", newKeyBody, k.header()).is(403, code)
		p.send("PUT", "/api/v2/vault", newCode, k.header()).is(403, code)
		p.send("POST", "/api/v2/transfers", object{"id": newID(), "box": wrap()}, k.header()).is(403, code)
		p.send("POST", "/api/v2/vault/removal", nil, k.header()).is(403, code)
	}
	all("CONFIRM_PASSWORD")
	awayFromTheQuarter()
	for range 5 {
		p.send("POST", "/api/v2/confirm", object{"password": "Wrong@12345"}).is(403, "INVALID_PASSWORD")
	}
	p.send("POST", "/api/v2/confirm", object{"password": goodPassword}).is(429, "RATE_LIMITED")
	all("CONFIRM_PASSWORD")
	w.sql(`DELETE FROM platform.rate_limit`)
	for _, bad := range []any{object{}, object{"password": ""}, object{"password": 5}, "", "{"} {
		if a := p.send("POST", "/api/v2/confirm", bad); a.status != 422 && a.status != 400 {
			t.Error(a.status, a.raw)
		}
	}
	all("CONFIRM_PASSWORD")

	// Typed on another device: that one may, this one still may not.
	other := *p
	other.signIn()
	other.send("POST", "/api/v2/confirm", object{"password": goodPassword}).is(200)
	all("CONFIRM_PASSWORD")
	other.send("POST", "/api/v2/transfers", object{"id": newID(), "box": wrap()}, k.header()).is(201)
	// Five minutes.
	w.sql(`UPDATE accounts.session SET password_until = password_until - interval '5 minutes'`)
	other.send("POST", "/api/v2/transfers", object{"id": newID(), "box": wrap()}, k.header()).is(403, "CONFIRM_PASSWORD")
	// Signing in with the password counts too.
	d := w.send("POST", "/api/v1/auth/login", object{"email": p.email, "password": goodPassword}, nil).is(200).data()
	other.access = d["tokens"].(object)["accessToken"].(string)
	if one_(w) != 1 || other.send("GET", "/api/v2/vault", nil).is(200).data()["keyNumber"] != 1.0 {
		t.Fatal("something was changed")
	}
	other.send("PUT", "/api/v2/vault", newKeyBody, k.header()).is(200)
	// What was sent is what comes back, so that the app can try the new wraps before it calls the old ones replaced.
	back := other.send("GET", "/api/v2/vault", nil).is(200).data()
	for _, field := range []string{"recoveryWrap", "previousWrap"} {
		if back[field] != newKeyBody[field] {
			t.Error(field, "came back different")
		}
	}
	// Without the key it is the slow way, which needs no password: the wait and the notice protect.
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	if strings.Contains(w.logs.text(), "@12345") {
		t.Error("the log holds a password")
	}
}
