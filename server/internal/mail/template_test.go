package mail

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"muhasabah/server/internal/platform"
)

// Every email the server has words for, as it looks in the template: one without a code says nothing about a code.
//
//	EMAILS_TO=/tmp/emails go test ./internal/mail    writes them there as pages, to look at
func TestAnEmailWithoutACodeShowsNone(t *testing.T) {
	template, err := os.ReadFile("template.html")
	if err != nil {
		t.Fatal(err)
	}
	address, noted := "somebody@example.com", map[string]string{"on": "2026-12-28T10:00:00Z", "due": "2027-01-11T10:00:00Z"}
	letters := map[string]Letter{}
	for purpose, words := range codeWords {
		letters[purpose] = Letter{To: address, Subject: words.subject, Text: words.text}
		if purpose != "SIGN_UP_AGAIN" && purpose != "EMAIL_CHANGE_TAKEN" {
			letters[purpose] = Letter{To: address, Subject: words.subject, Text: words.text, Code: "123456", Purpose: "x", Minutes: 10}
		}
	}
	for _, kind := range []string{"email_changed", "account_deleted", "account_deletion_waiting", "vault_removal_waiting",
		"vault_put_back_waiting", "email_change_waiting", "removal_stopped", "began_beside", aboutTheKey} {
		subject, text, err := notice{kind: kind, params: noted, present: &address}.words()
		if err != nil {
			t.Fatal(err)
		}
		letters[kind] = Letter{To: address, Subject: subject, Text: text}
	}
	for name, l := range letters {
		page := inTemplate(t, string(template), l)
		if folder := os.Getenv("EMAILS_TO"); folder != "" {
			if err := os.WriteFile(filepath.Join(folder, strings.ToLower(name)+".html"), []byte(page), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		body := page[strings.Index(page, "<body"):]
		if strings.Contains(page, "{{") || strings.Contains(body, "Hello") || strings.Contains(body, "Purpose") {
			t.Error(name, "has something of the template in it")
		}
		if title := html.EscapeString(strings.TrimSuffix(l.Subject, " - Muhasabah")); strings.Count(body, title+"</h1>") != 1 {
			t.Error(name, "doesn't begin with", title)
		}
		if n := strings.Count(body, `<p class="text"`); l.Code == "" && n != 1+strings.Count(l.Text, "\n\n") {
			t.Error(name, "has", n, "paragraphs")
		}
		for _, sign := range []string{`class="box"`, " minutes.", "Didn't ask for this code?"} {
			if strings.Contains(body, sign) != (l.Code != "") {
				t.Errorf("%s: %q shows, or is missing", name, sign)
			}
		}
		if l.Code != "" && !strings.Contains(body, ">123456</span>") {
			t.Error(name, "doesn't show its code")
		}
		if strings.Contains(page, "http") {
			t.Error(name, "has a link or a picture in it")
		}
	}
}

// inTemplate sends the letter to an email service of our own, and puts what arrives into the template as EmailJS says it
// does: {{#x}}…{{/x}} shows if there is an x, once for each of a list, {{^x}}…{{/x}} if there is none, and {{x}} is x.
// Inside {{#x}} only {{.}} is asked for: its documentation doesn't say whether other names are still known there.
func inTemplate(t *testing.T, template string, l Letter) string {
	t.Helper()
	var body struct {
		Fields map[string]any `json:"template_params"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	service := NewEmailJS(platform.EmailJS{})
	service.Address = server.URL
	if err := service.Send(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	for name := range map[string]bool{"title": true, "paragraphs": true, "otp_code": true, "expiry_minutes": true} {
		value := body.Fields[name]
		template = regexp.MustCompile(`(?s)\{\{#`+name+`\}\}(.*?)\{\{/`+name+`\}\}`).ReplaceAllStringFunc(template, func(part string) string {
			part = strings.TrimSuffix(strings.TrimPrefix(part, "{{#"+name+"}}"), "{{/"+name+"}}")
			list, isList := value.([]any)
			if !isList {
				if value == nil || value == "" {
					return ""
				}
				return strings.ReplaceAll(part, "{{.}}", html.EscapeString(value.(string)))
			}
			all := ""
			for _, one := range list {
				all += strings.ReplaceAll(part, "{{.}}", html.EscapeString(one.(string)))
			}
			return all
		})
		template = regexp.MustCompile(`(?s)\{\{\^`+name+`\}\}(.*?)\{\{/`+name+`\}\}`).ReplaceAllStringFunc(template, func(part string) string {
			if value != nil && value != "" {
				return ""
			}
			return strings.TrimSuffix(strings.TrimPrefix(part, "{{^"+name+"}}"), "{{/"+name+"}}")
		})
	}
	return regexp.MustCompile(`\{\{(\w+)\}\}`).ReplaceAllStringFunc(template, func(name string) string {
		value, _ := body.Fields[strings.Trim(name, "{}")].(string)
		return html.EscapeString(value)
	})
}
