package vault

import (
	"sync"
	"time"
)

// What the server remembers only in memory, because in the database it would show how often or when
// somebody saves. A restart forgets it, and that does no harm.

// daily counts how much each account has sent today, so that nobody can wear out the database.
type daily struct {
	mu   sync.Mutex
	day  int64
	sent map[string]int64
}

func (d *daily) allows(user string, bytes, most int64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if day := time.Now().Unix() / 86400; day != d.day {
		d.day, d.sent = day, map[string]int64{}
	}
	if d.sent[user] >= most {
		return false
	}
	d.sent[user] += bytes
	return true
}

// recent knows which boxes had a copy made lately. The app saves a record at most once a day, so in
// normal use every replacement leaves a copy. An app stuck in a loop leaves one in 16 hours: it keeps this
// server awake, so nothing is forgotten meanwhile.
type recent struct {
	mu    sync.Mutex
	at    map[string]time.Time
	swept time.Time
}

const copyEvery = 16 * time.Hour

func (r *recent) has(box string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return time.Since(r.at[box]) < copyEvery
}

// add is called once the copies are really stored.
func (r *recent) add(boxes []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if r.at == nil {
		r.at, r.swept = map[string]time.Time{}, now
	}
	if now.Sub(r.swept) > time.Hour {
		for box, at := range r.at {
			if now.Sub(at) >= copyEvery {
				delete(r.at, box)
			}
		}
		r.swept = now
	}
	for _, box := range boxes {
		r.at[box] = now
	}
}
