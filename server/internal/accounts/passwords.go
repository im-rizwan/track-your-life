package accounts

import (
	"context"
	"sync/atomic"
	"time"

	"muhasabah/server/internal/platform"

	"golang.org/x/crypto/bcrypt"
)

// Checking a password is slow on purpose: about a quarter of a second of a whole processor. So only
// a few are checked at a time and the rest wait their turn. Otherwise a rush of sign-ins would slow
// down everyone who is only saving an entry.

const (
	passwordCost = 12
	codeCost     = 10
	longestWait  = 20 * time.Second
	longestLine  = 40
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

// matches checks a password or a code against its hash.
func (g *gate) matches(ctx context.Context, hash, plain string) (bool, error) {
	leave, err := g.enter(ctx)
	if err != nil {
		return false, err
	}
	defer leave()
	return bcrypt.CompareHashAndPassword([]byte(hash), first72(plain)) == nil, nil
}

func (g *gate) hash(ctx context.Context, plain string, cost int) (string, error) {
	leave, err := g.enter(ctx)
	if err != nil {
		return "", err
	}
	defer leave()
	h, err := bcrypt.GenerateFromPassword(first72(plain), cost)
	return string(h), err
}

func hashPassword(plain string) ([]byte, error) {
	return bcrypt.GenerateFromPassword(first72(plain), passwordCost)
}

// first72: bcrypt looks at 72 bytes only. The old server's library ignores the rest, Go's refuses it.
// New passwords are never longer, so this matters only for a long wrong guess.
func first72(s string) []byte {
	if len(s) > 72 {
		s = s[:72]
	}
	return []byte(s)
}
