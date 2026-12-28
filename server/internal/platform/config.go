// Package platform holds what every part needs and no part owns: settings, logs, limits,
// the database connection and the shape of answers. It has no product rules.
package platform

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is every setting of the server. They come from the environment only.
type Config struct {
	Mode string // "live", "rehearsal" or "test"
	Port string

	Databases Databases

	JWTSecret     string
	RefreshSecret string
	AccessTTL     time.Duration
	RefreshTTL    time.Duration

	CORSOrigin     string
	TrustedProxies int // how many proxies stand in front of the server (Render: 1)

	LimitWindow   time.Duration
	LimitSignedIn int // requests in a window for one account
	LimitAddress  int // and for one address that isn't signed in
	StrictLimits  bool

	PasswordChecks int   // how many passwords are checked at the same time
	VaultMaxBytes  int64 // space for one account's records, and as much again for older copies

	DatabaseMaxBytes int64 // the size at which the database stops taking entries (Neon's free plan: 1 GB)

	VaultNewBytes  int64         // the same for an account in its first week
	EmailsPerMonth int           // what the email service's plan allows, 0 for no limit
	EmailEvery     time.Duration // between two emails: the service takes one a second (internal/mail/line.go)
	EmailOff       bool          // codes and notices are not sent. Never in live mode
	EmailJS        EmailJS

	// The versions of the Terms and the Privacy Policy that somebody may agree to when they sign up, each the day on the
	// pages. Without one the server doesn't ask, because nobody can agree to pages that aren't there.
	TermsVersions []string

	// How often a day, to everybody together, the server says at once that an address has an account. It answers four times
	// as many questions (accounts/taken.go). 0 is never: the address itself is told by email, and nobody else learns it.
	SayTakenPerDay int

	WebSignUp bool // whether a browser may make an account. Off once the website sends people to the phone app
}

// Databases has one address for each part. Each signs in with its own user.
type Databases struct{ Accounts, Vault, Catalogue, Mail, Platform string }

// EmailJS is the account at the present email service.
type EmailJS struct{ ServiceID, TemplateID, PublicKey, PrivateKey string }

// Test reports whether the server runs for automatic tests: codes are stored readable, limits are loose.
func (c Config) Test() bool { return c.Mode == "test" }

// Live reports whether real people use this server.
func (c Config) Live() bool { return c.Mode == "live" }

// LoadConfig reads and checks the settings. All problems are reported together.
func LoadConfig() (Config, error) {
	r := reader{}
	c := Config{
		Mode:             r.text("MODE", "live"),
		Port:             r.text("PORT", "10000"),
		JWTSecret:        r.secret("JWT_SECRET"),
		RefreshSecret:    r.secret("JWT_REFRESH_SECRET"),
		AccessTTL:        r.duration("JWT_EXPIRES_IN", "15m"),
		RefreshTTL:       r.duration("JWT_REFRESH_EXPIRES_IN", "7d"),
		CORSOrigin:       r.text("CORS_ORIGIN", "*"),
		TrustedProxies:   r.number("TRUSTED_PROXIES", 1),
		LimitWindow:      time.Duration(r.number("RATE_LIMIT_WINDOW_MS", 900000)) * time.Millisecond,
		LimitSignedIn:    r.number("RATE_LIMIT_MAX_REQUESTS_PER_USER", 1500),
		LimitAddress:     r.number("RATE_LIMIT_MAX_REQUESTS", 1500),
		PasswordChecks:   r.number("PASSWORD_CHECKS", 2),
		VaultMaxBytes:    int64(r.number("VAULT_MAX_MB", 20)) << 20,
		VaultNewBytes:    int64(r.number("VAULT_NEW_MB", 5)) << 20,
		DatabaseMaxBytes: int64(r.number("DATABASE_MAX_MB", 1024)) << 20,
		EmailsPerMonth:   r.number("EMAILS_PER_MONTH", 200), // EmailJS's free plan
		SayTakenPerDay:   r.number("SAY_TAKEN_PER_DAY", 50),
		EmailOff:         r.text("DISABLE_EMAIL", "false") == "true",
		EmailJS: EmailJS{
			ServiceID:  r.text("EMAILJS_SERVICE_ID", ""),
			TemplateID: r.text("EMAILJS_TEMPLATE_ID", ""),
			PublicKey:  r.text("EMAILJS_PUBLIC_KEY", ""),
			PrivateKey: r.text("EMAILJS_PRIVATE_KEY", ""),
		},
	}
	switch r.text("WEB_SIGN_UP", "on") {
	case "on":
		c.WebSignUp = true
	case "off":
	default:
		r.fail("WEB_SIGN_UP must be on or off")
	}
	for version := range strings.SplitSeq(r.text("TERMS_VERSIONS", ""), ",") {
		if version = strings.TrimSpace(version); version == "" {
			continue
		}
		if _, err := time.Parse(time.DateOnly, version); err != nil {
			r.fail("TERMS_VERSIONS must be days such as 2027-01-15, with commas between them")
		}
		c.TermsVersions = append(c.TermsVersions, version)
	}
	c.StrictLimits = r.text("STRICT_LIMITS", strconv.FormatBool(c.Mode != "test")) == "true"

	if !c.StrictLimits {
		c.EmailsPerMonth = 0
	}

	switch c.Mode {
	case "test":
		c.Databases = testDatabases(&r, r.required("DATABASE_URL"))
	case "live", "rehearsal":
		c.Databases = Databases{
			Accounts:  r.required("DATABASE_URL_ACCOUNTS"),
			Vault:     r.required("DATABASE_URL_VAULT"),
			Catalogue: r.required("DATABASE_URL_CATALOGUE"),
			Mail:      r.required("DATABASE_URL_MAIL"),
			Platform:  r.required("DATABASE_URL_PLATFORM"),
		}
	default:
		r.fail("MODE must be live, rehearsal or test")
	}
	if c.Live() && (c.EmailOff || !c.StrictLimits) {
		r.fail("DISABLE_EMAIL and STRICT_LIMITS=false are not allowed in live mode")
	}
	if !c.EmailOff && (c.EmailJS.ServiceID == "" || c.EmailJS.TemplateID == "" || c.EmailJS.PublicKey == "" || c.EmailJS.PrivateKey == "") {
		r.fail("the four EMAILJS_ settings are missing")
	}
	for _, address := range []string{c.Databases.Accounts, c.Databases.Vault, c.Databases.Catalogue, c.Databases.Mail, c.Databases.Platform} {
		if strings.Contains(address, "-pooler.") { // it refuses the time limits that every connection sets
			r.fail("use Neon's direct database address, the one without -pooler")
			break
		}
	}
	if c.JWTSecret != "" && c.JWTSecret == c.RefreshSecret {
		r.fail("JWT_SECRET and JWT_REFRESH_SECRET must differ")
	}
	usual := 1250
	if c.Test() {
		usual = 10
	}
	c.EmailEvery = time.Duration(r.number("EMAIL_EVERY_MS", usual)) * time.Millisecond
	if c.Live() && c.EmailEvery < time.Second {
		r.fail("EMAIL_EVERY_MS must be at least 1000 in live mode")
	}
	if c.PasswordChecks < 1 {
		r.fail("PASSWORD_CHECKS must be at least 1")
	}
	return c, errors.Join(r.problems...)
}

// testDatabases makes the five addresses from one. Test mode stores codes readable, so it refuses
// any database whose name doesn't end in "_test".
func testDatabases(r *reader, address string) Databases {
	u, err := url.Parse(address)
	if err != nil || !strings.HasSuffix(u.Path, "_test") {
		r.fail("in test mode the name of the database must end in _test")
		return Databases{}
	}
	as := func(user string) string {
		part := *u
		password, _ := u.User.Password()
		part.User = url.UserPassword(user, password)
		return part.String()
	}
	return Databases{
		Accounts: as("accounts_app"), Vault: as("vault_app"), Catalogue: as("catalogue_app"),
		Mail: as("mail_app"), Platform: as("platform_app"),
	}
}

type reader struct{ problems []error }

func (r *reader) fail(format string, args ...any) {
	r.problems = append(r.problems, fmt.Errorf(format, args...))
}

func (r *reader) text(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func (r *reader) required(name string) string {
	v := os.Getenv(name)
	if v == "" {
		r.fail("%s is missing", name)
	}
	return v
}

func (r *reader) secret(name string) string {
	v := os.Getenv(name)
	if len(v) < 32 {
		r.fail("%s must have at least 32 characters", name)
	}
	return v
}

func (r *reader) number(name string, fallback int) int {
	v := os.Getenv(name)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		r.fail("%s must be a whole number", name)
	}
	return n
}

// duration reads "15m", "12h" or "7d".
func (r *reader) duration(name, fallback string) time.Duration {
	v := r.text(name, fallback)
	if days, ok := strings.CutSuffix(v, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n > 0 {
			return time.Duration(n) * 24 * time.Hour
		}
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		r.fail("%s must be a time such as 15m or 7d", name)
	}
	return d
}

// CodeEmail is an email with a code, or the one that somebody gets in its place. Without an address nothing is sent.
type CodeEmail struct {
	To, Code, Purpose string
	Until             time.Time // the code works until then
}
