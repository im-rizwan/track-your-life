package vault

import (
	"net/http"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// A transfer brings the account key to a new device: the old phone locks it with a one-time code and
// leaves it here for ten minutes, and the person types the code into the new one. The server never
// sees the code, only a number worked out from it.

const (
	transferTTL   = 10 * time.Minute
	mostTransfers = 3
)

// wrongCodes: more than ten codes that don't exist, in 15 minutes, and the account has to wait.
var wrongCodes = platform.Rule{Name: "transfer-user", Max: 10, FailedOnly: true, Message: "Too many wrong codes, please try again later."}

func (s *Service) leaveTransfer(c *call) error {
	var body struct {
		ID  *string `json:"id"`
		Box *string `json:"box"`
	}
	if err := platform.ReadStrict(c.w, c.r, 8<<10, &body); err != nil {
		return err
	}
	if body.ID == nil {
		return platform.FieldProblem("id", "Is missing")
	}
	if body.Box == nil {
		return platform.FieldProblem("box", "Is missing")
	}
	id, ok := readID(*body.ID)
	if !ok {
		return platform.FieldProblem("id", "Must be 16 bytes in base64url")
	}
	box, ok := readWrap(*body.Box)
	if !ok {
		return platform.FieldProblem("box", "Must be a wrapped key: 61 to 256 bytes in base64")
	}
	ctx := c.ctx()
	expires := time.Now().UTC().Add(transferTTL)
	err := s.inOneStep(ctx, c.user, func(tx pgx.Tx, v *vaultRow) error {
		if v == nil {
			return errNoVault
		}
		if err := checkToken(v, c.r.Header.Get(tokenHeader)); err != nil {
			return err
		}
		if err := c.needPassword(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM vault.transfer WHERE user_id = $1 AND expires_at <= now()`, c.user); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO vault.transfer (user_id, id, box, expires_at) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, c.user, id, box, expires)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return platform.Conflict("TRANSFER_EXISTS", "This code is already waiting")
		}
		// At most three wait. A fourth replaces the oldest.
		_, err = tx.Exec(ctx, `DELETE FROM vault.transfer WHERE user_id = $1 AND id NOT IN
			(SELECT id FROM vault.transfer WHERE user_id = $1 ORDER BY expires_at DESC LIMIT $2)`, c.user, mostTransfers)
		return err
	})
	if err != nil {
		return s.explain(ctx, c.user, err)
	}
	return platform.Answer(c.w, http.StatusCreated, map[string]any{"expiresAt": platform.Time(expires)}, "")
}

// collectTransfer can be repeated until the new device says that it has the key, so that a lost answer doesn't lose the key.
func (s *Service) collectTransfer(c *call) error {
	id, err := readIDBody(c)
	if err != nil {
		return err
	}
	count, err := s.limits.Take(c.ctx(), c.w.Header(), wrongCodes, c.user)
	if err != nil {
		return err
	}
	var box []byte
	err = s.db.QueryRow(c.ctx(), `SELECT box FROM vault.transfer WHERE user_id = $1 AND id = $2 AND expires_at > now()`, c.user, id).Scan(&box)
	if err == pgx.ErrNoRows {
		// Unknown, expired, used or somebody else's: all look the same.
		return platform.NotFound("TRANSFER_NOT_FOUND", "This code is wrong or has run out")
	}
	if err != nil {
		return err
	}
	count.Settle(c.ctx(), http.StatusOK)
	return platform.OK(c.w, map[string]any{"box": box}, "")
}

func (s *Service) transferDone(c *call) error {
	id, err := readIDBody(c)
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(c.ctx(), `DELETE FROM vault.transfer WHERE user_id = $1 AND id = $2`, c.user, id); err != nil {
		return err
	}
	return platform.OK(c.w, nil, "")
}
