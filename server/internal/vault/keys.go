package vault

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// vaultAnswer is the vault as the app sees it.
type vaultAnswer struct {
	VaultID      string          `json:"vaultId"`
	Version      int             `json:"version"`
	KeyNumber    int             `json:"keyNumber"`
	RecoveryWrap []byte          `json:"recoveryWrap"` // Go writes bytes as base64
	PreviousWrap []byte          `json:"previousWrap"` // null when there is none
	EarlierWraps []earlierAnswer `json:"earlierWraps"`
	RemovalDue   *platform.Time  `json:"removalDue"`
	EmailDue     *platform.Time  `json:"emailChangeDue"`
	Generation   string          `json:"generation"`
	// Those beside it (beside.go), only with the account's own vault. An app knows by it that this server can have them.
	Beside *[]vaultAnswer `json:"beside,omitempty"`
}

func (v *vaultRow) answer(generation string) vaultAnswer {
	return vaultAnswer{v.id, v.version, v.keyNumber, v.recoveryWrap, v.previousWrap, v.wayBack(),
		platform.TimeOrNull(v.removalDue), platform.TimeOrNull(v.emailDue), generation, nil}
}

// earlierWrap is the way from one key to the one before it, as the journal kept it.
type earlierWrap struct {
	KeyNumber    int    `json:"key_number"`
	PreviousWrap []byte `json:"previous_wrap"`
}

type earlierAnswer struct {
	KeyNumber    int    `json:"keyNumber"`
	PreviousWrap []byte `json:"previousWrap"`
}

// wayBack gives, after a restore, the wraps that lead from the present key down to the oldest one that
// something here is still locked with. A key from a browser has no way back, and there it ends.
func (v *vaultRow) wayBack() []earlierAnswer {
	list := []earlierAnswer{}
	for _, w := range v.earlierWraps { // the newest first
		if v.lowestKey == nil || w.KeyNumber <= *v.lowestKey || w.PreviousWrap == nil {
			break
		}
		list = append(list, earlierAnswer(w))
	}
	return list
}

func (s *Service) readVault(c *call) error {
	read := func() (*vaultRow, error) {
		return scanVault(s.db.QueryRow(c.ctx(), `SELECT `+vaultColumns+` FROM vault.vault v WHERE v.account = $1 AND CASE WHEN $2 = '' THEN v.user_id = $1 ELSE v.vault_id::text = $2 END`, c.user, c.vaultID))
	}
	v, err := read()
	if v == nil && err == nil {
		if err = s.fillPlace(c.ctx(), c.user); err == nil {
			v, err = read()
		}
	}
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
	answer := v.answer(g)
	if !v.beside() {
		list, err := s.allBeside(c.ctx(), c.user, g)
		if err != nil {
			return err
		}
		answer.Beside = &list
	}
	return platform.OK(c.w, answer, "")
}

// keysBody is what a device sends about its keys, in PUT /v2/vault and in POST /v2/next.
type keysBody struct {
	KeyNumber      *int            `json:"keyNumber"`
	RecoveryWrap   *string         `json:"recoveryWrap"`
	PreviousWrap   json.RawMessage `json:"previousWrap"` // has to be there, and may be null
	WriteTokenHash *string         `json:"writeTokenHash"`
}

// keys is the same, checked.
type keys struct {
	number                     int
	recoveryWrap, previousWrap []byte
	tokenHash                  []byte
}

func (b keysBody) check() (k keys, err error) {
	missing := func(name string) error { return platform.FieldProblem(name, "Is missing") }
	var ok bool
	switch {
	case b.KeyNumber == nil:
		return k, missing("keyNumber")
	case b.RecoveryWrap == nil:
		return k, missing("recoveryWrap")
	case b.PreviousWrap == nil:
		return k, missing("previousWrap")
	case b.WriteTokenHash == nil:
		return k, missing("writeTokenHash")
	}
	if k.number = *b.KeyNumber; k.number < 1 || k.number > 1_000_000 {
		return k, platform.FieldProblem("keyNumber", "Must be at least 1")
	}
	if k.recoveryWrap, ok = readWrap(*b.RecoveryWrap); !ok {
		return k, platform.FieldProblem("recoveryWrap", "Must be a wrapped key: 61 to 256 bytes in base64")
	}
	var previous *string
	if json.Unmarshal(b.PreviousWrap, &previous) != nil {
		return k, platform.FieldProblem("previousWrap", "Must be text or null")
	}
	if previous != nil {
		if k.previousWrap, ok = readWrap(*previous); !ok {
			return k, platform.FieldProblem("previousWrap", "Must be a wrapped key: 61 to 256 bytes in base64")
		}
	}
	k.tokenHash, err = base64.StdEncoding.Strict().DecodeString(*b.WriteTokenHash)
	if err != nil || len(k.tokenHash) != 32 {
		return k, platform.FieldProblem("writeTokenHash", "Must be 32 bytes in base64")
	}
	return k, nil
}

// putVault sets a vault up where there is none. The first request wins, and every other learns that a
// vault exists: a second key for one account would lock entries that the other devices can't open.
//
// The key's number is usually 1. It may be higher when a device puts back a vault that a restore from a
// backup has lost. Changing one that is there goes through next.go.
//
// With "beside" it is for somebody who starts again without their key: the vault there is stays, and this one stands
// beside it (beside.go). Without another vault it is simply the account's.
func (s *Service) putVault(c *call) error {
	var body struct {
		VaultID *string `json:"vaultId"`
		Beside  bool    `json:"beside"`
		keysBody
	}
	if err := platform.ReadStrict(c.w, c.r, 8<<10, &body); err != nil {
		return err
	}
	if body.VaultID == nil {
		return platform.FieldProblem("vaultId", "Is missing")
	}
	id, ok := readUUID(*body.VaultID)
	if !ok {
		return platform.FieldProblem("vaultId", "Must be a UUID")
	}
	k, err := body.check()
	if err != nil {
		return err
	}
	ctx := c.ctx()
	var saved vaultAnswer
	if err := s.fillPlace(ctx, c.user); err != nil {
		return err
	}
	told := false
	err = s.inOneStep(ctx, c.user, func(tx pgx.Tx, v *vaultRow) error {
		exists := platform.Conflict("VAULT_EXISTS", "This account already has a vault")
		place, turn := c.user, 0
		if v != nil {
			if !body.Beside {
				return exists
			}
			var there bool
			var vaults int
			if err := tx.QueryRow(ctx, `SELECT count(*), max(turn) FILTER (WHERE turn < $3) + 1, coalesce(bool_or(vault_id = $2), false) FROM vault.vault WHERE account = $1`, c.user, id, laterTurn).Scan(&vaults, &turn, &there); err != nil {
				return err
			}
			if there {
				return exists
			}
			if vaults >= mostVaults {
				return platform.Conflict("BESIDE_FULL", "This account was started again too often in the last days. There is room once one of its vaults is erased")
			}
			place = c.user + "+" + id
			if v.removalDue == nil { // otherwise the owner has been told that somebody starts again
				if _, err := s.limits.Take(ctx, c.w.Header(), platform.Warnings, c.user); err != nil {
					return err
				}
				if err := leaveNotice(ctx, tx, c.user, "began_beside", nil); err != nil {
					return err
				}
				told = true
			}
		}
		var gone bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vault.gone WHERE user_id = $1 AND vault_id = $2)`, c.user, id).Scan(&gone); err != nil {
			return err
		}
		if gone {
			return platform.Conflict("VAULT_REMOVED", "This vault was removed and can't be set up again")
		}
		// A full database takes no entries from anybody. So the last tenth is for those who are here already.
		var size int64
		if err := tx.QueryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&size); err != nil {
			return err
		}
		if size > s.cfg.DatabaseMaxBytes/10*9 {
			s.log.Error("the database is nearly full, so nobody new gets in", "mb", size>>20)
			return platform.TryAgain("SERVER_FULL", "There is no room for new people right now. Please try again later", time.Hour)
		}
		// It begins with the line before the present one. Otherwise an app that counts wrongly could go through
		// many low ones, and each would push out good copies.
		tag, err := tx.Exec(ctx, `INSERT INTO vault.vault (user_id, vault_id, key_number, recovery_wrap, previous_wrap, write_token_hash, line, turn)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT DO NOTHING`, place, id, k.number, k.recoveryWrap, k.previousWrap, k.tokenHash, time.Now().Unix()/86400/28-1, turn)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return exists
		}
		saved, err = noteKeys(ctx, tx, place)
		return err
	})
	if err != nil {
		return err
	}
	if told {
		s.notify()
	}
	return platform.Answer(c.w, http.StatusCreated, saved, "")
}

// noteKeys is called after each change of the keys. It leaves in the journal what a restore needs to put
// the row back, and gives the vault as the app sees it.
func noteKeys(ctx context.Context, tx pgx.Tx, user string) (a vaultAnswer, err error) {
	v, err := lockVault(ctx, tx, `user_id = $1`, user)
	if err != nil {
		return a, err
	}
	g, err := generation(ctx, tx)
	if err != nil {
		return a, err
	}
	return v.answer(g), journal(ctx, tx, user, "vault_put", map[string]any{
		"vault_id": v.id, "version": v.version, "key_number": v.keyNumber, "recovery_wrap": v.recoveryWrap,
		"previous_wrap": v.previousWrap, "write_token_hash": v.tokenHash, "previous_token_hash": v.previousTokenHash, "last_next": v.lastNext,
	})
}
