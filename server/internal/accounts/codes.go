package accounts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// Everything that needs a code from an email: confirming an address, choosing a new password,
// changing the address, deleting the account.

const codeTTL = 10 * time.Minute

// Two emails without a code, for an address that already has an account.
const (
	alreadyThere = "SIGN_UP_AGAIN"
	alreadyTaken = "EMAIL_CHANGE_TAKEN"
)

func newCode() string { return strconv.Itoa(100000 + platform.RandomBelow(900000)) }

// storable is what is kept of a code. There are only 900,000 codes, so a plain hash could be tried out
// in a moment by whoever got the database. This one needs the server's secret too. In test mode it is
// the code itself, because the tests have no mailbox.
func (s *Service) storable(userID, purpose, code string) string {
	if s.cfg.Test() {
		return code
	}
	return hex.EncodeToString(s.keyed("code", userID+"\n"+purpose+"\n"+code))
}

// keyed is a hash that only this server can make.
func (s *Service) keyed(what, text string) []byte {
	mac := hmac.New(sha256.New, []byte(s.cfg.JWTSecret))
	mac.Write([]byte(what + "\n" + text))
	return mac.Sum(nil)
}

// findCode looks for a code that still works. It doesn't use it up.
func (s *Service) findCode(ctx context.Context, userID, code, purpose string) (*storedCode, error) {
	return codeByHash(ctx, s.db, userID, purpose, s.storable(userID, purpose, code))
}

func errCode() error { return platform.Invalid("", "Invalid or expired OTP") }

// resendVerification sends another code for one sign-up. Its number shows that it's the one who began it.
func (s *Service) resendVerification(c *call) error {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return err
	}
	email, number := f.Email("email"), f.Text("signUp", 1, 64, "Is missing")
	if err := f.Problem(); err != nil {
		return err
	}
	ctx := c.ctx()
	n, err := newcomerByNumber(ctx, s.db, s.addressHash(email), hashToken(number))
	if err != nil {
		return err
	}
	if n != nil || s.gave(email, number) { // a number of their own, so nobody asks here about any address they like
		if taken, err := s.sayTaken(c, f, email); err != nil {
			return err
		} else if taken {
			return errHasAccount()
		}
	}
	if n == nil && wantsToKnow(f) {
		return platform.NotFound("SIGN_UP_NOT_FOUND", "This sign-up has run out. Please sign up again")
	}
	if err := s.codes.Take(ctx, forVerifying); err != nil {
		return err
	}
	if n != nil {
		code := newCode()
		if err := recodeNewcomer(ctx, s.db, n.id, s.storable(n.id, forVerifying, code)); err != nil {
			return err
		}
		s.sendToNewcomer(n.id, email, code)
	}
	return platform.OK(c.w, map[string]string{"message": "If the email exists and is not verified, a new verification code has been sent."}, "Verification code sent")
}

// forgotPassword answers the same whether or not the email has an account.
func (s *Service) forgotPassword(message string) handler {
	return func(c *call) error {
		f, err := platform.ReadFields(c.body)
		if err != nil {
			return err
		}
		email := f.Email("email")
		if err := f.Problem(); err != nil {
			return err
		}
		if err := s.codes.Take(c.ctx(), forReset); err != nil {
			return err
		}
		s.sendForReset(email)
		return platform.OK(c.w, map[string]string{"message": message}, "Password reset code sent")
	}
}

// sendForReset makes the code only when its turn comes, and writes as much for an address without an account. Whoever
// sends the next request at once can't feel a difference.
func (s *Service) sendForReset(email string) {
	var user *User
	var code string
	var until time.Time
	s.codes.Later(func(ctx context.Context) (e platform.CodeEmail, err error) {
		if code != "" { // refused before
			return s.ifItStands(ctx, user.ID, platform.CodeEmail{To: user.Email, Code: code, Purpose: forReset, Until: until})
		}
		if user, err = userByEmail(ctx, s.db, email); err != nil {
			return e, err
		}
		if user == nil {
			return e, platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error { return storeNothing(ctx, tx) })
		}
		made, err := s.newStoredCode(ctx, user.ID, forReset, "")
		if err != nil {
			return e, err
		}
		code, until = made, now().Add(codeTTL)
		return platform.CodeEmail{To: user.Email, Code: code, Purpose: forReset, Until: until}, nil
	})
}

// ifItStands gives the email, or an empty one when its code is used by now or a newer one was asked for. Otherwise the
// last email in the mailbox could be one whose code doesn't work.
func (s *Service) ifItStands(ctx context.Context, userID string, e platform.CodeEmail) (platform.CodeEmail, error) {
	if found, err := s.findCode(ctx, userID, e.Code, e.Purpose); err != nil || found == nil {
		return platform.CodeEmail{}, err
	}
	return e, nil
}

// emailAndCode reads the two fields that most of these requests have.
func (s *Service) emailAndCode(c *call) (email, code string, err error) {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return "", "", err
	}
	email, code = f.Email("email"), f.Code("otp")
	return email, code, f.Problem()
}

// verifyEmail makes the account. It needs the code from the mailbox and the number of the sign-up, and the password of
// that very sign-up goes on the account. With the code alone, a stranger who signed up with the same address a moment
// later would get their own password confirmed by its owner.
func (s *Service) verifyEmail(c *call) error {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return err
	}
	email, code, number := f.Email("email"), f.Code("otp"), f.Text("signUp", 1, 64, "Is missing")
	if err := f.Problem(); err != nil {
		return err
	}
	ctx := c.ctx()
	n, err := newcomerByNumber(ctx, s.db, s.addressHash(email), hashToken(number))
	if err != nil {
		return err
	}
	if n == nil {
		// The answer to the right code can be lost on the way. Then the account is made, and the app tries the same again.
		if s.gave(email, number) {
			if taken, err := s.sayTaken(c, f, email); err != nil {
				return err
			} else if taken {
				return errHasAccount()
			}
		}
		return errCode()
	}
	var answer signedInAnswer
	err = platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		if won, err := useNewcomer(ctx, tx, n.id, s.storable(n.id, forVerifying, code)); err != nil {
			return err
		} else if !won {
			return errCode()
		}
		if answer.User, err = addUser(ctx, tx, email, *n); err != nil {
			return err
		}
		if answer.User == nil { // there is an account with this address, and whoever has the code has the mailbox too
			if wantsToKnow(f) {
				return errHasAccount()
			}
			return errCode()
		}
		answer.Tokens, err = s.startSession(ctx, tx, answer.User, platform.Meta(c.r))
		return err
	})
	if err != nil {
		return err
	}
	return platform.OK(c.w, answer, "Email verified successfully")
}

// verifyResetCode is the first of two steps to a new password: it swaps the code for a reset token.
func (s *Service) verifyResetCode(c *call) error {
	email, code, err := s.emailAndCode(c)
	if err != nil {
		return err
	}
	ctx := c.ctx()
	user, found, err := s.userOfCode(ctx, email, code, forReset)
	if err != nil {
		return err
	}
	if !user.IsActive { // only someone with a valid code gets this far, so it's safe to say why
		return errDeactivated()
	}
	if won, err := useCode(ctx, s.db, found.id); err != nil {
		return err
	} else if !won {
		return errCode()
	}
	token, err := s.tokens.signReset(user)
	if err != nil {
		return err
	}
	return platform.OK(c.w, map[string]any{"resetToken": token, "expiresInSeconds": int(resetTTL.Seconds())}, "Code verified")
}

// resetPassword takes a reset token, or, from older apps, the email and the code themselves.
func (s *Service) resetPassword(c *call) error {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return err
	}
	var token, email, code string
	if f.Has("resetToken") {
		token = f.Text("resetToken", 1, 2048, "Too small: expected string to have >=1 characters")
	}
	if f.Has("email") {
		email = f.Email("email")
	}
	if f.Has("otp") {
		code = f.Code("otp")
	}
	password := f.NewPassword("newPassword")
	if f.TypesOK() && !f.Has("resetToken") && (email == "" || code == "") {
		f.Add("", "Provide either resetToken, or both email and otp")
	}
	if err := f.Problem(); err != nil {
		return err
	}

	ctx := c.ctx()
	var user *User
	var found *storedCode
	if token != "" {
		user, err = s.userOfResetToken(ctx, token)
	} else {
		user, found, err = s.userOfCode(ctx, email, code, forReset)
	}
	if err != nil {
		return err
	}
	if !user.IsActive {
		return errDeactivated()
	}
	hash, err := s.gate.hash(ctx, password)
	if err != nil {
		return err
	}
	var answer signedInAnswer
	err = platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		if err := takeAccount(ctx, tx, user.ID); err != nil {
			return err
		}
		if found != nil {
			if won, err := useCode(ctx, tx, found.id); err != nil {
				return err
			} else if !won {
				return errCode()
			}
		}
		// Whoever has the code controls the mailbox, so the address counts as confirmed.
		if answer.User, err = setPassword(ctx, tx, user, hash, true); err != nil {
			return err
		}
		if answer.User == nil { // the same token twice at the same moment
			return errResetToken()
		}
		answer.Tokens, err = s.startSessionWithPassword(ctx, tx, answer.User, platform.Meta(c.r))
		return err
	})
	if err != nil {
		return err
	}
	s.afterNewPassword(ctx, answer.User.ID)
	return platform.OK(c.w, answer, "Password reset successful")
}

func (s *Service) userOfResetToken(ctx context.Context, token string) (*User, error) {
	claims, err := s.tokens.readReset(token)
	if err != nil {
		return nil, err
	}
	user, err := userByID(ctx, s.db, claims.UserID)
	if err != nil {
		return nil, err
	}
	if user == nil || fingerprint(user.password) != claims.Fingerprint {
		return nil, errResetToken()
	}
	return user, nil
}

// userOfCode finds who a code from an email belongs to. An unknown address, one that is confirmed already
// and a wrong code all get the same answer, after the same work.
func (s *Service) userOfCode(ctx context.Context, email, code, purpose string) (*User, *storedCode, error) {
	user, err := userByEmail(ctx, s.db, email)
	if err != nil {
		return nil, nil, err
	}
	id := ""
	if user != nil {
		id = user.ID
	}
	found, err := s.findCode(ctx, id, code, purpose)
	if err != nil {
		return nil, nil, err
	}
	if user == nil || found == nil {
		return nil, nil, errCode()
	}
	return user, found, nil
}

// afterNewPassword lets the owner lock everything with a new key at once, whatever somebody else began today. The password
// is changed already, so a failure here is only written down.
func (s *Service) afterNewPassword(ctx context.Context, userID string) {
	if err := s.limits.Forget(ctx, userID, platform.NewKeys, platform.NewCodes); err != nil {
		s.log.Error("the counts of new keys stay after a new password", "why", platform.SafeError(err))
	}
}

// changePassword is for someone who is signed in. Every other device is signed out.
func (s *Service) changePassword(c *call) error {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return err
	}
	current, next := f.Text("currentPassword", 1, 1024, "Current password is required"), f.NewPassword("newPassword")
	if err := f.Problem(); err != nil {
		return err
	}
	ctx := c.ctx()
	wrong := platform.Forbidden("INVALID_PASSWORD", "Current password is incorrect")
	if right, err := s.gate.matches(ctx, c.user.password, current); err != nil {
		return err
	} else if !right {
		return wrong
	}
	if current == next {
		return platform.Invalid("PASSWORD_UNCHANGED", "New password must be different from the current password")
	}
	hash, err := s.gate.hash(ctx, next)
	if err != nil {
		return err
	}
	var answer signedInAnswer
	err = platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		if answer.User, err = setPassword(ctx, tx, c.user, hash, false); err != nil {
			return err
		}
		if answer.User == nil { // changed on another device a moment ago
			return wrong
		}
		answer.Tokens, err = s.startSessionWithPassword(ctx, tx, answer.User, platform.Meta(c.r))
		return err
	})
	if err != nil {
		return err
	}
	s.afterNewPassword(ctx, answer.User.ID)
	return platform.OK(c.w, answer, "Password changed successfully")
}

// --- Changing the email ---

// askToChangeEmail needs the password, because the new address will get every later reset code.
// The password is checked first, so nobody without it learns whether an address has an account.
func (s *Service) askToChangeEmail(c *call) error {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return err
	}
	email, password := f.Email("newEmail"), f.Text("password", 1, 1024, "Password is required")
	if err := f.Problem(); err != nil {
		return err
	}
	ctx := c.ctx()
	if right, err := s.gate.matches(ctx, c.user.password, password); err != nil {
		return err
	} else if !right {
		return platform.Forbidden("INVALID_PASSWORD", "Incorrect password")
	}
	if email == c.user.Email {
		return errEmailTaken() // their own, so it's no news to them
	}
	if taken, err := s.tellTaken(c, email); err != nil { // apps from before know this answer too
		return err
	} else if taken {
		return errEmailTaken()
	}
	if err := s.takeSignedIn(c, forChange); err != nil {
		return err
	}
	// Anyone can make an account and ask here about other addresses. So when nothing is said any more, this too does and
	// answers the same for all: a code is stored, which ends the one before, and only the address itself is told.
	code, err := s.newStoredCode(ctx, c.user.ID, forChange, email)
	if err != nil {
		return err
	}
	mine := platform.CodeEmail{To: email, Code: code, Purpose: forChange, Until: now().Add(codeTTL)}
	s.codes.Later(func(ctx context.Context) (platform.CodeEmail, error) {
		e, err := s.ifItStands(ctx, c.user.ID, mine)
		if err != nil || e.To == "" {
			return e, err
		}
		if other, err := userByEmail(ctx, s.db, email); err != nil {
			return platform.CodeEmail{}, err
		} else if other != nil {
			e.Code, e.Purpose = "", alreadyTaken
		}
		return e, nil
	})
	return platform.OK(c.w, map[string]string{"message": "Verification code sent to new email address."}, "Verification code sent")
}

func errEmailTaken() error {
	return platform.Conflict("EMAIL_TAKEN", "This email address already has an account")
}

// newStoredCode makes and stores a code. It takes the place of an earlier one for the same purpose.
func (s *Service) newStoredCode(ctx context.Context, userID, purpose, newEmail string) (code string, err error) {
	code = newCode()
	return code, platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		return replaceCode(ctx, tx, userID, purpose, s.storable(userID, purpose, code), newEmail)
	})
}

func (s *Service) readCode(c *call) (string, error) {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return "", err
	}
	return f.Code("otp"), f.Problem()
}

func (s *Service) confirmChangeEmail(c *call) error {
	code, err := s.readCode(c)
	if err != nil {
		return err
	}
	ctx := c.ctx()
	found, err := s.findCode(ctx, c.user.ID, code, forChange)
	if err != nil {
		return err
	}
	if found == nil || found.newEmail == "" {
		return errCode()
	}
	if other, err := userByEmail(ctx, s.db, found.newEmail); err != nil {
		return err
	} else if other != nil {
		return errEmailTaken()
	}
	now, err := s.vault.MayActNow(ctx, c.user.ID, c.r.Header.Get("Vault-Write-Token"))
	if err != nil {
		return err
	}
	if _, err := s.limits.Take(ctx, c.w.Header(), platform.Warnings, c.user.ID); err != nil {
		return err
	}
	var due time.Time
	err = platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		if err := takeAccount(ctx, tx, c.user.ID); err != nil {
			return err
		}
		if won, err := useCode(ctx, tx, found.id); err != nil {
			return err
		} else if !won {
			return errCode()
		}
		if now {
			return setEmail(ctx, tx, c.user, found.newEmail)
		}
		// Without the vault's key it waits, like a removal. Whoever took over the mailbox could
		// otherwise keep the account, and its owner could never sign in again.
		due, err = letEmailWait(ctx, tx, c.user.ID, found.newEmail)
		return err
	})
	if platform.IsDuplicate(err) {
		return errEmailTaken()
	}
	if err != nil {
		return err
	}
	s.codes.Wake()
	if !now {
		return platform.Answer(c.w, http.StatusAccepted, map[string]any{
			"message":   "Your email address will change in 14 days. A device that holds your key can stop it until then.",
			"changeDue": platform.Time(due),
		}, "Email change is waiting")
	}
	return platform.OK(c.w, map[string]string{"message": "Email updated successfully."}, "Email updated successfully")
}

// --- Deleting the account ---

// takeSignedIn takes the place of an email that only somebody signed in can ask for. When strangers have used up the day's,
// each person still gets one from those that are kept. Otherwise strangers could stop anybody from deleting an account.
func (s *Service) takeSignedIn(c *call, purpose string) error {
	full := s.codes.Take(c.ctx(), purpose)
	if p := (*platform.Problem)(nil); !errors.As(full, &p) || p.Code != "EMAIL_LIMIT" {
		return full
	}
	if _, err := s.limits.Take(c.ctx(), http.Header{}, fromTheKept, c.user.ID); err != nil {
		return full
	}
	return s.codes.TakeKept(c.ctx())
}

func (s *Service) askToDelete(c *call) error {
	f, err := platform.ReadFields(c.body)
	if err != nil {
		return err
	}
	password := f.Text("password", 1, 1024, "Password is required")
	if v := f.Value("confirmation"); f.Has("confirmation") { // older apps send it. It is checked for its type and ignored
		if _, ok := v.(string); !ok {
			f.Text("confirmation", 0, 0, "")
		}
	}
	if err := f.Problem(); err != nil {
		return err
	}
	ctx := c.ctx()
	if right, err := s.gate.matches(ctx, c.user.password, password); err != nil {
		return err
	} else if !right {
		return platform.Forbidden("INVALID_PASSWORD", "Invalid password") // 403: 401 would mean "signed out"
	}
	if err := s.takeSignedIn(c, forDeletion); err != nil {
		return err
	}
	code, err := s.newStoredCode(ctx, c.user.ID, forDeletion, "")
	if err != nil {
		return err
	}
	mine := platform.CodeEmail{To: c.user.Email, Code: code, Purpose: forDeletion, Until: now().Add(codeTTL)}
	s.codes.Later(func(ctx context.Context) (platform.CodeEmail, error) { return s.ifItStands(ctx, c.user.ID, mine) })
	return platform.OK(c.w, map[string]string{
		"message": "Account deletion OTP sent to your email. Please verify to complete deletion.",
	}, "Account deletion initiated")
}

// confirmDelete deletes everything at once, except when there is a vault and this device can't show
// that it has the key. Then it happens in 14 days, so that someone who only got into the mailbox
// can't erase a history that its owner could still save.
func (s *Service) confirmDelete(c *call) error {
	code, err := s.readCode(c)
	if err != nil {
		return err
	}
	ctx := c.ctx()
	found, err := s.findCode(ctx, c.user.ID, code, forDeletion)
	if err != nil {
		return err
	}
	if found == nil {
		return errCode()
	}
	now, err := s.vault.MayActNow(ctx, c.user.ID, c.r.Header.Get("Vault-Write-Token"))
	if err != nil {
		return err
	}
	if !now {
		if _, err := s.limits.Take(ctx, c.w.Header(), platform.Warnings, c.user.ID); err != nil {
			return err
		}
	}
	if won, err := useCode(ctx, s.db, found.id); err != nil {
		return err
	} else if !won {
		return errCode()
	}
	if !now {
		due, err := s.vault.DeleteAccountLater(ctx, c.user.ID)
		if err != nil {
			return err
		}
		return platform.Answer(c.w, http.StatusAccepted, map[string]any{
			"message":    "Your account will be deleted in 14 days. A device that holds your key can stop it until then.",
			"removalDue": platform.Time(due),
		}, "Account deletion is waiting")
	}
	if err := deleteUser(ctx, s.db, c.user.ID); err != nil {
		return err
	}
	s.codes.Wake()
	return platform.OK(c.w, map[string]string{"message": "Account deleted successfully."}, "Account deleted successfully")
}
