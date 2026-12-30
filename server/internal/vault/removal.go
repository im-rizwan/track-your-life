package vault

import (
	"context"
	"encoding/base64"
	"net/http"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// Removing a vault, or the whole account. With the key it happens at once. Without it, it waits 14
// days from the moment the notice was really sent, and any device with the key can stop it, also one
// that is signed out. Without that wait, anyone who got into the mailbox could erase a history.
//
// Everything here takes the vault's lock first, so a stop and the job that removes can't both win.

const (
	removalWait = 14 * 24 * time.Hour
	holdAfter   = 30 * 24 * time.Hour
)

func errHeld() error {
	return platform.Conflict("REMOVAL_HELD", "A device that holds your key stopped this a short while ago. Use that device, or write to support")
}

func (v *vaultRow) held() bool { return v.heldUntil != nil && v.heldUntil.After(time.Now()) }

func (s *Service) startAgain(c *call) error {
	ctx := c.ctx()
	token := c.r.Header.Get(tokenHeader)
	var due time.Time
	erase := func(tx pgx.Tx, v *vaultRow) error {
		if v == nil {
			return errNoVault
		}
		if err := checkToken(v, token); err != nil {
			return err
		}
		if err := c.needPassword(); err != nil {
			return err
		}
		return removeVault(ctx, tx, v, true)
	}
	now := token != ""
	err := error(nil)
	if now {
		err = s.inVault(c, erase)
	} else {
		err = platform.InTransaction(ctx, s.db, func(tx pgx.Tx) (err error) {
			due, err = s.letAllWait(c, tx)
			return err
		})
	}
	if err != nil {
		return s.explain(ctx, c.user, err)
	}
	if now {
		return platform.OK(c.w, nil, "")
	}
	s.notify()
	return platform.Answer(c.w, http.StatusAccepted, map[string]any{"removalDue": platform.Time(due)}, "")
}

// letAllWait is starting again without a key: whoever asks can open none of the account's vaults. So each of them waits,
// those beside it too, and any device can stop it for the one whose key it has. There is one email for all.
func (s *Service) letAllWait(c *call, tx pgx.Tx) (due time.Time, err error) {
	ctx := c.ctx()
	all, err := lockAll(ctx, tx, c.user)
	if err != nil {
		return due, err
	}
	if len(all) == 0 || all[0].beside() {
		return due, errNoVault
	}
	own, some := all[0], false
	if own.held() {
		return due, errHeld()
	}
	for _, v := range all {
		some = some || v.removalDue == nil && !v.held()
	}
	if some { // it will send a warning
		if _, err := s.limits.Take(ctx, c.w.Header(), platform.Warnings, c.user); err != nil {
			return due, err
		}
	}
	if due, err = letWait(ctx, tx, own, "vault"); err != nil {
		return due, err
	}
	ownDue := due
	told := own.removalDue == nil || !own.removalDue.Equal(ownDue)
	if own.removalDue == nil {
		if _, err := tx.Exec(ctx, `UPDATE vault.vault SET turn = turn + $2 WHERE account = $1 AND turn BETWEEN 1 AND $2 - 1`, own.account, laterTurn); err != nil {
			return due, err
		}
	}
	for _, v := range all[1:] {
		if v.removalDue != nil || v.held() {
			continue
		}
		// The same day as the others that begin to wait now, because the email names one.
		until := time.Now().UTC().Add(removalWait).Truncate(time.Second)
		if told {
			until = due
		}
		if _, err := tx.Exec(ctx, `INSERT INTO vault.removal (user_id, kind, due_at) VALUES ($1, 'vault', $2)`, v.user, until); err != nil {
			return due, err
		}
		if !told {
			if err := leaveNotice(ctx, tx, c.user, "vault_removal_waiting", map[string]string{"due": until.Format(time.RFC3339)}); err != nil {
				return due, err
			}
			told, due = true, until
		}
	}
	return ownDue, nil // what the answer names is the account's own vault
}

// removeVault erases every record, older copy, transfer and wrapped key. onPurpose is remembered, so
// that a phone that was offline doesn't send the history back. If it was the account's own, one beside it
// takes its place.
func removeVault(ctx context.Context, tx pgx.Tx, v *vaultRow, onPurpose bool) error {
	if onPurpose {
		if _, err := tx.Exec(ctx, `INSERT INTO vault.gone (user_id, vault_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, v.account, v.id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM vault.vault WHERE user_id = $1`, v.user); err != nil {
		return err
	}
	if err := journal(ctx, tx, v.user, "vault_removed", map[string]any{"vault_id": v.id, "on_purpose": onPurpose}); err != nil || v.beside() {
		return err
	}
	return takePlace(ctx, tx, v.account)
}

// letWait notes a removal for later and leaves the notice about it. Asking again changes nothing and
// doesn't move the date. Only deleting the account takes the place of removing the vault: it is more,
// so it gets a notice and 14 days of its own.
func letWait(ctx context.Context, tx pgx.Tx, v *vaultRow, kind string) (due time.Time, err error) {
	if v.held() {
		return due, errHeld()
	}
	var present string
	err = tx.QueryRow(ctx, `SELECT kind, due_at FROM vault.removal WHERE user_id = $1`, v.user).Scan(&present, &due)
	if err != nil && err != pgx.ErrNoRows {
		return due, err
	}
	if present == kind || present == "account" {
		return due, nil
	}
	due = time.Now().UTC().Add(removalWait).Truncate(time.Second)
	if _, err := tx.Exec(ctx, `INSERT INTO vault.removal (user_id, kind, due_at) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET kind = $2, due_at = $3, put_back = NULL, requested_at = now(), notified_at = NULL`, v.user, kind, due); err != nil {
		return due, err
	}
	notice := "vault_removal_waiting"
	if kind == "account" {
		notice = "account_deletion_waiting"
	}
	return due, leaveNotice(ctx, tx, v.user, notice, map[string]string{"due": due.Format(time.RFC3339)})
}

// MayActNow is asked by Accounts before it deletes someone or changes their address.
func (s *Service) MayActNow(ctx context.Context, user, token string) (bool, error) {
	v, err := scanVault(s.db.QueryRow(ctx, `SELECT `+vaultColumns+` FROM vault.vault v WHERE v.user_id = $1`, user))
	if err != nil || v == nil {
		return err == nil, err
	}
	if token != "" {
		wrong := checkToken(v, token)
		if wrong == nil {
			return true, nil
		}
		// A key beside says nothing about the account: somebody who only knows the password can have made it. So it is
		// as if there were none.
		var beside bool
		raw, _ := base64.StdEncoding.DecodeString(token)
		if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vault.vault WHERE account = $1 AND user_id <> $1 AND write_token_hash = sha256($2))`, user, raw).Scan(&beside); err != nil || !beside {
			if err == nil {
				err = wrong
			}
			return false, err
		}
	}
	if v.held() {
		return false, errHeld()
	}
	return false, nil
}

// DeleteAccountLater is asked by Accounts when the device can't show that it has the key.
func (s *Service) DeleteAccountLater(ctx context.Context, user string) (due time.Time, err error) {
	err = s.inOneStep(ctx, user, func(tx pgx.Tx, v *vaultRow) (err error) {
		if v == nil {
			return platform.TryAgain("TRY_AGAIN", "Something changed meanwhile. Please try again", time.Second)
		}
		due, err = letWait(ctx, tx, v, "account")
		return err
	})
	if err == nil {
		s.notify()
	}
	return due, err
}

// byKey finds a vault for a device that is signed out: by its id and the write token. An unknown
// vault and a wrong token look the same.
func (s *Service) byKey(r *http.Request, fn func(tx pgx.Tx, v *vaultRow) error) error {
	ctx := r.Context()
	id, ok := readUUID(r.Header.Get("Vault-Id"))
	return platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		var v *vaultRow
		if ok {
			var err error
			if v, err = lockVault(ctx, tx, `vault_id = $1`, id); err != nil {
				return err
			}
		}
		if err := checkToken(v, r.Header.Get(tokenHeader)); err != nil {
			return err
		}
		return fn(tx, v)
	})
}

func (s *Service) readRemoval(w http.ResponseWriter, r *http.Request) error {
	answer := struct {
		RemovalDue *platform.Time `json:"removalDue"`
		Kind       string         `json:"kind,omitempty"`
		EmailDue   *platform.Time `json:"emailChangeDue"`
	}{}
	err := s.byKey(r, func(tx pgx.Tx, v *vaultRow) error {
		answer.EmailDue = platform.TimeOrNull(v.emailDue)
		if v.removalDue == nil {
			return nil
		}
		answer.RemovalDue = platform.TimeOrNull(v.removalDue)
		return tx.QueryRow(r.Context(), `SELECT kind FROM vault.removal WHERE user_id = $1`, v.user).Scan(&answer.Kind)
	})
	if err != nil {
		return err
	}
	return platform.OK(w, answer, "")
}

// stopRemoval stops all that is waiting: a removal and a change of address. If something was, asking
// for one again without the key is refused for 30 days, or whoever is in the mailbox would simply ask again.
func (s *Service) stopRemoval(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	stopped := false
	err := s.byKey(r, func(tx pgx.Tx, v *vaultRow) error {
		if v.beside() {
			return s.stopBeside(r, tx, v)
		}
		tag, err := tx.Exec(ctx, `DELETE FROM vault.removal WHERE user_id = $1`, v.user)
		if err != nil {
			return err
		}
		var address bool
		if err := tx.QueryRow(ctx, `SELECT accounts.stop_email_change($1)`, v.user).Scan(&address); err != nil {
			return err
		}
		if stopped = address || tag.RowsAffected() > 0; !stopped {
			return nil
		}
		return hold(ctx, tx, v)
	})
	if err != nil {
		return err
	}
	if stopped {
		s.notify()
	}
	return platform.OK(w, nil, "")
}

// hold lets nothing begin to wait for 30 days, and leaves the notice that something was stopped.
func hold(ctx context.Context, tx pgx.Tx, v *vaultRow) error {
	until := time.Now().UTC().Add(holdAfter)
	if _, err := tx.Exec(ctx, `INSERT INTO vault.hold (user_id, until) VALUES ($1, $2) ON CONFLICT (user_id) DO UPDATE SET until = $2`, v.account, until); err != nil {
		return err
	}
	return leaveNotice(ctx, tx, v.account, "removal_stopped", nil)
}

// RemoveDue is a job: it removes what has waited long enough. Not only the date counts: the notice
// must have been handed over that long ago.
func (s *Service) RemoveDue(ctx context.Context) error {
	const ready = `due_at <= now() AND notified_at <= now() - interval '14 days' + interval '1 hour'`
	rows, err := s.db.Query(ctx, `SELECT user_id FROM vault.removal WHERE `+ready)
	if err != nil {
		return err
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, user := range users {
		err := s.inOneStep(ctx, user, func(tx pgx.Tx, v *vaultRow) error {
			// Look again under the lock: it may have been stopped a moment ago.
			var kind string
			var number *int
			err := tx.QueryRow(ctx, `SELECT kind, put_back FROM vault.removal WHERE user_id = $1 AND `+ready, user).Scan(&kind, &number)
			if err == pgx.ErrNoRows || v == nil {
				return nil
			}
			if err != nil {
				return err
			}
			if kind == "account" {
				_, err = tx.Exec(ctx, `SELECT accounts.delete_user($1)`, user)
				return err
			}
			if kind == "put_back" {
				return putBack(ctx, tx, v, *number)
			}
			return removeVault(ctx, tx, v, true)
		})
		if err != nil {
			return err
		}
	}
	if len(users) > 0 {
		s.log.Info("removals done", "count", len(users))
	}
	if err := s.takePlaces(ctx); err != nil {
		return err
	}
	s.notify() // also for a notice that `backup put-back` has left
	var late int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM vault.removal WHERE notified_at IS NULL AND due_at < now() + interval '13 days'`).Scan(&late); err != nil {
		return err
	}
	if late > 0 {
		s.log.Error("removals wait because their notice can't be sent", "count", late)
	}
	return nil
}
