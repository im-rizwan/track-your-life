package platform

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// Problem is an error that the person's app may see. Anything else becomes a plain 500.
type Problem struct {
	Status     int
	Code       string
	Message    string
	Details    []Issue
	Extra      map[string]any // more fields beside code and message
	RetryAfter time.Duration
}

func (p *Problem) Error() string { return fmt.Sprintf("%d %s", p.Status, p.Code) }

// Issue says which field of a request is wrong. It never holds the field's value.
type Issue struct {
	Location string `json:"location"`
	Path     string `json:"path"`
	Message  string `json:"message"`
}

// plainCode is what the old server sends when an error has no code of its own.
const plainCode = "OPERATIONAL_ERROR"

// NewProblem makes a Problem. An empty code becomes OPERATIONAL_ERROR, as on the old server.
func NewProblem(status int, code, message string) *Problem {
	if code == "" {
		code = plainCode
	}
	return &Problem{Status: status, Code: code, Message: message}
}

func Unauthorized(code, message string) *Problem { return NewProblem(401, code, message) }
func Forbidden(code, message string) *Problem    { return NewProblem(403, code, message) }
func NotFound(code, message string) *Problem     { return NewProblem(404, code, message) }
func Conflict(code, message string) *Problem     { return NewProblem(409, code, message) }
func Invalid(code, message string) *Problem      { return NewProblem(422, code, message) }

// TryAgain asks the app to send the same request again later. Its queue keeps it until then.
func TryAgain(code, message string, after time.Duration) *Problem {
	p := NewProblem(503, code, message)
	p.RetryAfter = after
	return p
}

// Time is written like the old server's: UTC, with milliseconds.
type Time time.Time

func (t Time) MarshalJSON() ([]byte, error) {
	return []byte(`"` + time.Time(t).UTC().Format("2006-01-02T15:04:05.000Z") + `"`), nil
}

// TimeOrNull turns a time that may be missing into one that may be null.
func TimeOrNull(t *time.Time) *Time {
	if t == nil {
		return nil
	}
	v := Time(*t)
	return &v
}

// WriteJSON sends any value. Answers are about one person, so nothing may keep a copy.
func WriteJSON(w http.ResponseWriter, status int, value any) error {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	// The status has gone out: if the phone hung up meanwhile, there is nobody left to tell.
	_ = enc.Encode(value)
	return nil
}

type success struct {
	Success bool   `json:"success"`
	Data    any    `json:"data"`
	Message string `json:"message,omitempty"`
}

// OK sends { success: true, data, message }.
func OK(w http.ResponseWriter, data any, message string) error {
	return WriteJSON(w, 200, success{true, data, message})
}

// Answer is OK with another status.
func Answer(w http.ResponseWriter, status int, data any, message string) error {
	return WriteJSON(w, status, success{true, data, message})
}

// WriteProblem sends { success: false, error: { code, message, ... } }. An error that isn't a
// Problem is logged by the caller and shown as a plain 500, without its text.
func WriteProblem(w http.ResponseWriter, err error) int {
	var p *Problem
	if !errors.As(err, &p) {
		p = NewProblem(500, "INTERNAL_SERVER_ERROR", "An unexpected error occurred. Please try again later.")
	}
	body := map[string]any{"code": p.Code, "message": p.Message}
	if p.Details != nil {
		body["details"] = p.Details
	}
	for k, v := range p.Extra {
		body[k] = v
	}
	if p.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(p.RetryAfter.Seconds())))
	}
	_ = WriteJSON(w, p.Status, map[string]any{"success": false, "error": body})
	return p.Status
}
