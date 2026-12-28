package platform

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Limits. The strict ones (codes, passwords, emails, sign-ups) are counted in the database, so that
// two copies of the server share them and a restart doesn't forget them. They are counted for one
// account or one email, because people who share a network must not block each other. The general
// one is counted in memory, because it would cost a database write for every request.

const strictWindow = 15 * time.Minute

// Rule is one strict limit.
type Rule struct {
	Name       string // part of the key, so that two rules never share a count
	Max        int
	Message    string
	FailedOnly bool // requests that succeed don't use it up
	Day        bool // for a whole day, and not for 15 minutes
}

// Warnings is for what then waits, and sends somebody a warning. Above it the act itself is refused, or one account could
// use up the emails that everyone's warnings need. Stopping something is never refused.
var Warnings = Rule{Name: "warnings-user", Max: 6, Day: true, Message: "Too many changes today, please try again tomorrow."}

// NewCodes and NewKeys are what one person may begin in a day. Each has a number of its own: somebody else at the open
// phone could otherwise begin six codes, and the owner couldn't lock them out with a new key. Both begin again with a new
// password, because that signs everybody else out.
var (
	NewCodes = Rule{Name: "new-codes-user", Max: 6, Day: true, Message: "Too many changes today, please try again tomorrow."}
	NewKeys  = Rule{Name: "new-keys-user", Max: 6, Day: true, Message: "Too many changes today, please try again tomorrow."}
)

// KeyEmails is how many emails about a new code or key one person gets in a day. What comes after that is told the next
// day, all in one: the first two have warned them, and one person must not use up everybody's emails.
var KeyEmails = Rule{Name: "key-emails-user", Max: 2, Day: true, Message: "Not shown: the email waits until tomorrow."}

// Limiter counts strict limits.
type Limiter struct {
	db     *pgxpool.Pool
	key    []byte
	strict bool
}

// NewLimiter makes one. The key keeps emails and addresses out of the table: only a keyed hash is stored.
func NewLimiter(db *pgxpool.Pool, secret string, strict bool) *Limiter {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("rate-limit"))
	return &Limiter{db: db, key: mac.Sum(nil), strict: strict}
}

func (l *Limiter) hash(rule Rule, who string) []byte {
	mac := hmac.New(sha256.New, l.key)
	fmt.Fprintf(mac, "%s\n%s", rule.Name, who)
	return mac.Sum(nil)
}

func (r Rule) window() time.Duration {
	if r.Day {
		return 24 * time.Hour
	}
	return strictWindow
}

// Count is one counted request. It can be taken back if the request succeeds.
type Count struct {
	limiter *Limiter
	key     []byte
	window  time.Time
	rule    Rule
}

// Take counts a request and refuses it when the limit is used up. It counts before the work is done,
// so that many guesses at the same moment can't slip through together.
func (l *Limiter) Take(ctx context.Context, h http.Header, rule Rule, who string) (*Count, error) {
	most := rule.Max
	if !l.strict {
		most = 10000
	}
	c := &Count{l, l.hash(rule, who), time.Now().UTC().Truncate(rule.window()), rule}
	var used int
	err := l.db.QueryRow(ctx, `
		INSERT INTO platform.rate_limit AS r (key_hash, window_start, used) VALUES ($1, $2, 1)
		ON CONFLICT (key_hash, window_start) DO UPDATE SET used = r.used + 1
		RETURNING used`, c.key, c.window).Scan(&used)
	if err != nil {
		return nil, fmt.Errorf("count a limit: %w", err)
	}
	reset := time.Until(c.window.Add(rule.window()))
	setLimitHeaders(h, most, used, rule.window(), reset)
	if used > most {
		return nil, tooMany(rule.Message, reset)
	}
	return c, nil
}

// Settle takes the count back when the rule counts failures only and the request succeeded.
func (c *Count) Settle(ctx context.Context, status int) {
	if !c.rule.FailedOnly || status >= 400 {
		return
	}
	// If this fails, one success is counted as a failure. That is the safe side.
	_, _ = c.limiter.db.Exec(context.WithoutCancel(ctx),
		`UPDATE platform.rate_limit SET used = greatest(used - 1, 0) WHERE key_hash = $1 AND window_start = $2`, c.key, c.window)
}

// GiveBack is for a count that turned out not to be needed.
func (c *Count) GiveBack(ctx context.Context) error {
	_, err := c.limiter.db.Exec(ctx, `UPDATE platform.rate_limit SET used = greatest(used - 1, 0) WHERE key_hash = $1 AND window_start = $2`, c.key, c.window)
	return err
}

// Forget lets somebody's counts begin again.
func (l *Limiter) Forget(ctx context.Context, who string, rules ...Rule) error {
	for _, rule := range rules {
		if _, err := l.db.Exec(ctx, `DELETE FROM platform.rate_limit WHERE key_hash = $1`, l.hash(rule, who)); err != nil {
			return err
		}
	}
	return nil
}

// Clean removes counts that no longer matter.
func (l *Limiter) Clean(ctx context.Context) error {
	_, err := l.db.Exec(ctx, `DELETE FROM platform.rate_limit WHERE window_start < now() - interval '25 hours'`)
	return err
}

func tooMany(message string, reset time.Duration) *Problem {
	p := NewProblem(429, "RATE_LIMITED", message)
	p.RetryAfter = time.Duration(math.Ceil(reset.Seconds())) * time.Second
	return p
}

// IsTooMany says whether a limit was the reason.
func IsTooMany(err error) bool {
	var p *Problem
	return errors.As(err, &p) && p.Code == "RATE_LIMITED"
}

func setLimitHeaders(h http.Header, most, used int, window, reset time.Duration) {
	h.Set("RateLimit-Policy", fmt.Sprintf("%d;w=%d", most, int(window.Seconds())))
	h.Set("RateLimit-Limit", strconv.Itoa(most))
	h.Set("RateLimit-Remaining", strconv.Itoa(max(most-used, 0)))
	h.Set("RateLimit-Reset", strconv.Itoa(int(math.Ceil(reset.Seconds()))))
}

// GeneralLimiter is the loose limit on everything, for one account or, when signed out, one address.
type GeneralLimiter struct {
	window    time.Duration
	signedIn  int
	address   int
	accountOf func(*http.Request) string // the account behind a valid access token, or ""

	mu     sync.Mutex
	counts map[string]*generalCount
	swept  time.Time
}

type generalCount struct {
	used int
	ends time.Time
}

func NewGeneralLimiter(window time.Duration, signedIn, address int, accountOf func(*http.Request) string) *GeneralLimiter {
	return &GeneralLimiter{window: window, signedIn: signedIn, address: address, accountOf: accountOf,
		counts: map[string]*generalCount{}, swept: time.Now()}
}

// Take counts a request.
func (g *GeneralLimiter) Take(h http.Header, r *http.Request, address string) error {
	key, most := "ip:"+address, g.address
	if account := g.accountOf(r); account != "" {
		key, most = "user:"+account, g.signedIn
	}
	now := time.Now()
	g.mu.Lock()
	if now.Sub(g.swept) > time.Minute {
		for k, c := range g.counts {
			if now.After(c.ends) {
				delete(g.counts, k)
			}
		}
		g.swept = now
	}
	c := g.counts[key]
	if c == nil || now.After(c.ends) {
		c = &generalCount{ends: now.Add(g.window)}
		g.counts[key] = c
	}
	c.used++
	used, reset := c.used, c.ends.Sub(now)
	g.mu.Unlock()

	setLimitHeaders(h, most, used, g.window, reset)
	if used > most {
		return tooMany("Too many requests, please try again later.", reset)
	}
	return nil
}
