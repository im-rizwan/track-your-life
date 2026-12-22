package accounts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// All of this part's SQL is in this file. The tables belong to the old server's tool (Prisma), whose
// times have no zone and are always UTC. It fills "id" and "updatedAt" itself, so we do that too.

// database is a pool or a transaction.
type database interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// User is a person as the app sees them. The order of the fields is the old server's.
type User struct {
	ID              string         `json:"id"`
	Email           string         `json:"email"`
	IsEmailVerified bool           `json:"isEmailVerified"`
	DisplayName     *string        `json:"displayName"`
	Age             *int           `json:"age"`
	BirthDate       *platform.Time `json:"birthDate"`
	TimeAhead       bool           `json:"timeAhead"`
	City            *string        `json:"city"`
	Country         *string        `json:"country"`
	IsOnboarded     bool           `json:"isOnboarded"`
	Latitude        *float64       `json:"latitude"`
	Longitude       *float64       `json:"longitude"`
	Timezone        *string        `json:"timezone"`
	LastLoginAt     *platform.Time `json:"lastLoginAt"`
	IsActive        bool           `json:"isActive"`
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

const userColumns = `id, email, "isEmailVerified", "displayName", age, "birthDate", "timeAhead", city, country,
	"isOnboarded", latitude, longitude, timezone, "lastLoginAt", "isActive", "createdAt", "updatedAt", password, "tokenVersion"`

func scanUser(row pgx.Row) (*User, error) {
	var u User
	var birth, lastLogin *time.Time
	var created, updated time.Time
	err := row.Scan(&u.ID, &u.Email, &u.IsEmailVerified, &u.DisplayName, &u.Age, &birth, &u.TimeAhead, &u.City, &u.Country,
		&u.IsOnboarded, &u.Latitude, &u.Longitude, &u.Timezone, &lastLogin, &u.IsActive, &created, &updated, &u.password, &u.tokenVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.BirthDate, u.LastLoginAt = platform.TimeOrNull(birth), platform.TimeOrNull(lastLogin)
	u.CreatedAt, u.UpdatedAt = platform.Time(created), platform.Time(updated)
	return &u, nil
}

func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

func userByEmail(ctx context.Context, db database, email string) (*User, error) {
	return scanUser(db.QueryRow(ctx, `SELECT `+userColumns+` FROM "User" WHERE email = $1`, email))
}

func userByID(ctx context.Context, db database, id string) (*User, error) {
	return scanUser(db.QueryRow(ctx, `SELECT `+userColumns+` FROM "User" WHERE id = $1`, id))
}

func addUser(ctx context.Context, db database, email, passwordHash string) (id string, err error) {
	id = platform.NewRowID()
	_, err = db.Exec(ctx, `INSERT INTO "User" (id, email, password, "createdAt", "updatedAt") VALUES ($1, $2, $3, $4, $4)`,
		id, email, passwordHash, now())
	return id, err
}

func markVerified(ctx context.Context, db database, id string) (*User, error) {
	return scanUser(db.QueryRow(ctx, `UPDATE "User" SET "isEmailVerified" = true, "updatedAt" = $2 WHERE id = $1 RETURNING `+userColumns, id, now()))
}

func noteSignIn(ctx context.Context, db database, id string) error {
	_, err := db.Exec(ctx, `UPDATE "User" SET "lastLoginAt" = $2, "updatedAt" = $2 WHERE id = $1`, id, now())
	return err
}

// setPassword replaces the password only while it is still the one that was checked, and signs every
// device out. It gives nil if the password changed meanwhile.
func setPassword(ctx context.Context, db database, user *User, newHash string, verified bool) (*User, error) {
	updated, err := scanUser(db.QueryRow(ctx, `
		UPDATE "User" SET password = $3, "tokenVersion" = "tokenVersion" + 1,
			"isEmailVerified" = "isEmailVerified" OR $4, "updatedAt" = $5
		WHERE id = $1 AND password = $2 RETURNING `+userColumns, user.ID, user.password, newHash, verified, now()))
	if err != nil || updated == nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `DELETE FROM "RefreshToken" WHERE "userId" = $1`, user.ID); err != nil {
		return nil, err
	}
	return updated, journal(ctx, db, user.ID, "password_changed", map[string]any{"password": newHash})
}

func setEmail(ctx context.Context, db database, id, email string) error {
	_, err := db.Exec(ctx, `UPDATE "User" SET email = $2, "isEmailVerified" = true, "updatedAt" = $3 WHERE id = $1`, id, email, now())
	if err != nil {
		return err
	}
	return journal(ctx, db, id, "email_changed", map[string]any{"email": email})
}

// journal notes a change that a restore from a backup must not undo.
func journal(ctx context.Context, db database, id, kind string, state map[string]any) error {
	_, err := db.Exec(ctx, `INSERT INTO platform.journal (user_id, kind, state) VALUES ($1, $2, $3)`, id, kind, state)
	return err
}

func signOutEverywhere(ctx context.Context, db database, id string) error {
	if _, err := db.Exec(ctx, `UPDATE "User" SET "tokenVersion" = "tokenVersion" + 1, "updatedAt" = $2 WHERE id = $1`, id, now()); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `DELETE FROM "RefreshToken" WHERE "userId" = $1`, id)
	return err
}

// deleteUser also leaves the goodbye notice and the journal row (see migrations/003_accounts.sql).
func deleteUser(ctx context.Context, db database, id string) error {
	_, err := db.Exec(ctx, `SELECT accounts.delete_user($1)`, id)
	return err
}

// --- Emailed codes ---

// What a code is for. The names are the old server's.
const (
	forVerifying = "EMAIL_VERIFICATION"
	forReset     = "PASSWORD_RESET"
	forDeletion  = "ACCOUNT_DELETION"
	forChange    = "EMAIL_CHANGE"
)

type storedCode struct {
	id, token string
	newEmail  string
}

// replaceCode stores a new code and makes earlier ones for the same purpose useless.
func replaceCode(ctx context.Context, db database, userID, purpose, token, newEmail string) error {
	at := now()
	if _, err := db.Exec(ctx, `UPDATE "OtpToken" SET "isUsed" = true, "usedAt" = $3, "updatedAt" = $3
		WHERE "userId" = $1 AND purpose = $2::"OtpPurpose" AND NOT "isUsed"`, userID, purpose, at); err != nil {
		return err
	}
	var metadata []byte
	if newEmail != "" {
		metadata, _ = json.Marshal(map[string]string{"newEmail": newEmail})
	}
	_, err := db.Exec(ctx, `INSERT INTO "OtpToken" (id, "userId", token, purpose, "expiresAt", metadata, "createdAt", "updatedAt")
		VALUES ($1, $2, $3, $4::"OtpPurpose", $5, $6::jsonb, $7, $7)`, platform.NewRowID(), userID, token, purpose, at.Add(codeTTL), metadata, at)
	return err
}

func openCodes(ctx context.Context, db database, userID, purpose string) ([]storedCode, error) {
	rows, err := db.Query(ctx, `SELECT id, token, coalesce(metadata->>'newEmail', '') FROM "OtpToken"
		WHERE "userId" = $1 AND purpose = $2::"OtpPurpose" AND NOT "isUsed" AND "expiresAt" > $3 ORDER BY "createdAt" DESC LIMIT 5`,
		userID, purpose, now())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (storedCode, error) {
		var c storedCode
		return c, row.Scan(&c.id, &c.token, &c.newEmail)
	})
}

// useCode marks a code as used. Of several requests with the same code, only one gets true.
func useCode(ctx context.Context, db database, id string) (bool, error) {
	tag, err := db.Exec(ctx, `UPDATE "OtpToken" SET "isUsed" = true, "usedAt" = $2, "updatedAt" = $2 WHERE id = $1 AND NOT "isUsed"`, id, now())
	return tag.RowsAffected() == 1, err
}

func codeSentSince(ctx context.Context, db database, userID, purpose string, since time.Duration) (sent bool, err error) {
	err = db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM "OtpToken" WHERE "userId" = $1 AND purpose = $2::"OtpPurpose" AND "createdAt" >= $3)`,
		userID, purpose, now().Add(-since)).Scan(&sent)
	return sent, err
}

// --- Failed sign-ins ---

// failures counts wrong passwords in the last 15 minutes: of an account, or of an email without one.
type failures interface {
	recent(ctx context.Context, db database) (int, error)
	add(ctx context.Context, db database, meta platform.ClientMeta) error
}

type accountFailures struct{ userID string }

func (f accountFailures) recent(ctx context.Context, db database) (n int, err error) {
	err = db.QueryRow(ctx, `SELECT count(*) FROM "FailedLoginAttempt" WHERE "userId" = $1 AND "attemptedAt" >= $2`,
		f.userID, now().Add(-failureWindow)).Scan(&n)
	return n, err
}

func (f accountFailures) add(ctx context.Context, db database, meta platform.ClientMeta) error {
	_, err := db.Exec(ctx, `INSERT INTO "FailedLoginAttempt" (id, "userId", "ipAddress", "userAgent", "attemptedAt", "createdAt") VALUES ($1, $2, $3, $4, $5, $5)`,
		platform.NewRowID(), f.userID, meta.Address, meta.UserAgent, now())
	return err
}

func forgetFailures(ctx context.Context, db database, userID string) error {
	_, err := db.Exec(ctx, `DELETE FROM "FailedLoginAttempt" WHERE "userId" = $1`, userID)
	return err
}

type unknownFailures struct{ hash []byte }

func (s *Service) unknownEmail(email string) unknownFailures {
	mac := hmac.New(sha256.New, []byte(s.cfg.JWTSecret))
	mac.Write([]byte("unknown-email\n" + email))
	return unknownFailures{mac.Sum(nil)}
}

func (f unknownFailures) recent(ctx context.Context, db database) (n int, err error) {
	err = db.QueryRow(ctx, `SELECT count(*) FROM accounts.unknown_attempt WHERE email_hash = $1 AND attempted_at >= $2`,
		f.hash, now().Add(-failureWindow)).Scan(&n)
	return n, err
}

func (f unknownFailures) add(ctx context.Context, db database, _ platform.ClientMeta) error {
	_, err := db.Exec(ctx, `INSERT INTO accounts.unknown_attempt (email_hash, attempted_at) VALUES ($1, $2)`, f.hash, now())
	return err
}

// --- Sessions. A session is one row; its id stays the same while the refresh token in it changes ---

func addSession(ctx context.Context, db database, id, userID, refresh string, expires time.Time, meta platform.ClientMeta) error {
	_, err := db.Exec(ctx, `INSERT INTO "RefreshToken" (id, "userId", token, "expiresAt", "ipAddress", "userAgent", "createdAt", "lastUsedAt")
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`, id, userID, refresh, expires, meta.Address, meta.UserAgent, now())
	return err
}

type sessionRow struct {
	id, userID string
	expires    time.Time
}

func sessionByToken(ctx context.Context, db database, refresh string) (*sessionRow, error) {
	var s sessionRow
	err := db.QueryRow(ctx, `SELECT id, "userId", "expiresAt" FROM "RefreshToken" WHERE token = $1`, refresh).Scan(&s.id, &s.userID, &s.expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &s, err
}

func sessionExists(ctx context.Context, db database, id, userID string) (exists bool, err error) {
	err = db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM "RefreshToken" WHERE id = $1 AND "userId" = $2)`, id, userID).Scan(&exists)
	return exists, err
}

// swapToken puts a new refresh token in the place of the old one. Of several requests with the same
// old token, only one gets true.
func swapToken(ctx context.Context, db database, old, refresh string, expires time.Time, meta platform.ClientMeta) (bool, error) {
	tag, err := db.Exec(ctx, `UPDATE "RefreshToken" SET token = $2, "expiresAt" = $3, "lastUsedAt" = $4,
		"userAgent" = coalesce($5, "userAgent"), "ipAddress" = coalesce($6, "ipAddress") WHERE token = $1`,
		old, refresh, expires, now(), meta.UserAgent, meta.Address)
	return tag.RowsAffected() == 1, err
}

func deleteSessionByToken(ctx context.Context, db database, refresh string) error {
	_, err := db.Exec(ctx, `DELETE FROM "RefreshToken" WHERE token = $1`, refresh)
	return err
}

func deleteSession(ctx context.Context, db database, id, userID string) (bool, error) {
	tag, err := db.Exec(ctx, `DELETE FROM "RefreshToken" WHERE id = $1 AND "userId" = $2`, id, userID)
	return tag.RowsAffected() > 0, err
}

// Session is one signed-in device, as shown in the app.
type Session struct {
	ID         string        `json:"id"`
	DeviceName string        `json:"deviceName"`
	AppVersion *string       `json:"appVersion"`
	UserAgent  *string       `json:"userAgent"`
	IPAddress  *string       `json:"ipAddress"`
	CreatedAt  platform.Time `json:"createdAt"`
	LastUsedAt platform.Time `json:"lastUsedAt"`
	Current    bool          `json:"current"`
}

func sessionsOf(ctx context.Context, db database, userID string) ([]Session, error) {
	rows, err := db.Query(ctx, `SELECT id, "userAgent", "ipAddress", "createdAt", "lastUsedAt" FROM "RefreshToken"
		WHERE "userId" = $1 AND "expiresAt" > $2 ORDER BY "lastUsedAt" DESC`, userID, now())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Session, error) {
		var s Session
		var created, used time.Time
		err := row.Scan(&s.ID, &s.UserAgent, &s.IPAddress, &created, &used)
		s.CreatedAt, s.LastUsedAt = platform.Time(created), platform.Time(used)
		s.DeviceName, s.AppVersion = describeDevice(s.UserAgent)
		return s, err
	})
}

// Clean removes what has expired: sessions, codes and old failed sign-ins. A daily job.
func (s *Service) Clean(ctx context.Context) error {
	for _, sql := range []string{
		`DELETE FROM "RefreshToken" WHERE "expiresAt" < $1`,
		`DELETE FROM "OtpToken" WHERE "expiresAt" < $1::timestamp - interval '1 day'`,
		`DELETE FROM "FailedLoginAttempt" WHERE "attemptedAt" < $1::timestamp - interval '1 day'`,
		`DELETE FROM accounts.unknown_attempt WHERE attempted_at < $1::timestamp - interval '1 day'`,
	} {
		if _, err := s.db.Exec(ctx, sql, now()); err != nil {
			return err
		}
	}
	return nil
}
