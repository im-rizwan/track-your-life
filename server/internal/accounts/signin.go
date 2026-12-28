package accounts

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"slices"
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

const randomPart = 22 // letters of a number that are random: 16 bytes

// newNumber is the number of a sign-up: 16 random bytes, and a sign that this server gave it for this address, which holds
// also when the sign-up is over. Only its hash is stored.
func (s *Service) newNumber(email string) string {
	b := make([]byte, 16)
	rand.Read(b)
	number := base64.RawURLEncoding.EncodeToString(b)
	return number + s.signOf(email, number)
}

func (s *Service) signOf(email, random string) string {
	return base64.RawURLEncoding.EncodeToString(s.keyed("sign-up number", email+"\n"+random)[:16])
}

// gave says whether this server gave the number to a sign-up with this address.
func (s *Service) gave(email, number string) bool {
	return len(number) > randomPart && hmac.Equal([]byte(number[randomPart:]), []byte(s.signOf(email, number[:randomPart])))
}

// register begins a sign-up. An account here says something about a person's religion. Still an app that asks for it is told
// at once that the address has one: people waited for a code that never came. taken.go keeps that from being a way to
// check long lists of addresses. When it says nothing, the address itself is told by email.
//
// Then this answers the same for every address and also does the same: a sign-up is written down, and nothing of an account
// is touched. So whatever a stranger tries next with this sign-up, there is nothing that could answer differently.
func (s *Service) register(c *call) error {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return err
	}
	email, password, agreed := f.Email("email"), f.NewPassword("password"), agreedTo(f)
	if err := f.Problem(); err != nil {
		return err
	}
	// Before anything looks at the address, so this too says nothing about it.
	if len(s.cfg.TermsVersions) > 0 && !slices.Contains(s.cfg.TermsVersions, agreed) {
		return platform.Forbidden("TERMS_NOT_AGREED", "Please update Muhasabah. Making an account needs your yes to its Terms and Privacy Policy")
	}
	ctx := c.ctx()
	if taken, err := s.sayTaken(c, f, email); err != nil {
		return err
	} else if taken {
		return errHasAccount()
	}
	if err := s.codes.Take(ctx, forVerifying); err != nil {
		return err
	}
	hash, err := s.gate.hashWith(ctx, s.saltOf(email), password)
	if err != nil {
		return err
	}
	id, number, code := platform.NewUUID(), s.newNumber(email), newCode()
	if err := addNewcomer(ctx, s.db, newcomer{id, hash, agreed}, s.addressHash(email), hashToken(number), s.storable(id, forVerifying, code)); err != nil {
		return err
	}
	s.sendToNewcomer(id, email, code)
	return platform.Answer(c.w, http.StatusCreated, map[string]string{
		"email": email, "signUp": number, "message": "Registration successful. Please check your email for verification code.",
	}, "User registered successfully")
}

// agreedTo reads which version of the Terms and the Privacy Policy this person agreed to: the day on both pages. Their box
// also says that they are 18 or over, so an age is neither asked for nor kept here.
func agreedTo(f *platform.Fields) string {
	if !f.Has("agreed") {
		return "" // an app from before the pages. TERMS_VERSIONS says whether that is still enough
	}
	version, _ := f.Value("agreed").(string)
	if _, err := time.Parse(time.DateOnly, version); err != nil {
		f.Add("agreed", "Must be the day of the Terms, such as 2027-01-15")
	}
	return version
}

// sendToNewcomer sends the code, or, to an address that has an account, that it has one. Only here does it matter.
func (s *Service) sendToNewcomer(id, email, code string) {
	until := now().Add(codeTTL)
	s.codes.Later(func(ctx context.Context) (e platform.CodeEmail, err error) {
		if stands, err := newcomerCodeStands(ctx, s.db, id, s.storable(id, forVerifying, code)); err != nil || !stands {
			return e, err // used by now, or a newer one was asked for
		}
		user, err := userByEmail(ctx, s.db, email)
		if err != nil {
			return e, err
		}
		if user != nil {
			return platform.CodeEmail{To: email, Purpose: alreadyThere, Until: until}, nil
		}
		return platform.CodeEmail{To: email, Code: code, Purpose: forVerifying, Until: until}, nil
	})
}

// What is kept of a newcomer's address, and the salt of their password. All sign-ups with one address have the
// same salt, so that one slow calculation at sign-in is enough to compare with every one of them.
func (s *Service) addressHash(email string) []byte { return s.keyed("newcomer", email) }
func (s *Service) saltOf(email string) []byte      { return s.keyed("newcomer-salt", email)[:16] }

// login answers an unknown email exactly like a known one: same words, same count, about the same
// time. Otherwise anyone could find out who has an account. That a password is wrong is said after two slow
// calculations, for every address: one for the account, and one for those who are still signing up.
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
	who, hash := s.countedFor(email), s.spare
	if user != nil {
		hash = user.password
	}

	if err := s.mayTry(ctx, who); err != nil {
		return err
	}
	right, signUp, err := s.gate.signIn(ctx, hash, s.saltOf(email), password)
	if err != nil {
		return err
	}
	// Someone may send many guesses at the same moment, all counted as "no failures yet" above. Only
	// a few are checked at a time, so by now the wrong ones are counted: look again.
	if err := s.mayTry(ctx, who); err != nil {
		return err
	}
	if user == nil || !right || !user.IsActive {
		return s.notSignedIn(ctx, who, email, signUp, user != nil && right)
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

func (s *Service) mayTry(ctx context.Context, who string) error {
	n, err := failures(ctx, s.db, who)
	if err == nil && n >= mostFailures {
		return errProveByEmail()
	}
	return err
}

// notSignedIn counts a failure, whatever the reason and for an unknown email too. A password that belongs to a sign-up
// counts as well: a stranger can sign up with any guess, and would hear here that it isn't the account's. A right
// password doesn't take the count away: somebody else's next wrong one would show that the owner was here.
func (s *Service) notSignedIn(ctx context.Context, who, email, signUp string, right bool) error {
	if err := addFailure(ctx, s.db, who); err != nil {
		return err
	}
	if right { // only someone who knows the password may learn this about the account
		return errDeactivated()
	}
	// Someone who closed the app while signing up gets a number again. It belongs to that password, so a stranger's
	// sign-up gets nothing from it. Whether there is an account isn't looked at: that would answer a stranger's question.
	number := s.newNumber(email)
	if found, err := renumberNewcomer(ctx, s.db, s.addressHash(email), signUp, hashToken(number)); err != nil {
		return err
	} else if found {
		p := platform.Unauthorized("EMAIL_NOT_VERIFIED", "Please verify your email first")
		p.Facts = map[string]any{"signUp": number}
		return p
	}
	if err := s.mayTry(ctx, who); err != nil { // the fifth one hears it at once
		return err
	}
	return platform.Unauthorized("INVALID_CREDENTIALS", "Invalid email or password")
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

// LetIn signs a new device in without a password, because phone, which is signed in to this account, said yes to it
// (internal/vault/arrivals.go). It gives nil when it may not: the account or that phone is gone by now.
//
// The account is locked first. So "Sign out everywhere" comes either before, and then the phone is gone, or after, and
// then it finds this session too. still is asked once the session is there, for the same reason.
func (s *Service) LetIn(ctx context.Context, userID, phone string, meta platform.ClientMeta, still func() bool) (any, error) {
	var answer *signedInAnswer
	var session string
	err := platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM accounts.account WHERE id = $1 FOR UPDATE`, userID); err != nil {
			return err
		}
		user, err := userByID(ctx, tx, userID)
		if err != nil || user == nil || !user.IsActive {
			return err
		}
		if there, _, err := sessionState(ctx, tx, phone, userID); err != nil || !there {
			return err
		}
		if err := noteSignIn(ctx, tx, userID); err != nil {
			return err
		}
		tokens, id, err := s.openSession(ctx, tx, user, meta)
		answer, session = &signedInAnswer{user, tokens}, id
		return err
	})
	if err != nil || answer == nil {
		return nil, err
	}
	if !still() {
		_, err := deleteSession(ctx, s.db, session, userID)
		return nil, err
	}
	return answer, nil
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
