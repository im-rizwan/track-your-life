package app_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"muhasabah/server/internal/accounts"
	"muhasabah/server/internal/app"
	"muhasabah/server/internal/mail"
	"muhasabah/server/internal/platform"
	"muhasabah/server/migrations"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// These tests talk to the whole server over HTTP, on a real Postgres. Each test gets a database of
// its own, copied from a template that is made once.
//
//	TEST_POSTGRES   a Postgres where databases may be made and removed
//	                (default: postgresql://test_user:test_password@localhost:5433/postgres)

const (
	secret        = "test-jwt-secret-minimum-32-characters-long-for-testing"
	refreshSecret = "test-refresh-secret-minimum-32-characters-long-for-tests"
	goodPassword  = "Test@12345"
)

var (
	postgres     = "postgresql://test_user:test_password@localhost:5433/postgres"
	template     string
	passwordHash string // of goodPassword
)

func databaseURL(name string) string {
	return postgres[:strings.LastIndex(postgres, "/")+1] + name
}

func TestMain(m *testing.M) {
	if v := os.Getenv("TEST_POSTGRES"); v != "" {
		postgres = v
	}
	passwordHash = accounts.HashPassword(goodPassword)
	ctx := context.Background()
	if err := makeTemplate(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "these tests need a Postgres, see README.md:", err)
		os.Exit(1)
	}
	code := m.Run()
	if admin, err := pgx.Connect(ctx, postgres); err == nil {
		admin.Exec(ctx, `DROP DATABASE IF EXISTS `+template+` WITH (FORCE)`)
	}
	os.Exit(code)
}

// makeTemplate builds an empty database like the real one.
func makeTemplate(ctx context.Context) error {
	admin, err := pgx.Connect(ctx, postgres)
	if err != nil {
		return err
	}
	defer admin.Close(ctx)
	template = "go_template_" + short() + "_test"
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+template); err != nil {
		return err
	}
	conn, err := pgx.Connect(ctx, databaseURL(template))
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	if _, err := platform.Migrate(ctx, conn, migrations.Files); err != nil {
		return err
	}
	for _, user := range platform.PartUsers {
		if _, err := conn.Exec(ctx, `ALTER ROLE `+user+` PASSWORD 'test_password'`); err != nil {
			return err
		}
	}
	return nil
}

func short() string {
	b := make([]byte, 5)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// mailbox is an email service that keeps everything, and can be made to fail.
type mailbox struct {
	mu      sync.Mutex
	letters []mail.Letter
	broken  bool
	settle  func()                    // waits until nothing is on its way any more
	service func(l mail.Letter) error // instead of taking everything
}

func (m *mailbox) Send(_ context.Context, l mail.Letter) error {
	if m.service != nil {
		if err := m.service(l); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.broken {
		return fmt.Errorf("the mailbox of %s is broken", l.To)
	}
	m.letters = append(m.letters, l)
	return nil
}

func (m *mailbox) breakIt(broken bool) { m.mu.Lock(); m.broken = broken; m.mu.Unlock() }

func (m *mailbox) to(address string) (list []mail.Letter) {
	m.settle()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.letters {
		if l.To == address {
			list = append(list, l)
		}
	}
	return list
}

type syncBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}
func (b *syncBuffer) text() string { b.mu.Lock(); defer b.mu.Unlock(); return b.Buffer.String() }

// world is one running server with its own database.
type world struct {
	t    *testing.T
	url  string
	db   *pgxpool.Pool // the owner's connection: tests may look at and change everything
	name string
	app  *app.App
	mail *mailbox
	logs *syncBuffer
	cfg  platform.Config
	stop func()
}

type setting func(*platform.Config)

func start(t *testing.T, settings ...setting) *world {
	t.Helper()
	t.Parallel()
	ctx := context.Background()
	w := &world{t: t, name: "go_" + short() + "_test", mail: &mailbox{}, logs: &syncBuffer{}}
	admin, err := pgx.Connect(ctx, postgres)
	must(t, err)
	defer admin.Close(ctx)
	// Postgres copies a template for one at a time.
	copying.Lock()
	_, err = admin.Exec(ctx, `CREATE DATABASE `+w.name+` TEMPLATE `+template)
	copying.Unlock()
	must(t, err)
	t.Cleanup(func() {
		if admin, err := pgx.Connect(ctx, postgres); err == nil {
			admin.Exec(ctx, `DROP DATABASE IF EXISTS `+w.name+` WITH (FORCE)`)
			admin.Close(ctx)
		}
	})
	w.db, err = pgxpool.New(ctx, databaseURL(w.name))
	must(t, err)
	t.Cleanup(w.db.Close)
	w.run(settings...)
	return w
}

var copying sync.Mutex

func partsOf(name string) platform.Databases {
	as := func(user string) string { return strings.Replace(databaseURL(name), "test_user", user, 1) }
	return platform.Databases{Accounts: as("accounts_app"), Vault: as("vault_app"), Catalogue: as("catalogue_app"),
		Mail: as("mail_app"), Platform: as("platform_app")}
}

// run starts the server on this database. Called again, it is a restart.
func (w *world) run(settings ...setting) {
	w.t.Helper()
	w.cfg = platform.Config{
		Mode: "rehearsal", CORSOrigin: "*", WebSignUp: true, SayTakenPerDay: 50, JWTSecret: secret, RefreshSecret: refreshSecret,
		AccessTTL: 15 * time.Minute, RefreshTTL: 7 * 24 * time.Hour,
		LimitWindow: 15 * time.Minute, LimitSignedIn: 100000, LimitAddress: 100000, StrictLimits: true,
		PasswordChecks: 2, EmailEvery: time.Millisecond, VaultMaxBytes: 100 << 20, VaultNewBytes: 100 << 20, DatabaseMaxBytes: 1 << 30,
		Databases: partsOf(w.name),
	}
	for _, set := range settings {
		set(&w.cfg)
	}
	var err error
	w.app, err = app.New(context.Background(), w.cfg, platform.NewLogger(w.logs), w.mail)
	must(w.t, err)
	w.mail.settle = w.app.Settle
	server := httptest.NewServer(w.app.Handler)
	w.url = server.URL
	running := w.app
	w.stop = sync.OnceFunc(func() { server.Close(); running.Close() })
	w.t.Cleanup(w.stop)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (w *world) sql(text string, args ...any) {
	w.t.Helper()
	_, err := w.db.Exec(context.Background(), text, args...)
	must(w.t, err)
}

func one[T any](w *world, text string, args ...any) (v T) {
	w.t.Helper()
	must(w.t, w.db.QueryRow(context.Background(), text, args...).Scan(&v))
	return v
}

// aDayLater is a restart: the server forgets which boxes it copied in the last hours.
func (w *world) aDayLater() {
	w.t.Helper()
	w.stop() // or its connections stay open
	same := w.cfg
	w.run(func(c *platform.Config) { *c = same })
}

// sendMail hands over all waiting notices now.
func (w *world) sendMail() {
	w.t.Helper()
	_, err := w.app.Mail.SendWaiting(context.Background())
	must(w.t, err)
}

// runJobs runs every job, whenever it last ran.
func (w *world) runJobs() {
	w.t.Helper()
	w.sql(`DELETE FROM platform.job_run`)
	w.app.Jobs.RunDue(context.Background())
	if n := one[int](w, `SELECT count(*) FROM platform.job_run WHERE last_error IS NOT NULL`); n > 0 {
		w.t.Fatalf("%d jobs failed: %s", n, one[string](w, `SELECT string_agg(job || ': ' || last_error, '; ') FROM platform.job_run WHERE last_error IS NOT NULL`))
	}
}

// --- Requests ---

type answer struct {
	t      *testing.T
	what   string
	status int
	body   map[string]any
	header http.Header
	raw    string
}

type header map[string]string

func (w *world) send(method, path string, body any, headers header) *answer {
	w.t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		text, err := json.Marshal(b)
		must(w.t, err)
		reader = bytes.NewReader(text)
	}
	req, err := http.NewRequest(method, w.url+path, reader)
	must(w.t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		w.t.Errorf("%s %s: %v", method, path, err)
		return &answer{t: w.t, what: method + " " + path, header: http.Header{}}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	a := &answer{t: w.t, what: method + " " + path, status: resp.StatusCode, header: resp.Header, raw: string(raw)}
	_ = json.Unmarshal(raw, &a.body)
	return a
}

var client = &http.Client{Timeout: 60 * time.Second,
	Transport:     &http.Transport{MaxIdleConnsPerHost: 100},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// is checks the status and, for a refusal, the code.
func (a *answer) is(status int, code ...string) *answer {
	a.t.Helper()
	if a.status != status || (len(code) > 0 && a.code() != code[0]) {
		a.t.Fatalf("%s: wanted %d %v, got %d %.400s", a.what, status, code, a.status, a.raw)
	}
	return a
}

func (a *answer) code() string {
	e, _ := a.body["error"].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

func (a *answer) problem() map[string]any { e, _ := a.body["error"].(map[string]any); return e }
func (a *answer) facts() map[string]any   { d, _ := a.problem()["details"].(map[string]any); return d }
func (a *answer) data() map[string]any    { d, _ := a.body["data"].(map[string]any); return d }

// --- People and devices ---

// person is an account with one signed-in device.
type person struct {
	w                       *world
	id, email, access, mine string
	vault                   string // the vault that its requests name, if it isn't the account's own
}

// at is the same device, asking about one of the account's vaults by its id.
func (p *person) at(vault string) *person {
	other := *p
	other.vault = vault
	return &other
}

// person makes an account without going through sign-up, which would take half a second each time.
func (w *world) person() *person {
	w.t.Helper()
	p := &person{w: w, id: platform.NewUUID(), email: "p_" + short() + "@example.com"}
	w.sql(`INSERT INTO accounts.account (id, email, password, email_verified) VALUES ($1, $2, $3, true)`, p.id, p.email, passwordHash)
	p.signIn()
	return p
}

func (p *person) signIn() {
	p.mine = platform.NewUUID()
	p.w.sql(`INSERT INTO accounts.session (id, user_id, token_hash, expires_at) VALUES ($1, $2, $3, date_trunc('day', now(), 'UTC') + interval '8 days')`, p.mine, p.id, random(32))
	version := one[int](p.w, `SELECT token_version FROM accounts.account WHERE id = $1`, p.id)
	text, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"userId": p.id, "email": p.email, "sid": p.mine, "tv": version, "exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte(secret))
	must(p.w.t, err)
	p.access = text
}

func (p *person) send(method, path string, body any, more ...header) *answer {
	p.w.t.Helper()
	h := header{"Authorization": "Bearer " + p.access}
	if p.vault != "" {
		h["Vault-Id"] = p.vault
	}
	for _, m := range more {
		for k, v := range m {
			h[k] = v
		}
	}
	return p.w.send(method, path, body, h)
}

// key is what a device holds: here only the token made from it, since the server knows no more.
type key struct {
	number int
	token  string
}

func newKey(number int) key { return key{number, base64.StdEncoding.EncodeToString(random(32))} }

func (k key) header() header { return header{"Vault-Write-Token": k.token} }

func (k key) hash() string {
	raw, _ := base64.StdEncoding.DecodeString(k.token)
	sum := sha256.Sum256(raw)
	return base64.StdEncoding.EncodeToString(sum[:])
}

func random(n int) []byte { b := make([]byte, n); rand.Read(b); return b }
func newID() string       { return base64.RawURLEncoding.EncodeToString(random(16)) }
func wrap() string        { return base64.StdEncoding.EncodeToString(append([]byte{1}, random(60)...)) }
func box(size int) string {
	return base64.StdEncoding.EncodeToString(append([]byte{1}, random(size-1)...))
}

type object = map[string]any

// typesPassword is as if the password had just been typed on this device. The slow way, over HTTP, has
// tests of its own.
func (p *person) typesPassword() {
	p.w.t.Helper()
	p.w.sql(`UPDATE accounts.session SET password_until = now() + interval '5 minutes' WHERE id = $1`, p.mine)
}

func setup(id string, k key) object {
	return object{"vaultId": id, "keyNumber": k.number, "recoveryWrap": wrap(), "previousWrap": nil, "writeTokenHash": k.hash()}
}

// withVault makes a person whose vault is set up.
func (w *world) withVault() (*person, string, key) {
	w.t.Helper()
	p, id, k := w.person(), platform.NewUUID(), newKey(1)
	p.send("PUT", "/api/v2/vault", setup(id, k)).is(201)
	return p, id, k
}

// nextBody begins a new key, or, with the present key, only a new code.
func nextBody(id string, k key, previous any) object {
	return object{"id": id, "keyNumber": k.number, "recoveryWrap": wrap(), "previousWrap": previous, "writeTokenHash": k.hash(), "signOutOthers": false}
}

func ready(id, box string) object { return object{"id": id, "box": box} }

func (p *person) fill(k key, next string, boxes ...object) *answer {
	p.w.t.Helper()
	return p.send("POST", "/api/v2/next/records", object{"next": next, "changes": boxes}, k.header())
}

// readyCheck is what a device works out from the boxes that it believes are ready.
func readyCheck(boxes ...object) string {
	pieces := [][]byte{}
	for _, b := range boxes {
		id, _ := base64.RawURLEncoding.DecodeString(b["id"].(string))
		raw, _ := base64.StdEncoding.DecodeString(b["box"].(string))
		sum := sha256.Sum256(raw)
		pieces = append(pieces, append(id, sum[:]...))
	}
	slices.SortFunc(pieces, bytes.Compare)
	sum := sha256.Sum256(bytes.Join(pieces, nil))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// take is what a device sends that has just read everything, and has made these boxes ready.
func (p *person) take(next string, now any, boxes ...object) object {
	p.w.t.Helper()
	_, cursor := p.all("0")
	var tag any
	if n, ok := p.send("GET", "/api/v2/records", nil, header{"Vault-After": cursor}).is(200).data()["now"].(object); ok {
		tag = n["tag"]
	}
	return object{"next": next, "records": len(boxes), "check": readyCheck(boxes...), "leaving": 0, "now": now, "after": cursor, "nowTag": tag}
}

// changeKey does all three steps. boxes are what the vault holds afterwards.
func (p *person) changeKey(old, next key, previous any, now any, boxes ...object) (begun object, taken *answer) {
	p.w.t.Helper()
	id := newID()
	begun = nextBody(id, next, previous)
	p.typesPassword()
	p.send("POST", "/api/v2/next", begun, old.header()).is(200)
	if len(boxes) > 0 {
		p.fill(old, id, boxes...).is(200)
	}
	return begun, p.send("POST", "/api/v2/next/take", p.take(id, now, boxes...), old.header())
}

func change(id string, base any, k key, box string) object {
	return object{"id": id, "base": base, "keyNumber": k.number, "box": box}
}

func (p *person) save(k key, changes ...object) *answer {
	p.w.t.Helper()
	return p.send("POST", "/api/v2/records", object{"changes": changes}, k.header())
}

// results gives the answers to each change.
func (a *answer) results() (list []object) {
	a.t.Helper()
	a.is(200)
	for _, r := range a.data()["results"].([]any) {
		list = append(list, r.(object))
	}
	return list
}

// now saves the box Now and gives its new tag.
func (p *person) putNow(k key, base any, box string) *answer {
	p.w.t.Helper()
	return p.send("PUT", "/api/v2/now", object{"base": base, "keyNumber": k.number, "box": box}, k.header())
}

func (a *answer) tag() string {
	a.t.Helper()
	if a.is(200).data()["status"] != "saved" {
		a.t.Fatalf("wanted saved, got %s", a.raw)
	}
	return a.data()["tag"].(string)
}

func (a *answer) saved() int {
	a.t.Helper()
	r := a.results()[0]
	if r["status"] != "saved" {
		a.t.Fatalf("wanted saved, got %v", r)
	}
	return int(r["revision"].(float64))
}

// all reads every record from a cursor, page by page.
func (p *person) all(after string) (records []object, cursor string) {
	p.w.t.Helper()
	cursor = after
	for {
		d := p.send("GET", "/api/v2/records", nil, header{"Vault-After": cursor}).is(200).data()
		page := d["records"].([]any)
		for _, r := range page {
			records = append(records, r.(object))
		}
		cursor = d["cursor"].(string)
		if d["more"] != true {
			return records, cursor
		}
		if len(page) == 0 {
			p.w.t.Fatal("an empty page although there is more")
		}
	}
}

// together runs fn n times at the same moment.
func together(n int, fn func(i int)) {
	var wait sync.WaitGroup
	gate := make(chan struct{})
	for i := range n {
		wait.Go(func() { <-gate; fn(i) })
	}
	close(gate)
	wait.Wait()
}
