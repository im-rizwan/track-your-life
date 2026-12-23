// Package vault keeps what people log, locked. Their devices lock it before it leaves them, and the
// server never has a key: it can check a record's size and shape and nothing else.
//
// Two things protect a vault. A session says who someone is. The write token shows that a device has
// the account key; the server keeps only its SHA-256. Every change to records or keys needs both, so
// someone who only got into the mailbox can't change or quickly erase a history.
//
// The rules are in backend-plan/openapi.yaml, and the locked format in routines-goals/FORMAT.md.
package vault

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// People is what the vault asks Accounts: whose session is this?
type People interface {
	Identify(r *http.Request) (userID string, err error)
	// CheckPassword asks for the password again, before something that would hurt in the wrong hands.
	CheckPassword(ctx context.Context, h http.Header, userID, password string) error
}

// Service answers the vault's 11 requests.
type Service struct {
	cfg    platform.Config
	db     *pgxpool.Pool
	log    *slog.Logger
	limits *platform.Limiter
	notify func() // called after a notice was left for Mail
	people People
}

func New(cfg platform.Config, db *pgxpool.Pool, log *slog.Logger, limits *platform.Limiter, notify func()) *Service {
	return &Service{cfg: cfg, db: db, log: log, limits: limits, notify: notify}
}

// Connect tells the vault whom to ask about sessions.
func (s *Service) Connect(people People) { s.people = people }

// Routes adds this part's requests to the server.
func (s *Service) Routes(web *platform.Web) {
	web.Handle("GET /api/v2/vault", s.signedIn(s.readVault))
	web.Handle("PUT /api/v2/vault", s.signedIn(s.putVault))
	web.Handle("GET /api/v2/records", s.signedIn(s.readRecords))
	web.Handle("POST /api/v2/records", s.signedIn(s.saveRecords))
	web.Handle("GET /api/v2/records/older", s.signedIn(s.olderCopies))
	web.Handle("POST /api/v2/transfers", s.signedIn(s.leaveTransfer))
	web.Handle("GET /api/v2/transfers", s.signedIn(s.collectTransfer))
	web.Handle("DELETE /api/v2/transfers", s.signedIn(s.confirmTransfer))
	web.Handle("POST /api/v2/vault/removal", s.signedIn(s.startAgain))
	web.Handle("GET /api/v2/vault/removal", s.readRemoval) // these two need the key, not a session
	web.Handle("DELETE /api/v2/vault/removal", s.stopRemoval)
}

// call is one request from someone who is signed in.
type call struct {
	w    http.ResponseWriter
	r    *http.Request
	user string
}

func (c *call) ctx() context.Context { return c.r.Context() }

func (s *Service) signedIn(h func(c *call) error) platform.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		user, err := s.people.Identify(r)
		if err != nil {
			return err
		}
		return h(&call{w, r, user})
	}
}

// inOneStep runs fn in a transaction that holds the lock on this person's vault. Everything that
// changes a vault goes through here, so two changes to one account always happen one after the other.
// v is nil when there is no vault.
func (s *Service) inOneStep(ctx context.Context, user string, fn func(tx pgx.Tx, v *vaultRow) error) error {
	return platform.InTransaction(ctx, s.db, func(tx pgx.Tx) error {
		v, err := lockVault(ctx, tx, `user_id = $1`, user)
		if err != nil {
			return err
		}
		return fn(tx, v)
	})
}

// vaultRow is one vault as it is stored.
type vaultRow struct {
	user, id                           string
	version, keyNumber                 int
	recoveryWrap, idWrap, previousWrap []byte
	tokenHash, previousTokenHash       []byte
	lastRevision, used, older          int64
	writtenToday                       int64
	heldUntil, removalDue, emailDue    *time.Time
	created                            time.Time
}

const vaultColumns = `v.user_id, v.vault_id::text, v.version, v.key_number, v.recovery_wrap, v.id_wrap, v.previous_wrap,
	v.write_token_hash, v.previous_token_hash, v.last_revision, v.used_bytes, v.older_bytes,
	CASE WHEN v.written_on = (now() AT TIME ZONE 'UTC')::date THEN v.written_bytes ELSE 0 END, v.removal_held_until,
	(SELECT due_at FROM vault.removal r WHERE r.user_id = v.user_id), accounts.email_change_due(v.user_id), v.created_at`

func scanVault(row pgx.Row) (*vaultRow, error) {
	var v vaultRow
	err := row.Scan(&v.user, &v.id, &v.version, &v.keyNumber, &v.recoveryWrap, &v.idWrap, &v.previousWrap,
		&v.tokenHash, &v.previousTokenHash, &v.lastRevision, &v.used, &v.older, &v.writtenToday, &v.heldUntil, &v.removalDue, &v.emailDue, &v.created)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &v, err
}

// lockVault reads a vault and keeps everyone else from changing it until the transaction ends. The
// second read is needed: the first may have waited for another change, and shows its removal as it
// was before that.
func lockVault(ctx context.Context, tx pgx.Tx, where string, arg any) (*vaultRow, error) {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM vault.vault WHERE `+where+` FOR UPDATE`, arg); err != nil {
		return nil, err
	}
	return scanVault(tx.QueryRow(ctx, `SELECT `+vaultColumns+` FROM vault.vault v WHERE v.`+where, arg))
}

// --- The write token ---

const tokenHeader = "Vault-Write-Token"

// checkToken compares the token of a request with the vault's. It says nothing more than needed.
func checkToken(v *vaultRow, token string) error {
	if token == "" {
		return platform.Forbidden("WRITE_TOKEN_REQUIRED", "This needs a device that holds your key")
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(token)
	hash := sha256.Sum256(raw)
	if err == nil && len(raw) == 32 && v != nil {
		if subtle.ConstantTimeCompare(hash[:], v.tokenHash) == 1 {
			return nil
		}
		if v.previousTokenHash != nil && subtle.ConstantTimeCompare(hash[:], v.previousTokenHash) == 1 {
			return platform.Forbidden("KEY_REPLACED", "Your key was replaced on another device. Use a transfer code or your recovery code")
		}
	}
	return platform.Forbidden("WRITE_TOKEN_WRONG", "This device's key doesn't belong to this account")
}

// --- Shapes ---

var uuidShape = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func readUUID(s string) (string, bool) {
	s = strings.ToLower(s)
	return s, uuidShape.MatchString(s)
}

// readID reads the id of a record or a transfer: 16 bytes, written as 22 letters and digits.
func readID(s string) ([]byte, bool) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return raw, err == nil && len(raw) == 16 && len(s) == 22
}

func writeID(id []byte) string { return base64.RawURLEncoding.EncodeToString(id) }

// Ids and cursors come in headers and not in the address, because the hosting company writes every
// address into a log of its own, with the time and the internet address of the phone.
func headerID(r *http.Request, name string) ([]byte, error) {
	id, ok := readID(r.Header.Get(name))
	if !ok {
		return nil, headerProblem(name, "Must be 16 bytes in base64url")
	}
	return id, nil
}

func headerProblem(name, message string) error {
	p := platform.Invalid("VALIDATION_ERROR", message)
	p.Details = []platform.Issue{{Location: "headers", Path: name, Message: message}}
	return p
}

func generation(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (g string, err error) {
	err = db.QueryRow(ctx, `SELECT generation::text FROM platform.meta`).Scan(&g)
	return g, err
}

// noVault says why there is none. A device that holds a key learns from it whether the history was
// erased on purpose (lastRemovalAt is set) or lost by a restore (then it may put it back).
func (s *Service) noVault(ctx context.Context, user string) error {
	var g string
	var removed *time.Time
	err := s.db.QueryRow(ctx, `SELECT (SELECT generation::text FROM platform.meta), (SELECT max(removed_at) FROM vault.gone WHERE user_id = $1)`, user).Scan(&g, &removed)
	if err != nil {
		return err
	}
	p := platform.NotFound("VAULT_NOT_FOUND", "There is no vault yet")
	p.Extra = map[string]any{"generation": g, "lastRemovalAt": platform.TimeOrNull(removed)}
	return p
}

// errNoVault is returned inside a transaction and turned into the full answer outside it.
var errNoVault = errors.New("no vault")

func (s *Service) explain(ctx context.Context, user string, err error) error {
	if errors.Is(err, errNoVault) {
		return s.noVault(ctx, user)
	}
	return err
}

func journal(ctx context.Context, tx pgx.Tx, user, kind string, state map[string]any) error {
	_, err := tx.Exec(ctx, `SELECT platform.note($1, $2, $3)`, user, kind, state)
	return err
}

func leaveNotice(ctx context.Context, tx pgx.Tx, user, kind string, params map[string]string) error {
	if params == nil {
		params = map[string]string{}
	}
	_, err := tx.Exec(ctx, `INSERT INTO mail.outbox (user_id, kind, params) VALUES ($1, $2, $3)`, user, kind, params)
	return err
}
