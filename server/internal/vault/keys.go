package vault

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// vaultAnswer is the vault as the app sees it.
type vaultAnswer struct {
	VaultID      string         `json:"vaultId"`
	Version      int            `json:"version"`
	KeyNumber    int            `json:"keyNumber"`
	RecoveryWrap []byte         `json:"recoveryWrap"` // Go writes bytes as base64
	IDWrap       []byte         `json:"idWrap"`
	PreviousWrap []byte         `json:"previousWrap"` // null when there is none
	RemovalDue   *platform.Time `json:"removalDue"`
	EmailDue     *platform.Time `json:"emailChangeDue"`
	Generation   string         `json:"generation"`
	ServerTime   platform.Time  `json:"serverTime"`
}

func (v *vaultRow) answer(generation string) vaultAnswer {
	return vaultAnswer{v.id, v.version, v.keyNumber, v.recoveryWrap, v.idWrap, v.previousWrap,
		platform.TimeOrNull(v.removalDue), platform.TimeOrNull(v.emailDue), generation, platform.Time(time.Now())}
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

// vaultWrite is the body of PUT /v2/vault. The first seven fields have to be there; two may be null.
type vaultWrite struct {
	Replaces       json.RawMessage `json:"replaces"`
	VaultID        *string         `json:"vaultId"`
	KeyNumber      *int            `json:"keyNumber"`
	RecoveryWrap   *string         `json:"recoveryWrap"`
	IDWrap         *string         `json:"idWrap"`
	PreviousWrap   json.RawMessage `json:"previousWrap"`
	WriteTokenHash *string         `json:"writeTokenHash"`
	Password       string          `json:"password"` // only for a new account key
	SetAside       []string        `json:"setAside"` // only at the end of a key change
}

// wanted is the same, checked.
type wanted struct {
	replaces                           *int
	id                                 string
	keyNumber                          int
	recoveryWrap, idWrap, previousWrap []byte
	tokenHash                          []byte
	knowsPassword                      bool
	setAside                           [][]byte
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
	case b.IDWrap == nil:
		return w, missing("idWrap")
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
	if w.idWrap, ok = readWrap(*b.IDWrap); !ok {
		return w, platform.FieldProblem("idWrap", "Must be a wrapped key: 61 to 256 bytes in base64")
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
	if len(b.SetAside) > mostSaved {
		return w, platform.FieldProblem("setAside", fmt.Sprintf("Must hold at most %d ids", mostSaved))
	}
	for i, text := range b.SetAside {
		id, ok := readID(text)
		if !ok {
			return w, platform.FieldProblem(fmt.Sprintf("setAside.%d", i), "Must be 16 bytes in base64url")
		}
		w.setAside = append(w.setAside, id)
	}
	return w, nil
}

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
	if body.Password != "" { // slow, so not while the vault is locked
		if err := s.people.CheckPassword(c.ctx(), c.w.Header(), c.user, body.Password); err != nil {
			return err
		}
		want.knowsPassword = true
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
		"vault_id": v.id, "version": v.version, "key_number": v.keyNumber, "recovery_wrap": v.recoveryWrap, "id_wrap": v.idWrap,
		"previous_wrap": v.previousWrap, "write_token_hash": v.tokenHash, "previous_token_hash": v.previousTokenHash,
		"created_at": v.created.UTC().Format(time.RFC3339Nano),
	}
}

func errPassword() error {
	return platform.Forbidden("PASSWORD_REQUIRED", "Please type your password for this")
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
	tag, err := tx.Exec(c.ctx(), `INSERT INTO vault.vault (user_id, vault_id, key_number, recovery_wrap, id_wrap, previous_wrap, write_token_hash)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING`,
		c.user, want.id, want.keyNumber, want.recoveryWrap, want.idWrap, want.previousWrap, want.tokenHash)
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
	if want.id != v.id {
		return false, platform.FieldProblem("vaultId", "Never changes")
	}
	if *want.replaces != v.version {
		return false, platform.Conflict("VAULT_CHANGED", "The vault changed meanwhile. Read it again")
	}

	switch {
	case want.keyNumber == v.keyNumber+1: // a new account key
		if v.previousWrap != nil {
			return false, platform.Conflict("KEY_CHANGE_UNFINISHED", "The last key change isn't finished yet")
		}
		if want.previousWrap == nil {
			return false, platform.FieldProblem("previousWrap", "A new key has to wrap the one before it")
		}
		// A new key shuts out every other device and ends the recovery code. Someone who only picked up
		// an unlocked phone must not be able to do that.
		if !want.knowsPassword {
			return false, errPassword()
		}
		if bytes.Equal(want.tokenHash, v.tokenHash) {
			return false, platform.FieldProblem("writeTokenHash", "A new key has a new write token")
		}
		_, err = tx.Exec(ctx, `UPDATE vault.vault SET version = version + 1, key_number = $2, recovery_wrap = $3, id_wrap = $4, previous_wrap = $5,
			previous_token_hash = write_token_hash, write_token_hash = $6 WHERE user_id = $1`,
			c.user, want.keyNumber, want.recoveryWrap, want.idWrap, want.previousWrap, want.tokenHash)
		if err != nil {
			return false, err
		}
		return true, leaveNotice(ctx, tx, c.user, "key_changed", nil)

	case want.keyNumber != v.keyNumber:
		return false, platform.FieldProblem("keyNumber", "Must be the present number, or one more for a new key")
	case !bytes.Equal(want.tokenHash, v.tokenHash):
		return false, platform.FieldProblem("writeTokenHash", "Changes only with a new key")

	case want.previousWrap == nil && v.previousWrap != nil: // the key change is finished
		// A record that no device can open would block this for ever. The app asks the person first. The
		// record stays, marked, and is whole again as soon as some device saves it with the present key.
		if len(want.setAside) > 0 {
			if _, err := tx.Exec(ctx, `UPDATE vault.record SET set_aside = true WHERE user_id = $1 AND id = ANY($2) AND key_number < $3`, c.user, want.setAside, v.keyNumber); err != nil {
				return false, err
			}
		}
		var left bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vault.record WHERE user_id = $1 AND key_number < $2 AND NOT set_aside)`, c.user, v.keyNumber).Scan(&left); err != nil {
			return false, err
		}
		if left {
			return false, platform.Conflict("OLD_KEY_IN_USE", "Some records are still locked with the old key")
		}
		// Nobody could open these copies any more.
		if _, err := tx.Exec(ctx, `WITH dropped AS (DELETE FROM vault.older WHERE user_id = $1 AND key_number < $2 RETURNING octet_length(box) AS size)
			UPDATE vault.vault SET older_bytes = older_bytes - (SELECT coalesce(sum(size), 0) FROM dropped) WHERE user_id = $1`, c.user, v.keyNumber); err != nil {
			return false, err
		}
	case !bytes.Equal(want.previousWrap, v.previousWrap):
		return false, platform.FieldProblem("previousWrap", "Changes only with a new key")
	}
	// A new recovery code, or the end of a key change.
	_, err = tx.Exec(ctx, `UPDATE vault.vault SET version = version + 1, recovery_wrap = $2, id_wrap = $3, previous_wrap = $4 WHERE user_id = $1`,
		c.user, want.recoveryWrap, want.idWrap, want.previousWrap)
	return false, err
}
