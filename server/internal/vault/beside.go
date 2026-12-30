package vault

import (
	"context"
	"net/http"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// A vault beside. Somebody who has lost their key starts again. The account's vault then waits 14 days to be erased
// (removal.go), and the new one stands beside it from the first minute, with a key and a recovery code of its own. When
// the old one is erased, the new one takes its place. When it is kept, both stay until a device has joined them.
//
// It lies in the same tables, under a user_id of its own: the account's id, a plus sign and the vault's id. So everything
// about records, Now, new keys and older copies works on it as on any vault. A request says which it means with Vault-Id.
//
// The one thing to remember: whoever only knows the password can make one. So its key counts for itself alone, and
// never for the account. It doesn't delete the account, change the address, stop what waits for the account's vault, or
// hold anything (TestAKeyBesideHasNoSay).

// mostVaults an account can have: its own and two beside. A few, because somebody can lose the second code as well.
const mostVaults = 3

// laterTurn is added to the turn of those that were there before the account's vault began to wait. If they were first, a
// stranger with the password could put one there today, and it would be the account's when the owner starts again some day.
const laterTurn = 1000

func (v *vaultRow) beside() bool { return v.user != v.account }

// named reads which vault a request is about. Without the header it is the account's, and so it is when the header fits
// none: then the device sees by the vault's id in the answer that its own is gone.
func (c *call) named(ctx context.Context, s *Service) error {
	c.place = c.user
	text := c.r.Header.Get("Vault-Id")
	if text == "" {
		return nil
	}
	id, ok := readUUID(text)
	if !ok {
		return headerProblem("Vault-Id", "Must be a UUID")
	}
	err := s.db.QueryRow(ctx, `SELECT user_id FROM vault.vault WHERE account = $1 AND vault_id = $2`, c.user, id).Scan(&c.place)
	if err == nil {
		c.vaultID = id
	} else if err == pgx.ErrNoRows {
		err = nil
	}
	return err
}

// inVault is inOneStep for the vault that the request is about. One beside is found by its id: it may take its account's
// place between two requests, or while this one waits for the lock.
func (s *Service) inVault(c *call, fn func(tx pgx.Tx, v *vaultRow) error) error {
	if c.vaultID == "" {
		return s.inOneStep(c.ctx(), c.user, fn)
	}
	return platform.InTransaction(c.ctx(), s.db, func(tx pgx.Tx) error {
		v, err := lockVault(c.ctx(), tx, `vault_id = $1`, c.vaultID)
		if err != nil {
			return err
		}
		if v != nil && v.account != c.user {
			v = nil
		}
		return fn(tx, v)
	})
}

// lockAll locks all vaults of an account, its own first, so that two requests never wait for each other.
func lockAll(ctx context.Context, tx pgx.Tx, account string) (list []*vaultRow, err error) {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM vault.vault WHERE account = $1 ORDER BY turn, user_id FOR UPDATE`, account); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT `+vaultColumns+` FROM vault.vault v WHERE v.account = $1 ORDER BY v.turn, v.user_id`, account)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*vaultRow, error) { return scanVault(row) })
}

// takePlace gives the account's place to one beside it, once that is empty. All of its rows follow. One that nobody could
// open, and that waits to be erased itself, is no good as the account's. Of the others the one whose turn it is.
func takePlace(ctx context.Context, tx pgx.Tx, account string) error {
	tag, err := tx.Exec(ctx, `UPDATE vault.vault SET user_id = $1, turn = 0
		WHERE user_id = (SELECT user_id FROM vault.vault v WHERE account = $1
				ORDER BY EXISTS (SELECT 1 FROM vault.removal r WHERE r.user_id = v.user_id), turn, user_id LIMIT 1)
			AND NOT EXISTS (SELECT 1 FROM vault.vault WHERE user_id = $1)`, account)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	// While the account is held, nothing of it waits. So neither does this one any more.
	if _, err := tx.Exec(ctx, `DELETE FROM vault.removal WHERE user_id = $1 AND EXISTS (SELECT 1 FROM vault.hold WHERE user_id = $1 AND until > now())`, account); err != nil {
		return err
	}
	_, err = noteKeys(ctx, tx, account)
	return err
}

// takePlaces is a net under takePlace. The server's version before this one erases a vault and knows nothing of those beside.
func (s *Service) takePlaces(ctx context.Context) error {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT account FROM vault.vault b WHERE turn > 0 AND NOT EXISTS (SELECT 1 FROM vault.vault v WHERE v.user_id = b.account)`)
	if err != nil {
		return err
	}
	accounts, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, account := range accounts {
		if err == nil {
			err = s.fillPlace(ctx, account)
		}
	}
	return err
}

// fillPlace is that net for one account, for a request that comes before the job.
func (s *Service) fillPlace(ctx context.Context, account string) error {
	return platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := lockAll(ctx, tx, account); err != nil {
			return err
		}
		return takePlace(ctx, tx, account)
	})
}

// allBeside lists the vaults beside the account's, as the app sees them. A new device tries a recovery code on each.
func (s *Service) allBeside(ctx context.Context, account, generation string) ([]vaultAnswer, error) {
	rows, err := s.db.Query(ctx, `SELECT `+vaultColumns+` FROM vault.vault v WHERE v.account = $1 AND v.user_id <> $1 ORDER BY v.turn, v.user_id`, account)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (vaultAnswer, error) {
		v, err := scanVault(row)
		if err != nil {
			return vaultAnswer{}, err
		}
		return v.answer(generation), nil
	})
}

// joined is asked by a device that has opened an earlier vault, and has sent there everything it had in one beside. It
// shows the keys of both. The one beside goes, and nobody wants the other one erased any more: opening it was the answer.
// Without the password, because whoever has both keys has all that is in either.
func (s *Service) joined(c *call) error {
	var body struct {
		VaultID *string `json:"vaultId"`    // the one that goes
		Token   *string `json:"writeToken"` // its write token
	}
	if err := platform.ReadStrict(c.w, c.r, 4<<10, &body); err != nil {
		return err
	}
	if body.VaultID == nil {
		return platform.FieldProblem("vaultId", "Is missing")
	}
	if body.Token == nil {
		return platform.FieldProblem("writeToken", "Is missing")
	}
	id, ok := readUUID(*body.VaultID)
	if !ok {
		return platform.FieldProblem("vaultId", "Must be a UUID")
	}
	ctx := c.ctx()
	stopped := false
	err := platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		all, err := lockAll(ctx, tx, c.user)
		if err != nil {
			return err
		}
		var into, goes *vaultRow
		for _, v := range all {
			if v.id == id {
				goes = v
			} else if v.id == c.vaultID || c.vaultID == "" && !v.beside() {
				into = v
			}
		}
		if into == nil {
			return errNoVault
		}
		if err := checkToken(into, c.r.Header.Get(tokenHeader)); err != nil {
			return err
		}
		if goes == nil { // asked again after a lost answer
			return nil
		}
		if !goes.beside() {
			return platform.Conflict("NOT_BESIDE", "This is the account's own vault")
		}
		if err := checkToken(goes, *body.Token); err != nil {
			return err
		}
		if err := removeVault(ctx, tx, goes, true); err != nil {
			return err
		}
		if into.removalDue == nil {
			return nil
		}
		stopped, err = stopErasing(ctx, tx, into)
		return err
	})
	if err != nil {
		return s.explain(ctx, c.user, err)
	}
	if stopped {
		s.notify()
	}
	return platform.OK(c.w, nil, "")
}

// stopErasing ends the wait of this vault alone, and not that of the account or an address. It says whether there is a notice to send.
func stopErasing(ctx context.Context, tx pgx.Tx, v *vaultRow) (told bool, err error) {
	tag, err := tx.Exec(ctx, `DELETE FROM vault.removal WHERE user_id = $1 AND kind = 'vault'`, v.user)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if !v.beside() && v.emailDue != nil {
		return false, nil // the notice says that nothing changes, and the hold is for when nothing waits
	}
	if !v.beside() {
		return true, hold(ctx, tx, v)
	}
	// No email: it would say that nothing changes, while the account's own vault may still be waiting.
	_, err = tx.Exec(ctx, `UPDATE vault.vault SET kept_until = $2 WHERE user_id = $1`, v.user, time.Now().UTC().Add(holdAfter))
	return false, err
}

// stopBeside is what the key of a vault beside can stop: the erasing of that very vault. And only signed in, so that a new
// password ends it for somebody who shouldn't have been here.
func (s *Service) stopBeside(r *http.Request, tx pgx.Tx, v *vaultRow) error {
	who, err := s.people.Identify(r)
	if err != nil {
		return err
	}
	if who.UserID != v.account {
		return platform.Forbidden("WRITE_TOKEN_WRONG", "This device's key doesn't belong to this account")
	}
	_, err = stopErasing(r.Context(), tx, v)
	return err
}
