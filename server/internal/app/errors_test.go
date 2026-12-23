package app_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// error-codes.md is for whoever writes an app: a word that is spelled differently there is a mistake that
// nobody sees until it matters. It is made from this source.
//
//	UPDATE=1 go test -run TestErrorCodes ./internal/app
func TestErrorCodes(t *testing.T) {
	status := map[string]string{"Unauthorized": "401", "Forbidden": "403", "NotFound": "404", "Conflict": "409", "Invalid": "422", "TryAgain": "503",
		"http.StatusGone": "410", "http.StatusRequestEntityTooLarge": "413", "http.StatusTooManyRequests": "429", "http.StatusServiceUnavailable": "503"}
	made := regexp.MustCompile(`\b(Unauthorized|Forbidden|NotFound|Conflict|Invalid|TryAgain)\(\s*"([A-Z_]*)",\s*("[^"]*"|\w+)|\bNewProblem\((\d+|http\.\w+),\s*"([A-Z_]+)",\s*("[^"]*"|\w+)`)
	any := regexp.MustCompile(`\b(platform\.)?(Unauthorized|Forbidden|NotFound|Conflict|Invalid|TryAgain|NewProblem)\(`)
	rows := map[string]string{} // status and code, with what it says
	must(t, filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		text, err := os.ReadFile(path)
		must(t, err)
		found := made.FindAllStringSubmatch(string(text), -1)
		if n := len(any.FindAllString(string(text), -1)); n != len(found) && !strings.HasSuffix(path, "platform/answers.go") {
			t.Errorf("%s: %d errors are made there and %d were understood", path, n, len(found))
		}
		for _, m := range found {
			number, code, says := status[m[1]], m[2], m[3]
			if m[1] == "" {
				number, code, says = m[4], m[5], m[6]
				if s, ok := status[number]; ok {
					number = s
				}
			}
			if code == "" {
				code, says = "OPERATIONAL_ERROR", "no code of its own, only the message"
			}
			if !strings.HasPrefix(says, `"`) && code != "OPERATIONAL_ERROR" {
				says = "says what is wrong"
			}
			if row := number + " | `" + code + "`"; rows[row] == "" || says != "says what is wrong" {
				rows[row] = strings.Trim(says, `"`)
			}
		}
		return nil
	}))
	lines := []string{}
	for row, says := range rows {
		lines = append(lines, fmt.Sprintf("| %s | %s |", row, says))
	}
	slices.Sort(lines)
	want := "# Every error code of the server\n\nMade from the source by `internal/app/errors_test.go`, which fails when this list is out of date.\n\n" +
		"An error is `{ \"success\": false, \"error\": { \"code\", \"message\", \"details\"? } }`. The messages are only examples: an app goes by the code.\n\n" +
		"| Status | Code | Message |\n| --- | --- | --- |\n" + strings.Join(lines, "\n") + "\n"
	if os.Getenv("UPDATE") != "" {
		must(t, os.WriteFile("../../error-codes.md", []byte(want), 0o644))
	}
	if got, _ := os.ReadFile("../../error-codes.md"); string(got) != want {
		t.Error("error-codes.md is out of date. Run this test with UPDATE=1")
	}
}
