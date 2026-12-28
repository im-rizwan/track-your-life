package accounts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// All of this part's SQL is in this file.

// database is a pool or a transaction.
type database interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// User is a person as the app sees them. Their name, age and place are not here: the server doesn't
// know them.
type User struct {
	ID              string         `json:"id"`
	Email           string         `json:"email"`
	IsEmailVerified bool           `json:"isEmailVerified"`
	IsActive        bool           `json:"isActive"`
	LastLoginAt     *platform.Time `json:"lastLoginAt"`
	CreatedAt       platform.Time  `json:"createdAt"`
	UpdatedAt       platform.Time  `json:"updatedAt"`

	password     string // the hash. Small letters keep these two out of every answer
	tokenVersion int
}

// Tokens are what a device keeps to stay signed in.
type Tokens struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
}

type signedInAnswer struct {
	User   *User  `json:"user"`
	Tokens Tokens `json:"tokens"`
}

const userColumns = `id, email, email_verified, active, last_sign_in_at, created_at, updated_at, password, token_version`

func scanUser(row pgx.Row) (*User, error) {
	var u User
	var lastSignIn *time.Time
	var created, updated time.Time
	err := row.Scan(&u.ID, &u.Email, &u.IsEmailVerified, &u.IsActive, &lastSignIn, &created, &updated, &u.password, &u.tokenVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.LastLoginAt, u.CreatedAt, u.UpdatedAt = platform.TimeOrNull(lastSignIn), platform.Time(created), platform.Time(updated)
	return &u, nil
}

func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// userByEmail finds an account. One that isn't confirmed can only be left from an earlier version, and doesn't count.
func userByEmail(ctx context.Context, db database, email string) (*User, error) {
	return scanUser(db.QueryRow(ctx, `SELECT `+userColumns+` FROM accounts.account WHERE email = $1 AND email_verified`, email))
}

func userByID(ctx context.Context, db database, id string) (*User, error) {
	return scanUser(db.QueryRow(ctx, `SELECT `+userColumns+` FROM accounts.account WHERE id = $1`, id))
}

// addUser makes an account for someone who has confirmed their address, or gives nil if the address has one.
// What this very newcomer agreed to goes on it, never what somebody else ticked for the same address.
func addUser(ctx context.Context, tx pgx.Tx, email string, n newcomer) (*User, error) {
	// The server's version before this one made the account first. One that nobody confirmed is in the way.
	if _, err := tx.Exec(ctx, `DELETE FROM accounts.account WHERE email = $1 AND NOT email_verified`, email); err != nil {
		return nil, err
	}
	user, err := scanUser(tx.QueryRow(ctx, `INSERT INTO accounts.account (id, email, email_verified, password, created_at, updated_at, agreed) VALUES ($1, $2, true, $3, $4, $4, nullif($5, ''))
		ON CONFLICT (email) DO NOTHING RETURNING `+userColumns, platform.NewUUID(), email, n.password, now(), n.agreed))
	if err != nil || user == nil {
		return nil, err
	}
	return user, journal(ctx, tx, user.ID, "password_changed", map[string]any{"password": user.password, "verified": true})
}

// --- Newcomers: sign-ups that nobody has confirmed yet. Nothing here looks whether the address has an account ---

type newcomer struct{ id, password, agreed string }

// addNewcomer never takes another's place. Whoever began that one would see that somebody else signed up. The limits on
// emails keep them few.
func addNewcomer(ctx context.Context, db database, n newcomer, address, number []byte, codeHash string) error {
	_, err := db.Exec(ctx, `INSERT INTO accounts.newcomer (id, address_hash, number_hash, password, code_hash, code_until, created_at, agreed)
		VALUES ($1, $2, $3, $4, $5, $6, clock_timestamp(), nullif($7, ''))`, n.id, address, number, n.password, codeHash, now().Add(codeTTL), n.agreed)
	return err
}

func newcomerByNumber(ctx context.Context, db database, address, number []byte) (*newcomer, error) {
	var n newcomer
	err := db.QueryRow(ctx, `SELECT id, password, coalesce(agreed, '') FROM accounts.newcomer WHERE address_hash = $1 AND number_hash = $2`, address, number).Scan(&n.id, &n.password, &n.agreed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &n, err
}

// renumberNewcomer gives the newest sign-up with this password a new number. Its code, if one is in the mailbox,
// still works. The sign-ups of others stay as they are.
func renumberNewcomer(ctx context.Context, db database, address []byte, passwordHash string, number []byte) (found bool, err error) {
	tag, err := db.Exec(ctx, `UPDATE accounts.newcomer SET number_hash = $3 WHERE id =
		(SELECT id FROM accounts.newcomer WHERE address_hash = $1 AND password = $2 ORDER BY created_at DESC LIMIT 1)`, address, passwordHash, number)
	return tag.RowsAffected() > 0, err
}

// recodeNewcomer puts a new code in the place of the one before.
func recodeNewcomer(ctx context.Context, db database, id, codeHash string) error {
	_, err := db.Exec(ctx, `UPDATE accounts.newcomer SET code_hash = $2, code_until = $3 WHERE id = $1`, id, codeHash, now().Add(codeTTL))
	return err
}

func newcomerCodeStands(ctx context.Context, db database, id, codeHash string) (stands bool, err error) {
	err = db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM accounts.newcomer WHERE id = $1 AND code_hash = $2 AND code_until > $3)`, id, codeHash, now()).Scan(&stands)
	return stands, err
}

// useNewcomer ends a sign-up with its code. Of several requests with the same code, only one gets true. Other
// sign-ups with this address stay until they run out: whoever began them would see that somebody has confirmed it.
func useNewcomer(ctx context.Context, db database, id, codeHash string) (bool, error) {
	tag, err := db.Exec(ctx, `DELETE FROM accounts.newcomer WHERE id = $1 AND code_hash = $2 AND code_until > $3`, id, codeHash, now())
	return tag.RowsAffected() == 1, err
}

func noteSignIn(ctx context.Context, db database, id string) error {
	_, err := db.Exec(ctx, `UPDATE accounts.account SET last_sign_in_at = $2, updated_at = $2 WHERE id = $1`, id, now())
	return err
}

// setPassword replaces the password only while it is still the one that was checked, and signs every
// device out. It gives nil if the password changed meanwhile.
func setPassword(ctx context.Context, db database, user *User, newHash string, verified bool) (*User, error) {
	updated, err := scanUser(db.QueryRow(ctx, `
		UPDATE accounts.account SET password = $3, token_version = token_version + 1,
			email_verified = email_verified OR $4, updated_at = $5
		WHERE id = $1 AND password = $2 RETURNING `+userColumns, user.ID, user.password, newHash, verified, now()))
	if err != nil || updated == nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `DELETE FROM accounts.session WHERE user_id = $1`, user.ID); err != nil {
		return nil, err
	}
	return updated, journal(ctx, db, user.ID, "password_changed", map[string]any{"password": newHash, "verified": updated.IsEmailVerified})
}

// setEmail changes the address. The old one is told, in the same step, in case it wasn't its owner who
// did this. A change that was waiting is off.
func setEmail(ctx context.Context, db database, user *User, email string) error {
	if _, err := db.Exec(ctx, `UPDATE accounts.account SET email = $2, email_verified = true, updated_at = $3 WHERE id = $1`, user.ID, email, now()); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `DELETE FROM accounts.email_change WHERE user_id = $1`, user.ID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `INSERT INTO mail.outbox (user_id, to_address, kind) VALUES ($1, $2, 'email_changed')`, user.ID, user.Email); err != nil {
		return err
	}
	return journal(ctx, db, user.ID, "email_changed", map[string]any{"email": email})
}

const emailWait = 14 * 24 * time.Hour

// letEmailWait notes a change of address for later, with a notice to the present address. Asking again
// for the same address doesn't move the date. Another address starts its own wait.
func letEmailWait(ctx context.Context, db database, userID, email string) (due time.Time, err error) {
	err = db.QueryRow(ctx, `SELECT due_at FROM accounts.email_change WHERE user_id = $1 AND new_email = $2`, userID, email).Scan(&due)
	if !errors.Is(err, pgx.ErrNoRows) {
		return due, err
	}
	due = time.Now().UTC().Add(emailWait).Truncate(time.Second)
	if _, err := db.Exec(ctx, `INSERT INTO accounts.email_change (user_id, new_email, requested_at, due_at) VALUES ($1, $2, clock_timestamp(), $3)
		ON CONFLICT (user_id) DO UPDATE SET new_email = $2, due_at = $3, requested_at = excluded.requested_at, notified_at = NULL`, userID, email, due); err != nil {
		return due, err
	}
	_, err = db.Exec(ctx, `INSERT INTO mail.outbox (user_id, kind, params) VALUES ($1, 'email_change_waiting', $2)`, userID, map[string]string{"due": due.Format(time.RFC3339)})
	return due, err
}

// ChangeWaitingEmails is a job: it changes the addresses that have waited long enough. Taking the row
// away and changing the address is one step, so a device that stops it at the same moment either
// stops it or comes too late, never half of each.
func (s *Service) ChangeWaitingEmails(ctx context.Context) error {
	const ready = `due_at <= now() AND notified_at <= now() - interval '14 days' + interval '1 hour'`
	rows, err := s.db.Query(ctx, `SELECT user_id FROM accounts.email_change WHERE `+ready)
	if err != nil {
		return err
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range users {
		err := platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
			if err := takeAccount(ctx, tx, id); err != nil {
				return err
			}
			var email string
			err := tx.QueryRow(ctx, `DELETE FROM accounts.email_change WHERE user_id = $1 AND `+ready+` RETURNING new_email`, id).Scan(&email)
			if errors.Is(err, pgx.ErrNoRows) { // stopped a moment ago
				return nil
			}
			if err != nil {
				return err
			}
			user, err := userByID(ctx, tx, id)
			if err != nil || user == nil {
				return err
			}
			return setEmail(ctx, tx, user, email)
		})
		if platform.IsDuplicate(err) { // somebody signed up with that address meanwhile
			err = s.dropWaitingEmail(ctx, id)
		}
		if err != nil {
			return err
		}
	}
	if len(users) > 0 {
		s.codes.Wake()
	}
	return nil
}

// dropWaitingEmail ends a change that can't be made any more. The journal knows it, or a restore would let it
// wait again.
func (s *Service) dropWaitingEmail(ctx context.Context, id string) error {
	return platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM accounts.email_change WHERE user_id = $1`, id); err != nil {
			return err
		}
		return journal(ctx, tx, id, "email_change_dropped", map[string]any{})
	})
}

// journal notes a change that a restore from a backup must not undo.
func journal(ctx context.Context, db database, id, kind string, state map[string]any) error {
	_, err := db.Exec(ctx, `SELECT platform.note($1, $2, $3)`, id, kind, state)
	return err
}

func signOutEverywhere(ctx context.Context, db database, id string) error {
	if _, err := db.Exec(ctx, `UPDATE accounts.account SET token_version = token_version + 1, updated_at = $2 WHERE id = $1`, id, now()); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `DELETE FROM accounts.session WHERE user_id = $1`, id)
	return err
}

// deleteUser also leaves the goodbye notice and the journal row (see migrations/002_accounts.sql).
func deleteUser(ctx context.Context, db database, id string) error {
	_, err := db.Exec(ctx, `SELECT accounts.delete_user($1)`, id)
	return err
}

// --- Emailed codes ---

// What a code is for.
const (
	forVerifying = "EMAIL_VERIFICATION"
	forReset     = "PASSWORD_RESET"
	forDeletion  = "ACCOUNT_DELETION"
	forChange    = "EMAIL_CHANGE"
)

type storedCode struct{ id, newEmail string }

// replaceCode stores a new code and makes earlier ones for the same purpose useless. If the account is gone meanwhile,
// it stores nothing.
func replaceCode(ctx context.Context, db database, userID, purpose, hash, newEmail string) error {
	at := now()
	if err := holdAccount(ctx, db, userID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `UPDATE accounts.code SET used_at = $3 WHERE user_id = $1 AND purpose = $2 AND used_at IS NULL`, userID, purpose, at); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `INSERT INTO accounts.code (id, user_id, purpose, code_hash, new_email, expires_at, created_at)
		SELECT $1, id, $3, $4, nullif($5, ''), $6, $7 FROM accounts.account WHERE id = $2`,
		platform.NewUUID(), userID, purpose, hash, newEmail, at.Add(codeTTL), at)
	return err
}

// holdAccount keeps an account from being deleted until the transaction ends. Deleting it takes the account first and
// then its codes. In the other order the two could wait for each other, and the owner would get an error.
func holdAccount(ctx context.Context, db database, userID string) error {
	_, err := db.Exec(ctx, `SELECT FROM accounts.account WHERE id = $1 FOR KEY SHARE`, userID)
	return err
}

// takeAccount is for whoever goes on to change the account after using a code. It comes first, for the same reason. The
// strongest lock at once: the address is a unique column, and changing one needs it.
func takeAccount(ctx context.Context, db database, userID string) error {
	_, err := db.Exec(ctx, `SELECT FROM accounts.account WHERE id = $1 FOR UPDATE`, userID)
	return err
}

// storeNothing writes as much as replaceCode, for an address without an account: a row that nobody reads, gone in a day.
func storeNothing(ctx context.Context, db database) error {
	if err := holdAccount(ctx, db, ""); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `UPDATE accounts.code SET used_at = $1 WHERE user_id = '' AND used_at IS NULL`, now()); err != nil {
		return err
	}
	return addFailure(ctx, db, "nobody")
}

// codeByHash finds a code that still works. It gives nil for a wrong, used or expired one.
func codeByHash(ctx context.Context, db database, userID, purpose, hash string) (*storedCode, error) {
	var c storedCode
	err := db.QueryRow(ctx, `SELECT id, coalesce(new_email, '') FROM accounts.code
		WHERE user_id = $1 AND purpose = $2 AND code_hash = $3 AND used_at IS NULL AND expires_at > $4`,
		userID, purpose, hash, now()).Scan(&c.id, &c.newEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &c, err
}

// useCode marks a code as used. Of several requests with the same code, only one gets true.
func useCode(ctx context.Context, db database, id string) (bool, error) {
	tag, err := db.Exec(ctx, `UPDATE accounts.code SET used_at = $2 WHERE id = $1 AND used_at IS NULL`, id, now())
	return tag.RowsAffected() == 1, err
}

// --- Wrong passwords of the last 15 minutes ---

// who they are counted for: an address, whether or not it has an account. The address itself isn't stored.
func (s *Service) countedFor(email string) string {
	return "address " + hex.EncodeToString(s.keyed("failed-sign-in", email))
}

func failures(ctx context.Context, db database, who string) (n int, err error) {
	err = db.QueryRow(ctx, `SELECT count(*) FROM accounts.failed_sign_in WHERE who = $1 AND attempted_at >= $2`, who, now().Add(-failureWindow)).Scan(&n)
	return n, err
}

func addFailure(ctx context.Context, db database, who string) error {
	_, err := db.Exec(ctx, `INSERT INTO accounts.failed_sign_in (who, attempted_at) VALUES ($1, $2)`, who, now())
	return err
}

// --- Sessions. A session is one row; its id stays the same while the refresh token in it changes ---

// hashToken: only this is stored, so nobody can sign in with what is in the database. No key and no
// salt are needed, because a token is long and random.
func hashToken(refresh string) []byte {
	sum := sha256.Sum256([]byte(refresh))
	return sum[:]
}

func addSession(ctx context.Context, db database, id, userID, refresh string, expires time.Time, meta platform.ClientMeta) error {
	_, err := db.Exec(ctx, `INSERT INTO accounts.session (id, user_id, token_hash, expires_at, user_agent, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`, id, userID, hashToken(refresh), wholeDay(expires), meta.UserAgent, now())
	return err
}

type sessionRow struct {
	id, userID string
	expires    time.Time
}

func sessionByToken(ctx context.Context, db database, refresh string) (*sessionRow, error) {
	var s sessionRow
	err := db.QueryRow(ctx, `SELECT id, user_id, expires_at FROM accounts.session WHERE token_hash = $1`, hashToken(refresh)).Scan(&s.id, &s.userID, &s.expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &s, err
}

// sessionState says whether a device is still signed in, and whether its password was typed in the last
// five minutes.
func sessionState(ctx context.Context, db database, id, userID string) (exists, knowsPassword bool, err error) {
	err = db.QueryRow(ctx, `SELECT true, coalesce(password_until > now(), false) FROM accounts.session WHERE id = $1 AND user_id = $2`, id, userID).Scan(&exists, &knowsPassword)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return exists, knowsPassword, err
}

func notePassword(ctx context.Context, db database, id string) error {
	_, err := db.Exec(ctx, `UPDATE accounts.session SET password_until = now() + interval '5 minutes' WHERE id = $1`, id)
	return err
}

// wholeDay hides at what time a device was used. JWTs have their exact end inside.
func wholeDay(t time.Time) time.Time { return t.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour) }

// swapToken puts a new refresh token in the place of the old one. Of several requests with the same
// old token, only one gets true.
func swapToken(ctx context.Context, db database, old, refresh string, expires time.Time, meta platform.ClientMeta) (bool, error) {
	tag, err := db.Exec(ctx, `UPDATE accounts.session SET token_hash = $2, expires_at = $3, last_used_on = (now() AT TIME ZONE 'UTC')::date,
		user_agent = coalesce($4, user_agent) WHERE token_hash = $1`,
		hashToken(old), hashToken(refresh), wholeDay(expires), meta.UserAgent)
	return tag.RowsAffected() == 1, err
}

func deleteSessionByToken(ctx context.Context, db database, refresh string) error {
	_, err := db.Exec(ctx, `DELETE FROM accounts.session WHERE token_hash = $1`, hashToken(refresh))
	return err
}

func deleteSession(ctx context.Context, db database, id, userID string) (bool, error) {
	tag, err := db.Exec(ctx, `DELETE FROM accounts.session WHERE id = $1 AND user_id = $2`, id, userID)
	return tag.RowsAffected() > 0, err
}

// Session is one signed-in device, as shown in the app.
type Session struct {
	ID         string        `json:"id"`
	DeviceName string        `json:"deviceName"`
	AppVersion *string       `json:"appVersion"`
	UserAgent  *string       `json:"userAgent"`
	IPAddress  *string       `json:"ipAddress"` // always null: it isn't kept. The app expects the field
	CreatedAt  platform.Time `json:"createdAt"`
	LastUsedAt platform.Time `json:"lastUsedAt"` // only the day is known: its noon
	Current    bool          `json:"current"`
}

func sessionsOf(ctx context.Context, db database, userID string) ([]Session, error) {
	rows, err := db.Query(ctx, `SELECT id, user_agent, created_at, least(greatest(last_used_on + interval '12 hours', created_at AT TIME ZONE 'UTC'), now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' FROM accounts.session
		WHERE user_id = $1 AND expires_at > $2 ORDER BY last_used_on DESC, created_at DESC`, userID, now())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Session, error) {
		var s Session
		var created, used time.Time
		err := row.Scan(&s.ID, &s.UserAgent, &created, &used)
		s.CreatedAt, s.LastUsedAt = platform.Time(created), platform.Time(used)
		s.DeviceName, s.AppVersion = describeDevice(s.UserAgent)
		return s, err
	})
}

// Clean removes what has expired: sessions, codes and old failed sign-ins. A daily job.
func (s *Service) Clean(ctx context.Context) error {
	for _, sql := range []string{
		`DELETE FROM accounts.session WHERE expires_at < $1`,
		`DELETE FROM accounts.code WHERE expires_at < $1::timestamptz - interval '1 day'`,
		`DELETE FROM accounts.newcomer WHERE created_at < $1::timestamptz - interval '7 days'`,
		`DELETE FROM accounts.failed_sign_in WHERE attempted_at < $1::timestamptz - interval '1 day'`,
	} {
		if _, err := s.db.Exec(ctx, sql, now()); err != nil {
			return err
		}
	}
	return nil
}
