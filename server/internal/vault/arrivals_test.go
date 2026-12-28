package vault

import (
	"fmt"
	"strconv"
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

// One customer of a hosting company has many networks of IPv6. They can't fill the list with them.
func TestALargeRangeIsOneStranger(t *testing.T) {
	for name, c := range map[string]struct {
		address string // of the i-th
		most    int
	}{
		"one home":        {"2001:db8:1:100::/56", mostFromAddress},
		"one customer":    {"2001:db8:1:%x00::/56", mostFrom48},
		"a whole company": {"2001:db8:%x:100::/56", mostFrom32},
	} {
		l, got := &arrivals{}, 0
		for i := range 3000 {
			address := c.address
			switch name {
			case "one customer":
				address = fmt.Sprintf(address, i%256)
			case "a whole company":
				address = fmt.Sprintf(address, i)
			}
			if l.add(strconv.Itoa(i), &arrival{address: address, expires: time.Now().Add(arrivalTTL)}) == nil {
				got++
			}
		}
		if got != c.most {
			t.Errorf("%s: %d", name, got)
		}
		for _, other := range []string{"2001:db9:1:100::/56", "198.51.100.7"} {
			if err := l.add(other, &arrival{address: other, expires: time.Now().Add(arrivalTTL)}); err != nil {
				t.Error(name, "shuts out", other)
			}
		}
	}
}
