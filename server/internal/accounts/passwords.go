package accounts

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"muhasabah/server/internal/platform"

	"golang.org/x/crypto/argon2"
)

// Passwords are kept as Argon2id hashes, with the settings that OWASP recommends for small servers:
// 19 MB of memory, two rounds. Checking one is slow on purpose, so only a few are checked at a time
// and the rest wait their turn. Otherwise a rush of sign-ins would slow down everyone who is only
// saving an entry.
//
// The settings are written in front of each hash, so they can be raised later without anyone noticing.

const (
	hashMemory = 19 * 1024 // KB
	hashRounds = 2
	hashShape  = "$argon2id$v=19$m=%d,t=%d,p=1$%s$%s"

	longestWait = 20 * time.Second
	longestLine = 40
)

type gate struct {
	places  chan struct{}
	waiting atomic.Int32
}

func newGate(n int) *gate { return &gate{places: make(chan struct{}, n)} }

func (g *gate) enter(ctx context.Context) (leave func(), err error) {
	busy := platform.TryAgain("TRY_AGAIN", "Many people are signing in right now. Please try again in a moment.", 10*time.Second)
	if g.waiting.Add(1) > longestLine {
		g.waiting.Add(-1)
		return nil, busy
	}
	defer g.waiting.Add(-1)
	timer := time.NewTimer(longestWait)
	defer timer.Stop()
	select {
	case g.places <- struct{}{}:
		return func() { <-g.places }, nil
	case <-timer.C:
		return nil, busy
	case <-ctx.Done():
		return nil, busy
	}
}

// matches checks a password against its hash.
func (g *gate) matches(ctx context.Context, hash, plain string) (bool, error) {
	leave, err := g.enter(ctx)
	if err != nil {
		return false, err
	}
	defer leave()
	return checkPassword(hash, plain)
}

func (g *gate) hash(ctx context.Context, plain string) (string, error) {
	leave, err := g.enter(ctx)
	if err != nil {
		return "", err
	}
	defer leave()
	return HashPassword(plain), nil
}

// signIn compares a password with an account's and, if it isn't that one, gives what a sign-up with it has stored. Both
// are done in one turn: with two, somebody could send many guesses at once and have all of them compared with the
// account before the first wrong one is counted.
func (g *gate) signIn(ctx context.Context, hash string, salt []byte, plain string) (right bool, signUp string, err error) {
	leave, err := g.enter(ctx)
	if err != nil {
		return false, "", err
	}
	defer leave()
	if right, err = checkPassword(hash, plain); err != nil || right {
		return right, "", err
	}
	return false, hashPassword(plain, salt), nil
}

// hashWith is for a salt that is chosen already.
func (g *gate) hashWith(ctx context.Context, salt []byte, plain string) (string, error) {
	leave, err := g.enter(ctx)
	if err != nil {
		return "", err
	}
	defer leave()
	return hashPassword(plain, salt), nil
}

// HashPassword is also used by the tests, to make accounts.
func HashPassword(plain string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	return hashPassword(plain, salt)
}

func hashPassword(plain string, salt []byte) string {
	sum := argon2.IDKey([]byte(plain), salt, hashRounds, hashMemory, 1, 32)
	return fmt.Sprintf(hashShape, hashMemory, hashRounds, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(sum))
}

func checkPassword(hash, plain string) (bool, error) {
	var memory, rounds uint32
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false, fmt.Errorf("a stored password hash has an unknown form")
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=1", &memory, &rounds); err != nil {
		return false, fmt.Errorf("a stored password hash has unknown settings")
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) != 32 || memory > 1<<20 || rounds < 1 {
		return false, fmt.Errorf("a stored password hash is damaged")
	}
	got := argon2.IDKey([]byte(plain), salt, rounds, memory, 1, 32)
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
