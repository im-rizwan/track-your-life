package vault

import "encoding/base64"

// The server promises that it can't read anyone's entries. It holds no key, so it can't check that a
// box was locked well. But it can refuse what plainly wasn't locked, so that a mistake in an app is
// found on the first try, and never ends in readable entries lying here.
//
// These checks are a net under the app, not the promise itself: something that was only packed, or
// locked with a known key, looks the same as a locked box.

// looksLocked counts how often each of the 256 byte values is there. In a locked box all are about
// equally frequent. The sum below is then around 255 and as good as never above 600. For text, for
// base64, or for a short text filled up with zeros it is in the thousands.
func looksLocked(box []byte) bool {
	var count [256]int
	for _, b := range box {
		count[b]++
	}
	expected := float64(len(box)) / 256
	sum := 0.0
	for _, n := range count {
		off := float64(n) - expected
		sum += off * off / expected
	}
	return sum < 1000
}

const (
	wrapSize    = 61 // format number 1, nonce 12, key 32, tag 16
	wrapLargest = 256
)

// readWrap reads a wrapped key. Nothing shorter than a wrapped key is taken: a bare key has 32 bytes,
// and 44 or 64 characters when it is written out, so none can end up here by mistake. Neither can text.
func readWrap(s string) ([]byte, bool) { return readLocked(s, wrapSize, wrapLargest) }

func readLocked(s string, least, most int) ([]byte, bool) {
	raw, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || len(raw) < least || len(raw) > most {
		return nil, false
	}
	for _, b := range raw {
		if b < ' ' && b != '\n' && b != '\r' && b != '\t' || b > '~' {
			return raw, true
		}
	}
	return nil, false // only letters and signs: that isn't locked
}
