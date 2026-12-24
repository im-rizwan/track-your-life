package app_test

import (
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muhasabah/server/internal/accounts"
	"muhasabah/server/internal/platform"
)

// Limits, logs, and the server as a whole.

// Odd spellings of an address must not lead anywhere unexpected.
func TestOddSpellings(t *testing.T) {
	w := start(t)
	p := w.person()
	for _, path := range []string{
		"/api/v1/AUTH/login/", "/api/v1/Auth/login", "/api/v1//auth/login", "/api//v1/auth/login", "//api/v1/auth/login", "/api/v1/auth%2Flogin",
		"/api/v1/tracking/../auth/login", "/api/v1/tracking/%2e%2e/auth/login", "/api/v1/tracking/..%2fauth/login", "/api/v1/tracking\\auth", "/API/v1/tracking",
		"/api/v1/users", "/api/v1/users/other", "/api/v1/trackings", "/api/v1/auth/login/", "/api/v1/auth/nothing", "/api/v2/../v1/tracking/x", "/api/v2/records/", "/api/v2//records",
		"/debug/pprof/", "/debug/vars", "/admin", "/api/v2/admin", "/metrics", "/.env",
	} {
		for _, method := range []string{"GET", "POST"} {
			if status := rawRequest(t, w.url, method, path, "Bearer "+p.access); status != 404 && status != 400 {
				t.Errorf("%s %s: %d", method, path, status)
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

// Versions of the app from before entries were locked are told to update, and what they send is dropped.
func TestOldAppsAreTooOld(t *testing.T) {
	w := start(t)
	p := w.person()
	for _, path := range []string{"/tracking/prayers", "/tracking", "/customization/habits/1", "/routine/items", "/users/profile", "/users/onboarding", "/prayer-times", "/reference/surahs"} {
		p.send("GET", "/api/v1"+path, nil).is(410, "APP_TOO_OLD")
		for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
			if p.send(method, "/api/v1"+path, object{"notes": "felt ashamed 47110815"}).is(503, "APP_TOO_OLD").header.Get("Retry-After") == "" {
				t.Fatal("no Retry-After")
			}
		}
	}
	found := secrets{"entry": []byte("47110815")}
	for table, text := range w.everything() {
		found.lookIn(t, "table "+table, text)
	}
	found.lookIn(t, "the log", w.logs.text())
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

// Neon puts the database to sleep after five quiet minutes, and forgets every UNLOGGED table then. No limit may begin again
// because of that: somebody would only have to wait those five minutes.
func TestLimitsOutliveASleep(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.EmailsPerMonth = 10000 })
	sleep := func() {
		w.stop()
		// What Neon does.
		w.sql(`DO $$ DECLARE x regclass; BEGIN
			FOR x IN SELECT oid FROM pg_class WHERE relkind = 'r' AND relpersistence = 'u' LOOP EXECUTE 'TRUNCATE ' || x; END LOOP; END $$`)
		// And a real one, with nothing put in order before, if there is a command for it. No other test may run meanwhile.
		if command := os.Getenv("TEST_CRASH_DATABASE"); command != "" {
			if out, err := exec.Command("sh", "-c", command).CombinedOutput(); err != nil {
				t.Fatal(err, string(out))
			}
			w.db.Reset()
		}
		same := w.cfg
		w.run(func(c *platform.Config) { *c = same })
	}
	awayFromTheQuarter()
	const auth, users = "/api/v1/auth/", "/api/v1/users/"
	p := w.person()
	vault, _, _ := w.withVault()
	open := func(path string, body object) func(int) *answer {
		return func(int) *answer { return w.send("POST", auth+path, body, nil) }
	}
	signedIn := func(who *person, method, path string, body object) func(int) *answer {
		return func(int) *answer { return who.send(method, path, body) }
	}
	for _, limit := range []struct {
		name string
		most int
		ask  func(i int) *answer
	}{
		// Wrong passwords, for an address.
		{"PASSWORD_RESET_REQUIRED", 5, open("login", object{"email": p.email, "password": strangers})},
		// Wrong codes, and emails, for an address.
		{"RATE_LIMITED", 10, open("verify-reset-otp", object{"email": p.email, "otp": "000000"})},
		{"RATE_LIMITED", 5, open("forgot-password", object{"email": p.email})},
		// For somebody who is signed in: passwords, codes, and what sends a warning.
		{"RATE_LIMITED", 5, signedIn(p, "PUT", auth+"password", object{"currentPassword": strangers, "newPassword": "Other@12345"})},
		{"RATE_LIMITED", 10, signedIn(p, "POST", auth+"delete-account/confirm", object{"otp": "000000"})},
		{"RATE_LIMITED", 10, signedIn(p, "POST", users+"email/confirm", object{"otp": "000000"})},
		// For a network: sign-ups in 15 minutes, and emails in a day.
		{"RATE_LIMITED", 10, func(i int) *answer {
			return w.send("POST", auth+"register", object{"email": fmt.Sprintf("s%d@example.com", i), "password": goodPassword}, nil)
		}},
	} {
		refused := 0
		for i := range limit.most * 2 {
			if i == 0 {
				w.sql(`DELETE FROM platform.rate_limit`)
			} else if i == limit.most-1 {
				sleep()
			}
			if a := limit.ask(i); a.code() == limit.name {
				refused++
			} else if a.status >= 500 {
				t.Fatal(a.raw)
			}
		}
		if refused != limit.most && !(limit.name == "PASSWORD_RESET_REQUIRED" && refused == limit.most+1) { // the fifth wrong password hears it at once
			t.Errorf("%s: %d of %d were refused, with a sleep in between", limit.ask(0).what, refused, limit.most*2)
		}
	}
	// A day's emails for one network: 15, and signing up above has used them up.
	w.sql(`DELETE FROM platform.rate_limit WHERE window_start <> date_trunc('day', now(), 'UTC')`)
	w.send("POST", auth+"forgot-password", object{"email": "one.more@example.com"}, nil).is(429, "RATE_LIMITED")
	// A day's warnings for one account.
	for i := range 7 {
		if i == 5 {
			sleep()
		}
		a := vault.send("POST", "/api/v2/vault/removal", nil)
		if i == 6 {
			a.is(429, "RATE_LIMITED")
			break
		}
		a.is(202)
		w.sql(`DELETE FROM vault.removal`)
	}
	// Whatever is added later has to stay too.
	if names := one[string](w, `SELECT coalesce(string_agg(oid::regclass::text, ', '), '') FROM pg_class WHERE relpersistence <> 'p' AND relkind IN ('r', 'S')
		AND relnamespace::regnamespace::text IN ('platform', 'accounts', 'mail', 'vault', 'catalogue')`); names != "" {
		t.Error("forgotten in a sleep: ", names)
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
	w := start(t, func(c *platform.Config) { c.PasswordChecks = 1 })
	p, _, k := w.withVault()
	slow := w.person()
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

func TestLogsHoldNothingPrivate(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.TrustedProxies = 1 })
	p, vault, k := w.withVault()
	id, locked := newID(), box(4096)
	where := header{"X-Forwarded-For": "203.0.113.77"}
	p.save(k, change(id, 0, k, locked)).saved()
	p.send("POST", "/api/v2/records/older", object{"id": id}, where).is(200)
	p.send("POST", "/api/v2/transfers/collect", object{"id": id}, where).is(404)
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
	if !strings.Contains(text, "a notice could not be sent") || !strings.Contains(text, "broken") || !strings.Contains(text, "records/older") {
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

func TestHealth(t *testing.T) {
	w := start(t)
	w.send("GET", "/health", nil, nil).is(200)
	w.send("GET", "/api/v1/health/db", nil, nil).is(200)
}

// A browser asks which headers it may send, and leaves out the whole request if one is missing. These
// are the ones that the app sends. tests/app/with_the_app.mjs reads them from the app itself.
func TestWhatABrowserMaySend(t *testing.T) {
	w := start(t)
	a := w.send("OPTIONS", "/api/v2/records", nil, header{"Origin": "https://example.com"}).is(204)
	may := strings.Split(a.header.Get("Access-Control-Allow-Headers"), ",")
	for _, h := range []string{"Content-Type", "Authorization", "Vault-Write-Token", "Vault-Id", "Vault-After", "Vault-Now", "If-None-Match", "Idempotency-Key", "X-Request-ID"} {
		if !slices.Contains(may, h) {
			t.Error("the browser may not send", h)
		}
	}
	if len(may) != 9 {
		t.Error("more than the app needs:", may)
	}
	for _, m := range []string{"GET", "POST", "PUT", "DELETE"} {
		if !strings.Contains(a.header.Get("Access-Control-Allow-Methods"), m) {
			t.Error("the browser may not use", m)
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

// Odd input at the requests for signing in: refused, and never a 500.
func TestOddInput(t *testing.T) {
	w := start(t)
	deep := strings.Repeat(`{"a":`, 5000) + "1" + strings.Repeat("}", 5000)
	for _, path := range []string{"/auth/register", "/auth/login", "/auth/forgot-password", "/auth/refresh"} {
		for body, status := range map[string]int{
			"{": 400, "1": 400, `"x"`: 400, `{} {}`: 400, "": 422, "[]": 422, "null": 400, `{"email":5}`: 422, `{"email":["a@example.com"]}`: 422,
			`{"email":"a\u0000@example.com","password":"x","refreshToken":"x\u0000"}`: 422, deep: 422, `{"EMAIL":"a@example.com"}`: 422,
			`{"email":"` + strings.Repeat("a", 2<<20) + `"}`: 413,
		} {
			if a := w.send("POST", "/api/v1"+path, body, nil); a.status != status {
				t.Errorf("%s %.40s: %d, not %d", path, body, a.status, status)
			}
		}
	}
	// Other letters are fine everywhere.
	w.send("POST", "/api/v1/auth/login", object{"email": "someone@example.com", "password": "كلمة السر 📿"}, nil).is(401, "INVALID_CREDENTIALS")
	if strings.Contains(w.logs.text(), `"status":5`) {
		t.Error("a 500")
	}
}

// The whole way in, as an app goes it: sign up, confirm, refresh, change the password, reset it.
func TestTheWayIn(t *testing.T) {
	w := start(t)
	email := "way_" + short() + "@example.com"
	w.send("POST", "/api/v1/auth/register", object{"email": strings.ToUpper(email), "password": goodPassword}, nil).is(201)
	number := w.send("POST", "/api/v1/auth/login", object{"email": email, "password": goodPassword}, nil).is(401, "EMAIL_NOT_VERIFIED").facts()["signUp"]
	in := w.send("POST", "/api/v1/auth/verify-email", object{"signUp": number, "email": email, "otp": w.mail.to(email)[0].Code}, nil).is(200).data()
	tokens := in["tokens"].(object)
	// Nothing usable is in the database: not a password, not a code, not a token.
	text := strings.Join(slices.Collect(maps.Values(w.everything())), "\n")
	for name, secret := range map[string]string{"password": goodPassword, "code": w.mail.to(email)[0].Code, "refresh token": tokens["refreshToken"].(string), "access token": tokens["accessToken"].(string)} {
		if strings.Contains(text, secret) {
			t.Errorf("the database holds the %s", name)
		}
	}
	bearer := func(token any) header { return header{"Authorization": "Bearer " + token.(string)} }
	next := w.send("POST", "/api/v1/auth/refresh", object{"refreshToken": tokens["refreshToken"]}, nil).is(200).data()
	w.send("POST", "/api/v1/auth/refresh", object{"refreshToken": tokens["refreshToken"]}, nil).is(401) // used up
	w.send("GET", "/api/v1/auth/session", nil, bearer(next["refreshToken"])).is(401)                    // the wrong kind
	w.send("PUT", "/api/v1/auth/password", object{"currentPassword": goodPassword, "newPassword": "Newer@12345"}, bearer(next["accessToken"])).is(200)
	w.send("GET", "/api/v1/auth/session", nil, bearer(tokens["accessToken"])).is(401, "SESSION_REVOKED")
	w.send("POST", "/api/v1/auth/login", object{"email": email, "password": goodPassword}, nil).is(401)
	w.send("POST", "/api/v1/auth/forgot-password", object{"email": email}, nil).is(200)
	w.app.Close()
	w.run()
	list := w.mail.to(email)
	reset := w.send("POST", "/api/v1/auth/verify-reset-otp", object{"email": email, "otp": list[len(list)-1].Code}, nil).is(200).data()["resetToken"]
	w.send("POST", "/api/v1/auth/reset-password", object{"resetToken": reset, "newPassword": "Newest@12345"}, nil).is(200)
	w.send("POST", "/api/v1/auth/reset-password", object{"resetToken": reset, "newPassword": "Newest@12345"}, nil).is(422, "INVALID_RESET_TOKEN")
	w.send("POST", "/api/v1/auth/login", object{"email": email, "password": "Newest@12345"}, nil).is(200)
}

// Two passwords that share their first 72 bytes are two passwords.
func TestLongPasswords(t *testing.T) {
	w := start(t)
	p := w.person()
	long := "Aa1@" + strings.Repeat("x", 68)
	w.sql(`UPDATE accounts.account SET password = $1 WHERE id = $2`, accounts.HashPassword(long), p.id)
	w.send("POST", "/api/v1/auth/login", object{"email": p.email, "password": long + "y"}, nil).is(401)
	w.send("POST", "/api/v1/auth/login", object{"email": p.email, "password": long}, nil).is(200)
}
