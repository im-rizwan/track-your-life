package vault

import (
	"context"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// Older copies are the net under a mistake in the app, which could otherwise lock rubbish over good
// entries. A box, and Now too, has at most four:
//
//	last   what it was before the last time it was replaced
//	week   the one before that, as it stood at one request in seven
//	line   what it was when a line replaced it, for the two highest lines
//
// A date beside them would show who was up for Fajr, so each has only the number of the line it was made
// after. When a new line comes, those of the lowest number go, for the whole account.
const (
	lastCopy    = 1 // 2 is the weekly one
	lineCopy    = 3
	restoreCopy = 4 // of Now only: it was locked with an older key, that a restore had brought back
)

// copies makes the older copies for one save.
type copies struct {
	s                *Service
	v                *vaultRow
	line             int  // the line that counts from this save on
	newLine, forLine bool // it begins one, or belongs to the one that has just begun
}

func (s *Service) copiesFor(v *vaultRow, line *int) copies {
	c := copies{s: s, v: v, line: v.line}
	if line != nil {
		c.newLine = *line > v.line
		c.forLine = *line >= v.line
		c.line = max(*line, v.line)
	}
	return c
}

// make copies the records that are about to be replaced, and Now. It gives the names of what may not be
// copied again in the next 16 hours, to remember once everything is really stored.
func (c copies) make(ctx context.Context, tx pgx.Tx, ids [][]byte, revision int64) (made []string, err error) {
	// An app stuck in a loop must not push the good ones out.
	lately := func(name string) bool {
		if c.s.copied.has(name) {
			return true
		}
		made = append(made, name)
		return false
	}
	if c.forLine {
		if err := c.copy(ctx, tx, lineCopy, ids, true); err != nil {
			return nil, err
		}
	} else {
		seventh := revision%1000%7 == 0 && !lately(c.v.user+" week")
		if seventh {
			if err := c.keepForAWeek(ctx, tx, ids); err != nil {
				return nil, err
			}
		}
		var wanted [][]byte
		for _, id := range ids {
			if !lately(c.v.user+string(id)) || seventh {
				wanted = append(wanted, id)
			}
		}
		if err := c.copy(ctx, tx, lastCopy, wanted, !lately(c.v.user) || seventh); err != nil {
			return nil, err
		}
	}
	return made, c.tidy(ctx, tx)
}

// keepForAWeek makes the last copies of these records, and of Now, the weekly ones. New last ones follow.
func (c copies) keepForAWeek(ctx context.Context, tx pgx.Tx, ids [][]byte) error {
	for _, step := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM vault.older w USING vault.older l WHERE w.user_id = $1 AND w.id = ANY($2) AND w.kind = 2 AND l.user_id = $1 AND l.id = w.id AND l.kind = 1`, []any{ids}},
		{`UPDATE vault.older SET kind = 2 WHERE user_id = $1 AND id = ANY($2) AND kind = 1`, []any{ids}},
		{`DELETE FROM vault.now_older w USING vault.now_older l WHERE w.user_id = $1 AND w.kind = 2 AND l.user_id = $1 AND l.kind = 1`, nil},
		{`UPDATE vault.now_older SET kind = 2 WHERE user_id = $1 AND kind = 1`, nil},
	} {
		if _, err := tx.Exec(ctx, step.sql, append([]any{c.v.user}, step.args...)...); err != nil {
			return err
		}
	}
	return nil
}

// copy keeps one kind of copy of these records, and of Now if asked. Of the last ones a box has one. Of a
// line a second request may bring more boxes, and what is there stays.
func (c copies) copy(ctx context.Context, tx pgx.Tx, kind int, ids [][]byte, now bool) error {
	user := c.v.user
	if len(ids) > 0 {
		if kind != lineCopy {
			if _, err := tx.Exec(ctx, `DELETE FROM vault.older WHERE user_id = $1 AND id = ANY($2) AND kind = $3`, user, ids, kind); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO vault.older (user_id, id, kind, line, key_number, box)
			SELECT user_id, id, $3, $4, key_number, box FROM vault.record WHERE user_id = $1 AND id = ANY($2) ORDER BY id ON CONFLICT DO NOTHING`, user, ids, kind, c.line); err != nil {
			return err
		}
	}
	if !now {
		return nil
	}
	// The one before stays when there is no Now to take its place.
	if kind != lineCopy {
		if _, err := tx.Exec(ctx, `DELETE FROM vault.now_older o USING vault.now n WHERE o.user_id = $1 AND n.user_id = $1 AND o.kind = $2`, user, kind); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO vault.now_older (user_id, kind, line, key_number, box)
		SELECT user_id, $2, $3, key_number, box FROM vault.now WHERE user_id = $1 ON CONFLICT DO NOTHING`, user, kind, c.line)
	return err
}

// tidy deletes the copies of all but the two highest lines, and the oldest ones above the account's space.
func (c copies) tidy(ctx context.Context, tx pgx.Tx) error {
	if c.newLine {
		const kept = `(SELECT min(line) FROM (SELECT DISTINCT line FROM
			(SELECT line FROM vault.older WHERE user_id = $1 UNION ALL SELECT line FROM vault.now_older WHERE user_id = $1 UNION ALL SELECT $2::int) every
			ORDER BY line DESC LIMIT 2) two)`
		var lowest int
		if err := tx.QueryRow(ctx, `SELECT `+kept, c.v.user, c.line).Scan(&lowest); err != nil {
			return err
		}
		for _, table := range []string{`vault.older`, `vault.now_older`} {
			if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE user_id = $1 AND line < $2`, c.v.user, lowest); err != nil {
				return err
			}
		}
	}
	_, err := tx.Exec(ctx, `WITH counted AS (SELECT ctid, sum(octet_length(box)) OVER (ORDER BY line DESC, kind, id) AS total FROM vault.older WHERE user_id = $1)
		DELETE FROM vault.older o USING counted c WHERE o.ctid = c.ctid AND c.total > $2`, c.v.user, c.s.room(c.v))
	return err
}

// setOlderKeysAside: after a restore, records of an older key can be there beside those of the present
// one. By the first new line the devices have sent everything again under the present key. Then the
// others are set aside. But only if Now is under the present key: otherwise no device has been here yet.
func setOlderKeysAside(ctx context.Context, tx pgx.Tx, v *vaultRow) error {
	var there bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vault.record WHERE user_id = $1 AND key_number < $2)
		AND EXISTS (SELECT 1 FROM vault.now WHERE user_id = $1 AND key_number = $2)`, v.user, v.keyNumber).Scan(&there); err != nil || !there {
		return err
	}
	if err := setAside(ctx, tx, v, v.keyNumber-1); err != nil {
		return err
	}
	for _, table := range []string{`vault.record`, `vault.now_older`} {
		if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE user_id = $1 AND key_number < $2`, v.user, v.keyNumber); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE vault.vault SET earlier_wraps = NULL WHERE user_id = $1`, v.user)
	return err
}

// olderCopy is what a box once was. When that was, only the box itself knows.
type olderCopy struct {
	KeyNumber int    `json:"keyNumber"`
	Box       []byte `json:"box"`
}

// olderCopies gives the replaced copies of one record, or, with "now", those of the box Now. The newest
// comes first.
func (s *Service) olderCopies(c *call) error {
	var body struct {
		ID  *string `json:"id"`
		Now bool    `json:"now"`
	}
	if err := platform.ReadStrict(c.w, c.r, 4<<10, &body); err != nil {
		return err
	}
	if (body.ID == nil) == !body.Now {
		return platform.FieldProblem("id", "Is missing")
	}
	ctx := c.ctx()
	sql, args := `SELECT key_number, box FROM vault.now_older WHERE user_id = $1 ORDER BY line DESC, kind`, []any{c.place}
	if !body.Now {
		id, ok := readID(*body.ID)
		if !ok {
			return platform.FieldProblem("id", "Must be 16 bytes in base64url")
		}
		var exists bool
		if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vault.record WHERE user_id = $1 AND id = $2)`, c.place, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return platform.NotFound("RECORD_NOT_FOUND", "There is no such record")
		}
		sql, args = `SELECT key_number, box FROM vault.older WHERE user_id = $1 AND id = $2 ORDER BY line DESC, kind`, []any{c.place, id}
	}
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (x olderCopy, err error) {
		return x, row.Scan(&x.KeyNumber, &x.Box)
	})
	if err != nil {
		return err
	}
	return platform.OK(c.w, map[string]any{"copies": list}, "")
}

// Clean is a daily job: transfer codes that have run out, changes that nobody finished, and vaults that
// were set aside more than 7 days ago.
func (s *Service) Clean(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM vault.transfer WHERE expires_at < now()`); err != nil {
		return err
	}
	if _, err := s.db.Exec(ctx, `DELETE FROM vault.next WHERE begun < (now() AT TIME ZONE 'UTC')::date - $1::int`, nextDays); err != nil {
		return err
	}
	_, err := s.db.Exec(ctx, `DELETE FROM vault.aside a WHERE `+tooOld+` AND NOT `+asked)
	return err
}
