package vault

import (
	"testing"
	"time"
)

// Two minutes until it is scanned, and five from then on. Whatever has run out leaves the memory when the next one comes.
func TestArrivalsRunOut(t *testing.T) {
	l := &arrivals{}
	put := func(id string, left time.Duration) {
		if err := l.add(id, &arrival{address: id, expires: time.Now().Add(left)}); err != nil {
			t.Fatal(err)
		}
	}
	is := func(id string, want bool) {
		t.Helper()
		if there := l.with(id, func(*arrival) error { return nil }) == nil; there != want {
			t.Errorf("%s is there: %v", id, there)
		}
	}
	put("new", arrivalTTL)
	put("old", -time.Second)
	is("new", true)
	is("old", false)
	put("another", arrivalTTL)
	if len(l.waiting) != 2 {
		t.Error("the old one is still in memory")
	}
	for i := len(l.waiting); i < mostArrivals; i++ {
		l.waiting[string(rune(i))+"x"] = &arrival{expires: time.Now().Add(time.Minute)}
	}
	if l.add("one more", &arrival{expires: time.Now().Add(arrivalTTL)}) == nil {
		t.Error("the memory can be filled")
	}
}
