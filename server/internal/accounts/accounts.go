// Package accounts is who you are: email, password check, sessions, emailed codes and deleting an
// account. It never sees a key, a recovery code or an entry.
//
// Its answers have the shape that the first version of the server gave, because the app relies on them.
package accounts

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Vault is what Accounts asks the vault. The program that starts both connects them, so that neither
// part contains the other.
type Vault interface {
	// MayActNow says whether an account may be deleted, or get another address, now. Without a vault, or
	// with the right write token, it may. Without the token it has to wait (false). A wrong token, or one
	// that is missing right after its owner stopped something, is an error.
	MayActNow(ctx context.Context, userID, writeToken string) (bool, error)
	// DeleteAccountLater lets the account wait 14 days, and has a notice sent. It gives the day.
	DeleteAccountLater(ctx context.Context, userID string) (time.Time, error)
}

// Codes sends emails that hold a code. They leave after the answer, one after another, and are never stored.
type Codes interface {
	// Later sends what decide says when its turn comes. Everything that depends on whether there is an account belongs
	// in there: whoever waits for the answer, or for an email of their own, can't tell what it did.
	Later(decide func(ctx context.Context) (platform.CodeEmail, error))
	// Take takes the place of one email of the day, or gives the answer when none is left.
	Take(ctx context.Context, purpose string) error
	// TakeKept takes one of the few that are kept for people who are signed in, when the day's are used up.
	TakeKept(ctx context.Context) error
	// Wake is called after a notice was left in the list, so that it goes out now.
	Wake()
}

// Service answers the 20 requests of this part.
type Service struct {
	cfg    platform.Config
	db     *pgxpool.Pool
	log    *slog.Logger
	limits *platform.Limiter
	codes  Codes
	vault  Vault
	gate   *gate
	tokens tokens
	spare  string // the hash that unknown emails are checked against
}

func New(cfg platform.Config, db *pgxpool.Pool, log *slog.Logger, limits *platform.Limiter, codes Codes, vault Vault) *Service {
	return &Service{
		cfg: cfg, db: db, log: log, limits: limits, codes: codes, vault: vault,
		gate:   newGate(cfg.PasswordChecks),
		tokens: tokens{access: []byte(cfg.JWTSecret), refresh: []byte(cfg.RefreshSecret), accessTTL: cfg.AccessTTL, refreshTTL: cfg.RefreshTTL},
		spare:  HashPassword(platform.NewUUID()), // of a password that nobody knows
	}
}

// The strict limits, all for 15 minutes. Those for one address are only a loose backstop.
var (
	signInsByAddress = platform.Rule{Name: "login-address", Max: 100, FailedOnly: true, Message: "Too many sign-in attempts from this network, please try again later."}
	signUpsByAddress = platform.Rule{Name: "register-address", Max: 10, Message: "Too many sign-up attempts from this network, please try again later."}
	codesByAddress   = platform.Rule{Name: "code-address", Max: 200, Message: "Too many attempts, please try again later."}
	codesByEmail     = platform.Rule{Name: "code-email", Max: 10, Message: "Too many incorrect codes for this email, please try again later."}
	emailsByAddress  = platform.Rule{Name: "send-address", Max: 60, Message: "Too many email requests, please try again later."}
	emailsByEmail    = platform.Rule{Name: "send-email", Max: 5, Message: "Too many codes requested for this email, please try again later."}
	// Anyone can ask for these emails, and a free plan has few. One network can't use up everyone's.
	emailsByNetwork = platform.Rule{Name: "send-address-day", Max: 15, Day: true, Message: "Too many email requests from this network today, please try again tomorrow."}
	emailsByUser    = platform.Rule{Name: "send-user-day", Max: 6, Day: true, Message: "Too many email requests today, please try again tomorrow."}
	// How many one person gets from those that are kept, on a day when strangers have used up all others.
	fromTheKept = platform.Rule{Name: "kept-user-day", Max: 1, Day: true, Message: "Not shown: the answer is that there are none left."}
	// An app may say at once that an address has an account (taken.go). These keep anybody from checking a long list. They
	// refuse nothing: when one is used up, the answer is as for a new address, and the address itself is told by email.
	// Those without a Max here come from SAY_TAKEN_PER_DAY.
	askedByNetwork = platform.Rule{Name: "taken-asked-day", Max: 20, Day: true}
	askedByRange   = platform.Rule{Name: "taken-asked-range-day", Day: true}
	askedByCompany = platform.Rule{Name: "taken-asked-company-day", Day: true}
	askedByAll     = platform.Rule{Name: "taken-asked-all-day", Day: true}
	takenByNetwork = platform.Rule{Name: "taken-told-day", Max: 10, Day: true}
	takenByAll     = platform.Rule{Name: "taken-told-all-day", Day: true}
	// One budget for every request that checks the password of someone signed in, so that guesses
	// can't be spread over them.
	passwordGuesses = platform.Rule{Name: "password-user", Max: 5, FailedOnly: true, Message: "Too many incorrect password attempts, please try again later."}
	deletionCodes   = platform.Rule{Name: "delete-code-user", Max: 10, Message: "Too many attempts, please try again later."}
	changeRequests  = platform.Rule{Name: "email-request-user", Max: 5, Message: "Too many email requests, please try again later."}
	changeCodes     = platform.Rule{Name: "email-code-user", Max: 10, Message: "Too many attempts, please try again later."}
)

// Routes adds this part's requests to the server.
func (s *Service) Routes(web *platform.Web) {
	const auth, users = "/api/v1/auth", "/api/v1/users"
	web.Handle("POST "+auth+"/register", s.inTheApp(s.register, s.fewEmails(signUpsByAddress, emailsByEmail)...))
	web.Handle("POST "+auth+"/login", s.open(s.login, signInsByAddress))
	web.Handle("POST "+auth+"/verify-email", s.inTheApp(s.verifyEmail, codesByAddress, codesByEmail))
	web.Handle("POST "+auth+"/verify-reset-otp", s.open(s.verifyResetCode, codesByAddress, codesByEmail))
	web.Handle("POST "+auth+"/reset-password", s.open(s.resetPassword, codesByAddress, codesByEmail))
	web.Handle("POST "+auth+"/resend-verification", s.inTheApp(s.resendVerification, s.fewEmails(emailsByAddress, emailsByEmail)...))
	web.Handle("POST "+auth+"/forgot-password", s.open(s.forgotPassword("If the email exists, a password reset code has been sent."), s.fewEmails(emailsByAddress, emailsByEmail)...))
	web.Handle("POST "+auth+"/resend-reset-otp", s.open(s.forgotPassword("If the email exists, a new password reset code has been sent."), s.fewEmails(emailsByAddress, emailsByEmail)...))
	web.Handle("POST "+auth+"/refresh", s.open(s.refresh))
	web.Handle("POST "+auth+"/logout", s.open(s.logout))

	web.Handle("POST "+auth+"/logout-all", s.signedIn(s.logoutAll))
	web.Handle("PUT "+auth+"/password", s.signedIn(s.changePassword, passwordGuesses))
	web.Handle("GET "+auth+"/session", s.signedIn(s.session))
	web.Handle("GET "+auth+"/sessions", s.signedIn(s.listSessions))
	web.Handle("DELETE "+auth+"/sessions/{id}", s.signedIn(s.endSession))
	web.Handle("POST "+auth+"/delete-account/initiate", s.signedIn(s.askToDelete, passwordGuesses, emailsByUser))
	web.Handle("POST "+auth+"/delete-account/confirm", s.signedIn(s.confirmDelete, deletionCodes))
	web.Handle("POST /api/v2/confirm", s.signedIn(s.confirm, passwordGuesses))
	web.Handle("POST "+users+"/email/request", s.signedIn(s.askToChangeEmail, passwordGuesses, changeRequests, emailsByUser))
	web.Handle("POST "+users+"/email/confirm", s.signedIn(s.confirmChangeEmail, changeCodes))
}

// fewEmails adds the limit for one network while the email service has a small plan. With a larger one it
// would only hurt the many who share an address.
func (s *Service) fewEmails(rules ...platform.Rule) []platform.Rule {
	if s.cfg.EmailsPerMonth == 0 {
		return rules
	}
	return append([]platform.Rule{emailsByNetwork}, rules...)
}

// call is one request to this part, with its body read.
type call struct {
	w       http.ResponseWriter
	r       *http.Request
	body    any
	user    *User  // nil when the request needs no sign-in
	session string // id of the session behind the access token
}

func (c *call) ctx() context.Context { return c.r.Context() }

type handler func(c *call) error

// open is for requests that need no sign-in. Limits with "email" in their name count the address in
// the body, whether or not it has an account, so the limit itself gives nothing away.
func (s *Service) open(h handler, rules ...platform.Rule) platform.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		body, err := platform.ReadBody(w, r)
		if err != nil {
			return err
		}
		c := &call{w: w, r: r, body: body}
		return s.counted(c, h, rules, func(rule platform.Rule) string {
			if rule.Name == codesByEmail.Name || rule.Name == emailsByEmail.Name {
				return emailIn(body)
			}
			return platform.AddressKey(r)
		})
	}
}

// inTheApp is for the three steps of signing up. With WEB_SIGN_UP=off a browser can't take them: an account begins on the
// phone, which keeps the key. A browser always says from which website it asks, and a page can't leave that out. The app
// never does. Somebody with a program of their own can leave it out too, so this keeps the rule, it doesn't guard a secret.
func (s *Service) inTheApp(h handler, rules ...platform.Rule) platform.Handler {
	open := s.open(h, rules...)
	return func(w http.ResponseWriter, r *http.Request) error {
		if !s.cfg.WebSignUp && (r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Mode") != "") {
			return platform.Forbidden("SIGN_UP_ON_PHONE", "Please make your account in the Muhasabah phone app first")
		}
		return open(w, r)
	}
}

// signedIn is for requests that need a valid access token. Limits count the account.
func (s *Service) signedIn(h handler, rules ...platform.Rule) platform.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		body, err := platform.ReadBody(w, r)
		if err != nil {
			return err
		}
		user, session, _, err := s.authenticate(r)
		if err != nil {
			return err
		}
		c := &call{w: w, r: r, body: body, user: user, session: session}
		return s.counted(c, h, rules, func(platform.Rule) string { return user.ID })
	}
}

// counted applies the limits, runs the request, and takes back what doesn't count.
func (s *Service) counted(c *call, h handler, rules []platform.Rule, who func(platform.Rule) string) error {
	var counts []*platform.Count
	for _, rule := range rules {
		key := who(rule)
		if key == "" {
			continue
		}
		count, err := s.limits.Take(c.ctx(), c.w.Header(), rule, key)
		if err != nil {
			return err
		}
		counts = append(counts, count)
	}
	err := h(c)
	status := platform.StatusOf(c.w)
	if err != nil {
		status = 500
		if p, ok := err.(*platform.Problem); ok {
			status = p.Status
		}
	}
	for _, count := range counts {
		count.Settle(c.ctx(), status)
	}
	return err
}

func emailIn(body any) string {
	object, _ := body.(map[string]any)
	text, _ := object["email"].(string)
	return platform.Cut(platform.NormalEmail(text), 254)
}

// Identify gives the account behind a request, for the other parts, and whether its password was typed on
// this device in the last five minutes.
func (s *Service) Identify(r *http.Request) (platform.Who, error) {
	user, session, knowsPassword, err := s.authenticate(r)
	if err != nil {
		return platform.Who{}, err
	}
	return platform.Who{UserID: user.ID, Email: user.Email, Session: session, KnowsPassword: knowsPassword}, nil
}

// AccountOf reads the account from a valid access token without asking the database. Only for counting.
func (s *Service) AccountOf(r *http.Request) string {
	claims, err := s.tokens.readAccess(bearer(r))
	if err != nil {
		return ""
	}
	return claims.UserID
}

// confirm asks for the password again. For five minutes this device may then do what would hurt in the
// wrong hands: change the key or the code, let another device in, or erase everything. So somebody who
// only picked up an unlocked phone can't.
func (s *Service) confirm(c *call) error {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return err
	}
	password := f.Text("password", 1, 1024, "Password is required")
	if err := f.Problem(); err != nil {
		return err
	}
	if right, err := s.gate.matches(c.ctx(), c.user.password, password); err != nil {
		return err
	} else if !right {
		return platform.Forbidden("INVALID_PASSWORD", "Incorrect password")
	}
	if err := notePassword(c.ctx(), s.db, c.session); err != nil {
		return err
	}
	return platform.OK(c.w, nil, "")
}
