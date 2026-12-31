package app_test

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"muhasabah/server/internal/platform"
	"muhasabah/server/migrations"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
)

// Vaults beside the account's own (internal/vault/beside.go): for somebody who has lost their key and starts again.

func besideOf(id string, k key) object {
	o := setup(id, k)
	o["beside"] = true
	return o
}

// startsAgain is somebody without their key: the old vault waits, and a new one stands beside it.
func (p *person) startsAgain() (string, key) {
	p.w.t.Helper()
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	id, k := platform.NewUUID(), newKey(1)
	p.send("PUT", "/api/v2/vault", besideOf(id, k)).is(201)
	return id, k
}

func (p *person) seesBeside() (ids []string) {
	p.w.t.Helper()
	list, there := p.send("GET", "/api/v2/vault", nil).is(200).data()["beside"].([]any)
	if !there {
		p.w.t.Fatal("an app can't tell that this server has vaults beside")
	}
	for _, v := range list {
		ids = append(ids, v.(object)["vaultId"].(string))
	}
	return ids
}

// warned counts the emails that say that something will be erased.
func (p *person) warned() (n int) {
	for _, l := range p.w.mail.to(p.email) {
		if strings.Contains(l.Subject, "will be erased") {
			n++
		}
	}
	return n
}

// Everything that works on a vault works on one beside, and nothing gets from one into the other.
func TestAVaultBesideFromTheFirstMinute(t *testing.T) {
	w := start(t)
	p, old, oldKey := w.withVault()
	oldID := newID()
	p.save(oldKey, change(oldID, 0, oldKey, box(4096))).saved()
	oldNow := p.putNow(oldKey, nil, box(16384)).tag()
	if len(p.seesBeside()) != 0 {
		t.Fatal("there is none yet")
	}
	id, k := p.startsAgain()
	if got := p.seesBeside(); !slices.Equal(got, []string{id}) {
		t.Fatal(got)
	}
	q := p.at(id)
	d := q.send("GET", "/api/v2/vault", nil).is(200).data()
	if _, there := d["beside"]; there || d["vaultId"] != id || d["removalDue"] != nil {
		t.Fatal(d)
	}
	if d := p.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != old || d["removalDue"] == nil {
		t.Fatal("the old one isn't there as before: ", d)
	}

	// Records, Now and older copies.
	rec := newID()
	base := q.save(k, change(rec, 0, k, box(4096))).saved()
	q.save(k, change(rec, base, k, box(4096))).saved()
	tag := q.putNow(k, nil, box(16384)).tag()
	if records, _ := q.all("0"); len(records) != 1 || records[0]["id"] != rec {
		t.Fatal(records)
	}
	if records, _ := p.all("0"); len(records) != 1 || records[0]["id"] != oldID {
		t.Fatal(records)
	}
	if n := p.send("GET", "/api/v2/records", nil, header{"Vault-After": "0"}).is(200).data()["now"].(object); n["tag"] != oldNow {
		t.Fatal("the old vault's Now changed")
	}
	if n := len(q.older(object{"id": rec})); n != 1 {
		t.Fatal("older copies: ", n)
	}
	p.send("POST", "/api/v2/records/older", object{"id": rec}).is(404, "RECORD_NOT_FOUND")

	// Each key opens only its own.
	q.save(oldKey, change(newID(), 0, oldKey, box(4096))).is(403, "WRITE_TOKEN_WRONG")
	p.save(k, change(newID(), 0, k, box(4096))).is(403, "WRITE_TOKEN_WRONG")

	// A code for another device, and a new key.
	q.typesPassword()
	transfer := newID()
	q.send("POST", "/api/v2/transfers", object{"id": transfer, "box": wrap()}, k.header()).is(201)
	p.send("POST", "/api/v2/transfers/collect", object{"id": transfer}).is(404, "TRANSFER_NOT_FOUND")
	q.send("POST", "/api/v2/transfers/collect", object{"id": transfer}).is(200)
	q.send("POST", "/api/v2/transfers/done", object{"id": transfer}).is(200)
	k2 := newKey(2)
	_, a := q.changeKey(k, k2, wrap(), box(16384), ready(newID(), box(4096)))
	a.is(200)
	if d := q.send("GET", "/api/v2/vault", nil).is(200).data(); d["keyNumber"] != float64(2) {
		t.Fatal(d)
	}
	if d := p.send("GET", "/api/v2/vault", nil).is(200).data(); d["keyNumber"] != float64(1) {
		t.Fatal("the old vault got a new key: ", d)
	}
	_ = tag

	// Another account can't reach it by its id, with or without the key.
	other, _, _ := w.withVault()
	if d := other.at(id).send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] == id {
		t.Fatal("somebody else's vault")
	}
	other.at(id).save(k2, change(newID(), 0, k2, box(4096))).is(403, "WRITE_TOKEN_WRONG")
	p.at("nonsense").send("GET", "/api/v2/vault", nil).is(422)
}

// A new device that scans, or is let in, gets the right vault.
func TestLettingInToAVaultBeside(t *testing.T) {
	w := start(t)
	p, _, _ := w.withVault()
	id, k := p.startsAgain()
	n := w.arrives()
	// An app from before this doesn't say that it knows such a vault, so the phone can tell the person
	if p.scans(n).is(200).data()["beside"] != false {
		t.Error("an earlier app is taken for one that knows")
	}
	n = &newcomer{w: w, id: newID(), claim: claim(), from: header{}}
	n.ask("?beside=1").is(201)
	if p.scans(n).is(200).data()["beside"] != true {
		t.Error("the phone doesn't hear that the app knows")
	}
	p.at(id).typesPassword()
	p.at(id).letsIn(n, k, scanBox()).is(200)
	if d := n.ask("/collect").is(200).data(); d["state"] != "ready" || d["vaultId"] != id {
		t.Error("it got another vault", d)
	}
	n.ask("/enter").is(200)
}

func TestTheOneBesideTakesThePlace(t *testing.T) {
	w := start(t)
	p, old, oldKey := w.withVault()
	p.save(oldKey, change(newID(), 0, oldKey, box(4096))).saved()
	id, k := p.startsAgain()
	q := p.at(id)
	rec := newID()
	base := q.save(k, change(rec, 0, k, box(4096))).saved()
	q.save(k, change(rec, base, k, box(4096))).saved()
	k2 := newKey(2)
	relocked := newID()
	_, a := q.changeKey(k, k2, wrap(), box(16384), ready(relocked, box(4096))) // so that aside, older and Now have rows
	a.is(200)
	q.typesPassword()
	q.send("POST", "/api/v2/transfers", object{"id": newID(), "box": wrap()}, k2.header()).is(201)
	q.send("POST", "/api/v2/next", nextBody(newID(), newKey(3), wrap()), k2.header()).is(200)
	before, cursor := q.all("0")

	w.sendMail()
	if n := p.warned(); n != 1 {
		t.Fatal(n, "warnings")
	}
	w.week()
	w.runJobs()
	d := p.send("GET", "/api/v2/vault", nil).is(200).data()
	if d["vaultId"] != id || d["removalDue"] != nil || d["keyNumber"] != float64(2) || len(p.seesBeside()) != 0 {
		t.Fatal(d)
	}
	// It is the same with the header, which its device goes on sending until it knows.
	for _, r := range []*person{p, q} {
		records, c := r.all("0")
		if len(records) != 1 || c != cursor || records[0]["box"] != before[0]["box"] {
			t.Fatal(len(records), c, cursor)
		}
	}
	for _, r := range []*person{p, q} {
		r.save(k2, change(newID(), 0, k2, box(4096))).saved()
	}
	if n := one[int](w, `SELECT count(*) FROM vault.vault WHERE user_id <> account OR turn <> 0`); n != 0 {
		t.Fatal("something is still beside")
	}
	if one[int](w, `SELECT count(*) FROM platform.journal WHERE strpos(user_id, '+') > 0`) != 0 {
		t.Fatal("the journal still has it under the earlier name")
	}
	// Now its key counts for the account.
	w.send("GET", "/api/v2/vault/removal", nil, byKeyHeader(id, k2)).is(200)
	p.send("PUT", "/api/v2/vault", setup(old, oldKey)).is(409)
	p.send("PUT", "/api/v2/vault", besideOf(old, oldKey)).is(409, "VAULT_REMOVED")
	p.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": p.askToDelete()}, k2.header()).is(200)
}

// The heart of the matter. Whoever knows only the password can make a vault beside. Its key must not do a thing that
// they couldn't do without any.
func TestAKeyBesideHasNoSay(t *testing.T) {
	w := start(t)
	p, vault, ownersKey := w.withVault()
	p.save(ownersKey, change(newID(), 0, ownersKey, box(4096))).saved()
	id, k := p.startsAgain()
	w.sendMail()
	due := p.send("GET", "/api/v2/vault", nil).is(200).data()["removalDue"]

	// Erasing the owner's.
	p.typesPassword()
	p.send("POST", "/api/v2/vault/removal", nil, k.header()).is(403, "WRITE_TOKEN_WRONG")
	p.send("POST", "/api/v2/vault/joined", object{"vaultId": vault, "writeToken": ownersKey.token}, k.header(), header{"Vault-Id": id}).is(409, "NOT_BESIDE")
	p.send("POST", "/api/v2/vault/joined", object{"vaultId": vault, "writeToken": k.token}, k.header(), header{"Vault-Id": id}).is(409, "NOT_BESIDE")
	p.send("POST", "/api/v2/vault/joined", object{"vaultId": id, "writeToken": k.token}, k.header()).is(403, "WRITE_TOKEN_WRONG")
	p.send("POST", "/api/v2/vault/joined", object{"vaultId": id, "writeToken": newKey(1).token}, ownersKey.header()).is(403, "WRITE_TOKEN_WRONG")
	p.send("POST", "/api/v2/vault/joined", object{"vaultId": id}, ownersKey.header()).is(422)

	// Deleting the account and changing its address wait, with the notice.
	waits := p.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": p.askToDelete()}, k.header()).is(202).data()["removalDue"]
	if waits == nil {
		t.Fatal("no date")
	}
	thief := "thief_" + short() + "@example.com"
	p.send("POST", "/api/v1/users/email/request", object{"newEmail": thief, "password": goodPassword}).is(200)
	p.send("POST", "/api/v1/users/email/confirm", object{"otp": w.mail.to(thief)[0].Code}, k.header()).is(202)

	// It sees and stops none of that, signed in or not.
	if d := w.send("GET", "/api/v2/vault/removal", nil, byKeyHeader(id, k)).is(200).data(); d["removalDue"] != nil || d["emailChangeDue"] != nil {
		t.Fatal("it is told about the account: ", d)
	}
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(id, k)).is(401)
	p.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(id, k)).is(200)
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, k)).is(403, "WRITE_TOKEN_WRONG")
	if one[int](w, `SELECT count(*) FROM vault.removal WHERE kind = 'account'`) != 1 || one[int](w, `SELECT count(*) FROM accounts.email_change`) != 1 || one[int](w, `SELECT count(*) FROM vault.hold`) != 0 {
		t.Fatal("a key beside stopped something of the account's")
	}

	// The owner's phone stops all of it, signed out as it is.
	p.changePassword(goodPassword, "Thiefs@12345")
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, ownersKey)).is(200)
	if one[int](w, `SELECT (SELECT count(*) FROM vault.removal) + (SELECT count(*) FROM accounts.email_change)`) != 0 {
		t.Fatal("something still waits")
	}
	p.send("POST", "/api/v2/vault/removal", nil).is(409, "REMOVAL_HELD")
	_ = due

	// And the thief's own vault is no obstacle: it can't be larger than one of a new account.
	if got := p.seesBeside(); !slices.Equal(got, []string{id}) {
		t.Fatal(got)
	}
}

// What an account of long standing may hold isn't open to one beside it.
func TestOneBesideHoldsLess(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.VaultNewBytes = 64 << 10 })
	p, _, k := w.withVault()
	w.sql(`UPDATE accounts.account SET created_at = now() - interval '1 year'`)
	many := func(k key) (list []object) {
		for range 20 {
			list = append(list, change(newID(), 0, k, box(4096)))
		}
		return list
	}
	p.save(k, many(k)...).is(200)
	id, k2 := p.startsAgain()
	if r := p.at(id).save(k2, many(k2)...).results()[19]; r["status"] != "full" {
		t.Fatal(r)
	}
	w.sendMail()
	w.week()
	w.runJobs()
	if r := p.save(k2, many(k2)...).results()[19]; r["status"] != "saved" { // it is the account's now
		t.Fatal(r)
	}
}

// Somebody loses the second code as well: each waits its own 14 days, with an email of its own, and there are at most three.
func TestLosingTheSecondCodeToo(t *testing.T) {
	w := start(t)
	p, first, _ := w.withVault()
	second, secondKey := p.startsAgain()
	w.sendMail()
	w.sql(`UPDATE vault.removal SET due_at = due_at - interval '5 days', requested_at = requested_at - interval '5 days', notified_at = notified_at - interval '5 days'`)
	due := p.send("GET", "/api/v2/vault", nil).is(200).data()["removalDue"]
	third := platform.NewUUID()
	if got := p.send("POST", "/api/v2/vault/removal", nil).is(202).data()["removalDue"]; got != due {
		t.Fatal("the account's own date moved: ", got, due)
	}
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.sendMail()
	if n := p.warned(); n != 2 {
		t.Fatal("one for each that began to wait, not ", n)
	}
	p.send("PUT", "/api/v2/vault", besideOf(third, newKey(1))).is(201)
	p.send("PUT", "/api/v2/vault", besideOf(platform.NewUUID(), newKey(1))).is(409, "BESIDE_FULL")
	if one[int](w, `SELECT count(*) FROM vault.removal`) != 2 || one[int](w, `SELECT count(*) FROM vault.removal WHERE notified_at IS NULL`) != 0 {
		t.Fatal("not both wait, or not after their notice")
	}
	d := p.at(second).send("GET", "/api/v2/vault", nil).is(200).data()
	if d["removalDue"] == nil || d["removalDue"] == due {
		t.Fatal("it has 14 days of its own: ", d)
	}

	// The first is erased. The third takes its place, because nobody could open the second, and that goes on waiting.
	w.sql(`UPDATE vault.removal SET due_at = due_at - interval '10 days', requested_at = requested_at - interval '10 days', notified_at = notified_at - interval '10 days'`)
	w.runJobs()
	d = p.send("GET", "/api/v2/vault", nil).is(200).data()
	if d["vaultId"] != third || d["removalDue"] != nil || !slices.Equal(p.seesBeside(), []string{second}) {
		t.Fatal(d)
	}
	// It is found again after all: its own device keeps it.
	p.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(second, secondKey)).is(200)
	w.week()
	w.runJobs()
	if d := p.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != third || !slices.Equal(p.seesBeside(), []string{second}) {
		t.Fatal(d)
	}
	if one[int](w, `SELECT count(*) FROM vault.gone WHERE vault_id = $1`, first) != 1 {
		t.Fatal("the first isn't noted as erased")
	}
}

// The device of a vault beside is told that somebody else started again, and keeps its own.
func TestKeepingAVaultBeside(t *testing.T) {
	w := start(t)
	p, _, _ := w.withVault()
	id, k := p.startsAgain()
	p.send("POST", "/api/v2/vault/removal", nil).is(202) // from another device, which can open neither
	if w.send("GET", "/api/v2/vault/removal", nil, byKeyHeader(id, k)).is(200).data()["removalDue"] == nil {
		t.Fatal("it isn't told")
	}
	p.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(id, k)).is(200)
	if one[int](w, `SELECT count(*) FROM vault.removal`) != 1 || one[int](w, `SELECT count(*) FROM vault.hold`) != 0 {
		t.Fatal("its own wait ends, and only that")
	}
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	if one[int](w, `SELECT count(*) FROM vault.removal`) != 1 {
		t.Fatal("asked again although it was kept")
	}
	w.sendMail()
	w.week()
	w.runJobs()
	if d := p.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != id || d["removalDue"] != nil {
		t.Fatal(d)
	}
}

// A new password ends what somebody who knew the old one could do with a vault beside.
func TestANewPasswordEndsAThiefsVault(t *testing.T) {
	w := start(t)
	owner, vault, ownersKey := w.withVault()
	thief := *owner
	thief.signIn()
	id, k := thief.startsAgain()
	thief.at(id).save(k, change(newID(), 0, k, box(4096))).saved()
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, ownersKey)).is(200)
	owner.changePassword(goodPassword, "Fresh@12345") // signs the others out
	thief.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(id, k)).is(401)
	thief.at(id).save(k, change(newID(), 0, k, box(4096))).is(401)
	// The owner has it opened nowhere, so it goes like anything that nobody can open: with 14 days.
	w.sql(`UPDATE vault.hold SET until = now() - interval '1 second'`)
	owner.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.sendMail()
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(vault, ownersKey)).is(200)
	w.week()
	w.runJobs()
	if d := owner.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != vault || len(d["beside"].([]any)) != 0 {
		t.Fatal(d)
	}
}

// Opened again: everything was sent to the old one, and the one beside goes.
func TestJoined(t *testing.T) {
	w := start(t)
	p, vault, oldKey := w.withVault()
	id, k := p.startsAgain()
	p.at(id).save(k, change(newID(), 0, k, box(4096))).saved()
	w.sendMail()
	body := object{"vaultId": id, "writeToken": k.token}
	for range 2 { // the answer was lost
		p.send("POST", "/api/v2/vault/joined", body, oldKey.header()).is(200)
	}
	w.sendMail()
	if l := w.mail.to(p.email); len(l) != 2 || !strings.Contains(l[1].Subject, "Stopped, nothing changes") {
		t.Fatal(l)
	}
	d := p.send("GET", "/api/v2/vault", nil).is(200).data()
	if d["vaultId"] != vault || d["removalDue"] != nil || len(d["beside"].([]any)) != 0 || one_(w) != 0 {
		t.Fatal(d)
	}
	// A device that was offline can't bring it back.
	p.send("PUT", "/api/v2/vault", besideOf(id, k)).is(409, "VAULT_REMOVED")
	// The deletion of the account isn't stopped by it.
	id, k = platform.NewUUID(), newKey(1)
	p.send("PUT", "/api/v2/vault", besideOf(id, k)).is(201)
	w.sql(`DELETE FROM vault.hold`)
	p.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": p.askToDelete()}).is(202)
	p.send("POST", "/api/v2/vault/joined", object{"vaultId": id, "writeToken": k.token}, oldKey.header()).is(200)
	if one[int](w, `SELECT count(*) FROM vault.removal WHERE kind = 'account'`) != 1 {
		t.Fatal("the deletion was stopped")
	}
}

// Two beside: the second is joined with the first, which was opened with its code.
func TestJoinedIntoOneBeside(t *testing.T) {
	w := start(t)
	p, vault, _ := w.withVault()
	first, firstKey := p.startsAgain()
	second, secondKey := p.startsAgain()
	p.at(first).send("POST", "/api/v2/vault/joined", object{"vaultId": second, "writeToken": secondKey.token}, firstKey.header()).is(200)
	if !slices.Equal(p.seesBeside(), []string{first}) || one[int](w, `SELECT count(*) FROM vault.removal`) != 1 || one[int](w, `SELECT count(*) FROM vault.hold`) != 0 {
		t.Fatal("the account's own must go on waiting, and nothing else")
	}
	_ = vault
}

func TestSettingUpBeside(t *testing.T) {
	w := start(t)
	// Without another vault it is simply the account's.
	p := w.person()
	id, k := platform.NewUUID(), newKey(1)
	p.send("PUT", "/api/v2/vault", besideOf(id, k)).is(201)
	if d := p.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != id {
		t.Fatal(d)
	}
	// The answer was lost, and the app asks again.
	p.send("PUT", "/api/v2/vault", besideOf(id, k)).is(409, "VAULT_EXISTS")
	second := platform.NewUUID()
	p.send("PUT", "/api/v2/vault", besideOf(second, k)).is(201)
	p.send("PUT", "/api/v2/vault", besideOf(second, k)).is(409, "VAULT_EXISTS")
	if !slices.Equal(p.seesBeside(), []string{second}) {
		t.Fatal(p.seesBeside())
	}
	// Whoever doesn't say so gets what they got before.
	p.send("PUT", "/api/v2/vault", setup(platform.NewUUID(), k)).is(409, "VAULT_EXISTS")

	// Many at once: three in all, and each answer is true.
	q, own, _ := w.withVault()
	var made, full atomic.Int32
	together(12, func(int) {
		switch a := q.send("PUT", "/api/v2/vault", besideOf(platform.NewUUID(), newKey(1))); a.status {
		case 201:
			made.Add(1)
		case 409:
			full.Add(1)
		default:
			t.Error(a.status, a.raw)
		}
	})
	if made.Load() != 2 || full.Load() != 10 || len(q.seesBeside()) != 2 || q.send("GET", "/api/v2/vault", nil).data()["vaultId"] != own {
		t.Fatal(made.Load(), full.Load(), q.seesBeside())
	}
}

// The moment at which it takes the place, with its device saving, changing keys and joining all the while. No save
// that was answered is lost, and nobody waits for the other forever.
func TestTakingThePlaceWhileItIsUsed(t *testing.T) {
	w := start(t)
	for round := range 12 {
		p, old, oldKey := w.withVault()
		id, k := p.startsAgain()
		q := p.at(id)
		w.sendMail()
		w.week()
		w.sql(`DELETE FROM platform.job_run`)
		var saved atomic.Int32
		joined := 0
		together(6, func(i int) {
			switch {
			case i == 0:
				w.app.Jobs.RunDue(context.Background())
			case i == 1 && round%3 == 0:
				joined = p.send("POST", "/api/v2/vault/joined", object{"vaultId": id, "writeToken": k.token}, oldKey.header()).status
			case i == 1 && round%3 == 1:
				p.send("PUT", "/api/v2/vault", besideOf(platform.NewUUID(), newKey(1)))
			case i == 1:
				p.send("POST", "/api/v2/vault/removal", nil)
			default:
				for range 5 {
					a := q.save(k, change(newID(), 0, k, box(4096)))
					if a.status == 200 {
						saved.Add(1)
					} else if a.status != 403 && a.status != 404 {
						t.Error(a.status, a.raw)
					}
				}
			}
		})
		if joined == 200 {
			if d := p.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != old {
				t.Fatal(d)
			}
			continue
		}
		if d := p.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != id {
			t.Fatal(round, joined, d)
		}
		if records, _ := p.all("0"); len(records) != int(saved.Load()) {
			t.Fatal(len(records), "are there, and", saved.Load(), "were answered")
		}
	}
	if n := one[int](w, `SELECT count(*) FROM vault.vault b WHERE turn > 0 AND NOT EXISTS (SELECT 1 FROM vault.vault v WHERE v.user_id = b.account)`); n != 0 {
		t.Fatal(n, "stand beside nothing")
	}
}

func TestNothingIsLeftOfAnAccountWithTwo(t *testing.T) {
	w := start(t)
	p, vault, k := w.withVault()
	id, k2 := p.startsAgain()
	q := p.at(id)
	rec := newID()
	base := q.save(k2, change(rec, 0, k2, box(4096))).saved()
	q.save(k2, change(rec, base, k2, box(4096))).saved()
	q.putNow(k2, nil, box(4096)).tag()
	gone, goneKey := platform.NewUUID(), newKey(1)
	p.send("PUT", "/api/v2/vault", besideOf(gone, goneKey)).is(201)
	p.send("POST", "/api/v2/vault/joined", object{"vaultId": gone, "writeToken": goneKey.token}, k.header()).is(200)
	p.typesPassword()
	p.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": p.askToDelete()}, k.header()).is(200)
	w.sendMail()
	for name, text := range w.everything() {
		for _, what := range []string{p.id, vault, id, gone, p.email} {
			if strings.Contains(text, what) && name != "platform.journal" {
				t.Errorf("%s still names %s", name, what)
			}
		}
	}
	if one[int](w, `SELECT count(*) FROM platform.journal WHERE strpos(user_id, $1) = 1 AND (kind <> 'account_deleted' OR state <> '{}')`, p.id) != 0 || one[int](w, `SELECT count(*) FROM vault.vault`)+one_(w) != 0 {
		t.Error("something is left")
	}
}

// The version of the server that is live today, on the tables of this one: a release goes out while it runs, and it is
// what one goes back to. EARLIER_SERVER is its program, as `go build ./cmd/server` made it.
func TestTheServerBeforeOnTheseTables(t *testing.T) {
	program := os.Getenv("EARLIER_SERVER")
	if program == "" {
		t.Skip("EARLIER_SERVER isn't set")
	}
	w := start(t)
	p, vault, oldKey := w.withVault()
	id, k := p.startsAgain()
	p.at(id).save(k, change(newID(), 0, k, box(4096))).saved()
	w.stop()
	db := partsOf(w.name)
	cmd := exec.Command(program)
	cmd.Env = append(os.Environ(), "MODE=test", "DISABLE_EMAIL=true", "PORT=18739", "DATABASE_URL="+databaseURL(w.name), "JWT_SECRET="+secret, "JWT_REFRESH_SECRET="+refreshSecret,
		"DATABASE_URL_ACCOUNTS="+db.Accounts, "DATABASE_URL_VAULT="+db.Vault, "DATABASE_URL_CATALOGUE="+db.Catalogue, "DATABASE_URL_MAIL="+db.Mail, "DATABASE_URL_PLATFORM="+db.Platform)
	cmd.Stdout, cmd.Stderr = w.logs, w.logs
	must(t, cmd.Start())
	defer cmd.Process.Kill()
	w.url = "http://localhost:18739"
	for i := 0; ; i++ {
		if r, err := http.Get(w.url + "/health"); err == nil {
			r.Body.Close()
			break
		} else if i > 100 {
			t.Fatal("it doesn't start: ", w.logs.text())
		}
		time.Sleep(100 * time.Millisecond)
	}
	// It sees only the account's own, and doesn't touch the other. The device of the one beside keeps what it has.
	d := p.at(id).send("GET", "/api/v2/vault", nil).is(200).data()
	if _, there := d["beside"]; there || d["vaultId"] != vault {
		t.Fatal(d)
	}
	p.send("PUT", "/api/v2/vault", besideOf(platform.NewUUID(), newKey(1))).is(422)
	p.at(id).save(k, change(newID(), 0, k, box(4096))).is(403, "WRITE_TOKEN_WRONG")
	rec := newID()
	base := p.save(oldKey, change(rec, 0, oldKey, box(4096))).saved()
	p.save(oldKey, change(rec, base, oldKey, box(4096))).saved()
	p.putNow(oldKey, nil, box(4096)).tag()
	_, a := p.changeKey(oldKey, newKey(2), wrap(), box(4096), ready(newID(), box(4096)))
	a.is(200)
	other, _, otherKey := w.withVault()
	other.save(otherKey, change(newID(), 0, otherKey, box(4096))).saved()
	other.send("POST", "/api/v2/vault/removal", nil).is(202)
	must(t, cmd.Process.Signal(os.Interrupt))
	cmd.Wait()
	w.run()
	if got := p.seesBeside(); !slices.Equal(got, []string{id}) {
		t.Fatal(got)
	}
	p.at(id).save(k, change(newID(), 0, k, box(4096))).saved()
}

// The version before erases the account's own and knows nothing of one beside. The next one puts that right, whether an
// app has asked meanwhile or not.
func TestErasedByTheServerBefore(t *testing.T) {
	w := start(t)
	erased := func(p *person) { w.sql(`DELETE FROM vault.vault WHERE user_id = $1`, p.id) }
	p, _, _ := w.withVault()
	id, _ := p.startsAgain()
	erased(p)
	w.runJobs()
	if d := p.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != id {
		t.Fatal(d)
	}
	q, _, _ := w.withVault()
	id, _ = q.startsAgain()
	erased(q)
	q.send("PUT", "/api/v2/vault", setup(platform.NewUUID(), newKey(1))).is(409, "VAULT_EXISTS")
	if d := q.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != id {
		t.Fatal(d)
	}
}

// Yesterday's copy with somebody's two vaults in it, and what happened since: neither comes back that is gone, and
// neither is lost that is there.
func TestARestoreWithVaultsBeside(t *testing.T) {
	w := start(t)
	pair, err := age.GenerateX25519Identity()
	must(t, err)
	type twoVaults struct {
		*person
		first, beside string
		k, k2         key
	}
	have := func(startsAgain bool) (x twoVaults) {
		x.person, x.first, x.k = w.withVault()
		x.save(x.k, change(newID(), 0, x.k, box(4096))).saved()
		if startsAgain {
			x.beside, x.k2 = x.startsAgain()
			x.at(x.beside).save(x.k2, change(newID(), 0, x.k2, box(4096)), change(newID(), 0, x.k2, box(4096))).is(200)
			x.at(x.beside).putNow(x.k2, nil, box(4096)).tag()
		}
		return x
	}
	same, moved, joined, newKeys, kept, leaves := have(true), have(true), have(true), have(true), have(true), have(true)
	since := have(false)
	w.sendMail()
	copied := w.openCopy(pair)

	// Today.
	since.beside, since.k2 = since.startsAgain()
	since.at(since.beside).save(since.k2, change(newID(), 0, since.k2, box(4096))).saved()
	later := have(true) // signed up today
	moved.erase(moved.k)
	joined.send("POST", "/api/v2/vault/joined", object{"vaultId": joined.beside, "writeToken": joined.k2.token}, joined.k.header()).is(200)
	first := newKeys.k2
	newKeys.k2 = newKey(2)
	_, a := newKeys.at(newKeys.beside).changeKey(first, newKeys.k2, wrap(), box(4096), ready(newID(), box(4096)), ready(newID(), box(4096)))
	a.is(200)
	kept.send("POST", "/api/v2/vault/removal", nil).is(202) // now the one beside waits, too
	w.sendMail()
	kept.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(kept.beside, kept.k2)).is(200)
	leaves.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": leaves.askToDelete()}, leaves.k.header()).is(200)

	r := putInto(t, copied)
	notes, err := r.playBack(w, false)
	must(t, err)
	t.Log(notes)
	r.begin()
	for _, x := range []twoVaults{same, moved, joined, newKeys, kept, since, later} {
		x.w = r
		x.signIn()
	}
	boxes := func(p *person) int { list, _ := p.all("0"); return len(list) }
	for name, x := range map[string]twoVaults{"same": same, "new keys": newKeys, "kept": kept, "since": since, "later": later} {
		d := x.send("GET", "/api/v2/vault", nil).is(200).data()
		if d["vaultId"] != x.first || d["removalDue"] == nil || !slices.Equal(x.seesBeside(), []string{x.beside}) {
			t.Error(name, d)
			continue
		}
		b := x.at(x.beside).send("GET", "/api/v2/vault", nil).is(200).data()
		if b["removalDue"] != nil || b["keyNumber"] != float64(x.k2.number) {
			t.Error(name, b)
		}
		x.at(x.beside).save(x.k2, change(newID(), 0, x.k2, box(4096))).saved()
		x.save(x.k, change(newID(), 0, x.k, box(4096))).saved()
	}
	if n := boxes(same.at(same.beside)); n != 3 {
		t.Error("same: ", n, "boxes")
	}
	// The boxes from before its new key are there, and the way to them.
	if n := boxes(newKeys.at(newKeys.beside)); n != 3 {
		t.Error("new keys: ", n, "boxes")
	}
	newKeys.at(newKeys.beside).save(first, change(newID(), 0, first, box(4096))).is(403, "KEY_REPLACED")
	// It has taken its account's place, with what the copy has of it, and the first one is gone for good.
	if d := moved.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != moved.beside || d["removalDue"] != nil || len(moved.seesBeside()) != 0 || boxes(moved.person) != 2 {
		t.Error("moved: ", d)
	}
	moved.save(moved.k2, change(newID(), 0, moved.k2, box(4096))).saved()
	moved.send("PUT", "/api/v2/vault", besideOf(moved.first, moved.k)).is(409, "VAULT_REMOVED")
	if d := joined.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != joined.first || d["removalDue"] != nil || len(joined.seesBeside()) != 0 {
		t.Error("joined: ", d)
	}
	joined.send("PUT", "/api/v2/vault", besideOf(joined.beside, joined.k2)).is(409, "VAULT_REMOVED")
	if one[int](r, `SELECT count(*) FROM vault.vault WHERE account = $1`, leaves.id) != 0 {
		t.Error("the deleted account is back")
	}
	// It was kept, and nobody asks again.
	kept.send("POST", "/api/v2/vault/removal", nil).is(202)
	if kept.at(kept.beside).send("GET", "/api/v2/vault", nil).is(200).data()["removalDue"] != nil {
		t.Error("kept, and waits again")
	}
	// Each has one notice, and what waited is erased after it.
	r.sendMail()
	if n := same.warned(); n != 1 {
		t.Error(n, "warnings")
	}
	r.week()
	r.runJobs()
	if d := same.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != same.beside || boxes(same.person) != 3 {
		t.Error(d)
	}

	// The present database is lost: only the copy counts, with both.
	lost := putInto(t, copied)
	_, err = lost.playBack(nil, false)
	must(t, err)
	lost.begin()
	moved.w = lost
	moved.signIn()
	if moved.vaultIs(moved.first, moved.k); !slices.Equal(moved.seesBeside(), []string{moved.beside}) || boxes(moved.at(moved.beside)) != 2 {
		t.Error("lost")
	}
}

// before011 takes the step of migration 011 back, over a connection of its own.
func (w *world) before011() {
	w.t.Helper()
	ctx := context.Background()
	db, err := pgx.Connect(ctx, databaseURL(w.name))
	must(w.t, err)
	defer db.Close(ctx)
	_, err = db.Exec(ctx, `ALTER TABLE vault.vault DROP CONSTRAINT vault_account_fkey, DROP COLUMN account, DROP COLUMN turn, DROP COLUMN kept_until,
			ADD CONSTRAINT vault_user_id_fkey FOREIGN KEY (user_id) REFERENCES accounts.account(id) ON DELETE CASCADE;
		ALTER TABLE vault.removal DROP COLUMN account;`)
	must(w.t, err)
	for file, name := range map[string]string{"001": "platform.note", "002": "accounts.delete_user"} {
		found, err := fs.Glob(migrations.Files, file+"_*.sql")
		must(w.t, err)
		text, err := migrations.Files.ReadFile(found[0])
		must(w.t, err)
		was := regexp.MustCompile(`(?s)CREATE FUNCTION (` + regexp.QuoteMeta(name) + `\(.*?END \$\$;)`).FindStringSubmatch(string(text))
		_, err = db.Exec(ctx, `CREATE OR REPLACE FUNCTION `+was[1])
		must(w.t, err)
	}
	tag, err := db.Exec(ctx, `DELETE FROM platform.migration WHERE name LIKE '011%'`)
	must(w.t, err)
	if tag.RowsAffected() != 1 {
		w.t.Fatal("the note about it is somewhere else")
	}
}

// The day it goes live: the tables get their new columns while people have vaults and wait for them to be erased. And
// a copy from before that day comes back.
func TestTheStepToVaultsBeside(t *testing.T) {
	w := start(t)
	pair, err := age.GenerateX25519Identity()
	must(t, err)
	p, vault, k := w.withVault()
	rec := newID()
	base := p.save(k, change(rec, 0, k, box(4096))).saved()
	p.save(k, change(rec, base, k, box(4096))).saved()
	p.putNow(k, nil, box(4096)).tag()
	due := p.send("POST", "/api/v2/vault/removal", nil).is(202).data()["removalDue"]
	w.sendMail()
	w.stop()
	w.before011()
	copied := w.openCopy(pair)

	step := func(w *world) {
		db, err := pgx.Connect(context.Background(), databaseURL(w.name))
		must(t, err)
		defer db.Close(context.Background())
		_, err = platform.Migrate(context.Background(), db, migrations.Files)
		must(t, err)
	}
	step(w)
	w.run()
	d := p.send("GET", "/api/v2/vault", nil).is(200).data()
	if d["vaultId"] != vault || d["removalDue"] != due || len(p.seesBeside()) != 0 {
		t.Fatal(d)
	}
	// Somebody who began to wait before that day gets a vault beside now, and the date stays.
	id, k2 := platform.NewUUID(), newKey(1)
	p.send("PUT", "/api/v2/vault", besideOf(id, k2)).is(201)
	p.at(id).save(k2, change(newID(), 0, k2, box(4096))).saved()

	r := putInto(t, copied)
	_, err = r.playBack(w, false)
	must(t, err)
	step(r)
	r.begin()
	p.w = r
	p.signIn()
	if p.vaultIs(vault, k); !slices.Equal(p.seesBeside(), []string{id}) {
		t.Fatal("the one beside didn't come over")
	}
	p.at(id).save(k2, change(newID(), 0, k2, box(4096))).saved()

	// The other way round: a copy of today, and the present database is from before.
	w.stop()
	p.w = r
	r.stop()
	today := r.openCopy(pair)
	back := putInto(t, today)
	r.sql(`DELETE FROM vault.vault WHERE user_id <> account`)
	r.db.Close()
	r.before011()
	_, err = back.playBack(r, false)
	must(t, err)
	back.begin()
	p.w = back
	p.signIn()
	p.vaultIs(vault, k)
}

// Somebody who knows the password puts a vault beside the owner's, long before the owner loses their key. It must not be
// the account's one day, because then its key could delete the account and change its address at once.
func TestAStrangersVaultIsNotNext(t *testing.T) {
	w := start(t)
	p, _, _ := w.withVault()
	strangers, strangersKey := platform.NewUUID(), newKey(1)
	p.send("PUT", "/api/v2/vault", besideOf(strangers, strangersKey)).is(201)
	// The owner hears of it, because nothing else has told them.
	w.sendMail()
	if l := w.mail.to(p.email); len(l) != 1 || !strings.Contains(l[0].Subject, "A new beginning on your account") {
		t.Fatal(l)
	}
	own, _ := p.startsAgain()
	w.sendMail()
	if l := w.mail.to(p.email); len(l) != 2 || !strings.Contains(l[1].Subject, "will be erased") {
		t.Fatal("one more, and not one for the new vault too: ", l)
	}
	p.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(strangers, strangersKey)).is(200) // and keeps theirs
	w.week()
	w.runJobs()
	if d := p.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != own {
		t.Fatal("the stranger's vault is the account's now")
	}
	if !slices.Equal(p.seesBeside(), []string{strangers}) {
		t.Fatal(p.seesBeside())
	}
	// Without a session its key does nothing, and with one it has no more say than before.
	w.send("DELETE", "/api/v2/vault/removal", nil, byKeyHeader(strangers, strangersKey)).is(401)
	p.send("POST", "/api/v1/auth/delete-account/confirm", object{"otp": p.askToDelete()}, strangersKey.header()).is(202)

	// One that waits to be erased itself never takes the place while there is another, whoever came first.
	q, _, _ := w.withVault()
	first, _ := q.startsAgain()
	q.send("POST", "/api/v2/vault/removal", nil).is(202) // nobody could open the first one either
	second := platform.NewUUID()
	q.send("PUT", "/api/v2/vault", besideOf(second, newKey(1))).is(201)
	w.sendMail()
	w.sql(`UPDATE vault.removal SET due_at = due_at - interval '15 days', notified_at = notified_at - interval '15 days' WHERE user_id = $1`, q.id)
	w.runJobs()
	if d := q.send("GET", "/api/v2/vault", nil).is(200).data(); d["vaultId"] != second || !slices.Equal(q.seesBeside(), []string{first}) {
		t.Fatal(d)
	}
}
