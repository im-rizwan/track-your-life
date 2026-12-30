package vault

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

const (
	pageBytes  = 1 << 20 // of locked records in one answer or one save, before base64
	mostSaved  = 250     // records in one save
	saveBody   = 3 << 19 // 1.5 MB: the same records in base64, with their fields
	dailyTimes = 3       // times the account's space may be sent in a day: enough to lock everything again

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
}

func scanRecord(row pgx.CollectableRow) (record, error) {
	var x record
	var id []byte
	err := row.Scan(&id, &x.Revision, &x.KeyNumber, &x.Box)
	x.ID = writeID(id)
	return x, err
}

// readAsked reads the cursor and the tag that the app has. They come in headers and not in the address,
// because the hosting company writes every address into a log of its own, with the time and the internet
// address of the phone. Together with the tag in the database that would show who sends when.
func readAsked(r *http.Request) (after int64, now []byte, err error) {
	if r.URL.RawQuery != "" { // an app that sends them there would get everything, every time
		return 0, nil, headerProblem("Vault-After", "The cursor and the tag go in headers, not in the address")
	}
	if text := r.Header.Get("Vault-After"); text != "" {
		if !wholeNumber.MatchString(text) {
			return 0, nil, headerProblem("Vault-After", "Must be a cursor from an earlier answer")
		}
		after, _ = strconv.ParseInt(text, 10, 64)
	}
	if text := r.Header.Get("Vault-Now"); text != "" {
		var ok bool
		if now, ok = readID(text); !ok {
			return 0, nil, headerProblem("Vault-Now", "Must be a tag from an earlier answer")
		}
	}
	return after, now, nil
}

// readRecords gives what changed since a cursor, oldest change first. Revisions are given out under
// the vault's lock, so when number 12 can be seen, number 11 can too: a reader never skips one.
func (s *Service) readRecords(c *call) error {
	after, knownNow, err := readAsked(c.r)
	if err != nil {
		return err
	}
	ctx := c.ctx()
	answer := map[string]any{}
	// Everything is read as it was at one moment. The app moves entries from Now to the records in two
	// requests, and a reader in between must not miss them in both.
	err = pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var vaultID, g, place string
		var last int64
		var keyNumber int
		err := tx.QueryRow(ctx, `SELECT user_id, vault_id::text, key_number, last_revision, (SELECT generation::text FROM platform.meta) FROM vault.vault
			WHERE account = $1 AND CASE WHEN $2 = '' THEN user_id = $1 ELSE vault_id::text = $2 END`, c.user, c.vaultID).
			Scan(&place, &vaultID, &keyNumber, &last, &g)
		if err == pgx.ErrNoRows {
			return errNoVault
		}
		if err != nil {
			return err
		}
		if after > last {
			return errAhead()
		}
		list, more, err := page(ctx, tx, place, after)
		if err != nil {
			return err
		}
		cursor := after
		if len(list) > 0 {
			cursor = list[len(list)-1].Revision
		}
		answer["vaultId"], answer["keyNumber"], answer["generation"] = vaultID, keyNumber, g
		answer["records"], answer["cursor"], answer["more"] = list, strconv.FormatInt(cursor, 10), more
		if !more {
			answer["now"], err = readNow(ctx, tx, place, knownNow)
		}
		return err
	})
	if err != nil {
		return s.explain(ctx, c.user, err)
	}
	return platform.OK(c.w, answer, "")
}

func errAhead() error {
	return platform.Conflict("CURSOR_AHEAD", "The server was restored from a backup. Read everything from the beginning")
}

// page gives as many whole revisions as fit in 1 MB, and always at least one. It never splits a
// revision, because the cursor couldn't say where to go on. One save is at most 1 MB, so one always fits.
func page(ctx context.Context, tx pgx.Tx, user string, after int64) (list []record, more bool, err error) {
	// The sizes first. 257 of the smallest boxes are over 1 MB, so the last revision that the limit
	// may cut is never one that counts as fitting. sum() takes rows of the same revision together.
	rows, err := tx.Query(ctx, `
		WITH sizes AS (
			SELECT revision, sum(octet_length(box)) OVER (ORDER BY revision) AS total, dense_rank() OVER (ORDER BY revision) AS n
			FROM (SELECT revision, box FROM vault.record WHERE user_id = $1 AND revision > $2 ORDER BY revision LIMIT $4) next)
		SELECT r.id, r.revision, r.key_number, r.box, (SELECT max(revision) FROM vault.record WHERE user_id = $1) AS newest
		FROM vault.record r
		WHERE r.user_id = $1 AND r.revision > $2 AND r.revision <= (SELECT max(revision) FROM sizes WHERE total <= $3 OR n = 1)
		ORDER BY r.revision, r.id`, user, after, pageBytes, pageBytes/4096+1)
	if err != nil {
		return nil, false, err
	}
	list = []record{}
	var x record
	var id []byte
	var newest int64
	_, err = pgx.ForEachRow(rows, []any{&id, &x.Revision, &x.KeyNumber, &x.Box, &newest}, func() error {
		x.ID = writeID(id)
		list = append(list, x)
		return nil
	})
	return list, len(list) > 0 && newest > list[len(list)-1].Revision, err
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
		var problem string
		if x.box, problem = readBox(b.Box); problem != "" {
			return nil, wrong("box", problem)
		}
		x.digest = sha256.Sum256(x.box)
		total += len(x.box)
	}
	if total > pageBytes {
		return nil, errTooLarge()
	}
	return out, nil
}

func errTooLarge() error {
	return platform.NewProblem(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "At most 1 MB of records can be saved at once")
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
//
// All that is saved by one request gets the same revision, one more than the last. The request that ends
// a line, every 28 days, says which: `line` is its day since 1970, divided by 28. Then the revision goes on
// at the next round number, so that the ones before don't show on how many days the app was opened.
func (s *Service) saveRecords(c *call) error {
	var body struct {
		Line    *int         `json:"line"`
		Changes []changeBody `json:"changes"`
	}
	if err := platform.ReadStrict(c.w, c.r, saveBody, &body); err != nil {
		return err
	}
	changes, err := checkChanges(body.Changes)
	if err != nil {
		return err
	}
	// A phone whose clock is far ahead sends the number of a line in the future. It isn't refused, or that
	// phone could never save anything. But it doesn't count either, or no later line ever would. A day
	// more, because somewhere it is tomorrow already.
	if body.Line != nil && int64(*body.Line) > (time.Now().Unix()/86400+1)/28 {
		body.Line = nil
	}
	total := int64(0)
	for _, x := range changes {
		total += int64(len(x.box))
	}
	ctx := c.ctx()
	var results []result
	var revision *int64
	var copied []string
	var g string
	err = s.inVault(c, func(tx pgx.Tx, v *vaultRow) error {
		if v == nil {
			return errNoVault
		}
		if err := checkToken(v, c.r.Header.Get(tokenHeader)); err != nil {
			return err
		}
		for _, x := range changes {
			if err := checkKeyNumber(v, x.keyNumber); err != nil {
				return err
			}
		}
		if !s.today.allows(v.user, total, dailyTimes*s.room(v)) {
			return tooMuchToday(c.w)
		}
		if results, revision, copied, err = s.apply(ctx, tx, v, changes, body.Line); err != nil {
			return err
		}
		g, err = generation(ctx, tx)
		return err
	})
	if err != nil {
		return s.explain(ctx, c.user, err)
	}
	s.copied.add(copied)
	return platform.OK(c.w, map[string]any{"revision": revision, "results": results, "generation": g}, "")
}

func tooMuchToday(w http.ResponseWriter) error {
	now := time.Now().UTC()
	wait := now.Truncate(24 * time.Hour).Add(24 * time.Hour).Sub(now)
	w.Header().Set("RateLimit-Reset", strconv.Itoa(int(wait.Seconds())+1))
	p := platform.NewProblem(http.StatusTooManyRequests, "RATE_LIMITED", "Too much was saved today. Please try again tomorrow")
	p.RetryAfter = wait
	return p
}

// apply gives the revision too, or nil when nothing new was saved, and which boxes had a copy made.
func (s *Service) apply(ctx context.Context, tx pgx.Tx, v *vaultRow, changes []change, line *int) (results []result, given *int64, copied []string, err error) {
	ids := make([][]byte, len(changes))
	for i, x := range changes {
		ids[i] = x.id
	}
	present, err := storedUnder(ctx, tx, v.user, ids)
	if err != nil {
		return nil, nil, nil, err
	}
	// Only the present key counts: after a restore records can be there under an older one too.
	var used int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(sum(octet_length(box)), 0) FROM vault.record WHERE user_id = $1 AND key_number = $2`, v.user, v.keyNumber).Scan(&used); err != nil {
		return nil, nil, nil, err
	}

	copies, room := s.copiesFor(v, line), s.room(v)
	revision := v.lastRevision + 1
	if copies.newLine {
		revision = nextThousand(v.lastRevision)
	}
	results = make([]result, len(changes))
	var conflicts []int
	var replaced [][]byte
	saved := false
	batch := &pgx.Batch{}
	for i, x := range changes {
		results[i] = result{ID: writeID(x.id), Status: "saved"}
		size := int64(len(x.box))
		old, exists := present[string(x.id)]
		counted := old.size
		if old.keyNumber != v.keyNumber {
			counted = 0
		}
		switch {
		case exists && string(old.digest) == string(x.digest[:]) && old.keyNumber == x.keyNumber:
			results[i].Revision = &old.revision
			continue
		case exists && old.revision != x.base:
			results[i].Status = "conflict"
			conflicts = append(conflicts, i)
			continue
		case used-counted+size > room:
			results[i].Status = "full"
			continue
		}
		saved = true
		results[i].Revision = &revision
		used += size - counted
		if !exists {
			batch.Queue(`INSERT INTO vault.record (user_id, id, revision, key_number, box) VALUES ($1, $2, $3, $4, $5)`, v.user, x.id, revision, x.keyNumber, x.box)
			continue
		}
		replaced = append(replaced, x.id)
		batch.Queue(`UPDATE vault.record SET revision = $3, key_number = $4, box = $5 WHERE user_id = $1 AND id = $2`,
			v.user, x.id, revision, x.keyNumber, x.box)
	}
	if !saved {
		return results, nil, nil, s.addCurrent(ctx, tx, v.user, changes, results, conflicts)
	}
	if copied, err = copies.make(ctx, tx, replaced, revision); err != nil {
		return nil, nil, nil, err
	}
	batch.Queue(`UPDATE vault.vault SET last_revision = $2, line = $3 WHERE user_id = $1`, v.user, revision, copies.line)
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return nil, nil, nil, err
	}
	if copies.newLine {
		if err := setOlderKeysAside(ctx, tx, v); err != nil {
			return nil, nil, nil, err
		}
	}
	return results, &revision, copied, s.addCurrent(ctx, tx, v.user, changes, results, conflicts)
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
func (s *Service) addCurrent(ctx context.Context, tx pgx.Tx, user string, changes []change, results []result, conflicts []int) error {
	var ids [][]byte
	place := map[string]int{}
	for _, i := range conflicts {
		ids = append(ids, changes[i].id)
		place[results[i].ID] = i
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
		SELECT id, revision, key_number, box FROM vault.record WHERE user_id = $1 AND id IN (
			SELECT id FROM (SELECT r.id, sum(octet_length(box)) OVER (ORDER BY n) AS total
				FROM vault.record r JOIN unnest($2::bytea[]) WITH ORDINALITY AS asked(id, n) USING (id) WHERE user_id = $1) line
			WHERE total <= $3)`, user, ids, pageBytes)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, scanRecord)
	for i := range list {
		results[place[list[i].ID]].Current = &list[i]
	}
	return err
}
