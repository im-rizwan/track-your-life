package platform

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Fields checks the fields of a JSON object and collects every problem, so the app can show each
// message under its field. The messages are the old server's, word for word.
type Fields struct {
	object map[string]any
	issues []Issue
	kinds  bool // some field has the wrong type
}

// ReadFields starts checking a body. It refuses NUL characters first, as the old server does.
func ReadFields(body any) (*Fields, error) {
	if err := CheckNoNul(body); err != nil {
		return nil, err
	}
	f := &Fields{}
	object, ok := body.(map[string]any)
	if !ok {
		f.add("", "Invalid input: expected object, received "+kindOf(body))
		return nil, f.Problem()
	}
	f.object = object
	return f, nil
}

func (f *Fields) add(path, message string) {
	f.issues = append(f.issues, Issue{"body", path, message})
}

// Add notes a problem that the caller found.
func (f *Fields) Add(path, message string) { f.add(path, message) }

// Has reports whether a field was sent at all.
func (f *Fields) Has(name string) bool { _, ok := f.object[name]; return ok }

// TypesOK reports whether every field so far was sent with the right type.
func (f *Fields) TypesOK() bool { return !f.kinds }

// Value gives a field as it was sent.
func (f *Fields) Value(name string) any {
	if v, ok := f.object[name]; ok {
		return v
	}
	return Missing{}
}

// Problem returns what is wrong, or nil.
func (f *Fields) Problem() error {
	if len(f.issues) == 0 {
		return nil
	}
	messages := make([]string, len(f.issues))
	for i, issue := range f.issues {
		messages[i] = issue.Message
	}
	p := Invalid("VALIDATION_ERROR", strings.Join(messages, "; "))
	p.Details = f.issues
	return p
}

// kindOf names a JSON value's type the way the old server's messages do.
func kindOf(v any) string {
	switch v.(type) {
	case Missing:
		return "undefined"
	case nil:
		return "null"
	case string:
		return "string"
	case json.Number:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	}
	return "object"
}

// text gives a field that has to be text.
func (f *Fields) text(name string) (string, bool) {
	v := f.Value(name)
	s, ok := v.(string)
	if !ok {
		f.kinds = true
		f.add(name, "Invalid input: expected string, received "+kindOf(v))
	}
	return s, ok
}

// Length counts characters, so that é and 🌙 are one each.
func Length(s string) int { return utf8.RuneCountInString(s) }

// Text reads a text of a given length. Pass the messages for too short and too long.
func (f *Fields) Text(name string, least, most int, tooShort string) string {
	s, ok := f.text(name)
	if !ok {
		return ""
	}
	if Length(s) < least {
		f.add(name, tooShort)
	}
	if most > 0 && Length(s) > most {
		f.add(name, fmt.Sprintf("Too big: expected string to have <=%d characters", most))
	}
	return s
}

var (
	emailShape = regexp.MustCompile(`^[A-Za-z0-9_'+\-.]*[A-Za-z0-9_+-]@([A-Za-z0-9][A-Za-z0-9-]*\.)+[A-Za-z]{2,}$`)
	sixDigits  = regexp.MustCompile(`^[0-9]{6}$`)
	upper      = regexp.MustCompile(`[A-Z]`)
	lower      = regexp.MustCompile(`[a-z]`)
	digit      = regexp.MustCompile(`[0-9]`)
	special    = regexp.MustCompile(`[^A-Za-z0-9]`)
)

// NormalEmail trims and lowercases an address, so that one address has one spelling.
func NormalEmail(s string) string {
	// JavaScript lowercases İ to two characters and Go to a plain i, which would turn it into
	// somebody else's address. Keep it as it is: it isn't allowed in an address anyway.
	s = strings.ReplaceAll(s, "İ", "i\u0307")
	return strings.ToLower(strings.TrimFunc(s, isSpace))
}

// isSpace is what JavaScript's trim removes.
func isSpace(r rune) bool {
	switch {
	case r >= 0x09 && r <= 0x0D, r == ' ', r == 0xA0, r == 0x1680, r >= 0x2000 && r <= 0x200A,
		r == 0x2028, r == 0x2029, r == 0x202F, r == 0x205F, r == 0x3000, r == 0xFEFF:
		return true
	}
	return false
}

func validEmail(s string) bool {
	return !strings.HasPrefix(s, ".") && !strings.Contains(s, "..") && emailShape.MatchString(s)
}

// Email reads an email address, trimmed and in small letters.
func (f *Fields) Email(name string) string {
	s, ok := f.text(name)
	if !ok {
		return ""
	}
	s = NormalEmail(s)
	if Length(s) > 254 {
		f.add(name, "Email is too long")
	}
	if !validEmail(s) {
		f.add(name, "Invalid email address")
	}
	return s
}

// Code reads a six-digit code from an email.
func (f *Fields) Code(name string) string {
	s, ok := f.text(name)
	if !ok {
		return ""
	}
	if Length(s) != 6 {
		f.add(name, "OTP must be exactly 6 digits")
	}
	if !sixDigits.MatchString(s) {
		f.add(name, "OTP must contain only digits")
	}
	return s
}

// NewPassword reads a password that somebody is choosing.
func (f *Fields) NewPassword(name string) string {
	s, ok := f.text(name)
	if !ok {
		return ""
	}
	if Length(s) < 8 {
		f.add(name, "Password must be at least 8 characters")
	}
	// bcrypt ignores everything after 72 bytes, so two long passwords could count as the same one.
	if len(s) > 72 {
		f.add(name, "Password is too long (maximum 72 bytes; non-Latin characters count as 2-4 bytes each)")
	}
	for _, rule := range []struct {
		shape   *regexp.Regexp
		message string
	}{
		{upper, "Password must contain at least one uppercase letter"},
		{lower, "Password must contain at least one lowercase letter"},
		{digit, "Password must contain at least one number"},
		{special, "Password must contain at least one special character"},
	} {
		if !rule.shape.MatchString(s) {
			f.add(name, rule.message)
		}
	}
	return s
}
