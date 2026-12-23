package app_test

import (
	"regexp"
	"testing"
)

func TestCatalogue(t *testing.T) {
	w := start(t)
	a := w.send("GET", "/api/v2/catalogue", nil, nil).is(200)
	d := a.data()
	if len(d["surahs"].([]any)) != 114 || len(d["juzz"].([]any)) != 30 || len(d["countries"].([]any)) < 190 {
		t.Fatal("something is missing")
	}
	keys := map[string]bool{}
	shape := regexp.MustCompile(`^[a-z]+\.[a-z0-9_]+$`)
	for name, list := range d["lists"].(object) {
		for _, x := range list.([]any) {
			x := x.(object)
			k := x["key"].(string)
			if keys[k] || !shape.MatchString(k) || x["name"] == "" {
				t.Errorf("%s: %v", name, x)
			}
			keys[k] = true
		}
	}
	if len(keys) != 54 || !keys["dhikr.subhanallah"] || len(d["choices"].(object)) != 5 {
		t.Fatal("the lists changed: a key that is gone breaks the entries that hold it", len(keys))
	}

	tag := a.header.Get("ETag")
	if b := w.send("GET", "/api/v2/catalogue", nil, header{"If-None-Match": `"other", W/` + tag}).is(304); b.raw != "" {
		t.Fatal("304 with a body")
	}
	w.send("GET", "/api/v2/catalogue", nil, header{"If-None-Match": `"other"`}).is(200)
}

func TestAppInfo(t *testing.T) {
	w := start(t)
	w.sql(`UPDATE catalogue.app_info SET oldest_ios = '1.2.0'`)
	w.sql(`INSERT INTO catalogue.notice (id, body, shown_from, shown_until) VALUES
		('now', 'Hello', now() - interval '1 hour', now() + interval '1 hour'), ('always', 'Hi', now() - interval '2 hours', NULL),
		('later', 'x', now() + interval '1 hour', NULL), ('over', 'x', now() - interval '2 hours', now() - interval '1 hour')`)
	d := w.send("GET", "/api/v2/app", nil, nil).is(200).data()
	notices := d["notices"].([]any)
	if d["oldestAllowed"].(object)["ios"] != "1.2.0" || d["serverTime"] == nil || len(notices) != 2 ||
		notices[0].(object)["id"] != "always" || notices[1].(object)["text"] != "Hello" || notices[1].(object)["until"] == nil {
		t.Fatal(d)
	}
}
