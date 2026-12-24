package app_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"muhasabah/server/internal/app"
	"muhasabah/server/internal/backup"
	"muhasabah/server/internal/platform"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Yesterday's copy is put into a new database, the journal is played back, and a server runs on it.
func TestRestore(t *testing.T) {
	ctx := context.Background()
	w := start(t)

	// Yesterday.
	keeps, keepsVault, keepsKey := w.withVault()
	same, changed := newID(), newID()
	keeps.save(keepsKey, change(same, 0, keepsKey, box(4096)), change(changed, 0, keepsKey, box(4096))).results()
	yesterdaysTag := keeps.putNow(keepsKey, nil, box(16384)).tag()
	deleted, deletedVault, deletedKey := w.withVault()
	removed, removedVault, removedKey := w.withVault()
	stops, stopsVault, stopsKey := w.withVault()
	stops.send("POST", "/api/v2/vault/removal", nil).is(202)
	waits, _, _ := w.withVault()
	waits.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.sendMail()
	newKeys, _, oldKey := w.withVault()
	locked, relocked := newID(), newID() // the same record, under the id that each key gives it
	newKeys.save(oldKey, change(locked, 0, oldKey, box(4096))).saved()
	twice, _, twiceKey1 := w.withVault()
	twice.save(twiceKey1, change(newID(), 0, twiceKey1, box(4096))).saved()
	browser, _, browserKey := w.withVault() // gets its next key in a browser, so nothing leads back
	browser.save(browserKey, change(newID(), 0, browserKey, box(4096))).saved()
	password, email := w.person(), w.person()
	late := w.person() // sets its vault up after the copy
	w.runJobs()

	pair, err := age.GenerateX25519Identity()
	must(t, err)
	var copied bytes.Buffer
	must(t, w.copy(pair.Recipient().String(), &copied))

	// Today.
	last := keeps.save(keepsKey, change(changed, 1, keepsKey, box(4096))).saved()
	todaysTag := keeps.putNow(keepsKey, yesterdaysTag, box(16384)).tag()
	todays := newID()
	last = max(last, keeps.save(keepsKey, change(todays, 0, keepsKey, box(4096))).saved())
	deleted.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": deleted.askToDelete()}, deletedKey.header()).is(200)
	removed.typesPassword()
	removed.send("POST", "/api/v2/vault/removal", nil, removedKey.header()).is(200)
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(stopsVault, stopsKey)).is(200)
	newKey2 := newKey(2)
	put, taken := newKeys.changeKey(oldKey, newKey2, wrap(), box(4096), ready(relocked, box(4096)))
	taken.is(200)
	newKeys.typesPassword()
	newKeys.send("POST", "/api/v2/next", nextBody(newID(), newKey(3), wrap()), newKey2.header()).is(200) // begun and not finished
	line := theLine()
	newKeys.send("POST", "/api/v2/records", object{"line": line, "changes": []object{change(newID(), 0, newKey2, box(4096))}}, newKey2.header()).saved()
	// Two new keys in a row, and the answer to the second was lost.
	twiceKey2, twiceKey3 := newKey(2), newKey(3)
	toTwo, a := twice.changeKey(twiceKey1, twiceKey2, wrap(), box(4096), ready(newID(), box(4096)))
	a.is(200)
	twice.typesPassword()
	toThree, onlyBox := nextBody(newID(), twiceKey3, wrap()), ready(newID(), box(4096))
	twice.send("POST", "/api/v2/next", toThree, twiceKey2.header()).is(200)
	twice.fill(twiceKey2, toThree["id"].(string), onlyBox).is(200)
	lostTake := twice.take(toThree["id"].(string), box(4096), onlyBox)
	twice.send("POST", "/api/v2/next/take", lostTake, twiceKey2.header()).is(200)
	if got := twice.send("GET", "/api/v2/vault", nil).is(200).data()["earlierWraps"].([]any); len(got) != 0 {
		t.Fatal("given out without a restore", got)
	}
	_, a = browser.changeKey(browserKey, newKey(2), nil, nil, ready(newID(), box(4096)))
	a.is(200)
	password.send("PUT", "/api/v1/auth/password", object{"currentPassword": goodPassword, "newPassword": "Fresh@12345"}).is(200)
	newEmail := "new_" + email.email
	email.send("POST", "/api/v1/users/email/request", object{"newEmail": newEmail, "password": goodPassword}).is(200)
	email.send("POST", "/api/v1/users/email/confirm", object{"otp": w.mail.to(newEmail)[0].Code}).is(200)
	lateKey, lateVault := newKey(1), "7a1c2d3e-4a5b-4c6d-8e7f-90a1b2c3d4e5"
	late.send("PUT", "/api/v2/vault", setup(lateVault, lateKey)).is(201)

	// The copy opens only with the secret half, and not if a single byte is missing.
	other, _ := age.GenerateX25519Identity()
	if backup.Unlock(bytes.NewReader(copied.Bytes()), other.String(), &bytes.Buffer{}) == nil {
		t.Fatal("another key opened the copy")
	}
	if backup.Unlock(bytes.NewReader(copied.Bytes()[:copied.Len()-1]), pair.String(), &bytes.Buffer{}) == nil {
		t.Fatal("a copy that was cut short was taken")
	}
	file := filepath.Join(t.TempDir(), "copy")
	out, err := os.Create(file)
	must(t, err)
	must(t, backup.Unlock(&copied, pair.String(), out))
	must(t, out.Close())

	r := empty(t)
	started := time.Now()
	must(t, backup.Restore(ctx, databaseURL(r.name), file))
	if backup.Restore(ctx, databaseURL(r.name), file) == nil {
		t.Fatal("a database with something in it was written over")
	}
	restored, err := pgx.Connect(ctx, databaseURL(r.name))
	must(t, err)
	var n int
	must(t, restored.QueryRow(ctx, `SELECT (SELECT count(*) FROM accounts.session) + (SELECT count(*) FROM accounts.code)`).Scan(&n))
	if n != 0 {
		t.Fatal("the copy holds sessions or codes")
	}
	present, err := pgx.Connect(ctx, databaseURL(w.name))
	must(t, err)
	notes, err := backup.PlayBack(ctx, restored, present, backup.Options{})
	must(t, err)
	t.Log(time.Since(started), notes)
	if !slices.ContainsFunc(notes, func(s string) bool { return strings.HasPrefix(s, "1 accounts hold records") }) {
		t.Error("only one of them can't be helped: ", notes)
	}
	restored.Close(ctx)
	present.Close(ctx)
	r.db, err = pgxpool.New(ctx, databaseURL(r.name))
	must(t, err)
	t.Cleanup(r.db.Close)
	r.run()

	// Everyone was signed out, and signs in again.
	keeps.send("GET", "/api/v2/vault", nil).is(200) // still on the present server
	for _, p := range []*person{keeps, deleted, removed, stops, waits, newKeys, twice, password, email, late} {
		p.w = r
		p.send("GET", "/api/v2/vault", nil).is(401)
	}
	login := func(email, password string) *answer {
		return r.send("POST", "/api/v1/auth/login", object{"email": email, "password": password}, nil)
	}
	login(deleted.email, goodPassword).is(401)
	login(password.email, goodPassword).is(401)
	login(password.email, "Fresh@12345").is(200)
	login(email.email, goodPassword).is(401)
	login(newEmail, goodPassword).is(200)
	for _, p := range []*person{keeps, removed, stops, waits, newKeys, twice, late} {
		login(p.email, goodPassword).is(200)
		p.signIn()
	}
	if one[int](r, `SELECT count(*) FROM vault.vault WHERE vault_id = $1`, deletedVault) != 0 {
		t.Error("the deleted account's vault is back")
	}

	// A phone finds out, reads from the start and sends what is missing.
	if keeps.send("GET", "/api/v2/records", nil, header{"Vault-After": "9999999"}).is(409, "CURSOR_AHEAD"); keepsVault == "" {
		t.Fatal()
	}
	records, _ := keeps.all("0")
	if len(records) != 2 {
		t.Fatal(len(records), "records in yesterday's copy")
	}
	if rev := keeps.save(keepsKey, change(todays, last, keepsKey, box(4096))).saved(); rev <= last {
		t.Fatal("revision", rev, "was given out twice")
	}
	if got := keeps.save(keepsKey, change(changed, 3, keepsKey, box(4096))).results()[0]; got["status"] != "conflict" {
		t.Fatal(got)
	}

	// Now is yesterday's. A phone that knows today's is told so, reads it, joins, and sends it again.
	if keeps.putNow(keepsKey, todaysTag, box(16384)).is(200).data()["status"] != "conflict" {
		t.Error("yesterday's Now was written over")
	}
	if now := keeps.send("GET", "/api/v2/records", nil, header{"Vault-Now": todaysTag}).is(200).data()["now"].(object); now["tag"] != yesterdaysTag || now["box"] == nil {
		t.Error(now["tag"])
	}
	keeps.putNow(keepsKey, yesterdaysTag, box(16384)).tag()

	// Erased on purpose stays erased, and says so.
	if removed.send("GET", "/api/v2/vault", nil).is(404).facts()["lastRemovalAt"] == nil {
		t.Error("a phone would send the erased history back")
	}
	removed.send("PUT", "/api/v2/vault", setup(removedVault, removedKey)).is(409, "VAULT_REMOVED")

	// The stopped removal stays stopped. The one that still waits gets 14 days and a notice of its own.
	if stops.send("GET", "/api/v2/vault", nil).is(200).data()["removalDue"] != nil {
		t.Error("a stopped removal is back")
	}
	stops.send("POST", "/api/v2/vault/removal", nil).is(409, "REMOVAL_HELD")
	if !one[bool](r, `SELECT count(*) = 1 AND bool_and(notified_at IS NULL AND due_at > now() + interval '13 days 23 hours') FROM vault.removal`) {
		t.Error("the waiting removal doesn't start again")
	}
	r.sendMail()
	if l := r.mail.to(waits.email); len(l) != 1 || !strings.Contains(l[0].Subject, "will be erased") {
		t.Error("no new notice", l)
	}

	// The new key is there, the old one is refused, and the old record can still be opened.
	d := newKeys.send("GET", "/api/v2/vault", nil).is(200).data()
	if d["keyNumber"] != 2.0 || d["previousWrap"] != put["previousWrap"] || d["recoveryWrap"] != put["recoveryWrap"] || d["version"] != 2.0 {
		t.Error("the key change was undone", d)
	}
	newKeys.save(oldKey, change(newID(), 0, oldKey, box(4096))).is(403, "KEY_REPLACED")
	if list, _ := newKeys.all("0"); len(list) != 1 || list[0]["id"] != locked {
		t.Error("the old record isn't there")
	}
	if one[int](r, `SELECT (SELECT count(*) FROM vault.next) + (SELECT count(*) FROM vault.aside)`) != 0 {
		t.Error("what was getting ready, or set aside, is back")
	}
	// The phone sends everything again, without a password. The old records stay for whoever needs them, until
	// the first line after that, and then only if Now is under the new key.
	atLine := func(n int) {
		t.Helper()
		newKeys.send("POST", "/api/v2/records", object{"line": n, "changes": []object{change(newID(), 0, newKey2, box(4096))}}, newKey2.header()).saved()
	}
	older := func() (n int) {
		list, _ := newKeys.all("0")
		for _, x := range list {
			if x["keyNumber"] == 1.0 {
				n++
			}
		}
		return n
	}
	newKeys.save(newKey2, change(relocked, 2, newKey2, box(4096))).saved()
	if atLine(line); older() != 1 {
		t.Error("a line that had been counted as a new one")
	}
	r.sql(`UPDATE vault.vault SET line = line - 1 WHERE user_id = $1`, newKeys.id)
	if atLine(line); older() != 1 {
		t.Error("the old records went before any device had saved Now under the new key")
	}
	newKeys.putNow(newKey2, nil, box(4096)).tag()
	r.sql(`UPDATE vault.vault SET line = line - 1 WHERE user_id = $1`, newKeys.id)
	if atLine(line); older() != 0 {
		t.Error("the old records are still there")
	}
	if one[int](r, `SELECT count(*) FROM vault.aside_record WHERE id IS NOT NULL AND key_number = 1`) != 1 {
		t.Error("they weren't set aside")
	}

	// The copy still has a record under the first key, and the present one leads there in two steps.
	d = twice.send("GET", "/api/v2/vault", nil).is(200).data()
	way := []object{}
	for _, x := range d["earlierWraps"].([]any) {
		way = append(way, x.(object))
	}
	if len(way) != 2 || way[0]["keyNumber"] != 3.0 || way[0]["previousWrap"] != toThree["previousWrap"] || way[1]["keyNumber"] != 2.0 || way[1]["previousWrap"] != toTwo["previousWrap"] {
		t.Fatal("no way back to the first key", d)
	}
	// The device that never heard back asks again, and gets the same answer.
	if again := twice.send("POST", "/api/v2/next/take", lostTake, twiceKey2.header()).is(200).data(); again["keyNumber"] != 3.0 || len(again["earlierWraps"].([]any)) != 2 {
		t.Fatal(again)
	}
	// After another whole new key nothing old is left to open.
	_, a = twice.changeKey(twiceKey3, newKey(4), wrap(), nil, ready(newID(), box(4096)))
	if got := a.is(200).data()["earlierWraps"].([]any); len(got) != 0 {
		t.Fatal(got)
	}

	if late.send("GET", "/api/v2/vault", nil).is(200).data()["vaultId"] != lateVault {
		t.Error("the vault from after the copy is missing")
	}
	// New lines of the journal don't take numbers that were used.
	late.typesPassword()
	late.send("POST", "/api/v2/vault/removal", nil, lateKey.header()).is(200)
	r.runJobs()
}

// openCopy makes a copy and opens it into a file.
func (w *world) openCopy(pair *age.X25519Identity) string {
	w.t.Helper()
	var locked bytes.Buffer
	must(w.t, w.copy(pair.Recipient().String(), &locked))
	out, err := os.Create(filepath.Join(w.t.TempDir(), "copy"))
	must(w.t, err)
	must(w.t, backup.Unlock(&locked, pair.String(), out))
	must(w.t, out.Close())
	return out.Name()
}

// empty is a new database with nothing in it and no server.
func empty(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	r := &world{t: t, name: "go_" + short() + "_test", mail: &mailbox{}, logs: &syncBuffer{}}
	admin, err := pgx.Connect(ctx, postgres)
	must(t, err)
	_, err = admin.Exec(ctx, `CREATE DATABASE `+r.name)
	must(t, err)
	admin.Close(ctx)
	t.Cleanup(func() {
		if admin, err := pgx.Connect(ctx, postgres); err == nil {
			admin.Exec(ctx, `DROP DATABASE IF EXISTS `+r.name+` WITH (FORCE)`)
			admin.Close(ctx)
		}
	})
	return r
}

// putInto brings a copy into a new database, without making it ready.
func putInto(t *testing.T, file string) *world {
	t.Helper()
	r := empty(t)
	must(t, backup.Restore(context.Background(), databaseURL(r.name), file))
	return r
}

// playBack takes over what happened in present since, or nothing if that is lost. The world has no server yet.
func (r *world) playBack(present *world, goOn bool) ([]string, error) {
	r.t.Helper()
	return r.playBackWith(present, backup.Options{GoOn: goOn})
}

func (r *world) playBackWith(present *world, o backup.Options) ([]string, error) {
	r.t.Helper()
	ctx := context.Background()
	to, err := pgx.Connect(ctx, databaseURL(r.name))
	must(r.t, err)
	defer to.Close(ctx)
	if present == nil {
		return backup.PlayBack(ctx, to, nil, o)
	}
	from, err := pgx.Connect(ctx, databaseURL(present.name))
	must(r.t, err)
	defer from.Close(ctx)
	return backup.PlayBack(ctx, to, from, o)
}

func (r *world) begin() *world {
	r.t.Helper()
	var err error
	r.db, err = pgxpool.New(context.Background(), databaseURL(r.name))
	must(r.t, err)
	r.t.Cleanup(r.db.Close)
	r.run()
	return r
}

// An early copy was brought back by mistake, and people went on with it. Then the right one comes.
func TestAWrongCopyFirst(t *testing.T) {
	w := start(t)
	pair, err := age.GenerateX25519Identity()
	must(t, err)
	p, vault, k := w.withVault()
	leaves := w.person()
	other, _, _ := w.withVault()
	early := w.openCopy(pair)
	between, box1 := newID(), box(4096)
	p.save(k, change(between, 0, k, box1)).saved()
	// A line of the journal that gets the same number as another one in the life after the early copy.
	third := w.person()
	third.send("PUT", "/api/v1/auth/password", object{"currentPassword": goodPassword, "newPassword": "Third@12345"}).is(200)
	late := w.openCopy(pair)

	// The server doesn't start on a copy that isn't ready.
	wrong := putInto(t, early)
	cfg := w.cfg
	cfg.Databases = partsOf(wrong.name)
	if _, err := app.New(context.Background(), cfg, slog.New(slog.DiscardHandler), wrong.mail); err == nil || !strings.Contains(err.Error(), "copy that isn't ready") {
		t.Fatal("started on a copy: ", err)
	}

	notes, err := wrong.playBack(nil, false) // the first database is lost, or nobody would take a copy
	must(t, err)
	if !strings.Contains(notes[0], "is as it was on") || !strings.Contains(notes[len(notes)-1], "3 accounts, 2 vaults, 0 boxes") {
		t.Fatal(notes)
	}
	wrong.begin()
	for _, x := range []*person{p, leaves, other} {
		x.w = wrong
		x.signIn()
	}
	// Life goes on there: somebody leaves, and somebody gets a new key.
	leaves.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": leaves.askToDelete()}).is(200)

	// Without a new key the right copy goes in, and what happened in both holds: also lines with the same number.
	joined := putInto(t, late)
	notes, err = joined.playBack(wrong, false)
	must(t, err)
	if !slices.ContainsFunc(notes, func(s string) bool { return strings.Contains(s, "itself been brought back") }) {
		t.Fatal(notes)
	}
	joined.begin()
	joined.login(leaves.email, goodPassword).is(401)
	joined.login(third.email, "Third@12345").is(200)
	p.w = joined
	p.signIn()
	if list, _ := p.all("0"); len(list) != 1 || list[0]["box"] != box1 {
		t.Fatal("the entry from between isn't back")
	}

	// With a new key it stops, names whom it is about, and changes nothing.
	k2 := newKey(2)
	p.w = wrong
	p.signIn()
	_, a := p.changeKey(k, k2, wrap(), nil)
	a.is(200)
	again := putInto(t, late)
	_, err = again.playBack(wrong, false)
	if err == nil || !strings.Contains(err.Error(), p.email) || strings.Contains(err.Error(), other.email) || !strings.Contains(err.Error(), "GO_ON=") {
		t.Fatal(err)
	}
	// Bringing back the early one once more loses nothing: all of it was there when the key was made.
	_, err = putInto(t, early).playBack(wrong, false)
	must(t, err)
	// A later copy of the present life is an ordinary restore, also with a new key since.
	newest := wrong.openCopy(pair)
	_, a = p.changeKey(k2, newKey(3), wrap(), nil)
	a.is(200)
	ordinary := putInto(t, newest)
	_, err = ordinary.playBack(wrong, false)
	must(t, err)
	// And from there, the right copy of the first life is still another one, though that life is two restores back.
	ordinary.begin()
	if _, err = putInto(t, late).playBack(ordinary, false); err == nil {
		t.Fatal("it forgot where the present one came from")
	}
	// Whoever knows it can go on. The new key holds.
	_, err = again.playBack(wrong, true)
	must(t, err)
	again.begin()
	p.w = again
	p.signIn()
	if d := p.send("GET", "/api/v2/vault", nil).is(200).data(); d["keyNumber"] != 3.0 || d["vaultId"] != vault {
		t.Fatal(d)
	}
}

// changePassword, changeEmail and erase are what somebody does in the app.
func (p *person) changePassword(from, to string) {
	p.w.t.Helper()
	d := p.send("PUT", "/api/v1/auth/password", object{"currentPassword": from, "newPassword": to}).is(200).data()
	p.access = d["tokens"].(object)["accessToken"].(string)
}

func (p *person) changeEmail(password, to string) {
	p.w.t.Helper()
	p.w.sql(`DELETE FROM platform.rate_limit`)
	p.send("POST", "/api/v1/users/email/request", object{"newEmail": to, "password": password}).is(200)
	list := p.w.mail.to(to)
	p.send("POST", "/api/v1/users/email/confirm", object{"otp": list[len(list)-1].Code}).is(200)
	p.email = to
}

func (p *person) erase(k key) {
	p.w.t.Helper()
	p.typesPassword()
	p.send("POST", "/api/v2/vault/removal", nil, k.header()).is(200)
}

func (p *person) vaultIs(id string, k key) {
	p.w.t.Helper()
	d := p.send("GET", "/api/v2/vault", nil).is(200).data()
	if d["vaultId"] != id || d["keyNumber"] != float64(k.number) {
		p.w.t.Error("another vault or key: ", d["vaultId"], d["keyNumber"])
		return
	}
	p.save(k, change(newID(), 0, k, box(4096))).saved()
}

// The first database is lost, an early copy comes back by mistake, and then the right one. The journal keeps
// only the newest line about a password, an address or a vault. So one change is made before the early copy,
// and one after it. An old line that is only in the present database must not undo the newer one.
func TestAWrongCopyUndoesNothing(t *testing.T) {
	const first, second, third = "First@12345", "Second@12345", "Third@12345"
	w := start(t)
	pair, err := age.GenerateX25519Identity()
	must(t, err)
	password, email, usesPassword := w.person(), w.person(), w.person()
	password.changePassword(goodPassword, first)
	usesPassword.changePassword(goodPassword, first)
	email.changeEmail(goodPassword, "a_"+email.email)
	usesEmail := w.person()
	usesEmail.changeEmail(goodPassword, "a_"+usesEmail.email)
	erased, _, erasedKey := w.withVault()
	anew, _, anewKey := w.withVault()
	key1, keyVault, k1 := w.withVault()
	stops, stopsVault, stopsKey := w.withVault() // a removal waits, and is stopped after the early copy
	stops.send("POST", "/api/v2/vault/removal", nil).is(202)
	early := w.openCopy(pair)

	password.changePassword(first, second)
	usesPassword.changePassword(first, second)
	email.changeEmail(goodPassword, "b_"+email.email)
	usesEmail.changeEmail(goodPassword, "b_"+usesEmail.email)
	erased.erase(erasedKey)
	anew.erase(anewKey)
	newVault, newVaultKey := platform.NewUUID(), newKey(1)
	anew.send("PUT", "/api/v2/vault", setup(newVault, newVaultKey)).is(201)
	anew.save(newVaultKey, change(newID(), 0, newVaultKey, box(4096))).saved()
	k2 := newKey(2)
	_, a := key1.changeKey(k1, k2, wrap(), nil)
	a.is(200)
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(stopsVault, stopsKey)).is(200)
	late := w.openCopy(pair)

	wrong := putInto(t, early)
	_, err = wrong.playBack(nil, false)
	must(t, err)
	wrong.begin()
	// Some people do something on the wrong copy, and that is the newest then.
	usesPassword.w, usesEmail.w = wrong, wrong
	wrong.login(usesPassword.email, first).is(200)
	in := wrong.login(usesPassword.email, first).data()
	usesPassword.access = in["tokens"].(object)["accessToken"].(string)
	usesPassword.changePassword(first, third)
	usesEmail.email = strings.TrimPrefix(usesEmail.email, "b_")
	usesEmail.signIn()
	usesEmail.changeEmail(goodPassword, "c_"+usesEmail.email)
	// Somebody signs up, with a vault. Somebody else takes an address that the right copy has too.
	comes, comesVault, comesKey := wrong.withVault()
	number, code := wrong.signUp(email.email, strangers)
	wrong.confirm(email.email, number, code).is(200)
	// And somebody without the key asks to erase.
	asks, _, _ := wrong.withVault()
	asks.send("POST", "/api/v2/vault/removal", nil).is(202)

	right := putInto(t, late)
	notes, err := right.playBack(wrong, false) // nobody made a new key on the wrong copy, so it doesn't stop
	must(t, err)
	t.Log(notes)
	said := strings.Join(notes, "\n")
	for _, part := range []string{"2 accounts signed up since", "1 accounts signed up since with an address", "1 wishes"} {
		if !strings.Contains(said, part) {
			t.Errorf("it doesn't say: %s", part)
		}
	}
	right.begin()
	for _, x := range []struct {
		who                  *person
		password, notAnyMore string
	}{{password, second, first}, {usesPassword, third, second}, {email, goodPassword, first}, {usesEmail, goodPassword, first}} {
		right.login(x.who.email, x.password).is(200)
		right.login(x.who.email, x.notAnyMore).is(401)
	}
	right.login(strings.TrimPrefix(email.email, "b_"), goodPassword).is(401)
	right.login("b_"+strings.TrimPrefix(usesEmail.email, "c_"), goodPassword).is(401)
	for _, p := range []*person{erased, anew, key1, stops, comes, asks} {
		p.w = right
		p.signIn()
	}
	erased.send("GET", "/api/v2/vault", nil).is(404)
	anew.vaultIs(newVault, newVaultKey)
	key1.vaultIs(keyVault, k2)
	comes.vaultIs(comesVault, comesKey)
	if key1.save(k1, change(newID(), 0, k1, box(4096))).is(403); stops.send("GET", "/api/v2/vault", nil).is(200).data()["removalDue"] != nil {
		t.Error("a removal that was stopped is back")
	}
	stops.send("POST", "/api/v2/vault/removal", nil).is(409, "REMOVAL_HELD")
	if asks.send("GET", "/api/v2/vault", nil).is(200).data()["removalDue"] == nil {
		t.Error("a removal that was asked for is forgotten")
	}
	willBeErased := func(p *person) (n int) {
		for _, l := range right.mail.to(p.email) {
			if strings.Contains(l.Subject, "will be erased") {
				n++
			}
		}
		return n
	}
	if right.sendMail(); willBeErased(asks) != 1 || willBeErased(stops) != 0 {
		t.Error("the notices are wrong")
	}

	// Once people use it, nobody makes it ready a second time: that would undo what they did.
	password.w = right
	d := right.login(password.email, second).data()
	password.access = d["tokens"].(object)["accessToken"].(string)
	password.changePassword(second, "Fourth@12345")
	right.stop()
	right.db.Close()
	if _, err := right.playBack(wrong, true); err == nil || !strings.Contains(err.Error(), "ready already") {
		t.Fatal(err)
	}
	if _, err := right.playBackTo(wrong, time.Now()); err == nil || !strings.Contains(err.Error(), "ready with that present one already") {
		t.Fatal(err)
	}
}

func (r *world) playBackTo(present *world, moment time.Time) ([]string, error) {
	r.t.Helper()
	return r.playBackWith(present, backup.Options{BackTo: moment})
}

// People who leave and come back, and change places, since the copy. Nobody may be lost, and nothing that
// somebody called off may be back.
func TestAnOrdinaryRestoreLosesNobody(t *testing.T) {
	w := start(t)
	pair, err := age.GenerateX25519Identity()
	must(t, err)
	leaves, _, leavesKey := w.withVault()
	moves := w.person()
	a, b := w.person(), w.person()
	robbed, _, robbedKey := w.withVault() // a thief has asked for another address
	robbed.send("POST", "/api/v1/users/email/request", object{"newEmail": "thief_" + robbed.email, "password": goodPassword}).is(200)
	robbed.send("POST", "/api/v1/users/email/confirm", object{"otp": w.mail.to("thief_" + robbed.email)[0].Code}).is(202)
	late := w.person() // wants an address that somebody else takes before the 14 days are over
	late.w.sql(`INSERT INTO accounts.email_change (user_id, new_email, due_at) VALUES ($1, $2, now())`, late.id, moves.email)
	w.signUp("half_"+moves.email, goodPassword)
	w.sql(`DELETE FROM mail.outbox`)
	w.sql(`INSERT INTO mail.outbox (user_id, kind, next_try_at) VALUES ($1, 'key_changed', now() + interval '1 day')`, a.id) // has gone since
	copied := w.openCopy(pair)

	signUp := func(email string) (p *person, vault string, k key) {
		w.sql(`DELETE FROM platform.rate_limit`)
		number, code := w.signUp(email, strangers)
		w.confirm(email, number, code).is(200)
		p = &person{w: w, email: email, id: one[string](w, `SELECT id FROM accounts.account WHERE email = $1`, email)}
		p.access = w.login(email, strangers).is(200).data()["tokens"].(object)["accessToken"].(string)
		vault, k = platform.NewUUID(), newKey(1)
		p.send("PUT", "/api/v2/vault", setup(vault, k)).is(201)
		return p, vault, k
	}
	leaves.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": leaves.askToDelete()}, leavesKey.header()).is(200)
	again, againVault, againKey := signUp(leaves.email)
	old := moves.email
	moves.changeEmail(goodPassword, "new_"+moves.email)
	takes, takesVault, takesKey := signUp(old)
	comes, comesVault, comesKey := signUp("half_" + old) // the copy has this one, not yet confirmed
	aMail, bMail := a.email, b.email
	a.changeEmail(goodPassword, "between_"+aMail)
	b.changeEmail(goodPassword, aMail)
	a.changeEmail(goodPassword, bMail)
	w.sql(`DELETE FROM platform.rate_limit`)
	mine := "mine_" + robbed.email
	robbed.send("POST", "/api/v1/users/email/request", object{"newEmail": mine, "password": goodPassword}).is(200)
	robbed.send("POST", "/api/v1/users/email/confirm", object{"otp": w.mail.to(mine)[0].Code}, robbedKey.header()).is(200)
	w.sql(`UPDATE accounts.email_change SET notified_at = now() - interval '15 days'`)
	w.runJobs()
	if one[int](w, `SELECT count(*) FROM accounts.email_change`) != 0 {
		t.Fatal("a change to an address that is taken still waits")
	}
	w.sql(`DELETE FROM mail.outbox`)
	w.sql(`INSERT INTO mail.outbox (user_id, to_address, kind, next_try_at) VALUES ($1, 'before@example.com', 'email_changed', now() + interval '1 day')`, a.id)
	w.sql(`INSERT INTO mail.sent (day, sign_ups, codes) VALUES (current_date - 1, 7, 8)`)

	// Somebody new whose vault is older than the journal: the vault itself is taken over.
	w.sql(`DELETE FROM platform.journal WHERE kind = 'vault_put' AND user_id = $1`, comes.id)

	r := putInto(t, copied)
	notes, err := r.playBack(w, false)
	must(t, err)
	if said := strings.Join(notes, "\n"); strings.Contains(said, "CHECK") {
		t.Error(said)
	}
	r.begin()
	for _, p := range []*person{moves, a, b, robbed} {
		p.w = r
		p.signIn()
	}
	for email, who := range map[string]*person{leaves.email: again, "new_" + old: moves, old: takes, "half_" + old: comes, bMail: a, aMail: b, mine: robbed} {
		if one[string](r, `SELECT id FROM accounts.account WHERE email = $1`, email) != who.id {
			t.Errorf("%s belongs to somebody else", email)
		}
	}
	for _, x := range []struct {
		*person
		vault string
		k     key
	}{{again, againVault, againKey}, {takes, takesVault, takesKey}, {comes, comesVault, comesKey}} {
		x.w = r
		x.access = r.login(x.email, strangers).is(200).data()["tokens"].(object)["accessToken"].(string)
		x.vaultIs(x.vault, x.k)
	}
	if one[int](r, `SELECT count(*) FROM accounts.email_change`) != 0 {
		t.Error("a change of address is back that had ended")
	}
	if !one[bool](r, `SELECT count(*) = 1 AND bool_and(to_address = 'before@example.com') FROM mail.outbox`) || !one[bool](r, `SELECT sign_ups = 7 AND codes = 8 FROM mail.sent WHERE day = current_date - 1`) {
		t.Error("what the emails had left to do")
	}
}

// What was asked for on the wrong copy, and can't be done any more, is said.
func TestADroppedWishIsNamed(t *testing.T) {
	w := start(t)
	pair, err := age.GenerateX25519Identity()
	must(t, err)
	anew, _, anewKey := w.withVault()
	stops, stopsVault, stopsKey := w.withVault()
	stops.send("POST", "/api/v2/vault/removal", nil).is(202)
	early := w.openCopy(pair)
	anew.erase(anewKey)
	anew.send("PUT", "/api/v2/vault", setup(platform.NewUUID(), newKey(1))).is(201)
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(stopsVault, stopsKey)).is(200)
	late := w.openCopy(pair)

	wrong := putInto(t, early)
	_, err = wrong.playBack(nil, false)
	must(t, err)
	wrong.begin()
	anew.w = wrong
	anew.signIn()
	anew.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": anew.askToDelete()}).is(202)
	right := putInto(t, late)
	notes, err := right.playBack(wrong, false)
	must(t, err)
	said := strings.Join(notes, "\n")
	for _, part := range []string{"2 things that people asked for", anew.email + ", who wanted the account deleted", stops.email + ", who wanted the entries erased"} {
		if !strings.Contains(said, part) {
			t.Errorf("it doesn't say %q: %s", part, said)
		}
	}
}

// past moves everything that a restore looks at back in time, as if so many days had gone by. The daily job has
// cleaned the journal then.
func (w *world) past(days int, inUse bool) {
	w.t.Helper()
	db, err := pgx.Connect(context.Background(), databaseURL(w.name))
	must(w.t, err)
	defer db.Close(context.Background())
	for _, sql := range []string{
		`UPDATE platform.journal SET created_at = created_at - $1 * interval '1 day'`,
		`UPDATE platform.meta SET began = began - $1 * interval '1 day', copied_at = copied_at - $1 * interval '1 day'`,
		`UPDATE platform.earlier_life SET began = began - $1 * interval '1 day', until = until - $1 * interval '1 day', joined = joined - $1 * interval '1 day'`,
	} {
		_, err := db.Exec(context.Background(), sql, days)
		must(w.t, err)
	}
	if inUse {
		_, err := db.Exec(context.Background(), `DELETE FROM platform.journal WHERE created_at < now() - $1::interval`, platform.JournalKept)
		must(w.t, err)
	}
}

// edit changes a database that no server is running on, such as one that putInto gave.
func (w *world) edit(text string) {
	w.t.Helper()
	db, err := pgx.Connect(context.Background(), databaseURL(w.name))
	must(w.t, err)
	defer db.Close(context.Background())
	_, err = db.Exec(context.Background(), text)
	must(w.t, err)
}

// A wrong copy came back, and then the right one. Two weeks later somebody takes a copy from the time in between.
// It doesn't know that somebody left before it all began, and the journal has forgotten it.
func TestAThirdRestoreMuchLater(t *testing.T) {
	w := start(t)
	pair, err := age.GenerateX25519Identity()
	must(t, err)
	leaves, stays := w.person(), w.person()
	early := w.openCopy(pair)
	leaves.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": leaves.askToDelete()}).is(200)
	stays.changePassword(goodPassword, "Newer@12345")
	late := w.openCopy(pair)

	wrong := putInto(t, early)
	_, err = wrong.playBack(nil, false)
	must(t, err)
	wrong.begin()
	between := wrong.openCopy(pair)
	right := putInto(t, late)
	_, err = right.playBack(wrong, false)
	must(t, err)
	right.begin()
	newest := right.openCopy(pair)
	right.stop()
	right.db.Close()

	// On the same day the journal still knows everything.
	again := putInto(t, between)
	_, err = again.playBack(right, false)
	must(t, err)
	again.begin()
	again.login(leaves.email, goodPassword).is(401)
	again.login(stays.email, "Newer@12345").is(200)

	right.past(9, true)
	third := putInto(t, between)
	third.past(9, false)
	// The wrong copy was in use for two days, and this one was made at the end of them. So it isn't too old by itself.
	right.edit(`UPDATE platform.earlier_life SET joined = joined + interval '2 days' WHERE generation = (SELECT joined_with FROM platform.meta)`)
	right.edit(`UPDATE platform.meta SET began = began + interval '2 days'`)
	third.edit(`UPDATE platform.meta SET copied_at = copied_at + interval '2 days'`)
	if _, err = third.playBack(right, false); err == nil || !strings.Contains(err.Error(), "Entries may be only in the copy") {
		t.Fatal("it doesn't see what the journal has forgotten: ", err)
	}
	// A copy of the present life is an ordinary one.
	ordinary := putInto(t, newest)
	ordinary.past(7, false)
	ordinary.edit(`UPDATE platform.earlier_life SET began = began - interval '2 days', until = until - interval '2 days', joined = joined - interval '2 days'`)
	ordinary.edit(`UPDATE platform.earlier_life SET joined = joined + interval '2 days' WHERE generation = (SELECT joined_with FROM platform.meta)`)
	_, err = ordinary.playBack(right, false)
	must(t, err)
}

// A copy that somebody kept for weeks is brought back by mistake, and then comes last night's. Here the present
// database is the wrong one, so the refusal may not say to stay with it.
func TestAVeryOldCopyByMistake(t *testing.T) {
	w := start(t)
	pair, err := age.GenerateX25519Identity()
	must(t, err)
	leaves, stays := w.person(), w.person()
	kept := w.openCopy(pair)
	w.past(17, true)
	leaves.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": leaves.askToDelete()}).is(200)
	stays.changePassword(goodPassword, "Newer@12345")
	lastNight := w.openCopy(pair)

	wrong := putInto(t, kept)
	wrong.past(17, false)
	_, err = wrong.playBack(nil, false)
	must(t, err)
	right := putInto(t, lastNight)
	_, err = right.playBack(wrong, false)
	if err == nil || !strings.Contains(err.Error(), "PRESENT_DATABASE_URL=lost") || strings.Contains(err.Error(), "Stay with the present one, or") {
		t.Fatal("it gives the wrong advice: ", err)
	}
	t.Log(err)
	_, err = right.playBack(nil, false)
	must(t, err)
	right.begin()
	right.login(leaves.email, goodPassword).is(401)
	right.login(stays.email, "Newer@12345").is(200)
}

// Somebody erased their vault and began another, and then, on the wrong copy, got a new key for the old one.
// Neither may be mixed with the other.
func TestTwoVaultsInTwoLives(t *testing.T) {
	w := start(t)
	pair, err := age.GenerateX25519Identity()
	must(t, err)
	p, vault, k := w.withVault()
	q, qVault, qKey := w.withVault() // gets another key 2 in each life
	early := w.openCopy(pair)
	p.erase(k)
	other := newKey(1)
	p.send("PUT", "/api/v2/vault", setup(platform.NewUUID(), other)).is(201)
	p.save(other, change(newID(), 0, other, box(4096))).saved()
	_, a := q.changeKey(qKey, newKey(2), wrap(), box(4096), ready(newID(), box(4096)))
	a.is(200)
	late := w.openCopy(pair)

	wrong := putInto(t, early)
	_, err = wrong.playBack(nil, false)
	must(t, err)
	wrong.begin()
	p.w, q.w = wrong, wrong
	p.signIn()
	q.signIn()
	k2, qKey2 := newKey(2), newKey(2)
	_, a = p.changeKey(k, k2, wrap(), nil)
	a.is(200)
	_, a = q.changeKey(qKey, qKey2, wrap(), nil)
	a.is(200)

	right := putInto(t, late)
	if _, err = right.playBack(wrong, false); err == nil || !strings.Contains(err.Error(), p.email) || !strings.Contains(err.Error(), q.email) {
		t.Fatal(err)
	}
	_, err = right.playBack(wrong, true)
	must(t, err)
	right.begin()
	for _, x := range []struct {
		*person
		vault string
		k     key
	}{{p, vault, k2}, {q, qVault, qKey2}} {
		x.w = right
		x.signIn()
		if list, _ := x.all("0"); len(list) != 0 {
			t.Error("a box that no key of theirs opens")
		}
		x.vaultIs(x.vault, x.k)
		if one[int](right, `SELECT count(*) FROM vault.gone WHERE vault_id = $1::uuid`, x.vault) != 0 {
			t.Error("the vault that counts is down as erased")
		}
	}
}

// Neon can take a database back in time by itself. Then only a person knows to which moment.
func TestTakenBackByNeon(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	back := &world{t: t, name: "go_" + short() + "_test", mail: &mailbox{}, logs: &syncBuffer{}}
	branch := func(from, to *world) time.Time {
		from.stop()
		from.db.Close()
		admin, err := pgx.Connect(context.Background(), postgres)
		must(t, err)
		defer admin.Close(context.Background())
		_, err = admin.Exec(context.Background(), `CREATE DATABASE `+to.name+` TEMPLATE `+from.name)
		must(t, err)
		t.Cleanup(func() {
			if admin, err := pgx.Connect(context.Background(), postgres); err == nil {
				admin.Exec(context.Background(), `DROP DATABASE IF EXISTS `+to.name+` WITH (FORCE)`)
				admin.Close(context.Background())
			}
		})
		moment := time.Now()
		from.begin()
		return moment
	}
	moment := branch(w, back)
	second := &world{t: t, name: "go_" + short() + "_test", mail: &mailbox{}, logs: &syncBuffer{}}
	p.signIn()
	p.save(k, change(newID(), 0, k, box(4096))).saved() // leaves no line in the journal, and no job ran
	later := branch(w, second)

	if _, err := back.playBack(w, false); err == nil || !strings.Contains(err.Error(), "BACK_TO") {
		t.Fatal("it didn't ask for the moment", err)
	}
	for _, wrong := range []time.Time{moment.Add(-time.Hour), time.Now().Add(time.Hour)} {
		if _, err := back.playBackTo(w, wrong); err == nil || !strings.Contains(err.Error(), "can't be right") {
			t.Fatal(err)
		}
	}
	_, err := back.playBackTo(w, moment)
	must(t, err)
	back.begin()
	p.w = back
	p.signIn()
	_, a := p.changeKey(k, newKey(2), wrap(), nil)
	a.is(200)
	// The second try goes to a later moment. What was saved between the two would be hidden.
	if _, err := second.playBackTo(back, later); err == nil || !strings.Contains(err.Error(), p.email) {
		t.Fatal("it didn't see that they parted", err)
	}
}

// A copy holds no dates beside boxes. The order of its rows must not give the time away either: Postgres
// writes them as they lie in the file, and the one that was saved last lies last.
func TestACopyDoesNotShowWhoSavedFirst(t *testing.T) {
	w := start(t)
	type saver struct {
		*person
		k     key
		ids   []string
		bases []int
		tag   any
	}
	people := []*saver{}
	for range 8 {
		p, _, k := w.withVault()
		s := &saver{person: p, k: k}
		for range 5 {
			s.ids, s.bases = append(s.ids, newID()), append(s.bases, 0)
		}
		p.typesPassword()
		p.send("POST", "/api/v2/transfers", object{"id": newID(), "box": wrap()}, k.header()).is(201)
		// One vault is set aside, and another change gets ready.
		s.k = newKey(2)
		_, taken := s.changeKey(k, s.k, wrap(), nil)
		taken.is(200)
		next := newID()
		s.send("POST", "/api/v2/next", nextBody(next, newKey(3), wrap()), s.k.header()).is(200)
		s.fill(s.k, next, ready(newID(), box(4096))).is(200)
		people = append(people, s)
	}
	for day := range 5 {
		for i := range people { // another order each day
			s := people[(i*3+day)%len(people)]
			s.tag = s.putNow(s.k, s.tag, box(4096)).tag()
			changes := []object{}
			for j, id := range s.ids {
				changes = append(changes, change(id, s.bases[j], s.k, box(4096)))
			}
			for j, r := range s.save(s.k, changes...).results() {
				s.bases[j] = int(r["revision"].(float64))
			}
		}
		w.aDayLater()
	}
	pair, err := age.GenerateX25519Identity()
	must(t, err)
	var locked, copied bytes.Buffer
	must(t, w.copy(pair.Recipient().String(), &locked))
	must(t, backup.Unlock(&locked, pair.String(), &copied))
	cmd := exec.Command("pg_restore", "--file=-")
	cmd.Stdin = &copied
	plain, err := cmd.Output()
	must(t, err)

	// Every row begins with the account, then the id or the number. In order of those they say nothing.
	rows := map[string][]string{}
	table := ""
	for line := range strings.Lines(string(plain)) {
		if name, ok := strings.CutPrefix(line, "COPY "); ok {
			table, _, _ = strings.Cut(name, " ")
		} else if line == "\\.\n" {
			table = ""
		} else if table != "" {
			cells := strings.Split(line, "\t")
			rows[table] = append(rows[table], strings.Join(cells[:min(3, len(cells))], " "))
		}
	}
	for name, first := range map[string]int{"vault.vault": 1, "vault.record": 2, "vault.older": 3, "vault.now": 1, "vault.now_older": 2} {
		keys := []string{}
		for _, row := range rows[name] {
			keys = append(keys, strings.Join(strings.Fields(row)[:first], " "))
		}
		if len(keys) < 8 || !slices.IsSorted(keys) {
			t.Errorf("%s: %d rows, in the order in which they were saved", name, len(keys))
		}
	}
	for _, name := range []string{"vault.transfer", "vault.next", "vault.next_record", "vault.aside", "vault.aside_record", "accounts.session", "accounts.code", "accounts.newcomer"} {
		if len(rows[name]) != 0 {
			t.Error(name, "is in the copy")
		}
	}
}

func TestPlayBackRefusesARunningServer(t *testing.T) {
	w := start(t)
	w.person()
	db, err := pgx.Connect(context.Background(), databaseURL(w.name))
	must(t, err)
	defer db.Close(context.Background())
	if _, err := backup.PlayBack(context.Background(), db, nil, backup.Options{}); err == nil {
		t.Fatal("the server was still running")
	}
}

// copy makes a nightly copy, as the user who can change nothing, with a work database of its own.
func (w *world) copy(publicKey string, out io.Writer) error {
	w.t.Helper()
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, postgres)
	must(w.t, err)
	defer admin.Close(ctx)
	work := "go_work_" + short() + "_test"
	_, err = admin.Exec(ctx, `CREATE DATABASE `+work)
	must(w.t, err)
	defer admin.Exec(ctx, `DROP DATABASE `+work+` WITH (FORCE)`)
	return backup.Copy(ctx, strings.Replace(databaseURL(w.name), "test_user:test_password", "copies_app:test_password", 1), databaseURL(work), publicKey, out)
}

func copyKey(t *testing.T) string {
	pair, err := age.GenerateX25519Identity()
	must(t, err)
	return pair.Recipient().String()
}

// A copy may be eight days old. So the journal needs the way back from every key made since, whatever the hour.
func TestTheWayBackLastsAsLongAsACopy(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	k2 := newKey(2)
	_, a := p.changeKey(k, k2, wrap(), nil)
	a.is(200)
	kept := func(days int, next key) int {
		w.sql(`UPDATE platform.journal SET state = jsonb_set(state, '{wraps}', (SELECT jsonb_agg(jsonb_set(x, '{since}', to_jsonb((now() AT TIME ZONE 'UTC')::date - $1::int))) FROM jsonb_array_elements(state->'wraps') x)) WHERE kind = 'vault_put'`, days)
		_, a := p.changeKey(k2, next, wrap(), nil)
		a.is(200)
		k2 = next
		return one[int](w, `SELECT jsonb_array_length(state->'wraps') FROM platform.journal WHERE kind = 'vault_put'`)
	}
	if n := kept(8, newKey(3)); n != 3 {
		t.Error("a step that a copy may still need is gone: ", n)
	}
	if n := kept(9, newKey(4)); n != 1 {
		t.Error("steps that no copy needs are still there: ", n)
	}
}
