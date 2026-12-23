// Package oldserver passes requests for readable entries on to the old Node.js server, for accounts
// that haven't moved yet. It goes away together with that server.
//
// Only a fixed list is passed on, and never anything about signing in.
package oldserver

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"time"

	"muhasabah/server/internal/platform"
)

// passedOn is the whole list. Each part of the address may hold only plain letters, digits, - and _,
// so a doubled slash, "..", a coded letter or other capitals can't reach anything else over there.
var passedOn = regexp.MustCompile(`^/api/v1/(tracking|customization|routine|prayer-times|reference|users/profile|users/onboarding)(/[A-Za-z0-9_-]+)*$`)

// Tokens checks an access token without the database.
type Tokens interface {
	CheckToken(*http.Request) error
	AccountOf(*http.Request) string
}

// Vault says whether an account may still send and read readable entries.
type Vault interface {
	MayPassOn(ctx context.Context, user string, reads bool) error
}

// The old server sleeps when nobody uses it, and takes about a minute to wake up.
const patience = 110 * time.Second

// Routes passes the list on, or, once there is no old server any more, tells old apps to update.
func Routes(web *platform.Web, tokens Tokens, vault Vault) error {
	// Without this, Go would answer the bare address with a redirect.
	web.Handle("/api/v1", func(w http.ResponseWriter, r *http.Request) error {
		platform.NotFoundPage(w, r)
		return nil
	})
	if web.Config.OldServerURL == "" {
		web.Handle("/api/v1/", tooOld)
		return nil
	}
	target, err := url.Parse(web.Config.OldServerURL)
	if err != nil || target.Host == "" {
		return errors.New("OLD_SERVER_URL is not an address")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = patience
	transport.MaxIdleConnsPerHost = 20

	proxy := &httputil.ReverseProxy{
		Transport: transport,
		ErrorLog:  log.New(discard{}, "", 0), // its messages would quote addresses
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(target)
			info := platform.Info(p.In)
			p.Out.Header.Set("X-Forwarded-For", info.Address)
			p.Out.Header.Set("X-Request-ID", info.ID)
			p.Out.Header.Del("Vault-Write-Token") // nothing over there may see it
			p.Out.Header.Del("Vault-Id")
			p.Out.Header.Del("X-Small-Server")
			if web.Config.OldServerSecret != "" {
				p.Out.Header.Set("X-Small-Server", web.Config.OldServerSecret)
			}
		},
		// What this server sets itself comes once, from here.
		ModifyResponse: func(resp *http.Response) error {
			ours := http.Header{}
			platform.SafetyHeaders(ours, true)
			for name := range ours {
				resp.Header.Del(name)
			}
			for _, name := range []string{"X-Request-Id", "Ratelimit-Policy", "Ratelimit-Limit", "Ratelimit-Remaining", "Ratelimit-Reset",
				"Access-Control-Allow-Origin", "Access-Control-Expose-Headers", "Vary"} {
				resp.Header.Del(name)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				platform.WriteProblem(w, platform.NewProblem(413, "PAYLOAD_TOO_LARGE", "Request body is too large"))
				return
			}
			platform.Info(r).Note = "the old server did not answer: " + platform.SafeError(err)
			// 503 and not 4xx: the app keeps the entry and sends it again.
			platform.WriteProblem(w, platform.TryAgain("OLD_SERVER_ASLEEP", "The server is waking up. Please try again in a moment.", 15*time.Second))
		},
	}

	web.Handle("/api/v1/", func(w http.ResponseWriter, r *http.Request) error {
		m := passedOn.FindStringSubmatch(r.URL.EscapedPath())
		if m == nil {
			platform.NotFoundPage(w, r)
			return nil
		}
		platform.Info(r).Pattern = r.Method + " /api/v1/" + m[1] + "/… (passed on)"
		// Everything on the list needs a session. A request without one shouldn't wake a sleeping server.
		if err := tokens.CheckToken(r); err != nil {
			return err
		}
		reads := r.Method == http.MethodGet || r.Method == http.MethodHead
		if err := vault.MayPassOn(r.Context(), tokens.AccountOf(r), reads); err != nil {
			return err
		}
		if r.ContentLength > platform.MaxBody {
			return platform.NewProblem(413, "PAYLOAD_TOO_LARGE", "Request body is too large")
		}
		r.Body = http.MaxBytesReader(w, r.Body, platform.MaxBody)
		// If the phone hangs up, a change that was already sent is still saved, as when it talks to the
		// old server itself.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), patience+20*time.Second)
		defer cancel()
		proxy.ServeHTTP(w, r.WithContext(ctx))
		return nil
	})
	return nil
}

// tooOld answers apps from before the move, for good. A change gets 503, because an old app throws an
// entry away on any 4xx and keeps it on 503, until it is updated.
func tooOld(w http.ResponseWriter, r *http.Request) error {
	if passedOn.FindString(r.URL.EscapedPath()) == "" {
		platform.NotFoundPage(w, r)
		return nil
	}
	const message = "This version of Muhasabah is too old. Please update the app. Your entries are kept on your device until then."
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return platform.NewProblem(http.StatusGone, "APP_TOO_OLD", message)
	}
	return platform.TryAgain("APP_TOO_OLD", message, time.Hour)
}

type discard struct{}

func (discard) Write(b []byte) (int, error) { return len(b), nil }
