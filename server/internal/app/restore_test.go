package app_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"muhasabah/server/internal/backup"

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
	notes, err := backup.PlayBack(ctx, restored, present)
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
	for _, name := range []string{"vault.transfer", "vault.next", "vault.next_record", "vault.aside", "vault.aside_record", "accounts.session", "accounts.code"} {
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
	if _, err := backup.PlayBack(context.Background(), db, nil); err == nil {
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
