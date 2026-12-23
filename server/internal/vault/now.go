package vault

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// "Now" is one box that the app replaces at every change, so that other devices see it within seconds.
// Once a day the app moves what is in it to the records it belongs to.
//
// A count of saves would show which days were quiet. So this box has a random tag in place of a
// revision, no date stands beside it, and saving it touches no other row of the account. Copies of it
// are made only when the records are saved, once a day, so an app stuck in a loop can't push them out.

// nowAnswer is what GET /v2/records says about it. Key and box are left out when the app has it already.
type nowAnswer struct {
	Tag       string `json:"tag"`
	KeyNumber int    `json:"keyNumber,omitempty"`
	Box       []byte `json:"box,omitempty"`
}

// readNow gives nil when there is none. known is the tag that the app has, or nothing.
func readNow(ctx context.Context, tx pgx.Tx, user string, known []byte) (*nowAnswer, error) {
	var x nowAnswer
	var tag []byte
	err := tx.QueryRow(ctx, `SELECT tag, CASE WHEN tag = $2 THEN 0 ELSE key_number END, CASE WHEN tag = $2 THEN NULL ELSE box END
		FROM vault.now WHERE user_id = $1`, user, known).Scan(&tag, &x.KeyNumber, &x.Box)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	x.Tag = writeID(tag)
	return &x, err
}

// putNow has the same rules as saving a record, with a tag in place of a revision:
//
//	nothing stored                  saved. Also when base isn't null: a restore lost it
//	the stored box is this one      saved, with its tag. So a retry is always safe
//	base is the stored tag          saved
//	anything else                   conflict: read it, join, and send again
func (s *Service) putNow(c *call) error {
	var body struct {
		Base      *string `json:"base"`
		KeyNumber *int    `json:"keyNumber"`
		Box       *string `json:"box"`
	}
	if err := platform.ReadStrict(c.w, c.r, 128<<10, &body); err != nil {
		return err
	}
	var base []byte
	if body.Base != nil {
		var ok bool
		if base, ok = readID(*body.Base); !ok {
			return platform.FieldProblem("base", "Must be null or the tag this change was made from")
		}
	}
	if body.KeyNumber == nil || *body.KeyNumber < 1 {
		return platform.FieldProblem("keyNumber", "Must be at least 1")
	}
	box, problem := readBox(body.Box)
	if problem != "" {
		return platform.FieldProblem("box", problem)
	}
	ctx := c.ctx()
	var tag []byte
	var g string
	err := s.inOneStep(ctx, c.user, func(tx pgx.Tx, v *vaultRow) (err error) {
		if v == nil {
			return errNoVault
		}
		if err := checkToken(v, c.r.Header.Get(tokenHeader)); err != nil {
			return err
		}
		if err := checkKeyNumber(v, *body.KeyNumber); err != nil {
			return err
		}
		if !s.today.allows(v.user, int64(len(box)), dailyTimes*s.cfg.VaultMaxBytes) {
			return tooMuchToday(c.w)
		}
		if tag, err = replaceNow(ctx, tx, v.user, base, *body.KeyNumber, box); err != nil {
			return err
		}
		g, err = generation(ctx, tx)
		return err
	})
	if err != nil {
		return s.explain(ctx, c.user, err)
	}
	if tag == nil {
		return platform.Answer(c.w, http.StatusOK, map[string]any{"status": "conflict", "generation": g}, "")
	}
	return platform.OK(c.w, map[string]any{"status": "saved", "tag": writeID(tag), "generation": g}, "")
}

// replaceNow gives the new tag, or nil for a conflict.
func replaceNow(ctx context.Context, tx pgx.Tx, user string, base []byte, keyNumber int, box []byte) (tag []byte, err error) {
	var present, digest []byte
	var presentKey int
	err = tx.QueryRow(ctx, `SELECT tag, key_number, sha256(box) FROM vault.now WHERE user_id = $1`, user).Scan(&present, &presentKey, &digest)
	sum := sha256.Sum256(box)
	switch {
	case errors.Is(err, pgx.ErrNoRows): // nothing to compare with
	case err != nil:
		return nil, err
	case string(digest) == string(sum[:]) && presentKey == keyNumber:
		return present, nil
	case string(present) != string(base):
		return nil, nil
	}
	if presentKey != 0 && presentKey < keyNumber { // a restore brought it back, and entries may only be there
		if _, err := tx.Exec(ctx, `INSERT INTO vault.now_older (user_id, kind, line, key_number, box)
			SELECT n.user_id, $2, v.line, n.key_number, n.box FROM vault.now n JOIN vault.vault v USING (user_id) WHERE user_id = $1 ON CONFLICT DO NOTHING`, user, restoreCopy); err != nil {
			return nil, err
		}
	}
	tag = make([]byte, 16)
	rand.Read(tag) // never fails: Go stops the program first
	_, err = tx.Exec(ctx, `INSERT INTO vault.now (user_id, tag, key_number, box) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE SET tag = $2, key_number = $3, box = $4`, user, tag, keyNumber, box)
	return tag, err
}

// readBox reads a locked record. problem says what is wrong with it, or nothing.
func readBox(text *string) (box []byte, problem string) {
	if text == nil {
		return nil, "Is missing"
	}
	box, err := base64.StdEncoding.Strict().DecodeString(*text)
	if err != nil || !boxSizes[len(box)] {
		return nil, "Must be 4,096, 16,384 or 65,536 bytes in base64"
	}
	if !looksLocked(box) {
		return nil, "Is not locked"
	}
	return box, ""
}
