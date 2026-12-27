package mail

import (
	"context"
	"sync"
	"time"
)

// Emails leave one after another. The email service takes one a second and refuses more, and how one email goes must
// tell nobody about another: a stranger who asks for a new password for somebody's address, and then for an email of
// their own, would see from the second one whether the first was really sent, and so whether there is an account.
//
// So every request gets the next place in the line, whether or not an email will come of it. A place has two moments.
// The first is for the email of whoever got the place, and stays unused if there is none. The second is for what a
// request can't bring about: an email that was refused is tried again in one of these, and notices leave in them.
// So nothing that happens to one email moves the first try of another.
//
// The line is only in memory, because a code is never stored where it can be read. When the server stops, what still
// waits is lost, and the person asks for another code.
type line struct {
	every time.Duration // between two emails
	began time.Time

	mu    sync.Mutex
	last  int64          // the last place that was given away
	extra map[int64]bool // places whose second moment is taken

	busy    sync.WaitGroup
	stopped chan struct{}
	stop    func()
}

const (
	first, second, moments = 0, 1, 2

	longest  = 60 // more don't wait. With 1.25 seconds between two emails, the last one leaves after 2 and a half minutes
	signedIn = 15 // so many more can wait if somebody signed in asks. So strangers can't close the line for them
)

// again is how many places later an email is tried again: after about 20 seconds, 1 minute and 4 minutes. A code is
// good for 10.
var again = [...]int64{8, 28, 96}

func newLine(every time.Duration) *line {
	l := &line{every: max(every, time.Millisecond), began: time.Now(), extra: map[int64]bool{}, stopped: make(chan struct{})}
	l.stop = sync.OnceFunc(func() { close(l.stopped) })
	return l
}

// next is the first place whose moments are both still to come.
func (l *line) next() int64 { return int64(time.Since(l.began)/(l.every*moments)) + 1 }

// isFull says whether the line has no place left for a stranger, or for somebody who is signed in.
func (l *line) isFull(forSignedIn bool) bool {
	most := int64(longest)
	if forSignedIn {
		most += signedIn
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.last-l.next() >= most
}

func (l *line) join() (place int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last = max(l.next(), l.last+1)
	return l.last
}

// joinSecond gives the first place from this one on whose second moment is free.
func (l *line) joinSecond(place int64) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.next()
	for old := range l.extra {
		if old < next {
			delete(l.extra, old)
		}
	}
	place = max(place, next)
	for l.extra[place] {
		place++
	}
	l.extra[place] = true
	return place
}

// wait returns at a moment of a place, or gives false when the server stops first.
func (l *line) wait(ctx context.Context, place int64, moment int64) bool {
	timer := time.NewTimer(time.Until(l.began.Add(l.every * time.Duration(place*moments+moment))))
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-l.stopped:
	case <-ctx.Done():
	}
	return false
}
