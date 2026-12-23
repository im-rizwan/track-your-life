package vault

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// vaultAnswer is the vault as the app sees it.
type vaultAnswer struct {
	VaultID      string         `json:"vaultId"`
	Version      int            `json:"version"`
	KeyNumber    int            `json:"keyNumber"`
	RecoveryWrap []byte         `json:"recoveryWrap"` // Go writes bytes as base64
	PreviousWrap []byte         `json:"previousWrap"` // null when there is none
	RemovalDue   *platform.Time `json:"removalDue"`
	EmailDue     *platform.Time `json:"emailChangeDue"`
	Generation   string         `json:"generation"`
}

func (v *vaultRow) answer(generation string) vaultAnswer {
	return vaultAnswer{v.id, v.version, v.keyNumber, v.recoveryWrap, v.previousWrap,
		platform.TimeOrNull(v.removalDue), platform.TimeOrNull(v.emailDue), generation}
}

func (s *Service) readVault(c *call) error {
	v, err := scanVault(s.db.QueryRow(c.ctx(), `SELECT `+vaultColumns+` FROM vault.vault v WHERE v.user_id = $1`, c.user))
	if err != nil {
		return err
	}
	if v == nil {
		return s.noVault(c.ctx(), c.user)
	}
	g, err := generation(c.ctx(), s.db)
	if err != nil {
		return err
	}
	return platform.OK(c.w, v.answer(g), "")
}

// vaultWrite is the body of PUT /v2/vault. All but the last have to be there; two may be null.
type vaultWrite struct {
	Replaces       json.RawMessage `json:"replaces"`
	VaultID        *string         `json:"vaultId"`
	KeyNumber      *int            `json:"keyNumber"`
	RecoveryWrap   *string         `json:"recoveryWrap"`
	PreviousWrap   json.RawMessage `json:"previousWrap"`
	WriteTokenHash *string         `json:"writeTokenHash"`
	Leaving        int             `json:"leaving"` // only at the end of a key change: records that nobody could open
}

// wanted is the same, checked.
type wanted struct {
	replaces                   *int
	id                         string
	keyNumber                  int
	recoveryWrap, previousWrap []byte
	tokenHash                  []byte
	leaving                    int
}

func (b vaultWrite) check() (w wanted, err error) {
	missing := func(name string) error { return platform.FieldProblem(name, "Is missing") }
	var ok bool
	switch {
	case b.Replaces == nil:
		return w, missing("replaces")
	case b.VaultID == nil:
		return w, missing("vaultId")
	case b.KeyNumber == nil:
		return w, missing("keyNumber")
	case b.RecoveryWrap == nil:
		return w, missing("recoveryWrap")
	case b.PreviousWrap == nil:
		return w, missing("previousWrap")
	case b.WriteTokenHash == nil:
		return w, missing("writeTokenHash")
	}
	if json.Unmarshal(b.Replaces, &w.replaces) != nil {
		return w, platform.FieldProblem("replaces", "Must be a whole number or null")
	}
	if w.id, ok = readUUID(*b.VaultID); !ok {
		return w, platform.FieldProblem("vaultId", "Must be a UUID")
	}
	if w.keyNumber = *b.KeyNumber; w.keyNumber < 1 || w.keyNumber > 1_000_000 {
		return w, platform.FieldProblem("keyNumber", "Must be at least 1")
	}
	if w.recoveryWrap, ok = readWrap(*b.RecoveryWrap); !ok {
		return w, platform.FieldProblem("recoveryWrap", "Must be a wrapped key: 61 to 256 bytes in base64")
	}
	var previous *string
	if json.Unmarshal(b.PreviousWrap, &previous) != nil {
		return w, platform.FieldProblem("previousWrap", "Must be text or null")
	}
	if previous != nil {
		if w.previousWrap, ok = readWrap(*previous); !ok {
			return w, platform.FieldProblem("previousWrap", "Must be a wrapped key: 61 to 256 bytes in base64")
		}
	}
	w.tokenHash, err = base64.StdEncoding.Strict().DecodeString(*b.WriteTokenHash)
	if err != nil || len(w.tokenHash) != 32 {
		return w, platform.FieldProblem("writeTokenHash", "Must be 32 bytes in base64")
	}
	if w.leaving = b.Leaving; w.leaving < 0 {
		return w, platform.FieldProblem("leaving", "Must be 0 or more")
	}
	return w, nil
}

// newKeys: each one sends an email, and nobody needs more in a day.
var newKeys = platform.Rule{Name: "new-key-user", Max: 4, Day: true, Message: "Too many new keys today, please try again tomorrow."}

// putVault has four uses: first setup, a new recovery code, a new account key, and the end of a key
// change. Which one it is follows from `replaces` and `keyNumber`.
func (s *Service) putVault(c *call) error {
	var body vaultWrite
	if err := platform.ReadStrict(c.w, c.r, 8<<10, &body); err != nil {
		return err
	}
	want, err := body.check()
	if err != nil {
		return err
	}
	status := http.StatusOK
	if want.replaces == nil {
		status = http.StatusCreated
	}
	var saved *vaultRow
	var g string
	newKey := false
	err = s.inOneStep(c.ctx(), c.user, func(tx pgx.Tx, v *vaultRow) error {
		if want.replaces == nil {
			err = s.setUp(c, tx, v, want)
		} else {
			newKey, err = s.changeKeys(c, tx, v, want)
		}
		if err != nil {
			return err
		}
		if saved, err = lockVault(c.ctx(), tx, `user_id = $1`, c.user); err != nil {
			return err
		}
		if g, err = generation(c.ctx(), tx); err != nil {
			return err
		}
		return journal(c.ctx(), tx, c.user, "vault_put", saved.forJournal())
	})
	if err != nil {
		return s.explain(c.ctx(), c.user, err)
	}
	if newKey {
		s.notify()
	}
	return platform.Answer(c.w, status, saved.answer(g), "")
}

// forJournal is what a restore needs to put the row back.
func (v *vaultRow) forJournal() map[string]any {
	return map[string]any{
		"vault_id": v.id, "version": v.version, "key_number": v.keyNumber, "recovery_wrap": v.recoveryWrap,
		"previous_wrap": v.previousWrap, "write_token_hash": v.tokenHash, "previous_token_hash": v.previousTokenHash,
	}
}

// setUp makes the vault. The first request wins, and every other learns that a vault exists: a second
// key for one account would lock entries that the other devices can't open.
//
// The key's number is usually 1. It may be higher when a device puts back a vault that a restore
// from a backup has lost.
func (s *Service) setUp(c *call, tx pgx.Tx, v *vaultRow, want wanted) error {
	exists := platform.Conflict("VAULT_EXISTS", "This account already has a vault")
	if v != nil {
		return exists
	}
	var gone bool
	if err := tx.QueryRow(c.ctx(), `SELECT EXISTS (SELECT 1 FROM vault.gone WHERE user_id = $1 AND vault_id = $2)`, c.user, want.id).Scan(&gone); err != nil {
		return err
	}
	if gone {
		return platform.Conflict("VAULT_REMOVED", "This vault was removed and can't be set up again")
	}
	tag, err := tx.Exec(c.ctx(), `INSERT INTO vault.vault (user_id, vault_id, key_number, recovery_wrap, previous_wrap, write_token_hash)
		VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`,
		c.user, want.id, want.keyNumber, want.recoveryWrap, want.previousWrap, want.tokenHash)
	if err == nil && tag.RowsAffected() == 0 {
		return exists
	}
	return err
}

func (s *Service) changeKeys(c *call, tx pgx.Tx, v *vaultRow, want wanted) (newKey bool, err error) {
	ctx := c.ctx()
	if v == nil {
		return false, errNoVault
	}
	if err := checkToken(v, c.r.Header.Get(tokenHeader)); err != nil {
		return false, err
	}
	if err := c.needPassword(); err != nil {
		return false, err
	}
	if want.id != v.id {
		return false, platform.FieldProblem("vaultId", "Never changes")
	}
	if *want.replaces != v.version {
		return false, platform.Conflict("VAULT_CHANGED", "The vault changed meanwhile. Read it again")
	}

	switch {
	case want.keyNumber > v.keyNumber: // a new account key
		// Usually one more. It is several more when this server has lost key changes in a restore, and a
		// phone brings it up to date. Only then may it come on top of a change that isn't finished:
		// otherwise nobody could open the records of the key before the last, if that phone breaks.
		if v.previousWrap != nil && want.keyNumber == v.keyNumber+1 {
			return false, platform.Conflict("KEY_CHANGE_UNFINISHED", "The last key change isn't finished yet")
		}
		if want.previousWrap == nil {
			return false, platform.FieldProblem("previousWrap", "A new key has to wrap the one before it")
		}
		if bytes.Equal(want.tokenHash, v.tokenHash) {
			return false, platform.FieldProblem("writeTokenHash", "A new key has a new write token")
		}
		if _, err := s.limits.Take(ctx, c.w.Header(), newKeys, c.user); err != nil {
			return false, err
		}
		_, err = tx.Exec(ctx, `UPDATE vault.vault SET version = version + 1, key_number = $2, recovery_wrap = $3, previous_wrap = $4,
			previous_token_hash = write_token_hash, write_token_hash = $5 WHERE user_id = $1`,
			c.user, want.keyNumber, want.recoveryWrap, want.previousWrap, want.tokenHash)
		if err != nil {
			return false, err
		}
		return true, leaveNotice(ctx, tx, c.user, "key_changed", nil)

	case want.keyNumber < v.keyNumber:
		return false, checkKeyNumber(v, want.keyNumber)
	case !bytes.Equal(want.tokenHash, v.tokenHash):
		return false, platform.FieldProblem("writeTokenHash", "Changes only with a new key")
	case want.previousWrap == nil && v.previousWrap != nil:
		if err := endKeyChange(ctx, tx, v, want.leaving); err != nil {
			return false, err
		}
	case !bytes.Equal(want.previousWrap, v.previousWrap):
		return false, platform.FieldProblem("previousWrap", "Changes only with a new key")
	}
	// A new recovery code, or the end of a key change.
	_, err = tx.Exec(ctx, `UPDATE vault.vault SET version = version + 1, recovery_wrap = $2, previous_wrap = $3 WHERE user_id = $1`,
		c.user, want.recoveryWrap, want.previousWrap)
	return false, err
}

// endKeyChange deletes everything that is still under an older key. By then the app has saved each
// record again under the new one, with a new id.
//
// The server can't tell which old record became which new one, but it can count. If fewer are there
// than before, a mistake in the app would erase entries for good, so it is refused, unless the app says
// how many it leaves behind: those that no device could open. It asks the person first.
func endKeyChange(ctx context.Context, tx pgx.Tx, v *vaultRow, leaving int) error {
	var before, there int
	if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE key_number < $2), count(*) FILTER (WHERE key_number = $2) FROM vault.record WHERE user_id = $1`,
		v.user, v.keyNumber).Scan(&before, &there); err != nil {
		return err
	}
	if there+leaving < before {
		p := platform.Conflict("OLD_KEY_IN_USE", "Fewer records are locked with the new key than there were before")
		p.Facts = map[string]any{"before": before, "there": there}
		return p
	}
	for _, sql := range []string{
		`DELETE FROM vault.record WHERE user_id = $1 AND key_number < $2`, // their older copies go with them
		`DELETE FROM vault.older WHERE user_id = $1 AND key_number < $2`,
		`DELETE FROM vault.now WHERE user_id = $1 AND key_number < $2`,
		`DELETE FROM vault.now_older WHERE user_id = $1 AND key_number < $2`,
	} {
		if _, err := tx.Exec(ctx, sql, v.user, v.keyNumber); err != nil {
			return err
		}
	}
	return nil
}
