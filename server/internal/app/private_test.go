package app_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"maps"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"muhasabah/server/internal/backup"
	"muhasabah/server/internal/platform"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
)

// The promise to people is that nobody but them can read their entries. These tests fail when a key, a
// code or something readable gets into the server, or out of it, by any way that it has.

// secrets are things that must never be anywhere but on the person's own devices.
type secrets map[string][]byte

// spellings are the ways in which bytes could be written down.
func spellings(b []byte) []string {
	out := []string{string(b), hex.EncodeToString(b), strings.ToUpper(hex.EncodeToString(b)), url.QueryEscape(string(b))}
	// Inside a longer base64 text the same bytes look different depending on where they begin.
	for shift := range 3 {
		if len(b) < 8 {
			break
		}
		whole := base64.StdEncoding.EncodeToString(append(make([]byte, shift), b...))
		middle := whole[4*((shift+2)/3) : len(whole)-4]
		out = append(out, middle, strings.NewReplacer("+", "-", "/", "_").Replace(middle))
	}
	return out
}

func (s secrets) lookIn(t *testing.T, where, text string) {
	t.Helper()
	for name, secret := range s {
		for _, spelling := range spellings(secret) {
			// Postgres shows bytes as hex, so a text stored as bytes is looked for as hex too.
			if strings.Contains(text, spelling) || strings.Contains(text, hex.EncodeToString([]byte(spelling))) {
				t.Errorf("%s holds the %s", where, name)
				break
			}
		}
	}
}

// everything gives the whole database as text, one piece for each table.
func (w *world) everything() map[string]string {
	w.t.Helper()
	ctx := context.Background()
	rows, err := w.db.Query(ctx, `SELECT format('%I.%I', schemaname, tablename) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')`)
	must(w.t, err)
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(w.t, err)
	out := map[string]string{}
	for _, table := range tables {
		out[table] = one[string](w, `SELECT coalesce(string_agg(x::text, E'\n'), '') FROM `+table+` x`)
	}
	return out
}

// A whole life with a vault, done as the app does it, with text that can be recognised. Afterwards no
// key, code or entry is in the database, the log, the emails, the copies or any answer.
func TestTheServerNeverHoldsAKeyOrAnEntry(t *testing.T) {
	oldURL, oldSeen := oldServer(t, nil)
	w := start(t, func(c *platform.Config) { c.OldServerURL = oldURL })
	who := w.person()
	vaultID := platform.NewUUID()
	vaultBytes, _ := hex.DecodeString(strings.ReplaceAll(vaultID, "-", ""))

	first := phone{vaultBytes, random(32), random(32), 1}
	recovery, transfer := random(16), random(13)
	entry := `{"n":"day/2026-12-22/1","c":1,"d":{"notes":"Prayed Fajr late, felt ashamed 47110815"}}`
	arabic := `{"n":"profile","c":2,"d":{"name":"سُبْحَان الشخص 47110815"}}`
	hidden := secrets{
		"account key": first.accountKey, "id key": first.idKey, "recovery code": recovery, "transfer code": transfer,
		"record key": derive(first.accountKey, "records", 32), "wrap key": derive(first.accountKey, "wrap", 32),
		"recovery key": derive(recovery, "recovery", 32), "transfer key": derive(transfer, "transfer-box", 32),
		"entry": []byte("felt ashamed 47110815"), "name in Arabic": []byte("سُبْحَان الشخص 47110815"), "record's name": []byte("day/2026-12-22/1"),
	}
	answers := &strings.Builder{}
	do := func(k key, method, path string, body any) *answer {
		t.Helper()
		a := who.send(method, path, body, k.header())
		fmt.Fprintln(answers, a.raw, a.header)
		return a
	}
	b64 := base64.StdEncoding.EncodeToString
	token := func(p phone) key { return key{p.number, b64(derive(p.accountKey, "write", 32))} }
	put := func(p phone, replaces any, previous any, code []byte) object {
		return object{"replaces": replaces, "vaultId": vaultID, "keyNumber": p.number, "previousWrap": previous, "writeTokenHash": token(p).hash(),
			"recoveryWrap": b64(p.wrap("recovery-wrap", derive(code, "recovery", 32), p.accountKey, p.number)),
			"idWrap":       b64(p.wrap("id-wrap", derive(p.accountKey, "wrap", 32), p.idKey, p.number))}
	}
	record := func(p phone, name, text string, base int) object {
		return change(base64.RawURLEncoding.EncodeToString(p.recordID(name)), base, token(p), b64(p.lockRecord(name, text, random(12))))
	}

	do(token(first), "PUT", "/api/v2/vault", put(first, nil, nil, recovery)).is(201)
	do(token(first), "POST", "/api/v2/records", object{"changes": []object{record(first, "day/2026-12-22/1", entry, 0), record(first, "profile", arabic, 0)}}).is(200)
	do(token(first), "POST", "/api/v2/records", object{"changes": []object{record(first, "day/2026-12-22/1", entry, 1)}}).is(200)
	do(token(first), "POST", "/api/v2/records", object{"changes": []object{record(first, "day/2026-12-22/1", entry, 1)}}).is(200) // a conflict
	do(token(first), "POST", "/api/v2/transfers", object{"id": base64.RawURLEncoding.EncodeToString(derive(transfer, "transfer-id", 16)),
		"box": b64(first.wrap("transfer-wrap", derive(transfer, "transfer-box", 32), first.accountKey, 1))}).is(201)
	do(token(first), "GET", "/api/v2/transfers/"+base64.RawURLEncoding.EncodeToString(derive(transfer, "transfer-id", 16)), nil).is(200)

	// Another key and another recovery code, as after a lost phone.
	second := phone{vaultBytes, first.idKey, random(32), 2}
	newCode := random(16)
	hidden["second account key"], hidden["second recovery code"] = second.accountKey, newCode
	do(token(first), "PUT", "/api/v2/vault", put(second, 1, b64(second.wrap("previous-wrap", derive(second.accountKey, "wrap", 32), first.accountKey, 2)), newCode)).is(200)
	do(token(second), "POST", "/api/v2/records", object{"changes": []object{record(second, "profile", arabic, 2)}}).is(200)
	who.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.sendMail()
	do(token(second), "GET", "/api/v2/vault", nil).is(200)
	page := do(token(second), "GET", "/api/v2/records", nil).is(200).data()["records"].([]any)

	// The phone can open what comes back, so this really is the way the app works.
	opened := 0
	for _, x := range page {
		x := x.(object)
		id, _ := base64.RawURLEncoding.DecodeString(x["id"].(string))
		box, _ := base64.StdEncoding.DecodeString(x["box"].(string))
		number := int(x["keyNumber"].(float64))
		text, err := []phone{first, second}[number-1].openRecord(id, box, number)
		if err != nil || !strings.Contains(text, "47110815") {
			t.Fatal("the phone can't open its own record", err)
		}
		opened++
	}
	if opened != 2 {
		t.Fatal(opened, "records came back")
	}

	// Now look everywhere. The write token isn't a key: it opens nothing. But it must not be kept either.
	answersOnly := maps.Clone(hidden)
	hidden["write token"], hidden["second write token"] = derive(first.accountKey, "write", 32), derive(second.accountKey, "write", 32)
	held := 0
	for table, text := range w.everything() {
		hidden.lookIn(t, "table "+table, text)
		held += len(text)
	}
	if held < 20000 {
		t.Fatal("the database wasn't really read")
	}
	hidden.lookIn(t, "the log", w.logs.text())
	hidden.lookIn(t, "an email", fmt.Sprint(w.mail.to(who.email)))
	answersOnly.lookIn(t, "an answer", answers.String())
	if seen := oldSeen(); len(seen) != 0 {
		t.Error("something went to the old server", seen)
	}

	// The nightly copy, opened with the owner's own secret key and turned into plain text.
	pair, err := age.GenerateX25519Identity()
	must(t, err)
	var locked, copied bytes.Buffer
	must(t, backup.Copy(context.Background(), databaseURL(w.name), pair.Recipient().String(), &locked))
	must(t, backup.Unlock(&locked, pair.String(), &copied))
	cmd := exec.Command("pg_restore", "--file=-")
	cmd.Stdin = &copied
	plain, err := cmd.Output()
	must(t, err)
	if !bytes.Contains(plain, []byte(vaultID)) {
		t.Fatal("the copy wasn't really read")
	}
	hidden.lookIn(t, "the nightly copy", string(plain))
}

// The searching itself has to work, or the test above would always pass.
func TestLookingFindsWhatIsThere(t *testing.T) {
	secret := []byte("0123456789abcdefghijklmnopqrstuv")
	for name, text := range map[string]string{
		"plain": string(secret), "hex": hex.EncodeToString(secret), "bytes": `\x00` + hex.EncodeToString(secret), "base64": base64.StdEncoding.EncodeToString(secret),
		"inside base64": base64.URLEncoding.EncodeToString(append([]byte(`{"k":"`), secret...)), "base64 as bytes": hex.EncodeToString([]byte(base64.StdEncoding.EncodeToString(secret))),
	} {
		quiet := &testing.T{}
		func() {
			defer func() { recover() }()
			secrets{"x": secret}.lookIn(quiet, "", text)
		}()
		if !quiet.Failed() {
			t.Error("not found:", name)
		}
	}
}

// An app that forgot to lock something is refused, and nothing of it is kept or logged.
func TestReadableThingsAreRefused(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	b64 := base64.StdEncoding.EncodeToString
	entry := `{"n":"day/2026-12-22/1","c":1,"d":{"notes":"felt ashamed 47110815"}}`
	filled := func(text string, size int) string {
		b := make([]byte, size)
		b[0] = 1
		copy(b[1:], text)
		return b64(b)
	}
	long := strings.Repeat(entry, 1000)
	halfLocked := append(random(2048), []byte(long[:2048])...)
	for name, box := range map[string]string{
		"filled up with zeros": filled(entry, 4096), "all text": filled(long, 16384), "in Arabic": filled(strings.Repeat("سُبْحَان ", 1000), 4096),
		"base64 of a locked box": b64([]byte(b64(random(3072)))), "hex": b64([]byte(hex.EncodeToString(random(2048)))),
		"half of it locked": b64(halfLocked), "empty": b64(make([]byte, 65536)),
	} {
		if a := p.save(k, change(newID(), 0, k, box)); a.status != 422 {
			t.Errorf("a box %s was taken", name)
		}
	}
	bareKey := random(32)
	for name, bare := range map[string]string{
		"key": b64(bareKey), "key in hex": b64([]byte(hex.EncodeToString(bareKey))), "key in base64": b64([]byte(b64(bareKey))),
		"recovery code": b64([]byte("2491-650N-2RBH-G68T-3CE1-T7GZ-40D0")), "both codes": b64([]byte("2491-650N-2RBH-G68T-3CE1-T7GZ-40D0 2491-650N-2RBH-G68T-3CE1-T7GZ-40D0")),
		"key in JSON": b64([]byte(`{"accountKey":"` + b64(bareKey) + `","recovery":"2491-650N-2RBH"}`)),
	} {
		for _, field := range []string{"recoveryWrap", "idWrap"} {
			put := setup(vault, k)
			put["replaces"], put[field] = 1, bare
			if a := p.send("PUT", "/api/v2/vault", put, k.header()); a.status != 422 {
				t.Errorf("a bare %s was taken as %s", name, field)
			}
		}
		if a := p.send("POST", "/api/v2/transfers", object{"id": newID(), "box": bare}, k.header()); a.status != 422 {
			t.Errorf("a bare %s was taken as a transfer", name)
		}
	}
	// One field too many: refused by every request that has a body.
	for _, extra := range []string{"accountKey", "recoveryCode", "name", "notes", "date", "email", "password", "Box", "text47110815"} {
		c := change(newID(), 0, k, box(4096))
		c[extra] = "felt ashamed 47110815"
		p.save(k, c).is(422)
		for path, body := range map[string]object{
			"POST /api/v2/records":   {"changes": []object{change(newID(), 0, k, box(4096))}},
			"PUT /api/v2/vault":      setup(vault, k),
			"POST /api/v2/transfers": {"id": newID(), "box": wrap()},
			"PUT /api/v2/move":       {"to": "frozen", "freezeId": freezeA},
		} {
			body[extra] = "felt ashamed 47110815"
			method, path, _ := strings.Cut(path, " ")
			a := p.send(method, path, body, k.header()).is(422)
			if strings.Contains(a.raw, "47110815") {
				t.Error("the answer repeats it")
			}
		}
	}
	// In places where nothing should be.
	where := header{"X-Request-ID": "felt.ashamed.47110815", "User-Agent": "felt ashamed 47110815", "Idempotency-Key": "47110815", "Vault-Write-Token": "ashamed47110815"}
	p.send("GET", "/api/v2/records?note=ashamed47110815", nil, where).is(200)
	p.send("GET", "/api/v2/records/ashamed47110815/older", nil, where).is(422)
	p.send("GET", "/api/v2/ashamed47110815", nil, where).is(404)
	p.send("POST", "/api/v2/records", `{"changes":[{"id":"ashamed47110815`, where)
	p.send("POST", "/api/v2/records", `{"changes":"ashamed47110815"}`, where)

	found := secrets{"entry": []byte("47110815"), "key": bareKey}
	for table, text := range w.everything() {
		found.lookIn(t, "table "+table, text)
	}
	found.lookIn(t, "the log", w.logs.text())
	if one_(w) != 0 {
		t.Error("something was saved")
	}
}

// Chance alone must never refuse a box that is locked.
func TestLockedBoxesAreNeverTakenForReadable(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.VaultMaxBytes = 1 << 30 })
	p, _, k := w.withVault()
	for range 20 {
		list := []object{}
		for range 250 {
			list = append(list, change(newID(), 0, k, box(4096)))
		}
		p.save(k, list...).is(200)
	}
}

// An account with a vault can't send a readable entry any more, not even with an old app.
func TestNoWayRoundTheVault(t *testing.T) {
	oldURL, seen := oldServer(t, nil)
	w := start(t, func(c *platform.Config) { c.OldServerURL = oldURL })
	refused := func(p *person, code string, methods ...string) {
		t.Helper()
		for _, m := range methods {
			for _, path := range []string{"/tracking/prayers", "/customization/x", "/routine/items", "/users/profile", "/users/onboarding", "/prayer-times", "/reference/surahs"} {
				p.send(m, "/api/v1"+path, nil).is(503, code)
			}
		}
		if n := len(seen()); n != 0 {
			t.Fatal(n, "requests reached the old server")
		}
	}
	passes := func(p *person, method string) {
		t.Helper()
		p.send(method, "/api/v1/tracking/prayers", nil).is(201)
		seen()
	}
	every := []string{"GET", "POST", "PUT", "PATCH", "DELETE"}

	locked, _, _ := w.withVault() // has a vault from the first day
	refused(locked, "ACCOUNT_MOVED", every...)

	p := w.person()
	passes(p, "POST")
	p.move("frozen", freezeA).is(200)
	passes(p, "GET") // the app reads what it is about to lock
	refused(p, "ACCOUNT_MOVING", every[1:]...)
	k := newKey(1)
	p.send("PUT", "/api/v2/vault", setup(platform.NewUUID(), k)).is(201)
	passes(p, "GET")
	refused(p, "ACCOUNT_MOVING", every[1:]...)
	// The phone died on the way. The account hasn't moved, so its old app goes on.
	w.sql(`UPDATE move.account SET frozen_until = now() - interval '1 second'`)
	passes(p, "POST")
	w.sql(`UPDATE move.account SET frozen_until = now() + interval '1 hour'`)
	p.move("moved", freezeA, k.header()).is(200)
	refused(p, "ACCOUNT_MOVED", every...)
	p.move("open", nil, k.header()).is(200) // going back is the person's own decision, and needs the key
	passes(p, "POST")
}

// Every column of the vault, with what it holds. If you add one, ask first whether it tells anything
// about an entry, and write it down here and in ENCRYPTION.md.
func TestTheVaultHasNoReadableColumn(t *testing.T) {
	w := start(t)
	want := []string{
		"gone.removed_at", "gone.user_id", "gone.vault_id",
		"older.box", "older.id", "older.key_number", "older.replaced_at", "older.revision", "older.saved_at", "older.user_id",
		"record.box", "record.id", "record.key_number", "record.revision", "record.updated_at", "record.user_id",
		"removal.due_at", "removal.kind", "removal.notified_at", "removal.requested_at", "removal.user_id",
		"transfer.box", "transfer.expires_at", "transfer.id", "transfer.user_id",
		"vault.created_at", "vault.id_wrap", "vault.key_number", "vault.last_revision", "vault.older_bytes", "vault.previous_token_hash", "vault.previous_wrap",
		"vault.recovery_wrap", "vault.removal_held_until", "vault.used_bytes", "vault.user_id", "vault.vault_id", "vault.version",
		"vault.write_token_hash", "vault.written_bytes", "vault.written_on",
	}
	rows, err := w.db.Query(context.Background(), `SELECT table_name || '.' || column_name FROM information_schema.columns WHERE table_schema = 'vault'`)
	must(t, err)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(t, err)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("the vault's columns changed: %v", got)
	}
}

// The server's own code can't open anything: no package in it can lock or unlock.
func TestTheServerHasNoCodeToOpenABox(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", `{{.ImportPath}} {{join .Imports " "}}`, "../../cmd/server", "../...").Output()
	must(t, err)
	for line := range strings.Lines(string(out)) {
		for _, used := range strings.Fields(line)[1:] {
			if slices.Contains([]string{"crypto/aes", "crypto/cipher", "crypto/hkdf", "golang.org/x/crypto/hkdf", "golang.org/x/crypto/chacha20poly1305"}, used) {
				t.Error(strings.Fields(line)[0], "uses", used)
			}
		}
	}
}
