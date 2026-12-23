package app_test

import (
	"regexp"
	"strings"
	"testing"
)

func TestCatalogue(t *testing.T) {
	w := start(t)
	// Three of the old server's own items, one under an old name, and one that a person added.
	p := w.person()
	w.sql(`INSERT INTO "DhikrType" ("updatedAt", id, name, "isDefault") VALUES (now(), 'old-1', 'SubhanAllah', true)`)
	w.sql(`INSERT INTO "FitnessActivity" ("updatedAt", id, name, "isDefault", "isActive") VALUES (now(), 'old-2', 'Horse Riding', true, false)`)
	w.sql(`INSERT INTO "FastingType" ("updatedAt", id, name, "isDefault") VALUES (now(), 'old-3', 'Ayyam Al Bidh', true)`)
	w.sql(`INSERT INTO "FastingType" ("updatedAt", id, name, "isDefault", "userId") VALUES (now(), 'mine', 'Ramadan', false, $1)`, p.id)
	w.sql(`INSERT INTO "PrayerStatus" ("updatedAt", id, name, label, "sortOrder") VALUES (now(), 'old-4', 'QADA', 'Qada', 3)`)
	w.run()

	a := w.send("GET", "/api/v2/catalogue", nil, nil).is(200)
	d := a.data()
	if len(d["surahs"].([]any)) != 114 || len(d["juzz"].([]any)) != 30 || len(d["countries"].([]any)) < 190 {
		t.Fatal("something is missing")
	}
	keys, ids := map[string]bool{}, map[string]string{}
	shape := regexp.MustCompile(`^[a-z]+\.[a-z0-9_]+$`)
	for name, list := range d["lists"].(object) {
		for _, x := range list.([]any) {
			x := x.(object)
			k := x["key"].(string)
			if keys[k] || !shape.MatchString(k) || x["name"] == "" {
				t.Errorf("%s: %v", name, x)
			}
			keys[k] = true
			for _, id := range words(x["formerIds"]) {
				ids[id] = k
			}
		}
	}
	for _, x := range d["choices"].(object)["prayerStatus"].([]any) {
		for _, id := range words(x.(object)["formerIds"]) {
			ids[id] = x.(object)["key"].(string)
		}
	}
	if len(ids) != 4 || ids["old-1"] != "dhikr.subhanallah" || ids["old-2"] != "activity.horse_riding" || ids["old-3"] != "fasting.white_days" || ids["old-4"] != "QADA" {
		t.Fatal(ids)
	}
	if strings.Contains(a.raw, "formerNames") {
		t.Error("the old names are nobody's business")
	}

	tag := a.header.Get("ETag")
	if b := w.send("GET", "/api/v2/catalogue", nil, header{"If-None-Match": `"other", W/` + tag}).is(304); b.raw != "" {
		t.Fatal("304 with a body")
	}
	w.send("GET", "/api/v2/catalogue", nil, header{"If-None-Match": `"other"`}).is(200)
}

func words(v any) (list []string) {
	items, _ := v.([]any)
	for _, x := range items {
		list = append(list, x.(string))
	}
	return list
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
