package vault

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// A new key, or only a new recovery code. Both happen whole or not at all, in three steps:
//
//	begin   POST /v2/next           the new keys, for the password. Nothing changes yet
//	fill    POST /v2/next/records   every record again, locked with the new key. Not for a new code
//	take    POST /v2/next/take      in one step of the database the new one takes the old one's place
//
// Until the last step the old key and the old code go on working, and nobody is given anything of what is
// getting ready. So it can stop anywhere, for a week, and do no harm. What was there before a new key is
// set aside for 7 days, as a net under a mistake in the app.

const nextDays = 7 // how long a change may be getting ready, and how long an old vault is set aside

type nextRow struct {
	id            []byte
	version       int
	signOutOthers bool
	keys
}

// readNext gives nil when nothing is getting ready, or when it was begun too long ago.
func readNext(ctx context.Context, tx pgx.Tx, user string) (*nextRow, error) {
	var n nextRow
	err := tx.QueryRow(ctx, `SELECT id, version, sign_out_others, key_number, recovery_wrap, previous_wrap, write_token_hash FROM vault.next
		WHERE user_id = $1 AND begun >= (now() AT TIME ZONE 'UTC')::date - $2::int`, user, nextDays).
		Scan(&n.id, &n.version, &n.signOutOthers, &n.number, &n.recoveryWrap, &n.previousWrap, &n.tokenHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &n, err
}

func errNoNext() error {
	return platform.NotFound("NEXT_NOT_FOUND", "This change isn't getting ready any more: another one was begun, or it took more than a week")
}

// readNextID reads the id of a change: 16 bytes, chosen by the app.
func readNextID(field string, text *string) ([]byte, error) {
	if text == nil {
		return nil, platform.FieldProblem(field, "Is missing")
	}
	id, ok := readID(*text)
	if !ok {
		return nil, platform.FieldProblem(field, "Must be 16 bytes in base64url")
	}
	return id, nil
}

// beginNext takes everything that will count later, so that the password covers all of it. Whoever picks
// up the unlocked phone after that can only finish what its owner began.
func (s *Service) beginNext(c *call) error {
	var body struct {
		ID *string `json:"id"`
		keysBody
		SignOutOthers *bool `json:"signOutOthers"`
	}
	if err := platform.ReadStrict(c.w, c.r, 8<<10, &body); err != nil {
		return err
	}
	id, err := readNextID("id", body.ID)
	if err != nil {
		return err
	}
	k, err := body.check()
	if err != nil {
		return err
	}
	if body.SignOutOthers == nil {
		return platform.FieldProblem("signOutOthers", "Is missing")
	}
	ctx := c.ctx()
	var g string
	err = s.inOneStep(ctx, c.user, func(tx pgx.Tx, v *vaultRow) error {
		if v == nil {
			return errNoVault
		}
		if err := checkToken(v, c.r.Header.Get(tokenHeader)); err != nil {
			return err
		}
		if err := c.needPassword(); err != nil {
			return err
		}
		sameToken := bytes.Equal(k.tokenHash, v.tokenHash)
		switch {
		case k.number < v.keyNumber:
			return checkKeyNumber(v, k.number)
		case k.number == v.keyNumber && !sameToken:
			return platform.FieldProblem("writeTokenHash", "Changes only with a new key")
		case k.number > v.keyNumber && sameToken:
			return platform.FieldProblem("writeTokenHash", "A new key has a new write token")
		}
		if g, err = generation(ctx, tx); err != nil {
			return err
		}
		used := platform.FieldProblem("id", "Was used for another change")
		if bytes.Equal(id, v.lastNext) {
			return used
		}
		present, err := readNext(ctx, tx, v.user)
		if err != nil {
			return err
		}
		if present != nil && bytes.Equal(id, present.id) { // sent again after a lost answer
			if k.number == present.number && bytes.Equal(k.recoveryWrap, present.recoveryWrap) &&
				bytes.Equal(k.previousWrap, present.previousWrap) && bytes.Equal(k.tokenHash, present.tokenHash) && *body.SignOutOthers == present.signOutOthers {
				return nil
			}
			return used
		}
		rule := platform.NewCodes
		if k.number > v.keyNumber {
			rule = platform.NewKeys
		}
		if _, err := s.limits.Take(ctx, c.w.Header(), rule, c.user); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM vault.next WHERE user_id = $1`, v.user); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO vault.next (user_id, id, version, key_number, recovery_wrap, previous_wrap, write_token_hash, sign_out_others)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, v.user, id, v.version, k.number, k.recoveryWrap, k.previousWrap, k.tokenHash, *body.SignOutOthers); err != nil {
			return err
		}
		if *body.SignOutOthers {
			s.arrivals.forget(v.user)
			_, err = tx.Exec(ctx, `SELECT accounts.sign_out_others($1, $2)`, v.user, c.session)
		}
		return err
	})
	if err != nil {
		return s.explain(ctx, c.user, err)
	}
	return platform.OK(c.w, map[string]any{"generation": g}, "")
}

// fillNext makes boxes ready. One that is there already is replaced. The account's space counts here by
// itself, so a full vault can get a new key too.
func (s *Service) fillNext(c *call) error {
	var body struct {
		Next    *string `json:"next"`
		Changes []struct {
			ID  *string `json:"id"`
			Box *string `json:"box"`
		} `json:"changes"`
	}
	if err := platform.ReadStrict(c.w, c.r, saveBody, &body); err != nil {
		return err
	}
	next, err := readNextID("next", body.Next)
	if err != nil {
		return err
	}
	if len(body.Changes) < 1 || len(body.Changes) > mostSaved {
		return platform.FieldProblem("changes", fmt.Sprintf("Must hold 1 to %d changes", mostSaved))
	}
	ids, boxes, total := [][]byte{}, [][]byte{}, 0
	seen := map[string]bool{}
	for i, x := range body.Changes {
		id, err := readNextID(fmt.Sprintf("changes.%d.id", i), x.ID)
		if err != nil {
			return err
		}
		if seen[string(id)] {
			return platform.FieldProblem(fmt.Sprintf("changes.%d.id", i), "Is in this request twice")
		}
		seen[string(id)] = true
		box, problem := readBox(x.Box)
		if problem != "" {
			return platform.FieldProblem(fmt.Sprintf("changes.%d.box", i), problem)
		}
		ids, boxes, total = append(ids, id), append(boxes, box), total+len(box)
	}
	if total > pageBytes {
		return errTooLarge()
	}
	ctx := c.ctx()
	var there int
	err = s.inOneStep(ctx, c.user, func(tx pgx.Tx, v *vaultRow) error {
		if v == nil {
			return errNoVault
		}
		if err := checkToken(v, c.r.Header.Get(tokenHeader)); err != nil {
			return err
		}
		n, err := readNext(ctx, tx, v.user)
		if err != nil {
			return err
		}
		if n == nil || !bytes.Equal(n.id, next) {
			return errNoNext()
		}
		if n.number == v.keyNumber {
			return platform.FieldProblem("next", "Only a new key needs the records again, not a new code")
		}
		if !s.today.allows(v.user, int64(total), dailyTimes*s.room(v)) {
			return tooMuchToday(c.w)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO vault.next_record (user_id, id, box) SELECT $1, * FROM unnest($2::bytea[], $3::bytea[])
			ON CONFLICT (user_id, id) DO UPDATE SET box = excluded.box`, v.user, ids, boxes); err != nil {
			return err
		}
		var size int64
		if err := tx.QueryRow(ctx, `SELECT count(*), sum(octet_length(box)) FROM vault.next_record WHERE user_id = $1`, v.user).Scan(&there, &size); err != nil {
			return err
		}
		if size > s.room(v) {
			return platform.Conflict("VAULT_FULL", "That is more than one account may hold")
		}
		return nil
	})
	if err != nil {
		return s.explain(ctx, c.user, err)
	}
	return platform.OK(c.w, map[string]any{"there": there}, "")
}

// takeBody is the last step. For a new code only `next` is there.
type takeBody struct {
	Next    *string `json:"next"`
	Records *int    `json:"records"` // how many boxes are ready
	Check   *string `json:"check"`   // SHA-256 of what this device believes is ready, see readyCheck
	Leaving *int    `json:"leaving"` // records that nobody can open. The person agreed to their number
	Now     *string `json:"now"`     // the box, or null for none
	After   *string `json:"after"`   // the cursor up to which this device has read
	NowTag  *string `json:"nowTag"`  // the tag that this device has read, or null for none
}

// taking is the same, checked.
type taking struct {
	next             []byte
	forKey           bool
	records, leaving int
	check            []byte
	now, nowTag      []byte
	after            int64
}

var wholeNumber = regexp.MustCompile(`^[0-9]{1,18}$`)

func (b takeBody) check() (t taking, err error) {
	if t.next, err = readNextID("next", b.Next); err != nil {
		return t, err
	}
	if t.forKey = b.Records != nil || b.Check != nil || b.Leaving != nil || b.Now != nil || b.After != nil || b.NowTag != nil; !t.forKey {
		return t, nil
	}
	switch {
	case b.Records == nil || *b.Records < 0:
		return t, platform.FieldProblem("records", "Must be 0 or more")
	case b.Check == nil:
		return t, platform.FieldProblem("check", "Is missing")
	case b.Leaving == nil || *b.Leaving < 0:
		return t, platform.FieldProblem("leaving", "Must be 0 or more")
	case b.After == nil || !wholeNumber.MatchString(*b.After):
		return t, platform.FieldProblem("after", "Must be the cursor from the last answer, as text")
	}
	t.records, t.leaving = *b.Records, *b.Leaving
	t.after, _ = strconv.ParseInt(*b.After, 10, 64)
	if t.check, err = base64.StdEncoding.Strict().DecodeString(*b.Check); err != nil || len(t.check) != 32 {
		return t, platform.FieldProblem("check", "Must be 32 bytes in base64")
	}
	if b.Now != nil {
		var problem string
		if t.now, problem = readBox(b.Now); problem != "" {
			return t, platform.FieldProblem("now", problem)
		}
	}
	if b.NowTag != nil {
		t.nowTag, err = readNextID("nowTag", b.NowTag)
	}
	return t, err
}

func (s *Service) takeNext(c *call) error {
	var body takeBody
	if err := platform.ReadStrict(c.w, c.r, 128<<10, &body); err != nil {
		return err
	}
	want, err := body.check()
	if err != nil {
		return err
	}
	ctx := c.ctx()
	var saved vaultAnswer
	newKey := false
	err = s.inOneStep(ctx, c.user, func(tx pgx.Tx, v *vaultRow) error {
		if v == nil {
			return errNoVault
		}
		if bytes.Equal(want.next, v.lastNext) { // done already, and the answer was lost
			g, err := generation(ctx, tx)
			saved = v.answer(g)
			return err
		}
		if err := checkToken(v, c.r.Header.Get(tokenHeader)); err != nil {
			return err
		}
		n, err := readNext(ctx, tx, v.user)
		if err != nil {
			return err
		}
		if n == nil || !bytes.Equal(n.id, want.next) {
			return errNoNext()
		}
		if n.version != v.version {
			return platform.Conflict("VAULT_CHANGED", "The vault changed meanwhile. Read it again")
		}
		newKey = n.number > v.keyNumber
		switch {
		case newKey && !want.forKey:
			return platform.FieldProblem("records", "Is missing")
		case !newKey && want.forKey:
			return platform.FieldProblem("next", "Is only a new code, so nothing else belongs here")
		case newKey:
			err = replaceVault(ctx, tx, v, n, want)
		default:
			_, err = tx.Exec(ctx, `UPDATE vault.vault SET version = version + 1, recovery_wrap = $2, last_next = $3 WHERE user_id = $1`, v.user, n.recoveryWrap, n.id)
		}
		if err != nil {
			return err
		}
		// Always, and in the same words for a first code, another one and a new key. Whoever is at somebody else's open
		// browser or phone and knows the password can make a code for themselves, and only this email tells the owner.
		// The app may know that it's the first code, but not who is making it. So nobody can ask for silence here.
		if err := s.tellAboutTheKey(c, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM vault.next WHERE user_id = $1`, v.user); err != nil {
			return err
		}
		saved, err = noteKeys(ctx, tx, v.user)
		return err
	})
	if err != nil {
		return s.explain(ctx, c.user, err)
	}
	s.notify()
	s.arrivals.forget(c.user) // what waits for a new device was locked with the key before
	return platform.OK(c.w, saved, "")
}

// tellAboutTheKey leaves the notice about a new code or key. The third of a day waits until the next one, and then it
// tells about all that came after it too (tidy in internal/mail/mail.go). It goes to the address of this moment: whoever
// made the code for themselves could change the address before the notice leaves.
func (s *Service) tellAboutTheKey(c *call, tx pgx.Tx) error {
	ctx, from := c.ctx(), time.Now().UTC()
	on := map[string]string{"on": from.Format(time.RFC3339)}
	if _, err := s.limits.Take(ctx, http.Header{}, platform.KeyEmails, c.user); platform.IsTooMany(err) {
		from = from.Truncate(24 * time.Hour).Add(24*time.Hour + time.Minute)
	} else if err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO mail.outbox (user_id, to_address, kind, params, next_try_at) VALUES ($1, $2, 'key_changed', $3, $4)`, c.user, c.email, on, from)
	return err
}

// readyCheck is the SHA-256 over every id with the SHA-256 of its box, in the order of the ids' bytes
// (FORMAT.md, "The check of a new key"). The number of boxes alone isn't enough: a slow request can arrive after
// a newer one and leave an older box.
const readyCheck = `sha256(coalesce((SELECT string_agg(id || sha256(box), ''::bytea ORDER BY id) FROM vault.next_record WHERE user_id = $1), ''::bytea))`

// replaceVault puts what is ready in the place of what is there. It refuses when the device hasn't seen
// everything, or when fewer records are ready than there are: that would be a mistake in the app.
func replaceVault(ctx context.Context, tx pgx.Tx, v *vaultRow, n *nextRow, want taking) error {
	if want.after > v.lastRevision {
		return errAhead()
	}
	var unseen bool
	var underPresent, underOlder, ready int
	var nowTag, check []byte
	err := tx.QueryRow(ctx, `SELECT coalesce(max(revision) > $2, false), count(*) FILTER (WHERE key_number = $3), count(*) FILTER (WHERE key_number <> $3),
			(SELECT count(*) FROM vault.next_record WHERE user_id = $1), (SELECT tag FROM vault.now WHERE user_id = $1), `+readyCheck+`
		FROM vault.record WHERE user_id = $1`, v.user, want.after, v.keyNumber).Scan(&unseen, &underPresent, &underOlder, &ready, &nowTag, &check)
	if err != nil {
		return err
	}
	if unseen || !bytes.Equal(nowTag, want.nowTag) {
		return platform.Conflict("RECORDS_CHANGED", "Another device saved something meanwhile. Read it first")
	}
	if ready != want.records || !bytes.Equal(check, want.check) {
		p := platform.Conflict("NEXT_CHANGED", "Something else is ready than this device believes. Make it ready again")
		p.Facts = map[string]any{"there": ready}
		return p
	}
	// After a restore the same records can be there under two keys. Then the larger number counts.
	if present := max(underPresent, underOlder); ready+want.leaving < present {
		p := platform.Conflict("RECORDS_MISSING", "Fewer records are ready than there are now")
		p.Facts = map[string]any{"present": present, "there": ready}
		return p
	}

	if err := setAside(ctx, tx, v, v.keyNumber); err != nil {
		return err
	}
	first := nextThousand(v.lastRevision)
	for _, step := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM vault.record WHERE user_id = $1`, nil}, // their older copies go with them
		{`DELETE FROM vault.now WHERE user_id = $1`, nil},
		{`DELETE FROM vault.now_older WHERE user_id = $1`, nil},
		{`DELETE FROM vault.transfer WHERE user_id = $1`, nil},
		{`UPDATE vault.vault SET last_revision = $2 WHERE user_id = $1`, []any{first}},
		{`WITH moved AS (INSERT INTO vault.record (user_id, id, revision, key_number, box)
				SELECT user_id, id, $2 + ` + pageOf + `, $3, box FROM vault.next_record WHERE user_id = $1 ORDER BY id RETURNING revision)
			UPDATE vault.vault SET last_revision = greatest(last_revision, (SELECT max(revision) FROM moved)) WHERE user_id = $1`, []any{first, n.number}},
		{`UPDATE vault.vault SET version = version + 1, key_number = $2, recovery_wrap = $3, previous_wrap = $4,
			previous_token_hash = write_token_hash, write_token_hash = $5, last_next = $6, earlier_wraps = NULL WHERE user_id = $1`,
			[]any{n.number, n.recoveryWrap, n.previousWrap, n.tokenHash, n.id}},
	} {
		if _, err := tx.Exec(ctx, step.sql, append([]any{v.user}, step.args...)...); err != nil {
			return err
		}
	}
	if want.now != nil {
		tag := make([]byte, 16)
		rand.Read(tag)
		if _, err := tx.Exec(ctx, `INSERT INTO vault.now (user_id, tag, key_number, box) VALUES ($1, $2, $3, $4)`, v.user, tag, n.number, want.now); err != nil {
			return err
		}
	}
	// Until the next nightly copy, a restore would bring back records under the old key. So one is wanted soon.
	_, err = tx.Exec(ctx, `UPDATE platform.meta SET copy_wanted_at = now()`)
	return err
}

// pageOf numbers records from 0 so that those with the same number fit in one answer: one request of the
// app is at most 1 MB, but a whole vault can be 20. The order is that of the ids, which are random.
const pageOf = `(sum(octet_length(box)) OVER (ORDER BY id) - 1) / 983040`

// nextThousand is where the revisions go on after a line or a new key: at a round number, so that they
// don't show how many saves there were before.
func nextThousand(last int64) int64 { return (last/1000 + 1) * 1000 }
