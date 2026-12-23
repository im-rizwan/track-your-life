package app_test

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muhasabah/server/internal/platform"
)

// Group 3 of backend-plan/TESTS.md: the vault.

func TestOtherPeopleGetNothing(t *testing.T) {
	w := start(t)
	a, aVault, aKey := w.withVault()
	b, _, bKey := w.withVault()
	id := newID()
	a.save(aKey, change(id, 0, aKey, box(4096))).saved()
	a.save(aKey, change(id, 1, aKey, box(4096))).saved()
	code := newID()
	a.send("POST", "/api/v2/transfers", object{"id": code, "box": wrap()}, aKey.header()).is(201)

	if records, _ := b.all("0"); len(records) != 0 {
		t.Fatal("B sees A's records")
	}
	b.send("GET", "/api/v2/records/older", nil, header{"Vault-Record": id}).is(404, "RECORD_NOT_FOUND")
	b.send("GET", "/api/v2/transfers", nil, header{"Vault-Transfer": code}).is(404, "TRANSFER_NOT_FOUND")
	b.send("DELETE", "/api/v2/transfers", nil, header{"Vault-Transfer": code}).is(200)
	a.send("GET", "/api/v2/transfers", nil, header{"Vault-Transfer": code}).is(200) // B's confirm did nothing to it

	// The same id is a record of B's own, with a revision of its own.
	if r := b.save(bKey, change(id, 1, bKey, box(4096))).saved(); r != 1 {
		t.Fatal("B's record got A's counter", r)
	}
	// A's key in B's session, and the other way round.
	b.save(aKey, change(newID(), 0, aKey, box(4096))).is(403, "WRITE_TOKEN_WRONG")
	a.save(bKey, change(newID(), 0, bKey, box(4096))).is(403, "WRITE_TOKEN_WRONG")
	b.send("POST", "/api/v2/vault/removal", withPassword, aKey.header()).is(403, "WRITE_TOKEN_WRONG")
	w.send("DELETE", "/api/v2/vault/removal", nil, header{"Vault-Id": aVault, "Vault-Write-Token": bKey.token}).is(403, "WRITE_TOKEN_WRONG")
	w.send("GET", "/api/v2/vault/removal", nil, header{"Vault-Id": platform.NewUUID(), "Vault-Write-Token": bKey.token}).is(403, "WRITE_TOKEN_WRONG")
	// B can't take A's vault id for a vault of their own.
	b.send("POST", "/api/v2/vault/removal", withPassword, bKey.header()).is(200)
	b.send("PUT", "/api/v2/vault", setup(aVault, bKey)).is(409, "VAULT_EXISTS")

	if records, _ := a.all("0"); len(records) != 1 {
		t.Fatal("A lost something")
	}
}

func TestEveryRequestNeedsASession(t *testing.T) {
	w := start(t)
	for _, r := range [][2]string{{"GET", "/vault"}, {"PUT", "/vault"}, {"POST", "/vault/removal"}, {"GET", "/records"}, {"POST", "/records"},
		{"GET", "/records/older"}, {"POST", "/transfers"}, {"GET", "/transfers"}, {"DELETE", "/transfers"}} {
		w.send(r[0], "/api/v2"+r[1], nil, newKey(1).header()).is(401)
		w.send(r[0], "/api/v2"+r[1], nil, header{"Authorization": "Bearer nonsense"}).is(401)
	}
	w.send("GET", "/api/v2/vault/removal", nil, nil).is(403, "WRITE_TOKEN_REQUIRED")
	w.send("DELETE", "/api/v2/vault/removal", nil, nil).is(403, "WRITE_TOKEN_REQUIRED")
}

func TestSetupHappensOnce(t *testing.T) {
	w := start(t)
	p := w.person()
	p.send("GET", "/api/v2/records", nil).is(404, "VAULT_NOT_FOUND")
	if p.send("GET", "/api/v2/vault", nil).is(404, "VAULT_NOT_FOUND").problem()["lastRemovalAt"] != nil {
		t.Fatal("nothing was removed yet")
	}
	ids := make([]string, 12)
	var made atomic.Int32
	var winner atomic.Value
	together(12, func(i int) {
		ids[i] = platform.NewUUID()
		a := p.send("PUT", "/api/v2/vault", setup(ids[i], newKey(1)))
		if a.status == 201 {
			made.Add(1)
			winner.Store(ids[i])
		} else if a.status != 409 || a.code() != "VAULT_EXISTS" {
			t.Errorf("%d %s", a.status, a.raw)
		}
	})
	if made.Load() != 1 {
		t.Fatalf("%d vaults were made", made.Load())
	}
	// A device whose answer was lost finds out here whether it won.
	d := p.send("GET", "/api/v2/vault", nil).is(200).data()
	if d["vaultId"] != winner.Load() || d["version"] != 1.0 || d["keyNumber"] != 1.0 || d["previousWrap"] != nil || d["removalDue"] != nil {
		t.Fatal(d)
	}
}

func TestWhyThereIsNoVault(t *testing.T) {
	w := start(t)
	p, id, k := w.withVault()
	before := p.send("GET", "/api/v2/vault", nil).is(200).data()["generation"]

	// Lost by a restore: nobody removed it, so the device may put the same vault back, with its key.
	w.sql(`DELETE FROM vault.vault WHERE user_id = $1`, p.id)
	w.sql(`UPDATE platform.meta SET generation = gen_random_uuid()`)
	e := p.send("GET", "/api/v2/vault", nil).is(404).problem()
	if e["lastRemovalAt"] != nil || e["generation"] == before {
		t.Fatal(e)
	}
	again := setup(id, k)
	again["keyNumber"], again["previousWrap"] = 3, wrap() // its key had been changed since
	p.send("PUT", "/api/v2/vault", again).is(201)

	// Removed on purpose.
	p.send("POST", "/api/v2/vault/removal", withPassword, k.header()).is(200)
	if p.send("GET", "/api/v2/vault", nil).is(404).problem()["lastRemovalAt"] == nil {
		t.Fatal("a device must learn that the history was erased on purpose")
	}
	p.send("PUT", "/api/v2/vault", setup(id, k)).is(409, "VAULT_REMOVED")
	p.send("PUT", "/api/v2/vault", setup(platform.NewUUID(), newKey(1))).is(201)
}

func TestWhatSetupRefuses(t *testing.T) {
	w := start(t)
	p := w.person()
	good := setup(platform.NewUUID(), newKey(1))
	for field, values := range map[string][]any{
		"replaces": {"1", true, 1.5}, "vaultId": {nil, "x", 5, ""}, "keyNumber": {nil, 0, -1, "1", 1.5, 99999999999},
		"recoveryWrap": {nil, "", "*", base64.StdEncoding.EncodeToString(random(257)), strings.TrimRight(wrap(), "=") + "!"},
		"idWrap":       {nil, "", 7}, "previousWrap": {"", 7, "%"}, "writeTokenHash": {nil, "", base64.StdEncoding.EncodeToString(random(31))},
	} {
		without := object{}
		for k, v := range good {
			if k != field {
				without[k] = v
			}
		}
		p.send("PUT", "/api/v2/vault", without).is(422, "VALIDATION_ERROR")
		for _, v := range values {
			without[field] = v
			a := p.send("PUT", "/api/v2/vault", without).is(422, "VALIDATION_ERROR")
			if s, ok := v.(string); ok && len(s) > 3 && strings.Contains(a.raw, s) {
				t.Fatal("the answer repeats a value")
			}
		}
	}
	p.send("PUT", "/api/v2/vault", object{"extra": 1}).is(422, "VALIDATION_ERROR")
	p.send("PUT", "/api/v2/vault", "{").is(400, "INVALID_JSON")
	p.send("PUT", "/api/v2/vault", "").is(400)
	p.send("PUT", "/api/v2/vault", `{"vaultId":"`+strings.Repeat("x", 20000)+`"}`).is(413)
	p.send("GET", "/api/v2/vault", nil).is(404)
}

func TestWriteToken(t *testing.T) {
	w := start(t)
	p, id, k := w.withVault()
	one := change(newID(), 0, k, box(4096))
	newCode := setup(id, k)
	newCode["replaces"] = 1
	for name, h := range map[string]header{
		"WRITE_TOKEN_REQUIRED": {}, "WRITE_TOKEN_WRONG": newKey(1).header(),
	} {
		p.send("POST", "/api/v2/records", object{"changes": []object{one}}, h).is(403, name)
		p.send("PUT", "/api/v2/vault", newCode, h).is(403, name)
		p.send("POST", "/api/v2/transfers", object{"id": newID(), "box": wrap()}, h).is(403, name)
	}
	for _, odd := range []string{"x", " ", k.token[:43], k.token + "=", base64.StdEncoding.EncodeToString(random(31)), k.hash()} {
		p.send("POST", "/api/v2/records", object{"changes": []object{one}}, header{"Vault-Write-Token": odd}).is(403)
	}
	if n := one_(w); n != 0 {
		t.Fatal("something was saved without the key")
	}
	p.save(k, one).saved()
}

func one_(w *world) int { return one[int](w, `SELECT count(*) FROM vault.record`) }

func TestSaving(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	id, first, second := newID(), box(4096), box(16384)

	if r := p.save(k, change(id, 0, k, first)).saved(); r != 1 {
		t.Fatal(r)
	}
	// The same box again, as after a lost answer: saved once.
	if r := p.save(k, change(id, 0, k, first)).saved(); r != 1 {
		t.Fatal(r)
	}
	if r := p.save(k, change(id, 1, k, second)).saved(); r != 2 {
		t.Fatal(r)
	}
	// Out of date: refused, with the present record.
	r := p.save(k, change(id, 1, k, box(4096))).results()[0]
	current, _ := r["current"].(object)
	if r["status"] != "conflict" || current["box"] != second || current["revision"] != 2.0 || current["id"] != id {
		t.Fatal(r["status"])
	}
	// A base the server doesn't know, for a record it has: conflict. For one it lost: saved.
	if r := p.save(k, change(id, 99, k, box(4096))).results()[0]; r["status"] != "conflict" {
		t.Fatal(r)
	}
	if r := p.save(k, change(newID(), 99, k, box(4096))).saved(); r != 3 {
		t.Fatal(r)
	}
	// Several at once: each gets its own answer, in the order sent.
	x, y := newID(), newID()
	many := p.save(k, change(x, 0, k, box(4096)), change(id, 0, k, box(4096)), change(y, 0, k, box(65536))).results()
	if many[0]["id"] != x || many[0]["revision"] != 4.0 || many[1]["status"] != "conflict" || many[2]["id"] != y || many[2]["revision"] != 5.0 {
		t.Fatal(many[0], many[2])
	}
	// A newer format is not the server's business.
	odd := random(4096)
	odd[0] = 2
	p.save(k, change(newID(), 0, k, base64.StdEncoding.EncodeToString(odd))).saved()

	records, _ := p.all("0")
	for _, r := range records {
		if r["id"] == id && r["box"] != second {
			t.Fatal("the box came back different")
		}
	}
	w.checkSizes(p)
}

// checkSizes compares the counters with what is really stored.
func (w *world) checkSizes(p *person) {
	w.t.Helper()
	if !one[bool](w, `SELECT v.used_bytes = (SELECT coalesce(sum(octet_length(box)), 0) FROM vault.record WHERE user_id = v.user_id)
		AND v.older_bytes = (SELECT coalesce(sum(octet_length(box)), 0) FROM vault.older WHERE user_id = v.user_id)
		AND v.last_revision >= (SELECT coalesce(max(revision), 0) FROM vault.record WHERE user_id = v.user_id) FROM vault.vault v WHERE user_id = $1`, p.id) {
		w.t.Fatal("the counters are wrong")
	}
}

func TestWhatSavingRefuses(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	send := func(changes any) *answer {
		return p.send("POST", "/api/v2/records", object{"changes": changes}, k.header())
	}
	good := func() object { return change(newID(), 0, k, box(4096)) }
	send([]object{}).is(422)
	send(nil).is(422)
	p.send("POST", "/api/v2/records", object{}, k.header()).is(422)
	twice := good()
	send([]object{twice, twice}).is(422)
	for field, values := range map[string][]any{
		"id":        {nil, "", "x", newID() + "A", strings.Repeat("=", 22), 5},
		"base":      {nil, -1, "0", 1.5},
		"keyNumber": {nil, 0, 2, "1"},
		"box":       {nil, "", "x", box(4095), box(4097), box(65537), strings.TrimRight(box(4096), "="), 1},
	} {
		for _, v := range values {
			c := good()
			c[field] = v
			send([]object{good(), c}).is(422, "VALIDATION_ERROR")
		}
	}
	c := good()
	c["note"] = "x"
	send([]object{c}).is(422)

	over := []object{}
	for range 251 {
		over = append(over, change(newID(), 0, k, "x"))
	}
	send(over).is(422)
	big := []object{}
	for range 17 { // 17 × 64 KB is over 1 MB
		big = append(big, change(newID(), 0, k, box(65536)))
	}
	send(big).is(413, "PAYLOAD_TOO_LARGE")
	if one_(w) != 0 {
		t.Fatal("part of a refused request was saved")
	}
	if len(send(big[:16]).results()) != 16 {
		t.Fatal("1 MB must fit")
	}
	many := []object{}
	for range 250 {
		many = append(many, good())
	}
	if len(send(many).results()) != 250 {
		t.Fatal("250 must fit")
	}
}

func TestFullAccount(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.VaultMaxBytes = 5 * 4096 })
	p, _, k := w.withVault()
	id := newID()
	p.save(k, change(id, 0, k, box(4096))).saved()
	r := p.save(k, change(newID(), 0, k, box(16384)), change(newID(), 0, k, box(4096)), change(id, 1, k, box(16384)), change(newID(), 0, k, box(4096))).results()
	got := []any{r[0]["status"], r[1]["status"], r[2]["status"], r[3]["status"]}
	// 4 + 16 fits exactly. Then nothing new does, and nothing may grow.
	if fmt.Sprint(got) != "[saved full full full]" {
		t.Fatal(got)
	}
	if r[1]["revision"] != nil {
		t.Fatal("a refused change has no revision")
	}
	p.save(k, change(id, 1, k, box(4096))).saved() // changing without growing still works
	w.checkSizes(p)

	// Three times the space in a day, then it's enough until tomorrow.
	last := 0
	base := 3
	for last = 0; last < 40; last++ {
		a := p.save(k, change(id, base, k, box(4096)))
		if a.status == 429 {
			if a.code() != "RATE_LIMITED" || a.header.Get("Retry-After") == "" {
				t.Fatal(a.raw)
			}
			break
		}
		base = a.saved()
	}
	if last >= 40 || last < 5 {
		t.Fatal("the daily limit came after", last)
	}
	w.sql(`UPDATE vault.vault SET written_on = written_on - 1`)
	p.save(k, change(id, base, k, box(4096))).saved()
	w.checkSizes(p)
}

func TestTwoDevices(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	id := newID()
	base := p.save(k, change(id, 0, k, box(4096))).saved()
	var saved, conflict atomic.Int32
	together(12, func(int) {
		switch r := p.save(k, change(id, base, k, box(4096))).results()[0]; r["status"] {
		case "saved":
			saved.Add(1)
		case "conflict":
			conflict.Add(1)
		}
	})
	if saved.Load() != 1 || conflict.Load() != 11 {
		t.Fatalf("%d saved, %d conflicts", saved.Load(), conflict.Load())
	}
}

// A reader that moves its cursor while a thousand saves happen must not skip one of them.
func TestReaderNeverSkips(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	const writers, each = 10, 100
	done := make(chan struct{})
	seen := map[string]bool{}
	var reader sync.WaitGroup
	reader.Go(func() {
		cursor := "0"
		last := 0.0
		for finished := false; ; {
			var list []object
			list, cursor = p.all(cursor)
			for _, r := range list {
				if r["revision"].(float64) <= last {
					t.Error("out of order")
				}
				last = r["revision"].(float64)
				seen[r["id"].(string)] = true
			}
			if finished {
				return
			}
			select {
			case <-done:
				finished = true
			default:
			}
		}
	})
	together(writers, func(int) {
		for range each {
			p.save(k, change(newID(), 0, k, box(4096))).saved()
		}
	})
	close(done)
	reader.Wait()
	if len(seen) != writers*each {
		t.Fatalf("saw %d of %d", len(seen), writers*each)
	}
	if n := one[int](w, `SELECT count(DISTINCT revision) FROM vault.record`); n != writers*each {
		t.Fatal("a revision was given out twice")
	}
	w.checkSizes(p)
}

func TestReadingInPages(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	empty := p.send("GET", "/api/v2/records", nil).is(200).data()
	if empty["cursor"] != "0" || empty["more"] != false || len(empty["records"].([]any)) != 0 || empty["vaultId"] != vault {
		t.Fatal(empty)
	}
	sizes := []int{4096, 65536, 65536, 16384, 4096, 65536}
	want := []string{}
	for range 6 {
		batch := []object{}
		for _, size := range sizes {
			id := newID()
			want = append(want, id)
			batch = append(batch, change(id, 0, k, box(size)))
		}
		p.save(k, batch...).results()
	}
	first := p.send("GET", "/api/v2/records", nil, header{"Vault-After": "0"}).is(200)
	if first.data()["more"] != true {
		t.Fatal("1.3 MB must take two pages")
	}
	total := 0
	for _, r := range first.data()["records"].([]any) {
		raw, _ := base64.StdEncoding.DecodeString(r.(object)["box"].(string))
		total += len(raw)
	}
	if total > 1<<20 || total < 1<<20-65536 {
		t.Fatal("a page holds", total)
	}
	list, cursor := p.all("0")
	got := []string{}
	for _, r := range list {
		got = append(got, r["id"].(string))
	}
	if !slices.Equal(got, want) || cursor != strconv.Itoa(len(want)) {
		t.Fatal("wrong order or something missing", len(got), cursor)
	}
	p.send("GET", "/api/v2/records", nil, header{"Vault-After": "9999"}).is(409, "CURSOR_AHEAD")
	for _, bad := range []string{"-1", "x", "1.5", strings.Repeat("9", 19)} {
		p.send("GET", "/api/v2/records", nil, header{"Vault-After": bad}).is(422, "VALIDATION_ERROR")
	}
}

func TestManyConflictsStayUnderOneMegabyte(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	ids := []string{}
	for range 2 {
		batch := []object{}
		for range 15 {
			id := newID()
			ids = append(ids, id)
			batch = append(batch, change(id, 0, k, box(65536)))
		}
		p.save(k, batch...).results()
	}
	batch := []object{}
	for _, id := range ids {
		batch = append(batch, change(id, 0, k, box(4096)))
	}
	with := 0
	for i, r := range p.save(k, batch...).results() {
		if r["status"] != "conflict" || r["id"] != ids[i] {
			t.Fatal(r["status"])
		}
		if c, ok := r["current"].(object); ok {
			with++
			if c["id"] != ids[i] {
				t.Fatal("somebody else's record in the answer")
			}
		}
	}
	if with != 16 {
		t.Fatal(with, "of 30 conflicts came with their record")
	}
}

func TestOlderCopies(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	id := newID()
	p.send("GET", "/api/v2/records/older", nil, header{"Vault-Record": id}).is(404, "RECORD_NOT_FOUND")
	p.send("GET", "/api/v2/records/older", nil, header{"Vault-Record": "short"}).is(422)
	older := func() (boxes []string) {
		for _, c := range p.send("GET", "/api/v2/records/older", nil, header{"Vault-Record": id}).is(200).data()["copies"].([]any) {
			boxes = append(boxes, c.(object)["box"].(string))
		}
		return boxes
	}
	base := p.save(k, change(id, 0, k, box(4096))).saved()
	if len(older()) != 0 {
		t.Fatal("no copies yet")
	}
	// Three days, several changes on each. The clock is moved by making everything a day older.
	lastOfDay := []string{}
	for day := range 3 {
		if day > 0 {
			w.sql(`UPDATE vault.record SET saved_on = saved_on - 1`)
			w.sql(`UPDATE vault.older SET saved_on = saved_on - 1, replaced_on = replaced_on - 1`)
		}
		var last string
		for range 7 {
			last = box(4096)
			base = p.save(k, change(id, base, k, last)).saved()
		}
		lastOfDay = append(lastOfDay, last)
	}
	// Then an app stuck in a loop.
	w.sql(`UPDATE vault.record SET saved_on = saved_on - 1`)
	w.sql(`UPDATE vault.older SET saved_on = saved_on - 1, replaced_on = replaced_on - 1`)
	for range 200 {
		base = p.save(k, change(id, base, k, box(4096))).saved()
	}
	copies := older()
	if len(copies) != 5+3 {
		t.Fatal("kept", len(copies))
	}
	for day, good := range lastOfDay {
		if !slices.Contains(copies, good) {
			t.Fatalf("the last copy of day %d was pushed out", day)
		}
	}
	w.checkSizes(p)

	// After 30 days they go, also when nobody touches the record.
	w.sql(`UPDATE vault.older SET replaced_on = replaced_on - 31`)
	if len(older()) != 0 {
		t.Fatal("still shown after 30 days")
	}
	w.runJobs()
	if one[int](w, `SELECT count(*) FROM vault.older`) != 0 {
		t.Fatal("still stored after 30 days")
	}
	w.checkSizes(p)
}

func TestOlderCopiesHaveALimit(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.VaultMaxBytes = 20 * 4096 })
	p, _, k := w.withVault()
	bases := map[string]int{}
	ids := []string{}
	for range 8 {
		id := newID()
		ids = append(ids, id)
		bases[id] = p.save(k, change(id, 0, k, box(4096))).saved()
	}
	for range 5 {
		for _, id := range ids {
			bases[id] = p.save(k, change(id, bases[id], k, box(4096))).saved()
		}
	}
	if kept := one[int](w, `SELECT count(*) FROM vault.older`); kept != 20 { // 40 were made
		t.Fatal("kept", kept)
	}
	w.checkSizes(p)
}

func TestNewKey(t *testing.T) {
	w := start(t)
	p, vault, old := w.withVault()
	a, b := newID(), newID()
	p.save(old, change(a, 0, old, box(4096)), change(b, 0, old, box(4096))).results()
	p.save(old, change(a, 1, old, box(4096))).saved()

	next := newKey(2)
	put := setup(vault, next)
	put["replaces"], put["previousWrap"], put["password"] = 1, wrap(), goodPassword
	// Only with the old key, only one number more, and only from the present version.
	p.send("PUT", "/api/v2/vault", put, next.header()).is(403, "WRITE_TOKEN_WRONG")
	skip := setup(vault, newKey(3))
	skip["replaces"], skip["previousWrap"], skip["password"] = 1, wrap(), goodPassword
	p.send("PUT", "/api/v2/vault", skip, old.header()).is(422)
	late := setup(vault, next)
	late["replaces"], late["previousWrap"], late["password"] = 7, wrap(), goodPassword
	p.send("PUT", "/api/v2/vault", late, old.header()).is(409, "VAULT_CHANGED")
	without := setup(vault, next)
	without["replaces"], without["password"] = 1, goodPassword
	p.send("PUT", "/api/v2/vault", without, old.header()).is(422)
	other := setup(platform.NewUUID(), next)
	other["replaces"], other["previousWrap"], other["password"] = 1, wrap(), goodPassword
	p.send("PUT", "/api/v2/vault", other, old.header()).is(422)

	d := p.send("PUT", "/api/v2/vault", put, old.header()).is(200).data()
	if d["keyNumber"] != 2.0 || d["version"] != 2.0 || d["previousWrap"] != put["previousWrap"] {
		t.Fatal(d)
	}
	w.sendMail()
	if l := w.mail.to(p.email); len(l) != 1 || !strings.Contains(l[0].Subject, "new key") {
		t.Fatal("no notice about the new key")
	}
	// The old token is refused now, and says why.
	p.save(old, change(newID(), 0, old, box(4096))).is(403, "KEY_REPLACED")
	p.save(next, change(newID(), 0, old, box(4096))).is(422) // the right token, the old number
	// Records of the old key can still be read.
	if list, _ := p.all("0"); len(list) != 2 {
		t.Fatal(len(list))
	}
	// No second change until the first is finished, and it can't finish while old records are left.
	third := setup(vault, newKey(3))
	third["replaces"], third["previousWrap"], third["password"] = 2, wrap(), goodPassword
	p.send("PUT", "/api/v2/vault", third, next.header()).is(409, "KEY_CHANGE_UNFINISHED")
	finish := setup(vault, next)
	finish["replaces"] = 2
	p.send("PUT", "/api/v2/vault", finish, next.header()).is(409, "OLD_KEY_IN_USE")
	p.save(next, change(a, 3, next, box(4096)), change(b, 2, next, box(4096))).results()
	if d := p.send("PUT", "/api/v2/vault", finish, next.header()).is(200).data(); d["previousWrap"] != nil || d["version"] != 3.0 {
		t.Fatal(d)
	}
	// Copies that nobody could open any more are gone.
	if n := one[int](w, `SELECT count(*) FROM vault.older`); n != 0 {
		t.Fatal(n, "copies of the old key are left")
	}
	w.checkSizes(p)
	third["replaces"] = 3
	p.send("PUT", "/api/v2/vault", third, next.header()).is(200)

	w.checkSizes(p)
}

func TestNewRecoveryCode(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	put := setup(vault, k)
	put["replaces"] = 1
	if d := p.send("PUT", "/api/v2/vault", put, k.header()).is(200).data(); d["recoveryWrap"] != put["recoveryWrap"] || d["version"] != 2.0 || d["keyNumber"] != 1.0 {
		t.Fatal(d)
	}
	p.send("PUT", "/api/v2/vault", put, k.header()).is(409, "VAULT_CHANGED")
	put["replaces"], put["writeTokenHash"] = 2, newKey(1).hash() // the token can't be changed on the side
	p.send("PUT", "/api/v2/vault", put, k.header()).is(422)
	put["writeTokenHash"], put["previousWrap"] = k.hash(), wrap()
	p.send("PUT", "/api/v2/vault", put, k.header()).is(422)
	// Two devices at once: one wins.
	var won atomic.Int32
	together(6, func(int) {
		again := setup(vault, k)
		again["replaces"] = 2
		if p.send("PUT", "/api/v2/vault", again, k.header()).status == 200 {
			won.Add(1)
		}
	})
	if won.Load() != 1 {
		t.Fatal(won.Load(), "won")
	}
}

func TestTransfer(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	id, locked := newID(), wrap()
	p.send("POST", "/api/v2/transfers", object{"id": id, "box": locked}, k.header()).is(201)
	p.send("POST", "/api/v2/transfers", object{"id": id, "box": wrap()}, k.header()).is(409, "TRANSFER_EXISTS")
	for range 2 { // a lost answer doesn't lose the key
		if p.send("GET", "/api/v2/transfers", nil, header{"Vault-Transfer": id}).is(200).data()["box"] != locked {
			t.Fatal("another box came back")
		}
	}
	p.send("DELETE", "/api/v2/transfers", nil, header{"Vault-Transfer": id}).is(200)
	p.send("GET", "/api/v2/transfers", nil, header{"Vault-Transfer": id}).is(404, "TRANSFER_NOT_FOUND")
	p.send("DELETE", "/api/v2/transfers", nil, header{"Vault-Transfer": id}).is(200)

	// Ten minutes.
	p.send("POST", "/api/v2/transfers", object{"id": id, "box": locked}, k.header()).is(201)
	w.sql(`UPDATE vault.transfer SET expires_at = expires_at - interval '10 minutes 1 second'`)
	p.send("GET", "/api/v2/transfers", nil, header{"Vault-Transfer": id}).is(404)
	w.runJobs()
	if one[int](w, `SELECT count(*) FROM vault.transfer`) != 0 {
		t.Fatal("the job left it")
	}
	// A fourth replaces the oldest.
	ids := []string{}
	for range 4 {
		ids = append(ids, newID())
		p.send("POST", "/api/v2/transfers", object{"id": ids[len(ids)-1], "box": wrap()}, k.header()).is(201)
	}
	p.send("GET", "/api/v2/transfers", nil, header{"Vault-Transfer": ids[0]}).is(404)
	p.send("GET", "/api/v2/transfers", nil, header{"Vault-Transfer": ids[1]}).is(200)
	for _, bad := range []object{{"id": id}, {"box": locked}, {"id": "x", "box": locked}, {"id": newID(), "box": ""}, {"id": newID(), "box": box(4096)}, {"id": newID(), "box": locked, "x": 1}} {
		p.send("POST", "/api/v2/transfers", bad, k.header()).is(422)
	}
	w.person().send("POST", "/api/v2/transfers", object{"id": id, "box": locked}, k.header()).is(404, "VAULT_NOT_FOUND")
}

func TestWrongTransferCodes(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	id := newID()
	p.send("POST", "/api/v2/transfers", object{"id": id, "box": wrap()}, k.header()).is(201)
	for range 15 { // right ones don't count
		p.send("GET", "/api/v2/transfers", nil, header{"Vault-Transfer": id}).is(200)
	}
	var refused atomic.Int32
	together(30, func(int) {
		if p.send("GET", "/api/v2/transfers", nil, header{"Vault-Transfer": newID()}).status == 429 {
			refused.Add(1)
		}
	})
	if refused.Load() != 20 {
		t.Fatal(30-refused.Load(), "wrong codes could be tried")
	}
	p.send("GET", "/api/v2/transfers", nil, header{"Vault-Transfer": id}).is(429, "RATE_LIMITED")
}

// Someone who picked up an unlocked phone has the session and the key, but not the password.
func TestABorrowedPhone(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	p.save(k, change(newID(), 0, k, box(4096))).saved()
	next := newKey(2)
	put := setup(vault, next)
	put["replaces"], put["previousWrap"] = 1, wrap()
	p.send("PUT", "/api/v2/vault", put, k.header()).is(403, "PASSWORD_REQUIRED")
	p.send("POST", "/api/v2/vault/removal", nil, k.header()).is(403, "PASSWORD_REQUIRED")
	p.send("POST", "/api/v2/vault/removal", nil).is(403, "PASSWORD_REQUIRED")
	awayFromTheQuarter()
	for range 3 {
		p.send("POST", "/api/v2/vault/removal", object{"password": "Wrong@12345"}, k.header()).is(403, "INVALID_PASSWORD")
	}
	put["password"] = "Wrong@12345"
	for range 2 {
		p.send("PUT", "/api/v2/vault", put, k.header()).is(403, "INVALID_PASSWORD")
	}
	put["password"] = goodPassword // guesses are counted together, wherever they are tried
	p.send("PUT", "/api/v2/vault", put, k.header()).is(429, "RATE_LIMITED")
	if w.vaults() != 1 || one_(w) != 1 || p.send("GET", "/api/v2/vault", nil).is(200).data()["keyNumber"] != 1.0 {
		t.Fatal("something was changed")
	}
	w.sql(`DELETE FROM platform.rate_limit`)
	p.send("PUT", "/api/v2/vault", put, k.header()).is(200)
	// What was sent is what comes back, so that the app can try the new wraps before it calls the old ones replaced.
	d := p.send("GET", "/api/v2/vault", nil).is(200).data()
	for _, field := range []string{"recoveryWrap", "idWrap", "previousWrap"} {
		if d[field] != put[field] {
			t.Error(field, "came back different")
		}
	}
	if strings.Contains(w.logs.text(), "@12345") {
		t.Error("the log holds a password")
	}
}

// One record that no device can open must not block every later key change.
func TestADamagedRecordIsSetAside(t *testing.T) {
	w := start(t)
	p, vault, old := w.withVault()
	good, damaged := newID(), newID()
	p.save(old, change(good, 0, old, box(4096)), change(damaged, 0, old, box(4096))).results()
	next := newKey(2)
	put := setup(vault, next)
	put["replaces"], put["previousWrap"], put["password"] = 1, wrap(), goodPassword
	p.send("PUT", "/api/v2/vault", put, old.header()).is(200)
	p.save(next, change(good, 1, next, box(4096))).saved()
	finish := setup(vault, next)
	finish["replaces"] = 2
	p.send("PUT", "/api/v2/vault", finish, next.header()).is(409, "OLD_KEY_IN_USE")
	finish["setAside"] = []string{"x"}
	p.send("PUT", "/api/v2/vault", finish, next.header()).is(422)
	finish["setAside"] = []string{good} // that one is fine, so it isn't set aside, and the other still counts
	p.send("PUT", "/api/v2/vault", finish, next.header()).is(409, "OLD_KEY_IN_USE")
	finish["setAside"] = []string{damaged, newID()}
	p.send("PUT", "/api/v2/vault", finish, next.header()).is(200)
	aside := map[string]any{}
	list, _ := p.all("0")
	for _, r := range list {
		aside[r["id"].(string)] = r["setAside"]
	}
	if len(list) != 2 || aside[damaged] != true || aside[good] != nil {
		t.Fatal(aside)
	}
	// The next key change isn't blocked either, and a device that still has the entry makes it whole.
	third := setup(vault, newKey(3))
	third["replaces"], third["previousWrap"], third["password"] = 3, wrap(), goodPassword
	p.send("PUT", "/api/v2/vault", third, next.header()).is(200)
	w.sql(`UPDATE vault.vault SET key_number = 2, previous_wrap = NULL, write_token_hash = previous_token_hash`)
	p.save(next, change(damaged, 2, next, box(4096))).saved()
	if one[int](w, `SELECT count(*) FROM vault.record WHERE set_aside OR key_number < 2`) != 0 {
		t.Fatal("still set aside")
	}
	w.checkSizes(p)
}

// A stolen copy of the database must not show at what time of day somebody saves. Revisions still show
// how often: that is for the app to even out.
func TestNoTimesBesideTheRecords(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	id := newID()
	p.save(k, change(id, 0, k, box(4096))).saved()
	p.save(k, change(id, 1, k, box(4096))).saved()
	if n := one[int](w, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'vault' AND table_name IN ('record', 'older') AND data_type LIKE '%time%'`); n != 0 {
		t.Fatal(n, "columns hold a time")
	}
	copies := p.send("GET", "/api/v2/records/older", nil, header{"Vault-Record": id}).is(200)
	if day := copies.data()["copies"].([]any)[0].(object)["replacedOn"]; day != time.Now().UTC().Format("2006-01-02") {
		t.Fatal(day)
	}
}

// Ids and cursors must not be in an address: the hosting company logs those.
func TestNothingPrivateInAddresses(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	p.save(k, change(newID(), 0, k, box(4096))).saved()
	p.send("GET", "/api/v2/records?after=0", nil).is(422)
	p.send("GET", "/api/v2/records/older", nil).is(422)
	p.send("GET", "/api/v2/transfers", nil).is(422)
	for _, pattern := range w.app.Patterns() {
		if strings.Contains(pattern, "/v2/") && strings.Contains(pattern, "{") {
			t.Error(pattern)
		}
	}
}
