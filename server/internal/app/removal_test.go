package app_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Removing a vault or an account, and moving one.

// week makes a waiting removal eight days old, notice included.
func (w *world) week() {
	w.t.Helper()
	w.sql(`UPDATE vault.removal SET due_at = due_at - interval '8 days', requested_at = requested_at - interval '8 days', notified_at = notified_at - interval '8 days'`)
}

func (w *world) vaults() int { return one[int](w, `SELECT count(*) FROM vault.vault`) }

func byKeyHeader(vault string, k key) header {
	return header{"Vault-Id": vault, "Vault-Write-Token": k.token}
}

func TestRemovalWithoutTheKeyWaits(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	p.save(k, change(newID(), 0, k, box(4096))).saved()

	due := p.send("POST", "/api/v2/vault/removal", nil).is(202).data()["removalDue"].(string)
	if again := p.send("POST", "/api/v2/vault/removal", nil).is(202).data()["removalDue"]; again != due {
		t.Fatal("asking twice moved the date")
	}
	if p.send("GET", "/api/v2/vault", nil).is(200).data()["removalDue"] != due {
		t.Fatal("the vault doesn't say that it will be removed")
	}
	// Nothing happens while the notice can't be sent, however long that takes.
	w.mail.breakIt(true)
	w.sendMail()
	w.sql(`UPDATE vault.removal SET due_at = due_at - interval '100 days', requested_at = requested_at - interval '100 days'`)
	w.sql(`UPDATE mail.outbox SET created_at = created_at - interval '100 days', next_try_at = now()`)
	w.sendMail()
	w.runJobs()
	if w.vaults() != 1 || one[int](w, `SELECT count(*) FROM mail.outbox`) != 1 {
		t.Fatal("removed without a notice, or the notice was given up")
	}
	if !strings.Contains(w.logs.text(), "removals wait because their notice can't be sent") {
		t.Fatal("nobody would find out")
	}
	// Sent now: seven days from here.
	w.mail.breakIt(false)
	w.sql(`UPDATE mail.outbox SET next_try_at = now()`)
	w.sendMail()
	if l := w.mail.to(p.email); len(l) != 1 || !strings.Contains(l[0].Subject, "will be erased") {
		t.Fatal(l)
	}
	w.runJobs()
	if w.vaults() != 1 {
		t.Fatal("removed right after the notice")
	}
	p.save(k, change(newID(), 0, k, box(4096))).saved() // still in use meanwhile

	// A signed-out device with the key sees it.
	d := w.send("GET", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(200).data()
	if d["kind"] != "vault" || d["removalDue"] == nil {
		t.Fatal(d)
	}
	w.week()
	w.runJobs()
	if w.vaults() != 0 || one_(w) != 0 {
		t.Fatal("not removed after the wait")
	}
	if p.send("GET", "/api/v2/vault", nil).is(404).problem()["lastRemovalAt"] == nil {
		t.Fatal("must read as removed on purpose")
	}
	w.send("GET", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(403)
}

func TestStoppingARemoval(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	// Nothing waits: stopping is fine, and holds nothing.
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(200)
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.sendMail()
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, newKey(1))).is(403, "WRITE_TOKEN_WRONG")
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(200)
	w.sendMail()
	if l := w.mail.to(p.email); len(l) != 2 || !strings.Contains(l[1].Subject, "Nothing will be erased") {
		t.Fatal(l)
	}
	if w.send("GET", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(200).data()["removalDue"] != nil {
		t.Fatal("still waiting")
	}
	p.send("POST", "/api/v2/vault/removal", nil).is(409, "REMOVAL_HELD")
	w.runJobs()
	if w.vaults() != 1 {
		t.Fatal("removed although it was stopped")
	}
	// After 30 days it may be asked again. With the key it was possible all along.
	w.sql(`UPDATE vault.vault SET removal_held_until = now() - interval '1 second'`)
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	p.send("POST", "/api/v2/vault/removal", nil, k.header()).is(200)
	if w.vaults() != 0 || one[int](w, `SELECT count(*) FROM vault.removal`) != 0 {
		t.Fatal("something is left")
	}
}

// The owner's stop and the job at the same moment: one of them wins, never half of each.
func TestStopAgainstTheJob(t *testing.T) {
	w := start(t)
	for range 15 {
		p, vault, k := w.withVault()
		p.send("POST", "/api/v2/vault/removal", nil).is(202)
		w.sendMail()
		w.week()
		w.sql(`DELETE FROM platform.job_run`)
		var status atomic.Int32
		together(2, func(i int) {
			if i == 0 {
				status.Store(int32(w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).status))
			} else {
				w.app.Jobs.RunDue(context.Background())
			}
		})
		exists := one[bool](w, `SELECT EXISTS (SELECT 1 FROM vault.vault WHERE vault_id = $1)`, vault)
		if (status.Load() == 200) != exists {
			t.Fatalf("told %d, vault there: %v", status.Load(), exists)
		}
		if one[int](w, `SELECT count(*) FROM vault.removal`) != 0 {
			t.Fatal("still waiting")
		}
	}
}

// codeFor makes the code to delete an account, as if it had been read from the email.
func (p *person) askToDelete() string {
	p.w.t.Helper()
	p.send("POST", "/api/v1/auth/delete-account/initiate", object{"password": goodPassword}).is(200)
	list := p.w.mail.to(p.email)
	return list[len(list)-1].Code
}

func TestDeletingAnAccountWithAVault(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	path := "/api/v1/auth/delete-account/confirm"
	code := p.askToDelete()
	// A wrong key is a mistake, not a reason to wait: the code stays good.
	p.send("POST", path, object{"otp": code}, newKey(1).header()).is(403, "WRITE_TOKEN_WRONG")
	due := p.send("POST", path, object{"otp": code}).is(202).data()["removalDue"]
	if due == nil {
		t.Fatal("no date")
	}
	p.send("GET", "/api/v1/auth/session", nil).is(200)
	if d := w.send("GET", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(200).data(); d["kind"] != "account" || d["removalDue"] != due {
		t.Fatal(d)
	}
	// Stopped by the phone at home, and then held.
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(200)
	p.send("POST", path, object{"otp": p.askToDelete()}).is(409, "REMOVAL_HELD")

	w.sql(`UPDATE vault.vault SET removal_held_until = NULL`)
	p.send("POST", path, object{"otp": p.askToDelete()}).is(202)
	w.sendMail()
	w.runJobs()
	if one[int](w, `SELECT count(*) FROM "User"`) != 1 {
		t.Fatal("deleted too early")
	}
	w.week()
	w.runJobs()
	if one[int](w, `SELECT count(*) FROM "User"`) != 0 {
		t.Fatal("not deleted after the wait")
	}
	w.sendMail()
	l := w.mail.to(p.email)
	if l[len(l)-1].Subject != "Account Deleted - Muhasabah" {
		t.Fatal("no goodbye")
	}
	p.send("GET", "/api/v2/vault", nil).is(401)
}

// Asking to erase the vault first must not shorten the wait for deleting the account.
func TestDeletingAfterStartingAgain(t *testing.T) {
	w := start(t)
	p, _, _ := w.withVault()
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.sendMail()
	w.sql(`UPDATE vault.removal SET due_at = due_at - interval '6 days', notified_at = notified_at - interval '6 days'`)
	p.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": p.askToDelete()}).is(202)
	if !one[bool](w, `SELECT kind = 'account' AND due_at > now() + interval '6 days 23 hours' AND notified_at IS NULL FROM vault.removal`) {
		t.Fatal("the account's deletion took over the vault's date")
	}
	p.send("POST", "/api/v2/vault/removal", nil).is(202) // and the smaller wish changes nothing
	if one[string](w, `SELECT kind FROM vault.removal`) != "account" {
		t.Fatal("the deletion was replaced")
	}
}

func TestNothingIsLeftOfAnAccount(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	other, _, otherKey := w.withVault()
	other.save(otherKey, change(newID(), 0, otherKey, box(4096))).saved()
	id := newID()
	p.save(k, change(id, 0, k, box(4096))).saved()
	p.save(k, change(id, 1, k, box(4096))).saved()
	p.send("POST", "/api/v2/transfers", object{"id": newID(), "box": wrap()}, k.header()).is(201)
	p.send("PUT", "/api/v2/move", object{"to": "frozen", "freezeId": "0b0e8a63-0b5b-4f0e-9a52-1c2f3d4e5f60"}).is(200)
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	p.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": p.askToDelete()}, k.header()).is(200)
	w.sendMail()

	// Look for the account, its email and its vault in every column of every table. Two places may
	// name it: the note that it was deleted, which a restore needs, and it holds only the id.
	rows, err := w.db.Query(context.Background(), `SELECT table_schema || '.' || quote_ident(table_name), quote_ident(column_name) FROM information_schema.columns
		JOIN information_schema.tables USING (table_schema, table_name) WHERE table_type = 'BASE TABLE' AND table_schema NOT IN ('pg_catalog', 'information_schema')`)
	must(t, err)
	type column struct{ Table, Name string }
	columns, err := pgx.CollectRows(rows, pgx.RowToStructByPos[column])
	must(t, err)
	if len(columns) < 100 {
		t.Fatal("not all tables were looked at")
	}
	for _, c := range columns {
		n := one[int](w, `SELECT count(*) FROM `+c.Table+` WHERE strpos(`+c.Name+`::text, $1) > 0 OR strpos(`+c.Name+`::text, $2) > 0 OR strpos(`+c.Name+`::text, $3) > 0`, p.id, p.email, vault)
		if n > 0 && c.Table != "platform.journal" {
			t.Errorf("%s.%s still names the account", c.Table, c.Name)
		}
	}
	if n := one[int](w, `SELECT count(*) FROM platform.journal WHERE user_id = $1 AND (kind <> 'account_deleted' OR state <> '{}')`, p.id); n > 0 {
		t.Error("the journal holds more than that the account was deleted")
	}
	if one_(w) != 1 {
		t.Error("the other account lost something")
	}
}

// --- Moving ---

const (
	freezeA = "0b0e8a63-0b5b-4f0e-9a52-1c2f3d4e5f60"
	freezeB = "9d1c1f0e-5d7a-4b8e-8f3e-2a1b0c9d8e7f"
)

func (p *person) move(to string, freeze any, more ...header) *answer {
	p.w.t.Helper()
	return p.send("PUT", "/api/v2/move", object{"to": to, "freezeId": freeze}, more...)
}

func TestMovingAnAccount(t *testing.T) {
	w := start(t)
	p := w.person()
	if p.send("GET", "/api/v2/move", nil).is(200).data()["state"] != "open" {
		t.Fatal("not open")
	}
	d := p.move("frozen", freezeA).is(200).data()
	if d["state"] != "frozen" || d["freezeId"] != freezeA || d["frozenUntil"] == nil {
		t.Fatal(d)
	}
	if p.move("frozen", freezeA).is(200).data()["frozenUntil"] != d["frozenUntil"] { // a lost answer
		t.Fatal("asking again moved the time")
	}
	p.move("frozen", freezeB).is(409, "ALREADY_FROZEN") // the other device
	p.move("open", freezeB).is(409, "ALREADY_FROZEN")
	p.move("moved", freezeA).is(403) // no vault, no key

	k := newKey(1)
	p.send("PUT", "/api/v2/vault", setup("6f1c2d3e-4a5b-4c6d-8e7f-90a1b2c3d4e5", k)).is(201)
	p.save(k, change(newID(), 0, k, box(4096))).saved()
	p.move("moved", freezeB, k.header()).is(409, "ALREADY_FROZEN")
	p.move("moved", freezeA, newKey(1).header()).is(403, "WRITE_TOKEN_WRONG")
	for range 2 {
		if p.move("moved", freezeA, k.header()).is(200).data()["state"] != "moved" {
			t.Fatal("not moved")
		}
	}
	p.move("frozen", freezeB).is(409, "ALREADY_MOVED")
	p.move("moved", freezeB, k.header()).is(409, "ALREADY_MOVED")

	// Going back needs the key, and works until the readable copies are gone.
	p.move("open", nil).is(403, "WRITE_TOKEN_REQUIRED")
	p.move("open", nil, k.header()).is(200)
	if w.vaults() != 1 {
		t.Fatal("going back erased the vault")
	}
	p.move("frozen", freezeB).is(200)
	p.move("moved", freezeB, k.header()).is(200)
	w.sql(`UPDATE move.account SET copies_deleted_at = now()`)
	p.move("open", nil, k.header()).is(409, "COPIES_DELETED")
	if p.send("GET", "/api/v2/move", nil).is(200).data()["copiesDeleted"] != true {
		t.Fatal("must say that the copies are gone")
	}
	for _, bad := range []object{{}, {"to": "x"}, {"to": "frozen"}, {"to": "frozen", "freezeId": "x"}, {"to": "frozen", "freezeId": freezeA, "x": 1}} {
		p.send("PUT", "/api/v2/move", bad).is(422)
	}
}

func TestAMoveThatDoesNotFinish(t *testing.T) {
	w := start(t)
	p := w.person()
	p.move("frozen", freezeA).is(200)
	k := newKey(1)
	p.send("PUT", "/api/v2/vault", setup("6f1c2d3e-4a5b-4c6d-8e7f-90a1b2c3d4e5", k)).is(201)
	// The hour runs out.
	w.sql(`UPDATE move.account SET frozen_until = now() - interval '1 second'`)
	if p.send("GET", "/api/v2/move", nil).is(200).data()["state"] != "open" {
		t.Fatal("a dead phone would lock the account")
	}
	p.move("moved", freezeA, k.header()).is(409, "FREEZE_ENDED")
	p.move("frozen", freezeA).is(409, "FREEZE_ENDED")
	// Given up properly: the half-filled vault goes, only with its key, and the same vault may come back.
	p.move("open", freezeA).is(403, "WRITE_TOKEN_REQUIRED")
	p.move("open", freezeA, k.header()).is(200)
	if w.vaults() != 0 || p.send("GET", "/api/v2/vault", nil).is(404).problem()["lastRemovalAt"] != nil {
		t.Fatal("a failed move isn't a removal on purpose")
	}
	p.send("PUT", "/api/v2/vault", setup("6f1c2d3e-4a5b-4c6d-8e7f-90a1b2c3d4e5", k)).is(201)
	// A vault that was there before a freeze is never emptied by giving up, and needs no key for it.
	p.save(k, change(newID(), 0, k, box(4096))).saved()
	p.move("frozen", freezeB).is(200)
	p.move("open", freezeB).is(200)
	if w.vaults() != 1 || one_(w) != 1 {
		t.Fatal("freezing and giving up erased a history")
	}
	// Two devices at once.
	var won atomic.Int32
	together(2, func(i int) {
		if p.move("frozen", []string{freezeA, freezeB}[i]).status == 200 {
			won.Add(1)
		}
	})
	if won.Load() != 1 {
		t.Fatal(won.Load(), "devices are moving the account")
	}
}
