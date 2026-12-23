package app_test

import (
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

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
	a.typesPassword()
	a.send("POST", "/api/v2/transfers", object{"id": code, "box": wrap()}, aKey.header()).is(201)

	if records, _ := b.all("0"); len(records) != 0 {
		t.Fatal("B sees A's records")
	}
	b.send("POST", "/api/v2/records/older", object{"id": id}).is(404, "RECORD_NOT_FOUND")
	b.send("POST", "/api/v2/transfers/collect", object{"id": code}).is(404, "TRANSFER_NOT_FOUND")
	b.send("POST", "/api/v2/transfers/done", object{"id": code}).is(200)
	a.send("POST", "/api/v2/transfers/collect", object{"id": code}).is(200) // B's confirm did nothing to it

	// The same id is a record of B's own, with a revision of its own.
	if r := b.save(bKey, change(id, 1, bKey, box(4096))).saved(); r != 1 {
		t.Fatal("B's record got A's counter", r)
	}
	// A's key in B's session, and the other way round.
	b.save(aKey, change(newID(), 0, aKey, box(4096))).is(403, "WRITE_TOKEN_WRONG")
	a.save(bKey, change(newID(), 0, bKey, box(4096))).is(403, "WRITE_TOKEN_WRONG")
	b.send("POST", "/api/v2/vault/removal", nil, aKey.header()).is(403, "WRITE_TOKEN_WRONG")
	w.send("DELETE", "/api/v2/vault/removal", nil, header{"Vault-Id": aVault, "Vault-Write-Token": bKey.token}).is(403, "WRITE_TOKEN_WRONG")
	w.send("GET", "/api/v2/vault/removal", nil, header{"Vault-Id": platform.NewUUID(), "Vault-Write-Token": bKey.token}).is(403, "WRITE_TOKEN_WRONG")
	// B can't take A's vault id for a vault of their own.
	b.typesPassword()
	b.send("POST", "/api/v2/vault/removal", nil, bKey.header()).is(200)
	b.send("PUT", "/api/v2/vault", setup(aVault, bKey)).is(409, "VAULT_EXISTS")

	if records, _ := a.all("0"); len(records) != 1 {
		t.Fatal("A lost something")
	}
}

func TestEveryRequestNeedsASession(t *testing.T) {
	w := start(t)
	for _, r := range [][2]string{{"GET", "/vault"}, {"PUT", "/vault"}, {"POST", "/vault/removal"}, {"GET", "/records"}, {"POST", "/records"},
		{"PUT", "/now"}, {"POST", "/next"}, {"POST", "/next/records"}, {"POST", "/next/take"}, {"POST", "/confirm"},
		{"POST", "/records/older"}, {"POST", "/transfers"}, {"POST", "/transfers/collect"}, {"POST", "/transfers/done"}} {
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
	if p.send("GET", "/api/v2/vault", nil).is(404, "VAULT_NOT_FOUND").facts()["lastRemovalAt"] != nil {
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
	e := p.send("GET", "/api/v2/vault", nil).is(404).facts()
	if e["lastRemovalAt"] != nil || e["generation"] == before {
		t.Fatal(e)
	}
	again := setup(id, k)
	again["keyNumber"], again["previousWrap"] = 3, wrap() // its key had been changed since
	p.send("PUT", "/api/v2/vault", again).is(201)

	// Removed on purpose.
	p.typesPassword()
	p.send("POST", "/api/v2/vault/removal", nil, k.header()).is(200)
	if p.send("GET", "/api/v2/vault", nil).is(404).facts()["lastRemovalAt"] == nil {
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
		"vaultId": {nil, "x", 5, ""}, "keyNumber": {nil, 0, -1, "1", 1.5, 99999999999},
		"recoveryWrap": {nil, "", "*", base64.StdEncoding.EncodeToString(random(257)), strings.TrimRight(wrap(), "=") + "!"},
		"previousWrap": {"", 7, "%"}, "writeTokenHash": {nil, "", base64.StdEncoding.EncodeToString(random(31))},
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
	p, _, k := w.withVault()
	one := change(newID(), 0, k, box(4096))
	newCode := nextBody(newID(), k, nil)
	for name, h := range map[string]header{
		"WRITE_TOKEN_REQUIRED": {}, "WRITE_TOKEN_WRONG": newKey(1).header(),
	} {
		p.send("POST", "/api/v2/records", object{"changes": []object{one}}, h).is(403, name)
		p.send("POST", "/api/v2/next", newCode, h).is(403, name)
		p.send("POST", "/api/v2/next/records", object{"next": newID(), "changes": []object{ready(newID(), box(4096))}}, h).is(403, name)
		p.send("POST", "/api/v2/next/take", object{"next": newID()}, h).is(403, name)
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
	if many[0]["id"] != x || many[0]["revision"] != 4.0 || many[1]["status"] != "conflict" || many[2]["id"] != y || many[2]["revision"] != 4.0 {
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
		"keyNumber": {nil, 0, "1"},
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

	// Three times the space in a day, then it's enough until tomorrow. The count is only in memory.
	base, last := 3, 0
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
	if last >= 40 || last < 3 {
		t.Fatal("the daily limit came after", last)
	}
	p.putNow(k, nil, box(4096)).is(429, "RATE_LIMITED")
	other, _, otherKey := w.withVault() // nobody else notices
	other.putNow(otherKey, nil, box(4096)).tag()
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
				if r["revision"].(float64) < last {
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
}

func TestReadingInPages(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	empty := p.send("GET", "/api/v2/records", nil).is(200).data()
	if now, there := empty["now"]; empty["cursor"] != "0" || empty["more"] != false || len(empty["records"].([]any)) != 0 || empty["vaultId"] != vault || empty["keyNumber"] != 1.0 || now != nil || !there {
		t.Fatal(empty)
	}
	p.putNow(k, nil, box(16384)).tag()
	sizes := []int{4096, 65536, 65536, 16384, 4096, 65536}
	want := map[string]int{}
	for save := range 6 {
		batch := []object{}
		for _, size := range sizes {
			id := newID()
			want[id] = save + 1
			batch = append(batch, change(id, 0, k, box(size)))
		}
		a := p.save(k, batch...)
		if a.saved(); a.data()["revision"] != float64(save+1) {
			t.Fatal("one request must be one revision", a.data()["revision"])
		}
	}
	first := p.send("GET", "/api/v2/records", nil, header{"Vault-After": "0"}).is(200).data()
	if _, there := first["now"]; first["more"] != true || there {
		t.Fatal("1.3 MB must take two pages, and Now comes with the last")
	}
	if n := len(first["records"].([]any)); n != 4*len(sizes) {
		t.Fatal("a page holds", n, "records")
	}
	list, cursor := p.all("0")
	if len(list) != len(want) || cursor != "6" {
		t.Fatal(len(list), cursor)
	}
	for _, r := range list {
		if want[r["id"].(string)] != int(r["revision"].(float64)) {
			t.Fatal("wrong revision")
		}
	}
	p.send("GET", "/api/v2/records", nil, header{"Vault-After": "9999"}).is(409, "CURSOR_AHEAD")
	for _, bad := range []string{"-1", "x", "1.5", strings.Repeat("9", 19)} {
		p.send("GET", "/api/v2/records", nil, header{"Vault-After": bad}).is(422, "VALIDATION_ERROR")
		p.send("GET", "/api/v2/records", nil, header{"Vault-Now": bad}).is(422, "VALIDATION_ERROR")
		p.send("GET", "/api/v2/records?after="+bad, nil).is(422, "VALIDATION_ERROR")
	}
	p.send("GET", "/api/v2/records?after=1", nil).is(422, "VALIDATION_ERROR") // the hosting company logs addresses
}

// The biggest request there can be is one revision, and comes back in one page.
func TestAPageHoldsAWholeRevision(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	for range 3 {
		batch := []object{}
		for range 250 {
			batch = append(batch, change(newID(), 0, k, box(4096)))
		}
		p.save(k, batch...).saved()
	}
	cursor, pages := "0", 0
	for more := true; more; pages++ {
		d := p.send("GET", "/api/v2/records", nil, header{"Vault-After": cursor}).is(200).data()
		if n := len(d["records"].([]any)); n != 250 {
			t.Fatal(n, "records in a page")
		}
		cursor, more = d["cursor"].(string), d["more"].(bool)
	}
	if pages != 3 || cursor != "3" {
		t.Fatal(pages, cursor)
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

func TestTransfer(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	id, locked := newID(), wrap()
	p.typesPassword()
	p.send("POST", "/api/v2/transfers", object{"id": id, "box": locked}, k.header()).is(201)
	p.send("POST", "/api/v2/transfers", object{"id": id, "box": wrap()}, k.header()).is(409, "TRANSFER_EXISTS")
	for range 2 { // a lost answer doesn't lose the key
		if p.send("POST", "/api/v2/transfers/collect", object{"id": id}).is(200).data()["box"] != locked {
			t.Fatal("another box came back")
		}
	}
	p.send("POST", "/api/v2/transfers/done", object{"id": id}).is(200)
	p.send("POST", "/api/v2/transfers/collect", object{"id": id}).is(404, "TRANSFER_NOT_FOUND")
	p.send("POST", "/api/v2/transfers/done", object{"id": id}).is(200)

	// Ten minutes.
	p.send("POST", "/api/v2/transfers", object{"id": id, "box": locked}, k.header()).is(201)
	w.sql(`UPDATE vault.transfer SET expires_at = expires_at - interval '10 minutes 1 second'`)
	p.send("POST", "/api/v2/transfers/collect", object{"id": id}).is(404)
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
	p.send("POST", "/api/v2/transfers/collect", object{"id": ids[0]}).is(404)
	p.send("POST", "/api/v2/transfers/collect", object{"id": ids[1]}).is(200)
	for _, bad := range []object{{"id": id}, {"box": locked}, {"id": "x", "box": locked}, {"id": newID(), "box": ""}, {"id": newID(), "box": box(4096)}, {"id": newID(), "box": locked, "x": 1}} {
		p.send("POST", "/api/v2/transfers", bad, k.header()).is(422)
	}
	w.person().send("POST", "/api/v2/transfers", object{"id": id, "box": locked}, k.header()).is(404, "VAULT_NOT_FOUND")
}

func TestWrongTransferCodes(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	id := newID()
	p.typesPassword()
	p.send("POST", "/api/v2/transfers", object{"id": id, "box": wrap()}, k.header()).is(201)
	for range 15 { // right ones don't count
		p.send("POST", "/api/v2/transfers/collect", object{"id": id}).is(200)
	}
	var refused atomic.Int32
	together(30, func(int) {
		if p.send("POST", "/api/v2/transfers/collect", object{"id": newID()}).status == 429 {
			refused.Add(1)
		}
	})
	if refused.Load() != 20 {
		t.Fatal(30-refused.Load(), "wrong codes could be tried")
	}
	p.send("POST", "/api/v2/transfers/collect", object{"id": id}).is(429, "RATE_LIMITED")
}
