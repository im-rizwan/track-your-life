package app_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"muhasabah/server/internal/backup"
	"muhasabah/server/internal/mail"
	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// A new key or a new code, whole or not at all. And the older copies, with the lines that they belong to.

// theLine is the highest line that the server's date allows today.
func theLine() int { return int(time.Now().Unix()/86400) / 28 }

func TestNewKey(t *testing.T) {
	w := start(t)
	p, vault, old := w.withVault()
	a, b := newID(), newID()
	p.save(old, change(a, 0, old, box(4096)), change(b, 0, old, box(4096))).results()
	p.save(old, change(a, 1, old, box(4096))).saved()
	p.putNow(old, nil, box(4096)).tag()
	p.typesPassword()
	p.send("POST", "/api/v2/transfers", object{"id": newID(), "box": wrap()}, old.header()).is(201)
	before := p.send("GET", "/api/v2/records", nil).is(200).raw

	next, id := newKey(2), newID()
	put := nextBody(id, next, wrap())
	p.send("POST", "/api/v2/next", put, next.header()).is(403, "WRITE_TOKEN_WRONG")
	p.send("POST", "/api/v2/next", nextBody(newID(), key{2, old.token}, wrap()), old.header()).is(422) // the same token
	p.send("POST", "/api/v2/next", nextBody(newID(), key{1, newKey(1).token}, nil), old.header()).is(422)
	p.fill(old, id, ready(newID(), box(4096))).is(404, "NEXT_NOT_FOUND")
	p.send("POST", "/api/v2/next", put, old.header()).is(200)
	p.send("POST", "/api/v2/next", put, old.header()).is(200) // the answer was lost
	other := nextBody(id, next, wrap())
	p.send("POST", "/api/v2/next", other, old.header()).is(422) // the same id with other keys

	a2, b2 := newID(), newID() // a new key gives new ids
	if n := p.fill(old, id, ready(a2, box(4096))).is(200).data()["there"]; n != 1.0 {
		t.Fatal(n)
	}
	last, other2 := box(16384), box(4096)
	if n := p.fill(old, id, ready(a2, last), ready(b2, other2)).is(200).data()["there"]; n != 2.0 {
		t.Fatal("one that is there is replaced", n)
	}
	// Until the last step nothing has changed for anybody.
	if p.send("GET", "/api/v2/records", nil).is(200).raw != before {
		t.Fatal("something of the new key can be seen")
	}
	if d := p.send("GET", "/api/v2/vault", nil).is(200).data(); d["keyNumber"] != 1.0 || d["version"] != 1.0 {
		t.Fatal(d)
	}
	if one[int](w, `SELECT count(*) FROM mail.outbox`) != 0 {
		t.Fatal("a notice before anything happened")
	}

	// The last step needs no password: it was given for all of this.
	w.sql(`UPDATE accounts.session SET password_until = NULL`)
	now := box(4096)
	take := p.take(id, now, ready(a2, last), ready(b2, other2))
	refused := func(status int, code string, change object) *answer {
		t.Helper()
		body := object{}
		for k, v := range take {
			body[k] = v
		}
		for k, v := range change {
			if body[k] = v; v == "left out" {
				delete(body, k)
			}
		}
		return p.send("POST", "/api/v2/next/take", body, old.header()).is(status, code)
	}
	refused(404, "NEXT_NOT_FOUND", object{"next": newID()})
	refused(409, "RECORDS_CHANGED", object{"after": "1"})
	refused(409, "RECORDS_CHANGED", object{"nowTag": nil})
	refused(409, "RECORDS_CHANGED", object{"nowTag": newID()})
	if e := refused(409, "NEXT_CHANGED", object{"records": 3}).facts(); e["there"] != 2.0 {
		t.Fatal(e)
	}
	for field, values := range map[string][]any{"next": {nil, "x", 5}, "records": {nil, -1, "2", "left out"}, "leaving": {nil, -1, "left out"}, "check": {nil, "x", box(33), "left out"},
		"after": {nil, 2, "x", "left out"}, "nowTag": {"x", 1}, "now": {"x", box(5000)}, "keyNumber": {2}} {
		for _, v := range values {
			refused(422, "VALIDATION_ERROR", object{field: v})
		}
	}
	p.send("POST", "/api/v2/next/take", object{"next": id}, old.header()).is(422) // as if it were only a code
	d := p.send("POST", "/api/v2/next/take", take, old.header()).is(200).data()
	if d["keyNumber"] != 2.0 || d["version"] != 2.0 || d["vaultId"] != vault || d["previousWrap"] != put["previousWrap"] || d["recoveryWrap"] != put["recoveryWrap"] {
		t.Fatal(d)
	}
	// Its answer was lost: the same again, though the token is an old one by now.
	if again := p.send("POST", "/api/v2/next/take", take, old.header()).is(200).data(); again["version"] != 2.0 {
		t.Fatal(again)
	}
	p.typesPassword()
	p.send("POST", "/api/v2/next", nextBody(id, newKey(3), wrap()), next.header()).is(422) // that id is used up

	page := p.send("GET", "/api/v2/records", nil).is(200).data()
	list := page["records"].([]any)
	if len(list) != 2 || page["cursor"] != "1000" || page["now"].(object)["box"] != now || page["now"].(object)["keyNumber"] != 2.0 {
		t.Fatal(len(list), page["cursor"])
	}
	for _, x := range list {
		if x := x.(object); x["keyNumber"] != 2.0 || x["revision"] != 1000.0 || x["id"] == a2 && x["box"] != last {
			t.Fatal(x["id"], x["revision"])
		}
	}
	for _, table := range []string{"older", "now_older", "transfer", "next", "next_record"} {
		if n := one[int](w, `SELECT count(*) FROM vault.`+table); n != 0 {
			t.Error(n, "are left in", table)
		}
	}
	w.sendMail()
	if l := w.mail.to(p.email); len(l) != 1 || !strings.Contains(l[0].Subject, "new recovery code") {
		t.Fatal("no notice about the new key")
	}
	// The old token is refused now, and says why. So is another number, with the new token.
	p.save(old, change(newID(), 0, old, box(4096))).is(403, "KEY_REPLACED")
	p.putNow(old, nil, box(4096)).is(403, "KEY_REPLACED")
	if e := p.save(next, change(newID(), 0, old, box(4096))).is(409, "KEY_CHANGED").facts(); e["keyNumber"] != 2.0 {
		t.Fatal(e)
	}
	p.putNow(key{3, next.token}, nil, box(4096)).is(409, "KEY_CHANGED")
	p.send("POST", "/api/v2/next", nextBody(newID(), newKey(1), nil), next.header()).is(409, "KEY_CHANGED") // never backwards
	if r := p.save(next, change(a2, 1000, next, box(4096))).saved(); r != 1001 {
		t.Fatal(r)
	}
}

// Fewer records than before is a mistake in the app, unless the person agreed to go on without some.
func TestANewKeyLosesNothing(t *testing.T) {
	w := start(t)
	p, _, old := w.withVault()
	p.save(old, change(newID(), 0, old, box(4096)), change(newID(), 0, old, box(4096)), change(newID(), 0, old, box(4096))).results()
	next, id := newKey(5), newID()
	p.typesPassword()
	p.send("POST", "/api/v2/next", nextBody(id, next, wrap()), old.header()).is(200)
	take := p.take(id, nil)
	if e := p.send("POST", "/api/v2/next/take", take, old.header()).is(409, "RECORDS_MISSING").facts(); e["present"] != 3.0 || e["there"] != 0.0 {
		t.Fatal(e)
	}
	good := newID()
	kept := box(4096)
	p.fill(old, id, ready(good, kept)).is(200)
	take["records"], take["check"], take["leaving"] = 1, readyCheck(ready(good, kept)), 1
	p.send("POST", "/api/v2/next/take", take, old.header()).is(409, "RECORDS_MISSING")
	if n := one[int](w, `SELECT count(*) FROM vault.record`); n != 3 {
		t.Fatal("a refused step changed something")
	}
	// Another device saves something in between.
	late := newID()
	p.save(old, change(late, 0, old, box(4096))).saved()
	take["leaving"] = 3
	p.send("POST", "/api/v2/next/take", take, old.header()).is(409, "RECORDS_CHANGED")
	p.putNow(old, nil, box(4096)).tag()
	p.send("POST", "/api/v2/next/take", take, old.header()).is(409, "RECORDS_CHANGED")
	take = p.take(id, nil, ready(good, kept))
	take["leaving"] = 3
	p.send("POST", "/api/v2/next/take", take, old.header()).is(200)
	if list, _ := p.all("0"); len(list) != 1 || list[0]["id"] != good || list[0]["keyNumber"] != 5.0 {
		t.Fatal(len(list))
	}
}

func TestTwoChangesAtOnce(t *testing.T) {
	w := start(t)
	p, _, old := w.withVault()
	p.save(old, change(newID(), 0, old, box(4096))).saved()
	p.typesPassword()
	begin := func(k key, previous any) string {
		id := newID()
		p.send("POST", "/api/v2/next", nextBody(id, k, previous), old.header()).is(200)
		return id
	}
	// Another change takes the first one's place, with what was ready for it.
	first := begin(newKey(2), wrap())
	p.fill(old, first, ready(newID(), box(4096))).is(200)
	second := begin(newKey(2), wrap())
	p.fill(old, first, ready(newID(), box(4096))).is(404, "NEXT_NOT_FOUND")
	p.send("POST", "/api/v2/next/take", p.take(first, nil), old.header()).is(404, "NEXT_NOT_FOUND")
	only := ready(newID(), box(4096))
	if n := p.fill(old, second, only).is(200).data()["there"]; n != 1.0 {
		t.Fatal(n)
	}
	// Two devices finish at the same moment, while a third saves: the step happens once, and a box that was
	// saved is either refused later or seen before.
	take := p.take(second, nil, only)
	var done atomic.Int32
	var late *answer
	together(7, func(i int) {
		if i == 0 {
			late = p.save(old, change(newID(), 0, old, box(4096)))
		} else if p.send("POST", "/api/v2/next/take", take, old.header()).status == 200 {
			done.Add(1)
		}
	})
	versions, records := one[int](w, `SELECT version FROM vault.vault`), one[int](w, `SELECT count(*) FROM vault.record`)
	if late.status == 200 && (done.Load() != 0 || versions != 1 || records != 2) || late.status == 403 && (done.Load() != 6 || versions != 2 || records != 1) || late.status != 200 && late.status != 403 {
		t.Fatal(late.status, done.Load(), versions, records)
	}
	// It takes too long.
	p.signIn()
	p.typesPassword()
	x, _, k := w.withVault()
	x.typesPassword()
	id := newID()
	x.send("POST", "/api/v2/next", nextBody(id, newKey(2), wrap()), k.header()).is(200)
	w.sql(`UPDATE vault.next SET begun = begun - 7`)
	x.fill(k, id, only).is(200)
	w.sql(`UPDATE vault.next SET begun = begun - 1`)
	x.fill(k, id, ready(newID(), box(4096))).is(404, "NEXT_NOT_FOUND")
	x.send("POST", "/api/v2/next/take", x.take(id, nil, only), k.header()).is(404, "NEXT_NOT_FOUND")
	w.runJobs()
	if one[int](w, `SELECT count(*) FROM vault.next_record WHERE user_id = $1`, x.id) != 0 {
		t.Fatal("the job left it")
	}
	// Erasing the vault takes along what is getting ready and what was set aside.
	x.send("POST", "/api/v2/next", nextBody(id, newKey(2), wrap()), k.header()).is(200)
	x.fill(k, id, only).is(200)
	x.send("POST", "/api/v2/next/take", x.take(id, nil, only), k.header()).is(200)
	if one[int](w, `SELECT count(*) FROM vault.aside WHERE user_id = $1`, x.id) != 1 {
		t.Fatal("nothing was set aside")
	}
	x.w.sql(`DELETE FROM vault.hold`)
	x.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.sendMail()
	x.w.week()
	x.w.runJobs()
	for _, table := range []string{"vault", "record", "next", "next_record", "aside", "aside_record"} {
		if one[int](w, `SELECT count(*) FROM vault.`+table+` WHERE user_id = $1`, x.id) != 0 {
			t.Error("something is left in", table)
		}
	}
}

func TestNewRecoveryCode(t *testing.T) {
	w := start(t)
	p, _, old := w.withVault()
	k := newKey(2)
	first, taken := p.changeKey(old, k, wrap(), box(4096), ready(newID(), box(4096)))
	taken.is(200)
	before, _ := p.all("0")
	id := newID()
	p.send("POST", "/api/v2/next", nextBody(id, k, nil), k.header()).is(200)
	p.fill(k, id, ready(newID(), box(4096))).is(422)
	p.send("POST", "/api/v2/next/take", p.take(id, nil), k.header()).is(422)
	code := nextBody(newID(), k, nil)
	p.send("POST", "/api/v2/next", code, k.header()).is(200)
	p.send("POST", "/api/v2/next/take", object{"next": id}, k.header()).is(404, "NEXT_NOT_FOUND")
	for range 2 { // the second is after a lost answer. It must not say that the new code isn't used
		d := p.send("POST", "/api/v2/next/take", object{"next": code["id"]}, k.header()).is(200).data()
		if d["recoveryWrap"] != code["recoveryWrap"] || d["version"] != 3.0 || d["keyNumber"] != 2.0 || d["previousWrap"] != first["previousWrap"] {
			t.Fatal("only the code may change", d)
		}
	}
	after, _ := p.all("0")
	if fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatal("a new code touched the records")
	}
	if one[int](w, `SELECT count(*) FROM vault.aside`) != 1 {
		t.Fatal("a new code sets nothing aside")
	}
}

func TestSigningOutTheOthers(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	lost := *p
	lost.signIn()
	stranger := w.person()
	begin := nextBody(newID(), newKey(2), wrap())
	delete(begin, "signOutOthers")
	p.typesPassword()
	p.send("POST", "/api/v2/next", begin, k.header()).is(422)
	begin["signOutOthers"] = true
	lost.send("POST", "/api/v2/next", begin, k.header()).is(403, "CONFIRM_PASSWORD")
	p.send("GET", "/api/v2/vault", nil).is(200)
	p.send("POST", "/api/v2/next", begin, k.header()).is(200)
	lost.save(k, change(newID(), 0, k, box(4096))).is(401)
	p.send("GET", "/api/v2/vault", nil).is(200)
	stranger.send("GET", "/api/v2/vault", nil).is(404)
}

// An account that is full must still be able to get a new key. Its records take several pages, and none
// is over 1 MB.
func TestNewKeyForAFullAccount(t *testing.T) {
	const most = 5 << 20
	w := start(t, func(c *platform.Config) { c.VaultMaxBytes = most })
	p, _, old := w.withVault()
	fill := func(save func([]string)) {
		for left := most; left > 0; {
			sizes := []string{}
			for part := 0; part < 900<<10 && left > 0; {
				size := []int{4096, 16384, 65536}[len(sizes)%3]
				if size > left {
					size = 4096
				}
				part, left = part+size, left-size
				sizes = append(sizes, box(size))
			}
			save(sizes)
		}
	}
	records := 0
	fill(func(boxes []string) {
		list := []object{}
		for _, b := range boxes {
			list = append(list, change(newID(), 0, old, b))
		}
		records += len(list)
		p.save(old, list...).saved()
	})
	next, id := newKey(2), newID()
	p.typesPassword()
	p.send("POST", "/api/v2/next", nextBody(id, next, wrap()), old.header()).is(200)
	all := []object{}
	fill(func(boxes []string) {
		list := []object{}
		for _, b := range boxes {
			list = append(list, ready(newID(), b))
		}
		all = append(all, list...)
		p.fill(old, id, list...).is(200)
	})
	p.fill(old, id, ready(newID(), box(4096))).is(409, "VAULT_FULL")
	p.send("POST", "/api/v2/next/take", p.take(id, box(65536), all...), old.header()).is(200)
	pages, cursor, there := 0, "0", 0
	for more := true; more; pages++ {
		d := p.send("GET", "/api/v2/records", nil, header{"Vault-After": cursor}).is(200).data()
		size := 0
		for _, x := range d["records"].([]any) {
			size += len(x.(object)["box"].(string)) * 3 / 4
			there++
		}
		if size > 1<<20+4 {
			t.Fatal(size, "bytes in a page")
		}
		cursor, more = d["cursor"].(string), d["more"].(bool)
	}
	if there != records || pages < 5 || pages > 7 {
		t.Fatal(there, "of", records, "in", pages, "pages")
	}
	if r := p.save(next, change(newID(), 0, next, box(4096))).results()[0]; r["status"] != "full" {
		t.Fatal(r)
	}
	// The next save goes on after the last page.
	list, _ := p.all("0")
	if r := p.save(next, change(list[0]["id"].(string), list[0]["revision"], next, box(4096))).saved(); fmt.Sprint(r-1) != cursor {
		t.Fatal(r, cursor)
	}
}

func (w *world) direct() *pgx.Conn {
	w.t.Helper()
	db, err := pgx.Connect(context.Background(), databaseURL(w.name))
	must(w.t, err)
	w.t.Cleanup(func() { db.Close(context.Background()) })
	return db
}

func (w *world) aside() string {
	return one[string](w, `SELECT coalesce(string_agg(key_number::text, ' ' ORDER BY since, key_number), '') FROM vault.aside`)
}

// Set aside for 7 days, given to nobody, at most two, and put back only by hand.
func TestSetAside(t *testing.T) {
	w := start(t)
	ctx, db := context.Background(), w.direct()
	p, _, k1 := w.withVault()
	lost, lostNow := box(4096), box(16384)
	p.save(k1, change(newID(), 0, k1, lost), change(newID(), 0, k1, box(4096))).results()
	p.putNow(k1, nil, lostNow).tag()
	k := []key{k1, k1, newKey(2), newKey(3), newKey(4)}
	for n := 2; n <= 4; n++ {
		_, a := p.changeKey(k[n-1], k[n], wrap(), box(4096), ready(newID(), box(4096)), ready(newID(), box(4096)))
		a.is(200)
	}
	// The first stays, and the newest took the place of the one before it.
	if got := w.aside(); got != "1 3" {
		t.Fatal(got)
	}
	// Nobody is given it, whatever they show.
	for _, k := range k {
		for _, path := range []string{"/api/v2/vault", "/api/v2/records"} {
			if strings.Contains(p.send("GET", path, nil, k.header()).raw, lost) {
				t.Fatal(path, "gives it out")
			}
		}
	}
	list, err := backup.ListAside(ctx, db, strings.ToUpper(p.email))
	must(t, err)
	if len(list) != 2 || list[0].Key != 1 || list[0].Records != 2 || list[1].Key != 3 {
		t.Fatal(list)
	}
	for _, wrong := range []struct {
		email string
		key   int
	}{{"nobody@example.com", 1}, {w.person().email, 1}, {p.email, 2}, {p.email, 4}} {
		if _, err := backup.PutBack(ctx, db, wrong.email, wrong.key); err == nil {
			t.Error("put back what isn't there")
		}
	}
	// The newest comes back beside the present ones: the present key leads to it.
	note, err := backup.PutBack(ctx, db, strings.ToUpper(p.email), 3)
	must(t, err)
	there, _ := p.all("0")
	numbers := []any{}
	for _, x := range there {
		numbers = append(numbers, x["keyNumber"])
	}
	if len(there) != 4 || !slices.Equal(numbers, []any{4.0, 4.0, 3.0, 3.0}) || !strings.Contains(note, "present code") {
		t.Fatal(numbers, note)
	}
	p.save(k[4], change(newID(), 0, k[4], box(4096))).saved()

	// The first one: no key that the present one leads to. It has to take the present one's place, and its old
	// code counts again. So somebody with an old code or a lost phone may be behind it, and it waits.
	putBack := func() string {
		t.Helper()
		note, err := backup.PutBack(ctx, db, p.email, 1)
		must(t, err)
		return note
	}
	if note := putBack(); !strings.Contains(note, "14 days") {
		t.Fatal(note)
	}
	if _, err := backup.PutBack(ctx, db, p.email, 1); err == nil {
		t.Fatal("asked for twice")
	}
	w.runJobs() // this wakes the one who sends
	for range 50 {
		if w.sendMail(); one[int](w, `SELECT count(*) FROM mail.outbox`) == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if l := w.mail.to(p.email); !slices.ContainsFunc(l, func(l mail.Letter) bool { return strings.Contains(l.Subject, "earlier history will come back") }) {
		t.Fatal("no warning")
	}
	byKey := byKeyHeader(one[string](w, `SELECT vault_id::text FROM vault.vault WHERE user_id = $1`, p.id), k[4])
	if d := w.send("GET", "/api/v2/vault/removal", nil, byKey).is(200).data(); d["kind"] != "put_back" || d["removalDue"] == nil {
		t.Fatal(d)
	}
	// Any device with the present key stops it, and then it can't be asked for again right away.
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(byKey["Vault-Id"], k[1])).is(403)
	w.send("DELETE", "/api/v2/vault/removal", nil, byKey).is(200)
	if _, err := backup.PutBack(ctx, db, p.email, 1); err == nil {
		t.Fatal("asked for again at once")
	}
	w.sql(`DELETE FROM vault.hold`)
	putBack()
	// While it waits, the first one stays, however long that takes and whatever happens.
	w.sendMail()
	w.sql(`UPDATE vault.aside SET since = since - 12`)
	w.runJobs()
	_, a := p.changeKey(k[4], newKey(6), wrap(), nil, ready(newID(), box(4096)), ready(newID(), box(4096)), ready(newID(), box(4096)))
	if a.is(200); w.aside() != "1 4" {
		t.Fatal(w.aside())
	}
	w.runJobs()
	if d := p.send("GET", "/api/v2/vault", nil).is(200).data(); d["keyNumber"] != 6.0 {
		t.Fatal("it didn't wait")
	}
	w.sql(`UPDATE vault.removal SET due_at = due_at - interval '15 days', notified_at = notified_at - interval '15 days'`)
	w.runJobs()
	p.send("GET", "/api/v2/vault", nil).is(401) // everyone has to sign in again
	p.signIn()
	d := p.send("GET", "/api/v2/records", nil).is(200).data()
	there, _ = p.all("0")
	if len(there) != 2 || there[0]["keyNumber"] != 1.0 || d["keyNumber"] != 1.0 || d["now"].(object)["box"] != lostNow {
		t.Fatal(len(there))
	}
	if there[0]["box"] != lost && there[1]["box"] != lost {
		t.Fatal("it isn't what was there")
	}
	p.save(k1, change(newID(), 0, k1, box(4096))).saved()
	if w.aside() != "4 6" {
		t.Fatal("the present one wasn't set aside in turn: ", w.aside())
	}
	if n := one[int](w, `SELECT count(*) FROM vault.removal`); n != 0 {
		t.Fatal("it still waits")
	}
	// 7 days.
	w.sql(`UPDATE vault.aside SET since = (now() AT TIME ZONE 'UTC')::date - 7`)
	if w.runJobs(); w.aside() != "4 6" {
		t.Fatal("went too early")
	}
	w.sql(`UPDATE vault.aside SET since = since - 1`)
	w.runJobs()
	if one[int](w, `SELECT count(*) FROM vault.aside_record`) != 0 {
		t.Fatal("still there after 7 days")
	}
}

// What a stranger or a broken app does first must not push out what was there before it.
func TestTheFirstOneSetAsideStays(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	next := func(n int) {
		t.Helper()
		w.sql(`DELETE FROM platform.rate_limit`)
		to := newKey(n)
		_, a := p.changeKey(k, to, wrap(), nil)
		a.is(200)
		k = to
	}
	for n := 2; n <= 6; n++ {
		if next(n); one[int](w, `SELECT min(key_number) FROM vault.aside`) != 1 || one[int](w, `SELECT count(*) FROM vault.aside`) > 2 {
			t.Fatal(n, w.aside())
		}
	}
	// The first is too old after 7 days, and then the newest of those becomes the first.
	w.sql(`UPDATE vault.aside SET since = since - 8 WHERE key_number = 1`)
	if next(7); w.aside() != "5 6" {
		t.Fatal(w.aside())
	}
}

// Six new keys a day are enough for anybody, and six of what sends a warning and then waits.
func TestSixWarningsADay(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	for n := 2; n <= 7; n++ {
		to := newKey(n)
		_, a := p.changeKey(k, to, wrap(), nil)
		a.is(200)
		k = to
	}
	p.typesPassword()
	p.send("POST", "/api/v2/next", nextBody(newID(), newKey(8), wrap()), k.header()).is(429)
	for range 6 {
		p.send("POST", "/api/v2/vault/removal", nil).is(202)
		w.sql(`DELETE FROM vault.removal`)
	}
	p.send("POST", "/api/v2/vault/removal", nil).is(429)
	// Stopping something is never refused.
	w.sql(`INSERT INTO vault.removal (user_id, kind, due_at) VALUES ($1, 'vault', now() + interval '14 days')`, p.id)
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(200)
	if one[int](w, `SELECT count(*) FROM vault.removal`) != 0 {
		t.Fatal("it wasn't stopped")
	}
}

// The number of boxes can be right and one of them wrong: a slow request came in after a newer one.
func TestTheCheckOfANewKey(t *testing.T) {
	w := start(t)
	var given struct {
		NextCheck struct {
			Boxes []struct {
				ID   string
				Fill byte // what follows the first byte, 1
			}
			Check, OfNone string
		}
	}
	text, err := os.ReadFile("testdata/format-test-values.json")
	must(t, err)
	must(t, json.Unmarshal(text, &given))
	list := []object{}
	for _, r := range given.NextCheck.Boxes {
		list = append(list, ready(r.ID, base64.StdEncoding.EncodeToString(append([]byte{1}, bytes.Repeat([]byte{r.Fill}, 4095)...))))
	}
	if len(list) == 0 || readyCheck(list...) != given.NextCheck.Check || readyCheck() != given.NextCheck.OfNone {
		t.Fatal("not the check of FORMAT.md")
	}
	// The server's own way to work it out gives the same.
	p, _, k := w.withVault()
	id := newID()
	begin := nextBody(id, newKey(2), wrap())
	p.typesPassword()
	p.send("POST", "/api/v2/next", begin, k.header()).is(200)
	for _, r := range list {
		raw, _ := base64.StdEncoding.DecodeString(r["box"].(string))
		name, _ := base64.RawURLEncoding.DecodeString(r["id"].(string))
		w.sql(`INSERT INTO vault.next_record (user_id, id, box) VALUES ($1, $2, $3)`, p.id, name, raw)
	}
	// The same id with another wish is another change. It isn't quietly forgotten.
	other := maps.Clone(begin)
	other["signOutOthers"] = true
	p.send("POST", "/api/v2/next", other, k.header()).is(422)

	newer, late := ready(newID(), box(4096)), ready("", box(4096))
	late["id"] = newer["id"]
	p.fill(k, id, newer).is(200)
	p.fill(k, id, late).is(200) // it was sent first and comes in last
	all := append(list, newer)
	p.send("POST", "/api/v2/next/take", p.take(id, nil, all...), k.header()).is(409, "NEXT_CHANGED")
	if n := p.send("GET", "/api/v2/vault", nil).is(200).data()["keyNumber"]; n != 1.0 {
		t.Fatal("the late box was taken")
	}
	p.fill(k, id, newer).is(200)
	ahead := p.take(id, nil, all...)
	ahead["after"] = "1"
	p.send("POST", "/api/v2/next/take", ahead, k.header()).is(409, "CURSOR_AHEAD")
	p.send("POST", "/api/v2/next/take", p.take(id, nil, all...), k.header()).is(200)
}

// Until the next copy, a restore would bring back what was locked with the key before. So one is wanted soon.
func TestACopyIsWanted(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	wanted := func() bool { return one[bool](w, `SELECT copy_wanted_at IS NOT NULL FROM platform.meta`) }
	p.typesPassword()
	code := nextBody(newID(), k, nil)
	p.send("POST", "/api/v2/next", code, k.header()).is(200)
	p.send("POST", "/api/v2/next/take", object{"next": code["id"]}, k.header()).is(200)
	if wanted() {
		t.Fatal("a new code needs no copy")
	}
	_, a := p.changeKey(k, newKey(2), wrap(), nil)
	if a.is(200); !wanted() {
		t.Fatal("no copy is wanted")
	}
	if w.copy("not a key", io.Discard) == nil {
		t.Fatal("copied without a key")
	}
}

// In its first week an account gets less room, and nobody new gets in when the database is nearly full.
func TestRoomForNewPeople(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.VaultMaxBytes, c.VaultNewBytes = 64<<10, 8<<10 })
	p, _, k := w.withVault()
	for i, want := range []string{"saved", "saved", "full"} {
		if got := p.save(k, change(newID(), 0, k, box(4096))).results()[0]["status"]; got != want {
			t.Fatal(i, got)
		}
	}
	w.sql(`UPDATE accounts.account SET created_at = created_at - interval '8 days'`)
	p.save(k, change(newID(), 0, k, box(4096))).saved()
	late := w.person()
	w.run(func(c *platform.Config) { c.DatabaseMaxBytes = 1 << 20 })
	if a := late.send("PUT", "/api/v2/vault", setup(platform.NewUUID(), newKey(1))).is(503, "SERVER_FULL"); a.header.Get("Retry-After") == "" {
		t.Fatal("no word on when")
	}
	p.save(k, change(newID(), 0, k, box(4096))).saved() // those who are here go on
}

// --- Older copies and lines ---

func (p *person) older(what object) (boxes []string) {
	p.w.t.Helper()
	for _, c := range p.send("POST", "/api/v2/records/older", what).is(200).data()["copies"].([]any) {
		boxes = append(boxes, c.(object)["box"].(string))
	}
	return boxes
}

func TestOlderCopies(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	// A new vault begins with the line before the present one, so an app that counts from 0 pushes nothing out.
	if got := one[int](w, `SELECT line FROM vault.vault`); got != theLine()-1 {
		t.Fatal(got)
	}
	w.sql(`UPDATE vault.vault SET line = 0`)
	id := newID()
	p.send("POST", "/api/v2/records/older", object{"id": id}).is(404, "RECORD_NOT_FOUND")
	p.send("POST", "/api/v2/records/older", object{"id": "short"}).is(422)
	p.send("POST", "/api/v2/records/older", object{"now": true, "id": newID()}).is(422)
	p.send("POST", "/api/v2/records/older", object{"now": false}).is(422)

	// boxes[r] is what the record held after revision r of the first line, and nows[r] what Now held before
	// the request after it.
	boxes, nows, base := map[int]string{}, map[int]string{}, 0
	var tag any
	day := func() {
		w.aDayLater()
		b, n := box(4096), box(4096)
		tag = p.putNow(k, tag, n).tag()
		base = p.save(k, change(id, base, k, b)).saved()
		boxes[base], nows[base] = b, n
	}
	same := func(why string, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			names := []int{}
			for _, g := range got {
				at := -1
				for r, b := range boxes {
					if b == g || nows[r] == g {
						at = r
					}
				}
				names = append(names, at)
			}
			t.Fatal(why, "kept from revisions", names)
		}
	}
	day()
	same("the first", p.older(object{"id": id}))
	for range 12 {
		day()
	}
	// Revision 13: what was there before the last time, and what the last copy was at revision 7.
	same("two", p.older(object{"id": id}), boxes[12], boxes[5])
	same("two of Now", p.older(object{"now": true}), nows[13], nows[6])
	// An app stuck in a loop doesn't push the good ones out. The loop passes a seventh request, but only one counts.
	for range 40 {
		tag = p.putNow(k, tag, box(4096)).tag()
		base = p.save(k, change(id, base, k, box(4096))).saved()
	}
	same("after a loop", p.older(object{"id": id}), boxes[13], boxes[12])

	// Now with lines. The save that ends one goes on at a round number.
	at := func(line any, changes ...object) int {
		t.Helper()
		if len(changes) == 0 {
			b := box(4096)
			changes = []object{change(id, base, k, b)}
			defer func() { boxes[base] = b }()
		}
		base = p.send("POST", "/api/v2/records", object{"line": line, "changes": changes}, k.header()).saved()
		return base
	}
	line := theLine() - 3
	present := func() string { list, _ := p.all("0"); return list[0]["box"].(string) }
	was := []string{present()}
	if r := at(line); r != 1000 {
		t.Fatal(r)
	}
	// The same number again is an ordinary save, and pushes nothing out. A lower one counts for nothing, and
	// neither does one from the future: a phone with a wrong clock must still be able to save.
	if r := at(line); r != 1001 {
		t.Fatal(r)
	}
	for i, odd := range []int{line - 1, 0, -5, theLine() + 2, 1 << 40} {
		if r := at(odd); r != 1002+i {
			t.Fatal(odd, r)
		}
	}
	if one[int](w, `SELECT line FROM vault.vault`) != line {
		t.Fatal("a wrong number was remembered")
	}
	if got := p.older(object{"id": id}); !slices.Contains(got, was[0]) || len(got) > 4 {
		t.Fatal("what was there at the line is gone")
	}
	w.aDayLater()
	was = append(was, present())
	if r := at(line + 1); r != 2000 {
		t.Fatal(r)
	}
	if got := p.older(object{"id": id}); got[0] != was[1] || !slices.Contains(got, was[0]) {
		t.Fatal("both lines must be there", len(got), slices.Index(got, was[0]), slices.Index(got, was[1]))
	}
	for range 8 {
		day()
	}
	if got := p.older(object{"id": id}); len(got) != 4 || got[2] != was[1] || got[3] != was[0] {
		t.Fatal("at most four, the newest first", len(got))
	}
	// Of the third line on, the lowest goes, for the whole account, also of boxes that nobody touches.
	untouched := newID()
	first := box(4096)
	p.save(k, change(untouched, 0, k, first)).saved()
	w.aDayLater()
	p.save(k, change(untouched, base+1, k, box(4096))).saved()
	was = append(was, present())
	if r := at(line + 2); r != 3000 {
		t.Fatal(r)
	}
	if got := p.older(object{"id": id}); slices.Contains(got, was[0]) || !slices.Contains(got, was[1]) || got[0] != was[2] {
		t.Fatal("the lowest line must go")
	}
	same("one of the line before", p.older(object{"id": untouched}), first)
	at(line + 3)
	same("they go with their line", p.older(object{"id": untouched}))
	if one[int](w, `SELECT count(DISTINCT line) FROM (SELECT line FROM vault.older UNION ALL SELECT line FROM vault.now_older) x`) != 2 {
		t.Fatal("more than two lines are kept")
	}

	// A restore moves the revisions far ahead. That is no line.
	copies := p.older(object{"id": id})
	w.sql(`UPDATE vault.vault SET last_revision = last_revision + 1000000`)
	w.sql(`UPDATE vault.vault SET line = line - 1`)
	w.sql(`UPDATE vault.older SET line = line - 1`)
	if r := at(nil); r != 1004001 {
		t.Fatal(r)
	}
	if got := p.older(object{"id": id}); !slices.Contains(got, copies[0]) {
		t.Fatal("the older copies went with the restore")
	}
}

// A line that needs two requests is still one line, for the boxes of both.
func TestALineInTwoRequests(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	a, b, first, second := newID(), newID(), box(4096), box(4096)
	p.save(k, change(a, 0, k, first), change(b, 0, k, second)).saved()
	send := func(c object) int {
		t.Helper()
		return p.send("POST", "/api/v2/records", object{"line": theLine(), "changes": []object{c}}, k.header()).saved()
	}
	one, two := box(4096), box(4096)
	for range 3 { // sent again and again, because the answers are lost
		if r := send(change(a, 1, k, one)); r != 1000 {
			t.Fatal(r)
		}
		if r := send(change(b, 1, k, two)); r != 1001 {
			t.Fatal(r)
		}
	}
	if got := p.older(object{"id": a}); !slices.Equal(got, []string{first}) {
		t.Fatal(len(got))
	}
	if got := p.older(object{"id": b}); !slices.Equal(got, []string{second}) {
		t.Fatal(len(got))
	}
}

func TestOlderCopiesHaveALimit(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.VaultMaxBytes = 20 * 4096 })
	p, _, k := w.withVault()
	list, bases, last := []string{}, map[string]int{}, map[string]string{}
	for range 15 {
		list = append(list, newID())
	}
	all := func(line any) {
		t.Helper()
		w.aDayLater()
		changes := []object{}
		for _, id := range list {
			last[id] = box(4096)
			changes = append(changes, change(id, bases[id], k, last[id]))
		}
		for _, r := range p.send("POST", "/api/v2/records", object{"line": line, "changes": changes}, k.header()).results() {
			bases[r["id"].(string)] = int(r["revision"].(float64))
		}
	}
	all(nil)
	all(theLine() - 1)
	all(theLine())
	before := map[string]string{}
	for id, b := range last {
		before[id] = b
	}
	all(nil)
	if kept := one[int](w, `SELECT count(*) FROM vault.older`); kept != 20 {
		t.Fatal("kept", kept)
	}
	for _, id := range list {
		if p.older(object{"id": id})[0] != before[id] {
			t.Fatal("a record's newest copy is gone")
		}
	}
}
