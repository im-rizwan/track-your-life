package app_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// Removing a vault or an account.

// week makes what waits 15 days old, notice included.
func (w *world) week() {
	w.t.Helper()
	w.sql(`UPDATE accounts.email_change SET due_at = due_at - interval '15 days', requested_at = requested_at - interval '15 days', notified_at = notified_at - interval '15 days'`)
	w.sql(`UPDATE vault.removal SET due_at = due_at - interval '15 days', requested_at = requested_at - interval '15 days', notified_at = notified_at - interval '15 days'`)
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
	w.sql(`UPDATE mail.outbox SET created_at = created_at - interval '100 days', next_try_at = now(),
		params = jsonb_build_object('due', (SELECT due_at::text FROM vault.removal))`)
	w.sendMail()
	w.runJobs()
	if w.vaults() != 1 || one[int](w, `SELECT count(*) FROM mail.outbox`) != 1 {
		t.Fatal("removed without a notice, or the notice was given up")
	}
	if !strings.Contains(w.logs.text(), "removals wait because their notice can't be sent") {
		t.Fatal("nobody would find out")
	}
	// Sent now: 14 days from here.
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
	if p.send("GET", "/api/v2/vault", nil).is(404).facts()["lastRemovalAt"] == nil {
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
	if l := w.mail.to(p.email); len(l) != 2 || !strings.Contains(l[1].Subject, "Stopped, nothing changes") {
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
	w.sql(`UPDATE vault.hold SET until = now() - interval '1 second'`)
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	p.typesPassword()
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

	w.sql(`DELETE FROM vault.hold`)
	p.send("POST", path, object{"otp": p.askToDelete()}).is(202)
	w.sendMail()
	w.runJobs()
	if one[int](w, `SELECT count(*) FROM accounts.account`) != 1 {
		t.Fatal("deleted too early")
	}
	w.week()
	w.runJobs()
	if one[int](w, `SELECT count(*) FROM accounts.account`) != 0 {
		t.Fatal("not deleted after the wait")
	}
	w.sendMail()
	l := w.mail.to(p.email)
	if l[len(l)-1].Subject != "Your account is deleted - Muhasabah" {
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
	w.sql(`UPDATE vault.removal SET due_at = due_at - interval '13 days', notified_at = notified_at - interval '13 days'`)
	p.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": p.askToDelete()}).is(202)
	if !one[bool](w, `SELECT kind = 'account' AND due_at > now() + interval '13 days 23 hours' AND notified_at IS NULL FROM vault.removal`) {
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
	p.putNow(k, p.putNow(k, nil, box(4096)).tag(), box(4096)).tag()
	p.typesPassword()
	p.send("POST", "/api/v2/transfers", object{"id": newID(), "box": wrap()}, k.header()).is(201)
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
	if len(columns) < 60 {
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

// Someone who took over the mailbox can reset the password. They must not be able to keep the account.
func TestAStolenMailbox(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	ask := func(address string) string {
		t.Helper()
		w.sql(`DELETE FROM platform.rate_limit`)
		p.send("POST", "/api/v1/users/email/request", object{"newEmail": address, "password": goodPassword}).is(200)
		list := w.mail.to(address)
		return list[len(list)-1].Code
	}
	confirm := func(code string, more ...header) *answer {
		t.Helper()
		return p.send("POST", "/api/v1/users/email/confirm", object{"otp": code}, more...)
	}
	email := func() string { return one[string](w, `SELECT email FROM accounts.account WHERE id = $1`, p.id) }
	first, second := "thief1_"+short()+"@example.com", "thief2_"+short()+"@example.com"

	confirm(ask(first), newKey(1).header()).is(403, "WRITE_TOKEN_WRONG")
	due := confirm(ask(first)).is(202).data()["changeDue"]
	if due == nil || email() != p.email {
		t.Fatal("changed at once")
	}
	if confirm(ask(first)).is(202).data()["changeDue"] != due {
		t.Fatal("asking twice moved the date")
	}
	w.sendMail()
	if l := w.mail.to(p.email); len(l) != 1 || !strings.Contains(l[0].Subject, "another email address") {
		t.Fatal(l)
	}
	// Another address starts its own 14 days and needs its own notice.
	w.sql(`UPDATE accounts.email_change SET due_at = due_at - interval '13 days', notified_at = notified_at - interval '13 days'`)
	confirm(ask(second)).is(202)
	if !one[bool](w, `SELECT due_at > now() + interval '13 days 23 hours' AND notified_at IS NULL FROM accounts.email_change`) {
		t.Fatal("the second address took over the first one's date")
	}
	w.sendMail()
	w.runJobs()
	if email() != p.email {
		t.Fatal("changed before the wait was over")
	}
	// The owner's phone, signed out by the new password, sees it and stops it.
	if d := w.send("GET", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(200).data(); d["emailChangeDue"] == nil || d["removalDue"] != nil {
		t.Fatal(d)
	}
	if p.send("GET", "/api/v2/vault", nil).is(200).data()["emailChangeDue"] == nil {
		t.Fatal("the vault doesn't say it")
	}
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(200)
	confirm(ask(second)).is(409, "REMOVAL_HELD")
	p.send("POST", "/api/v2/vault/removal", nil).is(409, "REMOVAL_HELD")
	w.week()
	w.runJobs()
	if email() != p.email {
		t.Fatal("changed although it was stopped")
	}

	// Nobody stops it, and it happens. Its old address is told.
	w.sql(`DELETE FROM vault.hold`)
	confirm(ask(second)).is(202)
	w.week() // not yet: the notice was never handed over
	w.runJobs()
	if email() != p.email {
		t.Fatal("changed without a notice")
	}
	w.sendMail()
	w.sql(`UPDATE accounts.email_change SET notified_at = now() - interval '15 days'`)
	w.runJobs()
	if email() != second {
		t.Fatal("not changed after the wait")
	}
	w.sendMail()
	l := w.mail.to(p.email)
	if l[len(l)-1].Subject != "Your email address was changed - Muhasabah" {
		t.Fatal(l[len(l)-1].Subject)
	}

	// With the key it happens at once, and so it does without a vault.
	mine := "mine_" + short() + "@example.com"
	confirm(ask(mine), k.header()).is(200)
	if email() != mine {
		t.Fatal("the owner had to wait")
	}
}

// Stopping and changing the address at the same moment: one of them wins, never half of each.
func TestStopAgainstTheAddressJob(t *testing.T) {
	w := start(t)
	for range 15 {
		p, vault, k := w.withVault()
		thief := "thief_" + short() + "@example.com"
		p.send("POST", "/api/v1/users/email/request", object{"newEmail": thief, "password": goodPassword}).is(200)
		p.send("POST", "/api/v1/users/email/confirm", object{"otp": w.mail.to(thief)[0].Code}).is(202)
		w.sendMail()
		w.week()
		w.sql(`DELETE FROM platform.job_run`)
		together(2, func(i int) {
			if i == 0 {
				w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(200)
			} else {
				w.app.Jobs.RunDue(context.Background())
			}
		})
		held := one[bool](w, `SELECT EXISTS (SELECT 1 FROM vault.hold WHERE user_id = $1)`, p.id)
		changed := one[bool](w, `SELECT email = $2 FROM accounts.account WHERE id = $1`, p.id, thief)
		if held == changed {
			t.Fatalf("stopped: %v, changed: %v", held, changed)
		}
	}
}

// Stopping counts for the account. Otherwise whoever is in the mailbox would only need a new vault to ask again.
func TestTheHoldOutlivesTheVault(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(200)
	p.typesPassword()
	p.send("POST", "/api/v2/vault/removal", nil, k.header()).is(200) // with the key it may go at once
	p.send("PUT", "/api/v2/vault", setup(platform.NewUUID(), newKey(1))).is(201)
	p.send("POST", "/api/v2/vault/removal", nil).is(409, "REMOVAL_HELD")
	w.sql(`UPDATE vault.hold SET until = now() - interval '1 second'`)
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
}
