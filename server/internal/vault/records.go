package vault

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

const (
	pageBytes  = 1 << 20 // of locked records in one answer or one save, before base64
	mostSaved  = 250     // records in one save
	saveBody   = 3 << 19 // 1.5 MB: the same records in base64, with their fields
	dailyTimes = 3       // times the account's space may be written in a day: enough to lock everything again
	olderCount = 5       // newest older copies that are always kept
	olderDays  = 30
)

// boxSizes are the format's three sizes. A record is filled up to one of them, so that its length
// says little about what is inside. The first byte is the format's number and isn't checked: a newer
// app may use another.
var boxSizes = map[int]bool{4096: true, 16384: true, 65536: true}

// record is one locked record as the app sees it.
type record struct {
	ID        string `json:"id"`
	Revision  int64  `json:"revision"`
	KeyNumber int    `json:"keyNumber"`
	Box       []byte `json:"box"`
	SetAside  bool   `json:"setAside,omitempty"`
}

type olderRecord struct {
	record
	ReplacedOn string `json:"replacedOn"` // a day. The server doesn't keep the time
}

func scanRecord(row pgx.CollectableRow) (record, error) {
	var x record
	var id []byte
	err := row.Scan(&id, &x.Revision, &x.KeyNumber, &x.Box, &x.SetAside)
	x.ID = writeID(id)
	return x, err
}

var cursorShape = regexp.MustCompile(`^[0-9]{1,18}$`)

// readRecords gives what changed since a cursor, oldest change first. Revisions are given out under
// the vault's lock, so when number 12 can be seen, number 11 can too: a reader never skips one.
func (s *Service) readRecords(c *call) error {
	after := int64(0)
	if text := c.r.Header.Get("Vault-After"); text != "" {
		if !cursorShape.MatchString(text) {
			return headerProblem("Vault-After", "Must be a cursor from an earlier answer")
		}
		after, _ = strconv.ParseInt(text, 10, 64)
	}
	if c.r.URL.RawQuery != "" { // an app that sends its cursor there would get everything, every time
		return headerProblem("Vault-After", "The cursor goes in this header, not in the address")
	}
	ctx := c.ctx()
	var vaultID, g string
	var last int64
	err := s.db.QueryRow(ctx, `SELECT vault_id::text, last_revision, (SELECT generation::text FROM platform.meta) FROM vault.vault WHERE user_id = $1`, c.user).
		Scan(&vaultID, &last, &g)
	if err == pgx.ErrNoRows {
		return s.noVault(ctx, c.user)
	}
	if err != nil {
		return err
	}
	if after > last {
		return platform.Conflict("CURSOR_AHEAD", "The server was restored from a backup. Read everything from the beginning")
	}

	// The sizes first, so that a page holds as much as fits, and always at least one record. The newest
	// revision comes from the same statement: asked separately, a save in between would show up as
	// "there is more" on a page that is empty.
	rows, err := s.db.Query(ctx, `
		WITH sizes AS (
			SELECT revision, sum(octet_length(box)) OVER (ORDER BY revision) AS total, row_number() OVER (ORDER BY revision) AS n
			FROM (SELECT revision, box FROM vault.record WHERE user_id = $1 AND revision > $2 ORDER BY revision LIMIT $4) next)
		SELECT r.id, r.revision, r.key_number, r.box, r.set_aside, (SELECT max(revision) FROM vault.record WHERE user_id = $1) AS newest
		FROM vault.record r
		WHERE r.user_id = $1 AND r.revision > $2 AND r.revision <= (SELECT max(revision) FROM sizes WHERE total <= $3 OR n = 1)
		ORDER BY r.revision`, c.user, after, pageBytes, pageBytes/4096+1)
	if err != nil {
		return err
	}
	list := []record{}
	var x record
	var id []byte
	var newest int64
	if _, err := pgx.ForEachRow(rows, []any{&id, &x.Revision, &x.KeyNumber, &x.Box, &x.SetAside, &newest}, func() error {
		x.ID = writeID(id)
		list = append(list, x)
		return nil
	}); err != nil {
		return err
	}
	cursor := after
	if len(list) > 0 {
		cursor = list[len(list)-1].Revision
	}
	return platform.OK(c.w, map[string]any{
		"vaultId": vaultID, "records": list, "cursor": strconv.FormatInt(cursor, 10), "more": newest > cursor,
		"generation": g, "serverTime": platform.Time(time.Now()),
	}, "")
}

type changeBody struct {
	ID        *string `json:"id"`
	Base      *int64  `json:"base"`
	KeyNumber *int    `json:"keyNumber"`
	Box       *string `json:"box"`
}

type change struct {
	id        []byte
	base      int64
	keyNumber int
	box       []byte
	digest    [32]byte
}

func checkChanges(list []changeBody) ([]change, error) {
	if len(list) < 1 || len(list) > mostSaved {
		return nil, platform.FieldProblem("changes", fmt.Sprintf("Must hold 1 to %d changes", mostSaved))
	}
	seen := map[string]bool{}
	total := 0
	out := make([]change, len(list))
	for i, b := range list {
		wrong := func(field, message string) error {
			return platform.FieldProblem(fmt.Sprintf("changes.%d.%s", i, field), message)
		}
		x := &out[i]
		var ok bool
		var err error
		if b.ID == nil {
			return nil, wrong("id", "Is missing")
		}
		if x.id, ok = readID(*b.ID); !ok {
			return nil, wrong("id", "Must be 16 bytes in base64url")
		}
		if seen[*b.ID] {
			return nil, wrong("id", "Is in this request twice")
		}
		seen[*b.ID] = true
		if b.Base == nil || *b.Base < 0 {
			return nil, wrong("base", "Must be 0 or the revision this change was made from")
		}
		if b.KeyNumber == nil || *b.KeyNumber < 1 {
			return nil, wrong("keyNumber", "Must be at least 1")
		}
		x.base, x.keyNumber = *b.Base, *b.KeyNumber
		if b.Box == nil {
			return nil, wrong("box", "Is missing")
		}
		if x.box, err = base64.StdEncoding.Strict().DecodeString(*b.Box); err != nil || !boxSizes[len(x.box)] {
			return nil, wrong("box", "Must be 4,096, 16,384 or 65,536 bytes in base64")
		}
		if !looksLocked(x.box) {
			return nil, wrong("box", "Is not locked")
		}
		x.digest = sha256.Sum256(x.box)
		total += len(x.box)
	}
	if total > pageBytes {
		return nil, platform.NewProblem(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "At most 1 MB of records can be saved at once")
	}
	return out, nil
}

// result is the answer to one change.
type result struct {
	ID       string  `json:"id"`
	Status   string  `json:"status"` // saved, conflict or full
	Revision *int64  `json:"revision,omitempty"`
	Current  *record `json:"current,omitempty"`
}

// stored is what the server has under an id before a save.
type stored struct {
	revision  int64
	keyNumber int
	size      int64
	digest    []byte
}

// saveRecords gives every change its own answer:
//
//	nothing stored under the id          saved. Also when base isn't 0: a restore lost the record
//	the stored box is this very box      saved, with its revision. So a retry is always safe
//	base is the stored revision          saved, and the replaced copy is kept
//	anything else                        conflict, with the present record, for the app to merge
func (s *Service) saveRecords(c *call) error {
	var body struct {
		Changes []changeBody `json:"changes"`
	}
	if err := platform.ReadStrict(c.w, c.r, saveBody, &body); err != nil {
		return err
	}
	changes, err := checkChanges(body.Changes)
	if err != nil {
		return err
	}
	ctx := c.ctx()
	var results []result
	var g string
	err = s.inOneStep(ctx, c.user, func(tx pgx.Tx, v *vaultRow) error {
		if v == nil {
			return errNoVault
		}
		if err := checkToken(v, c.r.Header.Get(tokenHeader)); err != nil {
			return err
		}
		for i, x := range changes {
			if x.keyNumber != v.keyNumber {
				return platform.FieldProblem(fmt.Sprintf("changes.%d.keyNumber", i), "Must be the vault's present key")
			}
		}
		if v.writtenToday >= dailyTimes*s.cfg.VaultMaxBytes {
			return tooMuchToday(c.w)
		}
		if results, err = s.apply(ctx, tx, v, changes); err != nil {
			return err
		}
		g, err = generation(ctx, tx)
		return err
	})
	if err != nil {
		return s.explain(ctx, c.user, err)
	}
	return platform.OK(c.w, map[string]any{"results": results, "generation": g, "serverTime": platform.Time(time.Now())}, "")
}

func tooMuchToday(w http.ResponseWriter) error {
	now := time.Now().UTC()
	wait := now.Truncate(24 * time.Hour).Add(24 * time.Hour).Sub(now)
	w.Header().Set("RateLimit-Reset", strconv.Itoa(int(wait.Seconds())+1))
	p := platform.NewProblem(http.StatusTooManyRequests, "RATE_LIMITED", "Too much was saved today. Please try again tomorrow")
	p.RetryAfter = wait
	return p
}

func (s *Service) apply(ctx context.Context, tx pgx.Tx, v *vaultRow, changes []change) ([]result, error) {
	ids := make([][]byte, len(changes))
	for i, x := range changes {
		ids[i] = x.id
	}
	present, err := storedUnder(ctx, tx, v.user, ids)
	if err != nil {
		return nil, err
	}

	results := make([]result, len(changes))
	var conflicts []int
	var replaced [][]byte
	var written, olderAdded int64
	last, used := v.lastRevision, v.used
	batch := &pgx.Batch{}
	for i, x := range changes {
		results[i] = result{ID: writeID(x.id), Status: "saved"}
		size := int64(len(x.box))
		old, exists := present[string(x.id)]
		switch {
		case exists && string(old.digest) == string(x.digest[:]) && old.keyNumber == x.keyNumber:
			results[i].Revision = &old.revision
			continue
		case exists && old.revision != x.base:
			results[i].Status = "conflict"
			conflicts = append(conflicts, i)
			continue
		case used-old.size+size > s.cfg.VaultMaxBytes:
			results[i].Status = "full"
			continue
		}
		last++
		revision := last
		results[i].Revision = &revision
		used += size - old.size
		written += size
		if !exists {
			batch.Queue(`INSERT INTO vault.record (user_id, id, revision, key_number, box) VALUES ($1, $2, $3, $4, $5)`, v.user, x.id, revision, x.keyNumber, x.box)
			continue
		}
		replaced = append(replaced, x.id)
		olderAdded += old.size
		batch.Queue(`INSERT INTO vault.older (user_id, id, revision, key_number, box, saved_on)
			SELECT user_id, id, revision, key_number, box, saved_on FROM vault.record WHERE user_id = $1 AND id = $2`, v.user, x.id)
		batch.Queue(`UPDATE vault.record SET revision = $3, key_number = $4, box = $5, set_aside = false, saved_on = (now() AT TIME ZONE 'UTC')::date WHERE user_id = $1 AND id = $2`,
			v.user, x.id, revision, x.keyNumber, x.box)
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return nil, err
	}
	if written > 0 {
		dropped, err := thinOlder(ctx, tx, v.user, replaced)
		if err != nil {
			return nil, err
		}
		older := v.older + olderAdded - dropped
		if older > s.cfg.VaultMaxBytes {
			if dropped, err = dropOldest(ctx, tx, v.user, older-s.cfg.VaultMaxBytes); err != nil {
				return nil, err
			}
			older -= dropped
		}
		if _, err := tx.Exec(ctx, `UPDATE vault.vault SET last_revision = $2, used_bytes = $3, older_bytes = $4,
			written_on = (now() AT TIME ZONE 'UTC')::date, written_bytes = $5 WHERE user_id = $1`,
			v.user, last, used, older, v.writtenToday+written); err != nil {
			return nil, err
		}
	}
	return results, s.addCurrent(ctx, tx, v.user, changes, results, conflicts, present)
}

func storedUnder(ctx context.Context, tx pgx.Tx, user string, ids [][]byte) (map[string]stored, error) {
	rows, err := tx.Query(ctx, `SELECT id, revision, key_number, octet_length(box), sha256(box) FROM vault.record WHERE user_id = $1 AND id = ANY($2)`, user, ids)
	if err != nil {
		return nil, err
	}
	present := map[string]stored{}
	var id []byte
	var x stored
	_, err = pgx.ForEachRow(rows, []any{&id, &x.revision, &x.keyNumber, &x.size, &x.digest}, func() error {
		present[string(id)] = x
		return nil
	})
	return present, err
}

// addCurrent puts the present record into each conflict, until the answer holds 1 MB. The app reads
// the rest with GET.
func (s *Service) addCurrent(ctx context.Context, tx pgx.Tx, user string, changes []change, results []result, conflicts []int, present map[string]stored) error {
	var ids [][]byte
	var total int64
	place := map[string]int{}
	for _, i := range conflicts {
		if total += present[string(changes[i].id)].size; total > pageBytes {
			break
		}
		ids = append(ids, changes[i].id)
		place[results[i].ID] = i
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT id, revision, key_number, box, set_aside FROM vault.record WHERE user_id = $1 AND id = ANY($2)`, user, ids)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, scanRecord)
	for i := range list {
		results[place[list[i].ID]].Current = &list[i]
	}
	return err
}

// thinOlder keeps the five newest copies of a record and the last one saved on each earlier day, for
// 30 days. So an app stuck in a loop can't push out yesterday's good copy. It gives the bytes freed.
func thinOlder(ctx context.Context, tx pgx.Tx, user string, ids [][]byte) (freed int64, err error) {
	if len(ids) == 0 {
		return 0, nil
	}
	err = tx.QueryRow(ctx, `
		WITH ranked AS (
			SELECT id, revision, replaced_on,
				row_number() OVER (PARTITION BY id ORDER BY revision DESC) AS newest,
				row_number() OVER (PARTITION BY id, saved_on ORDER BY revision DESC) AS of_day,
				saved_on < (now() AT TIME ZONE 'UTC')::date AS earlier
			FROM vault.older WHERE user_id = $1 AND id = ANY($2)),
		dropped AS (
			DELETE FROM vault.older o USING ranked k
			WHERE o.user_id = $1 AND o.id = k.id AND o.revision = k.revision
				AND (k.replaced_on < (now() AT TIME ZONE 'UTC')::date - $4::int OR (k.newest > $3 AND NOT (k.of_day = 1 AND k.earlier)))
			RETURNING octet_length(o.box) AS size)
		SELECT coalesce(sum(size), 0) FROM dropped`, user, ids, olderCount, olderDays).Scan(&freed)
	return freed, err
}

// dropOldest frees at least `need` bytes of older copies, the oldest first.
func dropOldest(ctx context.Context, tx pgx.Tx, user string, need int64) (freed int64, err error) {
	err = tx.QueryRow(ctx, `
		WITH line AS (
			SELECT id, revision, sum(octet_length(box)) OVER (ORDER BY replaced_on, revision) - octet_length(box) AS before
			FROM vault.older WHERE user_id = $1),
		dropped AS (
			DELETE FROM vault.older o USING line l
			WHERE o.user_id = $1 AND o.id = l.id AND o.revision = l.revision AND l.before < $2 RETURNING octet_length(o.box) AS size)
		SELECT coalesce(sum(size), 0) FROM dropped`, user, need).Scan(&freed)
	return freed, err
}

func (s *Service) olderCopies(c *call) error {
	id, err := headerID(c.r, "Vault-Record")
	if err != nil {
		return err
	}
	ctx := c.ctx()
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vault.record WHERE user_id = $1 AND id = $2)`, c.user, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return platform.NotFound("RECORD_NOT_FOUND", "There is no such record")
	}
	rows, err := s.db.Query(ctx, `SELECT revision, key_number, box, replaced_on::text FROM vault.older
		WHERE user_id = $1 AND id = $2 AND replaced_on >= (now() AT TIME ZONE 'UTC')::date - $3::int ORDER BY revision DESC`, c.user, id, olderDays)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (olderRecord, error) {
		x := olderRecord{record: record{ID: writeID(id)}}
		return x, row.Scan(&x.Revision, &x.KeyNumber, &x.Box, &x.ReplacedOn)
	})
	if err != nil {
		return err
	}
	return platform.OK(c.w, map[string]any{"copies": list}, "")
}

// Clean is a daily job: older copies beyond 30 days of records that nobody touches, and transfer
// codes that have run out.
func (s *Service) Clean(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM vault.transfer WHERE expires_at < now()`); err != nil {
		return err
	}
	rows, err := s.db.Query(ctx, `SELECT DISTINCT user_id FROM vault.older WHERE replaced_on < (now() AT TIME ZONE 'UTC')::date - $1::int`, olderDays)
	if err != nil {
		return err
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, user := range users {
		err := s.inOneStep(ctx, user, func(tx pgx.Tx, v *vaultRow) error {
			_, err := tx.Exec(ctx, `WITH dropped AS (DELETE FROM vault.older WHERE user_id = $1 AND replaced_on < (now() AT TIME ZONE 'UTC')::date - $2::int RETURNING octet_length(box) AS size)
				UPDATE vault.vault SET older_bytes = older_bytes - (SELECT coalesce(sum(size), 0) FROM dropped) WHERE user_id = $1`, user, olderDays)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}
