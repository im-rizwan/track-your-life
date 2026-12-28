package app_test

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// The server is one program in parts. These tests keep the parts apart.

func TestNoPartUsesAnother(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", `{{.ImportPath}} {{join .Imports " "}}`, "../...").Output()
	must(t, err)
	const inside = "muhasabah/server/internal/"
	seen := 0
	for line := range strings.Lines(string(out)) {
		words := strings.Fields(line)
		part := strings.TrimPrefix(words[0], inside)
		if part == "app" { // it puts them together
			continue
		}
		seen++
		for _, other := range words[1:] {
			if other, ok := strings.CutPrefix(other, inside); ok && other != "platform" {
				t.Errorf("%s uses %s. Parts talk through an interface that internal/app connects", part, other)
			}
		}
	}
	if seen < 5 {
		t.Fatal("only", seen, "parts were looked at")
	}
}

// Each part's database user may open its own tables and the few others it needs, and nothing else.
func TestEachPartOpensOnlyItsTables(t *testing.T) {
	w := start(t)
	ctx := context.Background()
	may := map[string][]string{
		"accounts_app":  {"accounts.account", "accounts.code", "accounts.email_change", "accounts.failed_sign_in", "accounts.newcomer", "accounts.session", "accounts.sign_up", "platform.job_run"},
		"vault_app":     {"platform.job_run", "platform.meta", "vault.aside", "vault.aside_record", "vault.gone", "vault.hold", "vault.next", "vault.next_record", "vault.now", "vault.now_older", "vault.older", "vault.record", "vault.removal", "vault.transfer", "vault.vault"},
		"catalogue_app": {"catalogue.app_info", "catalogue.notice"},
		"mail_app":      {"mail.outbox", "mail.sent", "platform.job_run"},
		"platform_app":  {"platform.job_run", "platform.meta", "platform.migration", "platform.rate_limit"},
	}
	// Whoever makes the copies reads everything, and changes nothing.
	rows, err := w.db.Query(ctx, `SELECT schemaname || '.' || tablename FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')`)
	must(t, err)
	may["copies_app"], err = pgx.CollectRows(rows, pgx.RowTo[string])
	must(t, err)
	if one[bool](w, `SELECT bool_or(has_table_privilege('copies_app', format('%I.%I', schemaname, tablename), 'INSERT, UPDATE, DELETE, TRUNCATE'))
		OR bool_or(has_schema_privilege('copies_app', schemaname, 'CREATE')) OR has_function_privilege('copies_app', 'accounts.delete_user(text)', 'EXECUTE')
		OR has_function_privilege('copies_app', 'platform.note(text, text, jsonb)', 'EXECUTE')
		FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')`) {
		t.Error("whoever makes the copies can change something")
	}
	for _, user := range platform.PartUsers {
		rows, err := w.db.Query(ctx, `SELECT c.oid::regclass::text FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE c.relkind IN ('r', 'v', 'm') AND n.nspname NOT IN ('pg_catalog', 'information_schema')
			AND has_schema_privilege($1, n.oid, 'USAGE') AND has_table_privilege($1, c.oid, 'SELECT') ORDER BY 1`, user)
		must(t, err)
		can, err := pgx.CollectRows(rows, pgx.RowTo[string])
		must(t, err)
		slices.Sort(can)
		slices.Sort(may[user])
		if !slices.Equal(can, may[user]) {
			t.Errorf("%s can read %v", user, can)
		}
	}
	// Mail knows addresses and nothing else about people.
	if one[bool](w, `SELECT has_column_privilege('mail_app', 'accounts.account', 'password', 'SELECT')`) {
		t.Error("mail can read passwords")
	}
}

// Every request in openapi.yaml exists here, and every request here is in openapi.yaml.
func TestRequestsAreDescribed(t *testing.T) {
	text, err := os.ReadFile("../../openapi.yaml")
	must(t, err)
	described := map[string]bool{}
	path := ""
	pathLine, methodLine := regexp.MustCompile(`^  (/\S+):$`), regexp.MustCompile(`^    (get|post|put|patch|delete):$`)
	for line := range strings.Lines(string(text)) {
		line = strings.TrimRight(line, "\n")
		if m := pathLine.FindStringSubmatch(line); m != nil {
			path = m[1]
		} else if m := methodLine.FindStringSubmatch(line); m != nil {
			described[strings.ToUpper(m[1])+" /api"+path] = true
		}
	}
	w := start(t)
	here := map[string]bool{}
	for _, pattern := range w.app.Patterns() {
		if method, path, ok := strings.Cut(pattern, " "); ok && strings.HasPrefix(path, "/api/") {
			here[method+" "+path] = true
		}
	}
	for r := range described {
		if !here[r] {
			t.Error("described but not here:", r)
		}
	}
	for r := range here {
		if !described[r] {
			t.Error("here but not described:", r)
		}
	}
}
