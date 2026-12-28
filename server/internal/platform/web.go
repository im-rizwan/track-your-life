package platform

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"path"
	"regexp"
	"runtime/debug"
	"strings"
	"time"
)

// Web is the outside of the server: what happens to every request before a part sees it.
type Web struct {
	Config   Config
	Log      *slog.Logger
	General  *GeneralLimiter
	Mux      *http.ServeMux
	Patterns []string // everything added, for a test
}

type requestKey struct{}

// Request is what the outer layer knows about a request.
type Request struct {
	ID      string
	Address string // the person's internet address. Never logged
	Pattern string // which kind of request it was, for the log
	Note    string // why it failed, already safe for the log
}

// Info gives the outer layer's notes on a request.
func Info(r *http.Request) *Request {
	if info, ok := r.Context().Value(requestKey{}).(*Request); ok {
		return info
	}
	return &Request{}
}

// Handle adds one kind of request, such as "GET /api/v2/vault".
func (s *Web) Handle(pattern string, h Handler) {
	s.Patterns = append(s.Patterns, pattern)
	s.Mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		info := Info(r)
		info.Pattern = pattern
		if err := h(w, r); err != nil {
			if WriteProblem(w, err) == 500 {
				info.Note = SafeError(err)
			}
		}
	})
}

var plainRequestID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// ServeHTTP is the order of things: request number, safety headers, CORS, general limit, the parts.
func (s *Web) ServeHTTP(out http.ResponseWriter, r *http.Request) {
	start := time.Now()
	w := &recorder{ResponseWriter: out}
	info := &Request{ID: r.Header.Get("X-Request-ID"), Address: clientAddress(r, s.Config.TrustedProxies), Pattern: "none"}
	if !plainRequestID.MatchString(info.ID) {
		info.ID = NewUUID()
	}
	r = r.WithContext(context.WithValue(r.Context(), requestKey{}, info))
	w.Header().Set("X-Request-ID", info.ID)

	defer func() {
		if problem := recover(); problem != nil {
			if problem == http.ErrAbortHandler { // the connection broke while passing an answer on
				panic(problem)
			}
			s.Log.Error("crash", "request", info.logID(), "pattern", info.Pattern, "where", string(debug.Stack()))
			if w.status == 0 {
				WriteProblem(w, NewProblem(500, "INTERNAL_SERVER_ERROR", "An unexpected error occurred. Please try again later."))
			}
		}
		s.logRequest(r, info, w.status, time.Since(start))
	}()

	SafetyHeaders(w.Header(), s.Config.Live())
	if s.cors(w, r) {
		return
	}
	health := strings.HasPrefix(r.URL.Path, "/api/v1/health")
	if strings.HasPrefix(r.URL.Path, "/api/") && !health {
		if err := s.General.Take(w.Header(), r, limitAddress(info.Address)); err != nil {
			WriteProblem(w, err)
			return
		}
	}
	// Go would answer a doubled slash with a redirect. An address that isn't written plainly isn't ours.
	if path.Clean(r.URL.Path) != r.URL.Path && r.URL.Path != "/" {
		NotFoundPage(w, r)
		return
	}
	s.Mux.ServeHTTP(w, r)
}

// logID is the request's number for the log. An app may choose the number, and then only a real UUID is
// written down, because anything else could be text that doesn't belong in a log.
func (r *Request) logID() string {
	if uuidShape.MatchString(r.ID) {
		return r.ID
	}
	return "chosen by the app"
}

var uuidShape = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

func (s *Web) logRequest(r *http.Request, info *Request, status int, took time.Duration) {
	if info.Pattern == "GET /health" || info.Pattern == "GET /api/v1/health" {
		return
	}
	level := slog.LevelInfo
	switch {
	case status >= 500:
		level = slog.LevelError
	case status >= 400:
		level = slog.LevelWarn
	}
	args := []any{"request", info.logID(), "pattern", info.Pattern, "status", status, "ms", took.Milliseconds(), "proxies", proxiesSeen(r)}
	if info.Note != "" {
		args = append(args, "why", info.Note)
	}
	s.Log.Log(r.Context(), level, "request", args...)
}

// NotFoundPage answers an address that doesn't exist.
func NotFoundPage(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, NotFound("", "Route "+r.URL.Path+" not found"))
}

// SafetyHeaders tell browsers to be strict with what this server sends.
func SafetyHeaders(h http.Header, live bool) {
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Origin-Agent-Cluster", "?1")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains; preload")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-DNS-Prefetch-Control", "off")
	h.Set("X-Download-Options", "noopen")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Permitted-Cross-Domain-Policies", "none")
	h.Set("X-XSS-Protection", "0")
	if live {
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	}
}

// cors lets the web app call the server from its own address. It reports whether the request was
// only the browser asking for permission.
func (s *Web) cors(w http.ResponseWriter, r *http.Request) bool {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", s.Config.CORSOrigin)
	if s.Config.CORSOrigin != "*" {
		h.Add("Vary", "Origin")
	}
	h.Set("Access-Control-Expose-Headers", "Idempotent-Replayed,X-Request-ID,RateLimit-Policy,RateLimit-Limit,RateLimit-Remaining,RateLimit-Reset,Retry-After,ETag")
	if r.Method != http.MethodOptions {
		return false
	}
	Info(r).Pattern = "OPTIONS"
	h.Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
	// A browser asks here first and sends no other header. tests/app/with_the_app.mjs compares this with the app.
	h.Set("Access-Control-Allow-Headers", "Content-Type,Authorization,Idempotency-Key,X-Request-ID,Vault-Write-Token,Vault-Id,Vault-After,Vault-Now,If-None-Match")
	h.Set("Access-Control-Max-Age", "86400")
	w.WriteHeader(http.StatusNoContent)
	return true
}

// proxiesSeen counts the addresses that were added on the way here. It goes in the log, without the
// addresses, so that TRUSTED_PROXIES can be set to what is true at the hosting company (README.md).
func proxiesSeen(r *http.Request) int {
	n := 0
	for _, line := range r.Header.Values("X-Forwarded-For") {
		n += strings.Count(line, ",") + 1
	}
	return n
}

// clientAddress finds the person's internet address behind the proxies we know. Each proxy adds the
// address it saw at the end of X-Forwarded-For, so anything further left may be made up.
func clientAddress(r *http.Request, proxies int) string {
	if proxies > 0 {
		list := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		if n := len(list) - proxies; n >= 0 {
			if a := strings.TrimSpace(list[n]); a != "" {
				return a
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limitAddress is what an address is counted under. One home gets a whole range of IPv6 addresses,
// so those are counted together.
func limitAddress(address string) string {
	a, err := netip.ParseAddr(address)
	if err != nil {
		return Cut(address, 64)
	}
	a = a.Unmap()
	if a.Is4() {
		return a.String()
	}
	block, _ := a.WithZone("").Prefix(56)
	return block.String()
}

// AddressKey is the address a request is counted under.
func AddressKey(r *http.Request) string { return limitAddress(Info(r).Address) }

// RangesAround gives the larger ranges that an AddressKey lies in: what one customer of an internet or hosting company may
// have, and what the whole company may have. An IPv4 address has only the first.
func RangesAround(key string) (customer, company string) {
	if p, err := netip.ParsePrefix(key); err == nil { // only IPv6 is written as a range there
		wide, _ := p.Addr().Prefix(48)
		wider, _ := p.Addr().Prefix(32)
		return wide.String(), wider.String()
	}
	if a, err := netip.ParseAddr(key); err == nil && a.Is4() {
		wide, _ := a.Prefix(24)
		return wide.String(), ""
	}
	return "", ""
}

// Who is the person behind a request, as Accounts tells the other parts.
type Who struct {
	UserID, Email, Session string
	KnowsPassword          bool // typed on that device in the last five minutes
}

// Meta describes the device that sent a request.
func Meta(r *http.Request) ClientMeta {
	var m ClientMeta
	if a := Info(r).Address; a != "" {
		a = Cut(strings.ReplaceAll(a, "\x00", ""), 64)
		m.Address = &a
	}
	if u := r.UserAgent(); u != "" {
		u = Cut(strings.ToValidUTF8(u, "?"), 255)
		m.UserAgent = &u
	}
	return m
}

// recorder remembers the status of an answer.
type recorder struct {
	http.ResponseWriter
	status int
}

func (w *recorder) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *recorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets Go's own helpers reach the real writer.
func (w *recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// StatusOf gives the status that was sent.
func StatusOf(w http.ResponseWriter) int {
	if rec, ok := w.(*recorder); ok {
		return rec.status
	}
	return 0
}
