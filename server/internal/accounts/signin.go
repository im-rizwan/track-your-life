package accounts

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// After five wrong passwords in 15 minutes an account takes no password at all, not even the right one,
// until its owner has proved by email that it's them and chosen a new one, or the 15 minutes are over. No
// code is sent by itself: with one, anybody could use up the emails of everyone.
const (
	mostFailures  = 5
	failureWindow = 15 * time.Minute
)

func errProveByEmail() error {
	return platform.Unauthorized("PASSWORD_RESET_REQUIRED",
		"Too many incorrect passwords. Ask for a code by email to choose a new password, or try again in 15 minutes.")
}

// newNumber is the number of a sign-up: 16 random bytes. Only its hash is stored.
func newNumber() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// register answers the same whether or not the address has an account. An account here says something about
// a person's religion, so a stranger must not be able to find out. The address itself is told by email.
func (s *Service) register(c *call) error {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return err
	}
	email, password := f.Email("email"), f.NewPassword("password")
	if err := f.Problem(); err != nil {
		return err
	}
	ctx := c.ctx()
	if err := s.codes.Take(ctx, forVerifying); err != nil {
		return err
	}
	hash, err := s.gate.hash(ctx, password)
	if err != nil {
		return err
	}
	code, words, number := newCode(), forVerifying, newNumber()
	signUp := func(tx pgx.Tx) error {
		// Under a lock: someone may confirm the address at this moment.
		user, err := lockUserByEmail(ctx, tx, email)
		if err != nil {
			return err
		}
		id := ""
		switch {
		case user == nil:
			if id, err = addUser(ctx, tx, email, hash); err != nil {
				return err
			}
		case !user.IsEmailVerified:
			id = user.ID // somebody began before and didn't finish. Theirs stays, with its own number
		default:
			code, words = "", alreadyThere
		}
		if err := addSignUp(ctx, tx, id, hashToken(number), hash); err != nil {
			return err
		}
		return replaceSignUpCode(ctx, tx, id, s.storable(id, forVerifying, code), hashToken(number))
	}
	err = platform.InTransaction(ctx, s.db, signUp)
	if platform.IsDuplicate(err) { // two sign-ups at the same moment: the second finds the first
		err = platform.InTransaction(ctx, s.db, signUp)
	}
	if err != nil {
		return err
	}
	if err := s.send(ctx, email, code, words); err != nil {
		return err
	}
	return platform.Answer(c.w, http.StatusCreated, map[string]string{
		"email": email, "signUp": number, "message": "Registration successful. Please check your email for verification code.",
	}, "User registered successfully")
}

// login answers an unknown email exactly like a known one: same words, same count, about the same
// time. Otherwise anyone could find out who has an account.
func (s *Service) login(c *call) error {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return err
	}
	email, password := f.Email("email"), f.Text("password", 1, 0, "Password is required")
	if err := f.Problem(); err != nil {
		return err
	}
	ctx := c.ctx()
	user, err := userByEmail(ctx, s.db, email)
	if err != nil {
		return err
	}
	who, hash := s.countedFor(user, email), s.spare
	if user != nil {
		hash = user.password
	}

	if n, err := failures(ctx, s.db, who); err != nil {
		return err
	} else if n >= mostFailures {
		return errProveByEmail()
	}
	right, err := s.gate.matches(ctx, hash, password)
	if err != nil {
		return err
	}
	if user == nil || !right {
		return s.wrongPassword(c, who)
	}
	// Someone may send many guesses at the same moment, all counted as "no failures yet" above. Only
	// a few are checked at a time, so by now the wrong ones are counted: look again.
	if n, err := failures(ctx, s.db, who); err != nil {
		return err
	} else if n >= mostFailures {
		return errProveByEmail()
	}
	if err := forgetFailures(ctx, s.db, user.ID); err != nil {
		return err
	}
	// Only someone who knows the password may learn this about the account.
	if !user.IsActive {
		return errDeactivated()
	}
	if !user.IsEmailVerified {
		return s.notVerified(ctx, user)
	}
	if err := noteSignIn(ctx, s.db, user.ID); err != nil {
		return err
	}
	tokens, err := s.startSessionWithPassword(ctx, s.db, user, platform.Meta(c.r))
	if err != nil {
		return err
	}
	return platform.OK(c.w, signedInAnswer{user, tokens}, "Login successful")
}

// notVerified gives someone who closed the app while signing up a number again. Their password was right, and
// the number belongs to that password. So a stranger's sign-up with the same address gets nothing from it.
func (s *Service) notVerified(ctx context.Context, user *User) error {
	number := newNumber()
	if err := platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		return renumberSignUp(ctx, tx, user, hashToken(number))
	}); err != nil {
		return err
	}
	p := platform.Unauthorized("EMAIL_NOT_VERIFIED", "Please verify your email first")
	p.Facts = map[string]any{"signUp": number}
	return p
}

// wrongPassword counts a failure, for an unknown email too.
func (s *Service) wrongPassword(c *call, who string) error {
	ctx := c.ctx()
	if err := addFailure(ctx, s.db, who); err != nil {
		return err
	}
	n, err := failures(ctx, s.db, who)
	if err != nil {
		return err
	}
	if n < mostFailures {
		return platform.Unauthorized("INVALID_CREDENTIALS", "Invalid email or password")
	}
	return errProveByEmail()
}

func errDeactivated() error {
	return platform.Unauthorized("ACCOUNT_DEACTIVATED", "Account is deactivated")
}

// startSessionWithPassword signs a device in on which the password was just typed.
func (s *Service) startSessionWithPassword(ctx context.Context, db database, user *User, meta platform.ClientMeta) (Tokens, error) {
	pair, id, err := s.openSession(ctx, db, user, meta)
	if err != nil {
		return Tokens{}, err
	}
	return pair, notePassword(ctx, db, id)
}

// startSession signs a device in.
func (s *Service) startSession(ctx context.Context, db database, user *User, meta platform.ClientMeta) (Tokens, error) {
	pair, _, err := s.openSession(ctx, db, user, meta)
	return pair, err
}

func (s *Service) openSession(ctx context.Context, db database, user *User, meta platform.ClientMeta) (Tokens, string, error) {
	id := platform.NewUUID()
	pair, expires, err := s.tokens.pair(user, id)
	if err != nil {
		return Tokens{}, "", err
	}
	return pair, id, addSession(ctx, db, id, user.ID, pair.RefreshToken, expires, meta)
}

// authenticate finds the person behind an access token. Beyond the signature it checks, in the
// database, that the account is active and that neither the account nor this one device was signed out.
func (s *Service) authenticate(r *http.Request) (user *User, session string, knowsPassword bool, err error) {
	token := bearer(r)
	if token == "" {
		return nil, "", false, errNoToken()
	}
	claims, err := s.tokens.readAccess(token)
	if err != nil {
		return nil, "", false, err
	}
	ctx := r.Context()
	user, err = userByID(ctx, s.db, claims.UserID)
	if err != nil {
		return nil, "", false, err
	}
	if user == nil {
		return nil, "", false, platform.Unauthorized("", "User not found")
	}
	if !user.IsActive {
		return nil, "", false, platform.Unauthorized("", "Account is deactivated")
	}
	revoked := platform.Unauthorized("SESSION_REVOKED", "Session has been revoked")
	if claims.Version == nil || *claims.Version != user.tokenVersion {
		return nil, "", false, revoked
	}
	exists, knowsPassword, err := sessionState(ctx, s.db, claims.Session, user.ID)
	if err != nil {
		return nil, "", false, err
	}
	if !exists {
		return nil, "", false, revoked
	}
	return user, claims.Session, knowsPassword, nil
}

func (s *Service) readRefreshToken(c *call) (string, error) {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return "", err
	}
	return f.Text("refreshToken", 1, 0, "Refresh token is required"), f.Problem()
}

// refresh swaps a refresh token for a new pair. The session keeps its id.
func (s *Service) refresh(c *call) error {
	old, err := s.readRefreshToken(c)
	if err != nil {
		return err
	}
	if _, err := s.tokens.readRefresh(old); err != nil {
		return err
	}
	ctx := c.ctx()
	invalid := platform.Unauthorized("", "Invalid refresh token")
	session, err := sessionByToken(ctx, s.db, old)
	if err != nil {
		return err
	}
	if session == nil {
		return invalid
	}
	if session.expires.Before(time.Now()) {
		if err := deleteSessionByToken(ctx, s.db, old); err != nil {
			return err
		}
		return platform.Unauthorized("", "Refresh token expired")
	}
	user, err := userByID(ctx, s.db, session.userID)
	if err != nil {
		return err
	}
	if user == nil {
		return invalid
	}
	if !user.IsActive {
		return platform.Unauthorized("", "Account is deactivated")
	}
	pair, expires, err := s.tokens.pair(user, session.id)
	if err != nil {
		return err
	}
	won, err := swapToken(ctx, s.db, old, pair.RefreshToken, expires, platform.Meta(c.r))
	if err != nil {
		return err
	}
	if !won {
		return invalid
	}
	return platform.OK(c.w, pair, "Token refreshed successfully")
}

// logout works with any token, also one that is already gone, so that signing out never fails.
func (s *Service) logout(c *call) error {
	token, err := s.readRefreshToken(c)
	if err != nil {
		return err
	}
	if err := deleteSessionByToken(c.ctx(), s.db, token); err != nil {
		return err
	}
	return platform.OK(c.w, nil, "Logout successful")
}

func (s *Service) logoutAll(c *call) error {
	err := platform.InTransaction(c.ctx(), s.db, func(tx pgx.Tx) error { return signOutEverywhere(c.ctx(), tx, c.user.ID) })
	if err != nil {
		return err
	}
	return platform.OK(c.w, nil, "Logged out from all devices")
}

func (s *Service) session(c *call) error {
	return platform.OK(c.w, c.user, "User profile retrieved")
}

func (s *Service) listSessions(c *call) error {
	list, err := sessionsOf(c.ctx(), s.db, c.user.ID)
	if err != nil {
		return err
	}
	for i := range list {
		list[i].Current = list[i].ID == c.session
	}
	return platform.OK(c.w, list, "Sessions retrieved")
}

func (s *Service) endSession(c *call) error {
	id := c.r.PathValue("id")
	if err := platform.CheckPathNoNul("id", id); err != nil {
		return err
	}
	found, err := deleteSession(c.ctx(), s.db, id, c.user.ID)
	if err != nil {
		return err
	}
	if !found {
		return platform.NotFound("SESSION_NOT_FOUND", "Session not found")
	}
	return platform.OK(c.w, nil, "Session signed out")
}
