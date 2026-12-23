package vault

import (
	"context"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// Moving an account from readable entries on the old server to locked ones here. The phone does the
// work; this only keeps the state, so that two devices can't move one account and the old server
// takes no new entries meanwhile. Temporary: goes away with the old server.
//
//	open ── frozen (one hour) ── moved
//	  └────────┘ └──── back ──────┘

const freezeTTL = time.Hour

type moveRow struct {
	state                   string
	freezeID                *string
	frozenAt, until, copies *time.Time
}

type moveAnswer struct {
	State         string         `json:"state"`
	FreezeID      *string        `json:"freezeId"`
	FrozenUntil   *platform.Time `json:"frozenUntil"`
	CopiesDeleted bool           `json:"copiesDeleted"`
}

func (m *moveRow) ended() bool {
	return m != nil && m.state == "frozen" && !m.until.After(time.Now())
}

func (m *moveRow) answer() moveAnswer {
	if m == nil || m.state == "back" || m.ended() { // a freeze ends by itself, so a phone that dies halfway locks nobody out
		return moveAnswer{State: "open"}
	}
	a := moveAnswer{State: m.state, FreezeID: m.freezeID, CopiesDeleted: m.copies != nil}
	if m.state == "frozen" {
		a.FrozenUntil = platform.TimeOrNull(m.until)
	}
	return a
}

func (m *moveRow) forJournal() string {
	if m == nil {
		return "open"
	}
	return m.state
}

const moveColumns = `SELECT state, freeze_id::text, frozen_at, frozen_until, copies_deleted_at FROM move.account WHERE user_id = $1`

func scanMove(row pgx.Row) (*moveRow, error) {
	var m moveRow
	err := row.Scan(&m.state, &m.freezeID, &m.frozenAt, &m.until, &m.copies)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return &m, err
}

func (s *Service) readMove(c *call) error {
	m, err := scanMove(s.db.QueryRow(c.ctx(), moveColumns, c.user))
	if err != nil {
		return err
	}
	return platform.OK(c.w, m.answer(), "")
}

func (s *Service) putMove(c *call) error {
	var body struct {
		To       string  `json:"to"`
		FreezeID *string `json:"freezeId"`
	}
	if err := platform.ReadStrict(c.w, c.r, 4<<10, &body); err != nil {
		return err
	}
	freeze := ""
	if body.FreezeID != nil {
		var ok bool
		if freeze, ok = readUUID(*body.FreezeID); !ok {
			return platform.FieldProblem("freezeId", "Must be a UUID")
		}
	}
	steps := map[string]func(*call, pgx.Tx, *vaultRow, *moveRow, string) error{"frozen": s.freeze, "moved": s.finishMove, "open": s.reopen}
	step, ok := steps[body.To]
	if !ok {
		return platform.FieldProblem("to", "Must be frozen, moved or open")
	}
	ctx := c.ctx()
	var after *moveRow
	err := platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		// There may be no row to lock yet, so the account's own lock stands in for it. The old server
		// takes no part in it: it only reads the state.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('move:' || $1, 0))`, c.user); err != nil {
			return err
		}
		v, err := lockVault(ctx, tx, `user_id = $1`, c.user)
		if err != nil {
			return err
		}
		m, err := scanMove(tx.QueryRow(ctx, moveColumns, c.user))
		if err != nil {
			return err
		}
		if err := step(c, tx, v, m, freeze); err != nil {
			return err
		}
		if after, err = scanMove(tx.QueryRow(ctx, moveColumns, c.user)); err != nil {
			return err
		}
		return journal(ctx, tx, c.user, "move_state", map[string]any{"state": after.forJournal()})
	})
	if err != nil {
		return err
	}
	return platform.OK(c.w, after.answer(), "")
}

func errFreezeEnded() error {
	return platform.Conflict("FREEZE_ENDED", "The hour is over and entries may have come in. Start again from reading")
}

func errOtherFreeze() error {
	return platform.Conflict("ALREADY_FROZEN", "Another device is moving this account")
}

func needsFreezeID(freeze string) error {
	if freeze == "" {
		return platform.FieldProblem("freezeId", "Is missing")
	}
	return nil
}

// freeze: the app chooses the number, so that it can ask again when the answer was lost. One number is
// good for one hour only: entries may have come in after it.
func (s *Service) freeze(c *call, tx pgx.Tx, _ *vaultRow, m *moveRow, freeze string) error {
	if err := needsFreezeID(freeze); err != nil {
		return err
	}
	if m != nil {
		same := m.freezeID != nil && *m.freezeID == freeze
		switch {
		case m.state == "moved":
			return platform.Conflict("ALREADY_MOVED", "This account has already moved")
		case same && (m.ended() || m.state == "back"):
			return errFreezeEnded()
		case same:
			return nil
		case m.state == "frozen" && !m.ended():
			return errOtherFreeze()
		}
	}
	at := time.Now().UTC()
	_, err := tx.Exec(c.ctx(), `INSERT INTO move.account (user_id, state, freeze_id, frozen_at, frozen_until) VALUES ($1, 'frozen', $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE SET state = 'frozen', freeze_id = $2, frozen_at = $3, frozen_until = $4`, c.user, freeze, at, at.Add(freezeTTL))
	return err
}

func (s *Service) finishMove(c *call, tx pgx.Tx, v *vaultRow, m *moveRow, freeze string) error {
	if err := needsFreezeID(freeze); err != nil {
		return err
	}
	if err := checkToken(v, c.r.Header.Get(tokenHeader)); err != nil {
		return err
	}
	if m == nil {
		return errFreezeEnded()
	}
	if m.state == "back" {
		return errFreezeEnded()
	}
	if m.freezeID == nil || *m.freezeID != freeze {
		if m.state == "moved" {
			return platform.Conflict("ALREADY_MOVED", "This account has already moved")
		}
		return errOtherFreeze()
	}
	if m.state == "moved" { // the answer was lost
		return nil
	}
	if m.ended() {
		return errFreezeEnded()
	}
	_, err := tx.Exec(c.ctx(), `UPDATE move.account SET state = 'moved', moved_at = now(), frozen_until = NULL WHERE user_id = $1`, c.user)
	return err
}

// reopen gives up a move, or goes back after one.
func (s *Service) reopen(c *call, tx pgx.Tx, v *vaultRow, m *moveRow, freeze string) error {
	if m == nil || m.state == "back" {
		return nil
	}
	if m.state == "moved" {
		if err := checkToken(v, c.r.Header.Get(tokenHeader)); err != nil {
			return err
		}
		if m.copies != nil {
			return platform.Conflict("COPIES_DELETED", "The readable copies are gone, so there is no way back")
		}
		// The vault stays. The row says that this account may send readable entries again, by its own wish.
		_, err := tx.Exec(c.ctx(), `UPDATE move.account SET state = 'back', freeze_id = NULL WHERE user_id = $1`, c.user)
		return err
	} else {
		if err := needsFreezeID(freeze); err != nil {
			return err
		}
		if m.freezeID == nil || *m.freezeID != freeze {
			return errOtherFreeze()
		}
		// Empty the vault that this move filled, so that the next try starts clean. Never one that was
		// there before the freeze. And only with the key: otherwise freezing and giving up would be a
		// way to erase a history without it.
		if v != nil && !v.created.Before(*m.frozenAt) {
			if err := checkToken(v, c.r.Header.Get(tokenHeader)); err != nil {
				return err
			}
			if err := removeVault(c.ctx(), tx, v, false); err != nil {
				return err
			}
		}
	}
	_, err := tx.Exec(c.ctx(), `DELETE FROM move.account WHERE user_id = $1`, c.user)
	return err
}

// MayPassOn is asked before a request about readable entries goes to the old server. An account with a
// vault never sends a readable entry again: its entries are locked, and nothing may go round that.
//
// Three cases still pass: no vault yet, a move that isn't finished (reading only, while it is frozen),
// and an account that went back after its move.
func (s *Service) MayPassOn(ctx context.Context, user string, reads bool) error {
	var state *string
	var until *time.Time
	var hasVault, filledByMove bool
	err := s.db.QueryRow(ctx, `SELECT m.state, m.frozen_until, v.user_id IS NOT NULL, coalesce(v.created_at >= m.frozen_at, false)
		FROM (SELECT $1::text AS user_id) who LEFT JOIN move.account m USING (user_id) LEFT JOIN vault.vault v USING (user_id)`, user).
		Scan(&state, &until, &hasVault, &filledByMove)
	if err != nil {
		return err
	}
	moved := platform.TryAgain("ACCOUNT_MOVED", "This account's entries are locked now. Please update the app. Your entries are kept on your device until then.", time.Hour)
	switch {
	case state != nil && *state == "back":
		return nil
	case state != nil && *state == "moved":
		return moved
	case state != nil && *state == "frozen" && until.After(time.Now()):
		if reads {
			return nil
		}
		return platform.TryAgain("ACCOUNT_MOVING", "This account is being moved. Please try again in a few minutes.", time.Minute)
	case hasVault && !filledByMove:
		return moved
	}
	return nil
}
