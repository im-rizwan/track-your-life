package app_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muhasabah/server/internal/platform"
)

// Passing on, limits, logs, and the server as a whole.

type oldRequest struct {
	method, path string
	header       http.Header
	body         string
}

// oldServer stands in for the Node.js server and remembers what reached it.
func oldServer(t *testing.T, answer http.HandlerFunc) (string, func() []oldRequest) {
	var mu sync.Mutex
	var seen []oldRequest
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, oldRequest{r.Method, r.RequestURI, r.Header.Clone(), string(body)})
		mu.Unlock()
		if answer != nil {
			answer(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Idempotent-Replayed", "true")
		w.Header().Set("RateLimit-Limit", "1")
		w.WriteHeader(201)
		io.WriteString(w, `{"success":true,"data":{"from":"old"}}`)
	}))
	t.Cleanup(s.Close)
	return s.URL, func() []oldRequest {
		mu.Lock()
		defer mu.Unlock()
		list := seen
		seen = nil
		return list
	}
}

func TestPassingOn(t *testing.T) {
	url, seen := oldServer(t, nil)
	w := start(t, func(c *platform.Config) { c.OldServerURL, c.OldServerSecret, c.TrustedProxies = url, "between-us", 1 })
	p := w.person()

	a := p.send("POST", "/api/v1/tracking/prayers?date=2026-12-23&x=a%20b", object{"name": "fajr"}, header{
		"Idempotency-Key": "k1", "X-Forwarded-For": "6.6.6.6, 203.0.113.9", "Vault-Write-Token": "secret", "Vault-Id": "secret", "X-Small-Server": "made up"}).is(201)
	if a.data()["from"] != "old" || a.header.Get("Idempotent-Replayed") != "true" || a.header.Get("X-Request-ID") == "" {
		t.Fatal(a.raw, a.header)
	}
	if len(a.header.Values("RateLimit-Limit")) != 1 || a.header.Get("RateLimit-Limit") == "1" {
		t.Fatal("the old server's limit was shown")
	}
	got := seen()
	if len(got) != 1 {
		t.Fatal(len(got), "requests")
	}
	r := got[0]
	if r.method != "POST" || r.path != "/api/v1/tracking/prayers?date=2026-12-23&x=a%20b" || r.body != `{"name":"fajr"}` ||
		r.header.Get("Authorization") != "Bearer "+p.access || r.header.Get("Idempotency-Key") != "k1" {
		t.Fatal(r)
	}
	// A made-up address in front is dropped, and the key stays here.
	if f := r.header.Values("X-Forwarded-For"); len(f) != 1 || f[0] != "203.0.113.9" {
		t.Fatal(f)
	}
	if r.header.Get("Vault-Write-Token")+r.header.Get("Vault-Id") != "" || r.header.Get("X-Small-Server") != "between-us" {
		t.Fatal("wrong headers", r.header)
	}

	// Without a session nothing is passed on, so strangers can't keep the old server awake.
	w.send("GET", "/api/v1/tracking/prayers", nil, nil).is(401)
	w.send("GET", "/api/v1/tracking/prayers", nil, header{"Authorization": "Bearer x"}).is(401)
	if n := len(seen()); n != 0 {
		t.Fatal(n, "strangers got through")
	}
}

// Odd spellings of an address must never reach the old server's own sign-in.
func TestOddSpellings(t *testing.T) {
	url, seen := oldServer(t, nil)
	w := start(t, func(c *platform.Config) { c.OldServerURL = url })
	p := w.person()
	for _, path := range []string{
		"/api/v1/AUTH/login/", "/api/v1/Auth/login", "/api/v1//auth/login", "/api//v1/auth/login", "//api/v1/auth/login",
		"/api/v1/%61uth/login", "/api/v1/auth%2Flogin", "/api/v1/tracking/../auth/login", "/api/v1/tracking/%2e%2e/auth/login",
		"/api/v1/tracking/..%2fauth/login", "/api/v1/tracking//x", "/api/v1/tracking/", "/api/v1/tracking;x/y", "/api/v1/Tracking/prayers",
		"/api/v1/tracking%00", "/api/v1/tracking\\auth", "/API/v1/tracking", "/api/v1/users/email/request/", "/api/v1/users", "/api/v1/users/other",
		"/api/v1/trackings", "/api/v1/tracking/a.b", "/api/v1/auth/login/", "/api/v1/auth/nothing", "/api/v2/../v1/tracking/x",
	} {
		for _, method := range []string{"GET", "POST"} {
			status := rawRequest(t, w.url, method, path, "Bearer "+p.access)
			// "%61uth" is a correct way to write "auth", so this server answers that one itself.
			if status < 300 || status >= 500 {
				t.Errorf("%s %s: %d", method, path, status)
			}
			if list := seen(); len(list) != 0 {
				t.Errorf("%s %s reached the old server as %s", method, path, list[0].path)
			}
		}
	}
}

// rawRequest sends an address exactly as written. Go's own client would tidy it up.
func rawRequest(t *testing.T, url, method, path, token string) int {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(url, "http://"))
	must(t, err)
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	io.WriteString(conn, method+" "+path+" HTTP/1.1\r\nHost: x\r\nConnection: close\r\nContent-Length: 0\r\nAuthorization: "+token+"\r\n\r\n")
	raw, err := io.ReadAll(conn)
	must(t, err)
	if len(raw) < 12 {
		t.Fatalf("%s: no answer", path)
	}
	n := 0
	for _, c := range raw[9:12] {
		n = n*10 + int(c-'0')
	}
	return n
}

func TestOldServerAsleepOrGone(t *testing.T) {
	url, _ := oldServer(t, nil)
	w := start(t, func(c *platform.Config) { c.OldServerURL = "http://127.0.0.1:1" })
	p := w.person()
	a := p.send("POST", "/api/v1/tracking/prayers", object{}).is(503, "OLD_SERVER_ASLEEP")
	if a.header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	_ = url
	w.run()                                                                     // there is no old server any more
	p.send("POST", "/api/v1/tracking/prayers", object{}).is(503, "APP_TOO_OLD") // an old app keeps its entry
	p.send("DELETE", "/api/v1/customization/habits/1", nil).is(503, "APP_TOO_OLD")
	p.send("GET", "/api/v1/tracking/summary", nil).is(410, "APP_TOO_OLD")
	p.send("GET", "/api/v1/something", nil).is(404)
}

func TestStrictLimits(t *testing.T) {
	w := start(t)
	p := w.person()
	awayFromTheQuarter()
	// Five wrong passwords, spread over the requests that check one.
	for range 3 {
		p.send("POST", "/api/v1/auth/delete-account/initiate", object{"password": "Wrong@12345"}).is(403, "INVALID_PASSWORD")
	}
	for range 2 {
		p.send("PUT", "/api/v1/auth/password", object{"currentPassword": "Wrong@12345", "newPassword": "Other@12345"}).is(403)
	}
	p.send("POST", "/api/v1/auth/delete-account/initiate", object{"password": goodPassword}).is(429, "RATE_LIMITED")

	// Ten codes for one email, whatever address they come from, and also after a restart.
	other := w.person()
	guess := object{"email": other.email, "otp": "000000"}
	for range 9 {
		w.send("POST", "/api/v1/auth/verify-reset-otp", guess, nil).is(422)
	}
	w.run()
	w.send("POST", "/api/v1/auth/verify-reset-otp", guess, nil).is(422)
	w.send("POST", "/api/v1/auth/verify-reset-otp", guess, nil).is(429, "RATE_LIMITED")

	// Guesses sent at the same moment don't slip through together.
	third := w.person()
	var tried atomic.Int32
	together(40, func(int) {
		if w.send("POST", "/api/v1/auth/verify-reset-otp", object{"email": third.email, "otp": "000000"}, nil).status == 422 {
			tried.Add(1)
		}
	})
	if tried.Load() != 10 {
		t.Fatal(tried.Load(), "guesses got through")
	}
}

// awayFromTheQuarter waits if a new 15-minute window is about to begin in the middle of a test.
func awayFromTheQuarter() {
	now := time.Now()
	if left := now.Truncate(15 * time.Minute).Add(15 * time.Minute).Sub(now); left < 10*time.Second {
		time.Sleep(left + time.Second)
	}
}

// Fifty people signing in at once must not slow down saving: the slow password check has a queue of its own.
func TestSignInUnderPressure(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	slow := w.person()
	w.sql(`UPDATE "User" SET password = $1 WHERE id = $2`, slowHash, slow.id)
	stop := make(chan struct{})
	var signIns sync.WaitGroup
	for range 50 {
		signIns.Go(func() {
			select {
			case <-stop:
			default:
				if a := w.send("POST", "/api/v1/auth/login", object{"email": slow.email, "password": goodPassword}, nil); a.status != 200 && a.status != 503 {
					t.Errorf("%d %s", a.status, a.raw)
				}
			}
		})
	}
	time.Sleep(200 * time.Millisecond)
	worst := time.Duration(0)
	for range 20 {
		at := time.Now()
		p.save(k, change(newID(), 0, k, box(4096))).saved()
		worst = max(worst, time.Since(at))
	}
	close(stop)
	signIns.Wait()
	if worst > time.Second {
		t.Fatal("saving took", worst)
	}
	t.Log("slowest save", worst)
}

// goodPassword as the live server stores it, with cost 12.
var slowHash = func() string {
	return hashWithCost(goodPassword, 12)
}()

func TestLogsHoldNothingPrivate(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.TrustedProxies = 1 })
	p, vault, k := w.withVault()
	id, locked := newID(), box(4096)
	where := header{"X-Forwarded-For": "203.0.113.77"}
	p.save(k, change(id, 0, k, locked)).saved()
	p.send("GET", "/api/v2/records/"+id+"/older", nil, where).is(200)
	p.send("GET", "/api/v2/transfers/"+id, nil, where).is(404)
	p.send("GET", "/api/v1/auth/sessions/"+p.mine, nil, where).is(404)
	w.send("GET", "/api/v2/vault/removal", nil, byKeyHeader(vault, newKey(1))).is(403)
	w.send("POST", "/api/v1/auth/login", object{"email": p.email, "password": "Wrong@12345"}, where).is(401)
	w.mail.breakIt(true)
	p.send("POST", "/api/v1/auth/delete-account/initiate", object{"password": goodPassword}, where)
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.sendMail()
	w.mail.breakIt(false)
	code := p.askToDelete()
	// A database that fails in the middle.
	w.sql(`ALTER TABLE vault.record ADD CONSTRAINT broken CHECK (revision < 2)`)
	p.save(k, change(newID(), 0, k, locked)).is(500)
	w.runJobs()

	text := w.logs.text()
	if !strings.Contains(text, "a notice could not be sent") || !strings.Contains(text, "broken") || !strings.Contains(text, "{id}/older") {
		t.Fatal("the problems weren't logged: ", text)
	}
	for name, private := range map[string]string{"email": p.email, "account": p.id, "vault": vault, "record": id, "box": locked[:40], "key": k.token,
		"session": p.mine, "access token": p.access[:30], "code": `"` + code, "address": "203.0.113.77", "password": "12345"} {
		if strings.Contains(text, private) {
			t.Errorf("the log holds the %s", name)
		}
	}
	if strings.Contains(text, code) {
		t.Error("the log holds a code")
	}
}

// The made-up values that the app's encryption is tested with must fit through this server.
func TestTheAgreedFormat(t *testing.T) {
	raw, err := os.ReadFile("testdata/format-test-values.json")
	must(t, err)
	var f struct {
		VaultID string `json:"vaultId"`
		Keys    []struct {
			KeyNumber                  int
			WriteToken, WriteTokenHash string
		} `json:"keys"`
		RecordIDs []struct{ ID string } `json:"recordIds"`
	}
	must(t, json.Unmarshal(raw, &f))
	w := start(t)
	p := w.person()
	for i, x := range f.Keys {
		token, _ := base64.StdEncoding.DecodeString(x.WriteToken)
		if sum := sha256.Sum256(token); base64.StdEncoding.EncodeToString(sum[:]) != x.WriteTokenHash {
			t.Fatal("the server's hash of the write token isn't the format's")
		}
		k := key{x.KeyNumber, x.WriteToken}
		body, with := setup(f.VaultID, k), k
		if i > 0 {
			body["replaces"], body["previousWrap"] = i, wrap()
			with = key{f.Keys[i-1].KeyNumber, f.Keys[i-1].WriteToken}
		}
		if a := p.send("PUT", "/api/v2/vault", body, with.header()); a.status != 200 && a.status != 201 {
			t.Fatal(a.raw)
		}
		changes := []object{}
		for _, r := range f.RecordIDs {
			changes = append(changes, change(r.ID, i*len(f.RecordIDs), k, box(4096)))
		}
		for n, r := range p.save(k, changes...).results() {
			if i == 0 && r["status"] != "saved" {
				t.Fatal(n, r)
			}
		}
	}
	// Every box in the file has a size the server takes.
	var all any
	must(t, json.Unmarshal(raw, &all))
	boxes := 0
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for name, y := range x {
				if s, ok := y.(string); ok && name == "box" && len(s) > 5000 {
					b, err := base64.StdEncoding.DecodeString(s)
					if err != nil || (len(b) != 4096 && len(b) != 16384 && len(b) != 65536) {
						t.Error("a box of", len(b))
					}
					boxes++
				}
				walk(y)
			}
		case []any:
			for _, y := range x {
				walk(y)
			}
		}
	}
	walk(all)
	t.Log(boxes, "boxes in the file")
}

func TestHealth(t *testing.T) {
	w := start(t)
	w.send("GET", "/health", nil, nil).is(200)
	w.send("GET", "/api/v1/health/db", nil, nil).is(200)
	a := w.send("OPTIONS", "/api/v2/records", nil, header{"Origin": "https://example.com"}).is(204)
	for _, h := range []string{"Vault-Write-Token", "Vault-Id", "If-None-Match"} {
		if !strings.Contains(a.header.Get("Access-Control-Allow-Headers"), h) {
			t.Error("the browser may not send", h)
		}
	}
}

// A restart with work half done: notices leave and due jobs run by themselves.
func TestStartingWithWorkWaiting(t *testing.T) {
	w := start(t)
	p, _, _ := w.withVault()
	p.send("POST", "/api/v2/vault/removal", nil).is(202)
	w.run()
	w.app.Start()
	for range 200 {
		if len(w.mail.to(p.email)) == 1 && one[int](w, `SELECT count(*) FROM platform.job_run WHERE last_error IS NULL`) >= 4 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("nothing happened: " + w.logs.text())
}
