package platform

import (
	"bytes"
	"encoding/json"
	strict "encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// MaxBody is the largest request the server reads.
const MaxBody = 1 << 20

// Missing stands for a body or a field that wasn't sent. It isn't the same as null.
type Missing struct{}

// Handler answers one request, or returns why it can't.
type Handler func(w http.ResponseWriter, r *http.Request) error

// ReadBody reads a JSON body into Go's plain values (map, slice, string, json.Number, bool, nil).
// Field names have to match exactly: reading straight into a struct would accept "EMAIL" for "email".
func ReadBody(w http.ResponseWriter, r *http.Request) (any, error) {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "application/json" {
		return Missing{}, nil // also for a request without a body, which has no content type
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, NewProblem(413, "PAYLOAD_TOO_LARGE", "Request body is too large")
		}
		return nil, NewProblem(400, "INVALID_BODY", "The request body could not be read")
	}
	raw = bytes.TrimPrefix(raw, []byte("\ufeff")) // an invisible mark that some programs put first
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	broken := NewProblem(400, "INVALID_JSON", "Request body contains malformed JSON")
	if dec.Decode(&value) != nil {
		return nil, broken
	}
	if _, err := dec.Token(); err != io.EOF { // something after the first value
		return nil, broken
	}
	switch value.(type) {
	case map[string]any, []any:
		return value, nil
	}
	return nil, broken
}

const nulMessage = `Text must not contain the NUL character (\u0000)`

func nulProblem(location, path string) *Problem {
	p := Invalid("VALIDATION_ERROR", nulMessage)
	p.Details = []Issue{{location, path, nulMessage}}
	return p
}

// CheckNoNul refuses the character that Postgres can't store in text, wherever it is in the body.
func CheckNoNul(value any) error {
	if path, found := findNul(value, nil); found {
		return nulProblem("body", strings.Join(path, "."))
	}
	return nil
}

// CheckPathNoNul does the same for a part of the address.
func CheckPathNoNul(name, value string) error {
	if strings.Contains(value, "\x00") {
		return nulProblem("params", name)
	}
	return nil
}

func findNul(value any, path []string) ([]string, bool) {
	switch v := value.(type) {
	case string:
		return path, strings.Contains(v, "\x00")
	case []any:
		for i, item := range v {
			if p, found := findNul(item, append(path[:len(path):len(path)], strconv.Itoa(i))); found {
				return p, true
			}
		}
	case map[string]any:
		names := make([]string, 0, len(v))
		for name := range v {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if p, found := findNul(v[name], append(path[:len(path):len(path)], name)); found {
				return p, true
			}
		}
	}
	return nil, false
}

// ClientMeta is what is kept about a device, so that people can recognise it in their list of sessions.
type ClientMeta struct{ Address, UserAgent *string }

// Cut shortens text to at most n characters (UTF-16 units, as JavaScript counts them) and never
// splits a character.
func Cut(s string, n int) string {
	units := 0
	for i, c := range s {
		size := 1
		if c > 0xFFFF {
			size = 2
		}
		if units+size > n {
			return s[:i]
		}
		units += size
	}
	return s
}

// ReadStrict reads a JSON body into a struct. It refuses a field that it doesn't know, one that is
// written in other capitals, and one that is there twice. So nothing can slip in unnoticed that
// doesn't belong in a request, least of all something readable.
func ReadStrict(w http.ResponseWriter, r *http.Request, most int64, into any) error {
	err := strict.UnmarshalRead(http.MaxBytesReader(w, r.Body, most), into, strict.RejectUnknownMembers(true))
	if err == nil {
		return nil
	}
	var tooLarge *http.MaxBytesError
	var wrong *strict.SemanticError
	switch {
	case errors.As(err, &tooLarge):
		return NewProblem(413, "PAYLOAD_TOO_LARGE", "Request body is too large")
	case errors.Is(err, strict.ErrUnknownName):
		return FieldProblem("", "Holds a field that this request doesn't have")
	case errors.As(err, &wrong):
		return FieldProblem(strings.ReplaceAll(strings.TrimPrefix(string(wrong.JSONPointer), "/"), "/", "."), "Has the wrong type")
	}
	return NewProblem(400, "INVALID_JSON", "Request body contains malformed JSON")
}

// FieldProblem names a wrong field of the body, never its value.
func FieldProblem(path, message string) *Problem {
	p := Invalid("VALIDATION_ERROR", message)
	p.Details = []Issue{{"body", path, message}}
	return p
}
