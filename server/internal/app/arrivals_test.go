package app_test

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"muhasabah/server/internal/platform"
)

// Signing in to a new device with a QR code. See internal/vault/arrivals.go.

func claim() string { return base64.StdEncoding.EncodeToString(random(32)) }

// scanBox is the phone's public key and a locked account key.
func scanBox() string {
	return base64.StdEncoding.EncodeToString(append(random(32), append([]byte{1}, random(90)...)...))
}

// newcomer is a device that shows a QR code.
type newcomer struct {
	w         *world
	id, claim string
	from      header
}

func (w *world) arrives(from ...header) *newcomer {
	w.t.Helper()
	n := &newcomer{w: w, id: newID(), claim: claim(), from: header{}}
	for _, h := range from {
		for k, v := range h {
			n.from[k] = v
		}
	}
	n.ask("").is(201)
	return n
}

func (n *newcomer) ask(what string) *answer {
	n.w.t.Helper()
	return n.w.send("POST", "/api/v2/arrivals"+what, object{"id": n.id, "claim": n.claim}, n.from)
}
func (n *newcomer) state() any { n.w.t.Helper(); return n.ask("/collect").is(200).data()["state"] }
func (n *newcomer) gone()      { n.w.t.Helper(); n.ask("/collect").is(404, "ARRIVAL_NOT_FOUND") }

func (p *person) scans(n *newcomer) *answer {
	p.w.t.Helper()
	return p.send("POST", "/api/v2/arrivals/look", object{"id": n.id})
}
func (p *person) letsIn(n *newcomer, k key, box string) *answer {
	p.w.t.Helper()
	return p.send("POST", "/api/v2/arrivals/let-in", object{"id": n.id, "box": box}, k.header())
}

const chromeOnWindows = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"

func sessions(w *world, p *person) int {
	return one[int](w, `SELECT count(*) FROM accounts.session WHERE user_id = $1`, p.id)
}

func TestANewDeviceIsLetInByAScan(t *testing.T) {
	w := start(t)
	p, vaultID, k := w.withVault()
	n := w.arrives(header{"User-Agent": chromeOnWindows})
	if n.state() != "waiting" {
		t.Error("nobody has scanned it")
	}
	n.ask("/enter").is(404, "ARRIVAL_NOT_FOUND")
	if d := p.scans(n).is(200).data(); d["device"] != "Chrome on Windows" || d["near"] != true {
		t.Error(d)
	}
	if n.state() != "scanned" {
		t.Error("it was scanned")
	}
	box := scanBox()
	p.letsIn(n, k, box).is(403, "CONFIRM_PASSWORD")
	p.letsIn(n, newKey(1), box).is(403, "WRITE_TOKEN_WRONG")
	p.typesPassword()
	p.letsIn(n, newKey(1), box).is(403, "WRITE_TOKEN_WRONG")
	if n.state() != "scanned" {
		t.Error("nobody let it in")
	}
	p.letsIn(n, k, box).is(200)
	p.letsIn(n, k, scanBox()).is(404) // once
	p.scans(n).is(404)
	d := n.ask("/collect").is(200).data()
	if d["state"] != "ready" || d["box"] != box || d["vaultId"] != vaultID || d["keyNumber"] != 1.0 {
		t.Error(d)
	}
	if got := sessions(w, p); got != 1 {
		t.Errorf("%d sessions before anybody said that it's their account", got)
	}
	first := n.ask("/enter").is(200)
	if n.ask("/enter").is(200).raw != first.raw || sessions(w, p) != 2 {
		t.Error("a lost answer has to be given again, and never as another session")
	}
	in := first.data()
	if in["user"].(object)["email"] != p.email {
		t.Error(in)
	}
	n.ask("/over").is(200)
	n.gone()
	n.ask("/enter").is(404)
	n.ask("/over").is(200)

	// It is an ordinary session, and the password was not typed on it.
	tokens := in["tokens"].(object)
	other := &person{w: w, id: p.id, email: p.email, access: tokens["accessToken"].(string)}
	other.send("GET", "/api/v2/vault", nil).is(200)
	other.send("POST", "/api/v2/transfers", object{"id": newID(), "box": wrap()}, k.header()).is(403, "CONFIRM_PASSWORD")
	if !strings.Contains(p.send("GET", "/api/v1/auth/sessions", nil).is(200).raw, `"deviceName":"Chrome on Windows"`) {
		t.Error("it isn't in the list of devices")
	}
	w.send("POST", "/api/v1/auth/refresh", object{"refreshToken": tokens["refreshToken"]}, nil).is(200)
}

// A picture of the QR code gives the id, and never the claim.
func TestAPictureOfTheCodeGetsNothing(t *testing.T) {
	w := start(t)
	p, _, k := w.withVault()
	thief, _, thiefKey := w.withVault()
	n := w.arrives()
	picture := &newcomer{w: w, id: n.id, claim: claim()}
	picture.ask("").is(409, "ARRIVAL_EXISTS") // their own claim under the same id
	p.scans(n).is(200)
	thief.typesPassword()
	thief.scans(n).is(404, "ARRIVAL_NOT_FOUND")
	thief.letsIn(n, thiefKey, scanBox()).is(404)
	p.typesPassword()
	p.letsIn(n, k, scanBox()).is(200)
	for _, what := range []string{"/collect", "/enter"} {
		picture.ask(what).is(404, "ARRIVAL_NOT_FOUND")
	}
	picture.ask("/over").is(200)
	n.ask("/enter").is(200)
	if sessions(w, thief) != 1 {
		t.Error("somebody else got a session")
	}
	// The phone's no ends it. Only that phone's account can say it, and only before a yes.
	n = w.arrives()
	turnsAway := func(who *person) { who.send("POST", "/api/v2/arrivals/turn-away", object{"id": n.id}).is(200) }
	turnsAway(thief)
	p.scans(n).is(200)
	turnsAway(thief)
	if n.state() != "scanned" {
		t.Error("somebody else ended it")
	}
	turnsAway(p)
	n.gone()
	n = w.arrives()
	p.scans(n).is(200)
	p.letsIn(n, k, scanBox()).is(200)
	turnsAway(p)
	if n.state() != "ready" {
		t.Error("a no after the yes")
	}
	// Nobody may let a device in that they haven't looked at.
	unseen := w.arrives()
	thief.letsIn(unseen, thiefKey, scanBox()).is(404)
	// And the claim alone gives nothing under another id.
	(&newcomer{w: w, id: unseen.id, claim: n.claim}).ask("/collect").is(404)
}

// The phone says whether the screen is near. A stranger can't make theirs look near, and can't choose the words.
func TestWhoIsAskingToComeIn(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.TrustedProxies = 1 })
	p, _, _ := w.withVault()
	at := func(address string) header { return header{"X-Forwarded-For": address} }
	for _, c := range []struct {
		screen, phone string
		near          bool
	}{
		{"203.0.113.7", "203.0.113.7", true},
		{"203.0.113.7", "203.0.113.8", false},
		{"203.0.113.8, 198.51.100.9", "203.0.113.8", false}, // the left one is made up
		{"2001:db8:1:2::5", "2001:db8:1:ff::9", true},
		{"2001:db8:1:2::5", "2001:db8:1:102::9", false},
		{"2001:db8:1:2::5", "203.0.113.8", false},
	} {
		n := w.arrives(at(c.screen))
		if d := p.send("POST", "/api/v2/arrivals/look", object{"id": n.id}, at(c.phone)).is(200).data(); d["near"] != c.near {
			t.Errorf("%s and %s: %v", c.screen, c.phone, d)
		}
	}
	for agent, want := range map[string]string{
		"Muhasabah/1.2.0 (Your own phone, all is well; iOS 18)": "Unknown device",
		"Muhasabah/1.2.0 (iPhone; iOS 18)":                      "iPhone or iPad",
		"Muhasabah/1.2.0 (Android phone; Android 14)":           "Android phone or tablet",
		"Muhasabah/1.2.0 (Your own phone; checked)":             "Unknown device",
		"Your own phone": "Unknown device",
		"":               "Unknown device",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15": "Safari on macOS",
	} {
		n := w.arrives(header{"User-Agent": agent})
		if d := p.scans(n).is(200).data(); d["device"] != want {
			t.Errorf("%q: %v", agent, d["device"])
		}
	}
	// What another website can send from the person's browser without asking first.
	for _, kind := range []string{"text/plain", "application/x-www-form-urlencoded", "multipart/form-data", "text/plain; application/json", ""} {
		w.send("POST", "/api/v2/arrivals", object{"id": newID(), "claim": claim()}, header{"Content-Type": kind}).is(415, "NOT_JSON")
	}
	asked := w.send("OPTIONS", "/api/v2/arrivals", nil, header{"Origin": "https://stranger.example", "Access-Control-Request-Method": "POST"})
	if asked.header.Get("Access-Control-Allow-Origin") == "https://stranger.example" {
		t.Error("any website may begin one")
	}
}

// Whoever signs their other devices out means also the one that is just coming in.
func TestSigningOutStopsWhoIsComingIn(t *testing.T) {
	w := start(t)
	for name, act := range map[string]func(p *person, k key){
		"everywhere":     func(p *person, _ key) { p.send("POST", "/api/v1/auth/logout-all", nil).is(200) },
		"only the phone": func(p *person, _ key) { p.send("DELETE", "/api/v1/auth/sessions/"+p.mine, nil).is(200) },
		"a new password": func(p *person, _ key) {
			p.send("PUT", "/api/v1/auth/password", object{"currentPassword": goodPassword, "newPassword": "Newer@12345"}).is(200)
		},
		"a new key with signing out": func(p *person, k key) {
			body := nextBody(newID(), newKey(2), wrap())
			body["signOutOthers"] = true
			p.send("POST", "/api/v2/next", body, k.header()).is(200)
		},
	} {
		p, _, k := w.withVault()
		p.typesPassword()
		n := w.arrives()
		p.scans(n).is(200)
		p.letsIn(n, k, scanBox()).is(200)
		act(p, k)
		if a := n.ask("/enter"); a.status != 404 {
			t.Errorf("%s: it came in all the same: %d", name, a.status)
		}
	}
	// A new key without signing out: what waits was locked with the key before.
	p, _, k := w.withVault()
	p.typesPassword()
	n := w.arrives()
	p.scans(n).is(200)
	p.letsIn(n, k, scanBox()).is(200)
	_, taken := p.changeKey(k, newKey(2), wrap(), nil)
	taken.is(200)
	n.gone()
}

// The same at the same moment: afterwards the new device has no session, or it went with the others.
func TestSigningOutWhileSomebodyComesIn(t *testing.T) {
	w := start(t)
	for round := range 40 {
		p, _, k := w.withVault()
		p.typesPassword()
		n := w.arrives()
		p.scans(n).is(200)
		p.letsIn(n, k, scanBox()).is(200)
		body := nextBody(newID(), newKey(2), wrap())
		body["signOutOthers"] = true
		var both sync.WaitGroup
		both.Go(func() { n.ask("/enter") })
		both.Go(func() {
			if round%2 == 0 {
				p.send("POST", "/api/v1/auth/logout-all", nil).is(200)
			} else {
				p.send("POST", "/api/v2/next", body, k.header()).is(200)
			}
		})
		both.Wait()
		if got, want := sessions(w, p), round%2; got != want {
			t.Fatalf("round %d: %d sessions are left, not %d", round, got, want)
		}
	}
}

// Many requests at once: one device, one account, one session.
func TestAnArrivalCountsOnce(t *testing.T) {
	w := start(t)
	a, _, aKey := w.withVault()
	b, _, bKey := w.withVault()
	a.typesPassword()
	b.typesPassword()
	for range 10 {
		n := w.arrives()
		before := sessions(w, a) + sessions(w, b)
		var all sync.WaitGroup
		for range 6 {
			for _, one := range []struct {
				p *person
				k key
			}{{a, aKey}, {b, bKey}} {
				all.Go(func() {
					if one.p.scans(n).status == 200 {
						one.p.letsIn(n, one.k, scanBox())
					}
				})
			}
			all.Go(func() { n.ask("/enter") })
		}
		all.Wait()
		n.ask("/enter").is(200)
		if got := sessions(w, a) + sessions(w, b) - before; got != 1 {
			t.Fatalf("%d sessions from one QR code", got)
		}
	}
}

// Anybody may begin one, so nobody can fill the memory, and a full network frees itself.
func TestTooManyArrivals(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.TrustedProxies = 1 })
	from := func(n int) header { return header{"X-Forwarded-For": fmt.Sprintf("198.51.100.%d", n)} }
	for range 40 {
		w.arrives(from(1))
	}
	last := object{"id": newID(), "claim": claim()}
	if a := w.send("POST", "/api/v2/arrivals", last, from(1)).is(429, "RATE_LIMITED"); a.header.Get("Retry-After") != "120" {
		t.Error(a.header)
	}
	w.arrives(from(2))
	for _, bad := range []any{object{}, object{"id": newID()}, object{"claim": claim()}, object{"id": "x", "claim": claim()},
		object{"id": newID(), "claim": "x"}, object{"id": newID(), "claim": wrap()}, "", "{", object{"id": 5, "claim": claim()}} {
		for _, what := range []string{"", "/collect", "/enter", "/over"} {
			if a := w.send("POST", "/api/v2/arrivals"+what, bad, from(3)); a.status != 422 && a.status != http.StatusBadRequest {
				t.Error(what, a.status, a.raw)
			}
		}
	}
	p, _, k := w.withVault()
	p.typesPassword()
	n := w.arrives(from(3))
	p.scans(n).is(200)
	for _, bad := range []string{"", "x", wrap(), base64.StdEncoding.EncodeToString(random(92)), base64.StdEncoding.EncodeToString(random(401)),
		base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a readable key ", 10)))} {
		p.letsIn(n, k, bad).is(422)
	}
	p.letsIn(n, k, scanBox()).is(200)
}

// With WEB_SIGN_UP=off a browser makes no accounts. Whoever has one signs in there as before, the app signs up as before,
// and the answer to a browser is the same for an address with an account and one without.
func TestTheWebsiteMakesNoAccounts(t *testing.T) {
	w := start(t, func(c *platform.Config) { c.WebSignUp = false; c.CORSOrigin = "https://web.example" })
	browser := header{"Origin": "https://web.example", "User-Agent": chromeOnWindows}
	known, unknown := w.person().email, "nobody_"+short()+"@example.com"
	said := map[string]bool{}
	for _, email := range []string{known, unknown} {
		for path, body := range map[string]object{
			"register":            {"email": email, "password": goodPassword},
			"verify-email":        {"email": email, "otp": "123456", "signUp": "x"},
			"resend-verification": {"email": email, "signUp": "x"},
		} {
			for _, h := range []header{browser, {"Origin": "null"}, {"Sec-Fetch-Mode": "cors"}} {
				a := w.send("POST", "/api/v1/auth/"+path, body, h).is(403, "SIGN_UP_ON_PHONE")
				said[a.raw] = true
			}
		}
	}
	if len(said) != 1 || len(w.mail.to(known))+len(w.mail.to(unknown)) != 0 {
		t.Error("a browser hears more than that, or somebody got an email", said)
	}
	for _, path := range []string{"login", "forgot-password"} {
		w.send("POST", "/api/v1/auth/"+path, object{"email": known, "password": goodPassword}, browser).is(200)
	}
	app := header{"User-Agent": "Muhasabah/1.2.0 (iPhone; iOS 18)"}
	d := w.send("POST", "/api/v1/auth/register", object{"email": unknown, "password": goodPassword}, app).is(201).data()
	code := w.mail.to(unknown)[0].Code
	w.send("POST", "/api/v1/auth/verify-email", object{"email": unknown, "otp": code, "signUp": d["signUp"]}, browser).is(403, "SIGN_UP_ON_PHONE")
	w.send("POST", "/api/v1/auth/verify-email", object{"email": unknown, "otp": code, "signUp": d["signUp"]}, app).is(200)
	w.send("POST", "/api/v1/auth/login", object{"email": unknown, "password": goodPassword}, browser).is(200)
}
