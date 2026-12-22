package accounts

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/golang-jwt/jwt/v5"
)

// Three kinds of token, each signed with its own secret, so one can never be used as another:
// an access token (15 minutes, sent with every request), a refresh token (7 days, swapped for a new
// one each time it is used) and a reset token (10 minutes, to choose a new password once).

const resetTTL = 10 * time.Minute

type tokens struct {
	access, refresh       []byte
	accessTTL, refreshTTL time.Duration
}

// claims are the same fields as the old server's.
type claims struct {
	UserID  string `json:"userId"`
	Email   string `json:"email,omitempty"`
	Session string `json:"sid,omitempty"`
	Version *int   `json:"tv,omitempty"` // "User".tokenVersion when it was made

	Purpose     string `json:"purpose,omitempty"` // reset tokens only
	Fingerprint string `json:"pv,omitempty"`      // reset tokens only: of the password being replaced
	jwt.RegisteredClaims
}

func (t tokens) sign(c claims, secret []byte, ttl time.Duration) (string, time.Time, error) {
	now := time.Now().UTC().Truncate(time.Second)
	c.ID = platform.NewUUID() // two tokens made in the same second must still differ
	c.IssuedAt = jwt.NewNumericDate(now)
	c.ExpiresAt = jwt.NewNumericDate(now.Add(ttl))
	text, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString(secret)
	return text, now.Add(ttl), err
}

func read(text string, secret []byte) (*claims, error) {
	c := &claims{}
	_, err := jwt.ParseWithClaims(text, c, func(*jwt.Token) (any, error) { return secret, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired())
	if err != nil {
		return nil, err
	}
	return c, nil
}

// pair makes the two tokens of a session.
func (t tokens) pair(user *User, session string) (Tokens, time.Time, error) {
	c := claims{UserID: user.ID, Email: user.Email, Session: session, Version: &user.tokenVersion}
	access, _, err := t.sign(c, t.access, t.accessTTL)
	if err != nil {
		return Tokens{}, time.Time{}, err
	}
	refresh, expires, err := t.sign(c, t.refresh, t.refreshTTL)
	return Tokens{access, refresh}, expires, err
}

func (t tokens) readAccess(text string) (*claims, error) {
	c, err := read(text, t.access)
	if err != nil || c.UserID == "" {
		return nil, platform.Unauthorized("", "Invalid or expired access token")
	}
	return c, nil
}

func (t tokens) readRefresh(text string) (*claims, error) {
	c, err := read(text, t.refresh)
	if err != nil {
		return nil, platform.Unauthorized("", "Invalid or expired refresh token")
	}
	return c, nil
}

func (t tokens) resetSecret() []byte {
	mac := hmac.New(sha256.New, t.access)
	mac.Write([]byte("password-reset-token"))
	return []byte(hex.EncodeToString(mac.Sum(nil)))
}

// fingerprint of the present password hash. A reset token holds it, so the token stops working the
// moment the password changes.
func fingerprint(passwordHash string) string {
	sum := sha256.Sum256([]byte(passwordHash))
	return hex.EncodeToString(sum[:])[:16]
}

func (t tokens) signReset(user *User) (string, error) {
	text, _, err := t.sign(claims{UserID: user.ID, Purpose: "password_reset", Fingerprint: fingerprint(user.password)}, t.resetSecret(), resetTTL)
	return text, err
}

func (t tokens) readReset(text string) (*claims, error) {
	c, err := read(text, t.resetSecret())
	if err != nil || c.Purpose != "password_reset" || c.UserID == "" {
		return nil, errResetToken()
	}
	return c, nil
}

func bearer(r *http.Request) string {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return token
}

func errNoToken() error { return platform.Unauthorized("", "No token provided") }
func errResetToken() error {
	return platform.Invalid("INVALID_RESET_TOKEN", "Invalid or expired reset token")
}
