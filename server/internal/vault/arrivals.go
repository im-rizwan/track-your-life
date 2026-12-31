package vault

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"mime"
	"net/http"
	"sync"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
)

// An arrival is a new device that shows a QR code and waits for a phone that has the key. The phone scans it, the
// person says yes and gives the password, and the phone leaves the account key here, locked for that one device. Then
// this server signs the device in. Nothing is typed on it.
//
// The QR holds the new device's public key, made for this one time. The server is told only an id that is worked out
// from it, so it can't lock a key of its own for the device. What comes back goes to whoever has the claim, a random
// number that isn't in the QR. So a picture of the QR gets nothing.
//
// Arrivals are only in memory. They live for minutes, and a table would keep, and copy, who added a device and when.
// After a restart the new device shows another QR. With a second copy of this server they would need a table.

const anyVault = "any" // in Vault-Id, from an app that can name a vault. An earlier server passes over it here

const (
	arrivalTTL      = 2 * time.Minute // until somebody scans it
	scannedTTL      = 5 * time.Minute // from then on: to read who is asking, and to type the password
	mostArrivals    = 5000
	mostFromAddress = 40            // one home, one café
	mostFrom48      = 200           // and the larger ranges of IPv6 around it, because one customer can have 256 "homes", and a
	mostFrom32      = 1000          // hosting company 16 million. Otherwise one of them could fill the list, and nobody else gets in
	arrivalShortest = 32 + wrapSize // a public key, and the smallest box
	arrivalLargest  = 400
)

type arrival struct {
	claim   [sha256.Size]byte
	device  string // from a fixed list of words, see accounts.DeviceKind
	beside  bool   // its app knows vaults that stand beside the account's own. Those before 1.5 don't, and would find nothing
	address string
	wide    string // the ranges around it
	company string
	expires time.Time

	user, phone string // whoever scanned it first has it for themselves: the account, and the session of that phone
	box         []byte
	vaultID     string
	keyNumber   int

	entering sync.Mutex // one at a time, so that one arrival never gets two sessions
	answer   any        // the session. The same again if the device asks again, because an answer can be lost
}

type arrivals struct {
	mu      sync.Mutex
	waiting map[string]*arrival
}

func errNoArrival() error {
	return platform.NotFound("ARRIVAL_NOT_FOUND", "This QR code was used, or it has run out")
}

// add refuses when too many wait, because anybody may begin one.
func (l *arrivals) add(id string, a *arrival) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now, same, in48, in32 := time.Now(), 0, 0, 0
	a.wide, a.company = platform.RangesAround(a.address)
	range6 := a.company != "" // IPv4 has only the count for one address
	for key, other := range l.waiting {
		if now.After(other.expires) {
			delete(l.waiting, key)
			continue
		}
		if other.address == a.address {
			same++
		}
		if range6 && other.wide == a.wide {
			in48++
		}
		if range6 && other.company == a.company {
			in32++
		}
	}
	if same >= mostFromAddress || in48 >= mostFrom48 || in32 >= mostFrom32 {
		p := platform.NewProblem(429, "RATE_LIMITED", "Too many devices are waiting in this network, please try again in a few minutes.")
		p.RetryAfter = arrivalTTL
		return p
	}
	if len(l.waiting) >= mostArrivals {
		return platform.TryAgain("TRY_AGAIN", "Too many devices are waiting. Please try again in a few minutes", arrivalTTL)
	}
	if l.waiting[id] != nil {
		return platform.Conflict("ARRIVAL_EXISTS", "This QR code is already waiting")
	}
	if l.waiting == nil {
		l.waiting = map[string]*arrival{}
	}
	l.waiting[id] = a
	return nil
}

// with runs fn on an arrival that still waits, while nobody else touches it.
func (l *arrivals) with(id string, fn func(a *arrival) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.waiting[id]
	if a == nil || time.Now().After(a.expires) {
		return errNoArrival()
	}
	return fn(a)
}

// forget is called before a person's other devices are signed out, and after a new key: whatever was let in before that
// and hasn't come in yet, doesn't.
func (l *arrivals) forget(user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for id, a := range l.waiting {
		if a.user == user {
			delete(l.waiting, id)
		}
	}
}

// beginArrival is for a device that isn't signed in. It has to be sent as JSON: a browser then asks first whether another
// website may do this, and it may not. Otherwise a stranger's page could begin one from the person's own network, and the
// phone would say that the stranger's screen is near.
func (s *Service) beginArrival(w http.ResponseWriter, r *http.Request) error {
	if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
		return platform.NewProblem(415, "NOT_JSON", "This has to be sent as JSON")
	}
	id, claim, err := readClaim(w, r)
	if err != nil {
		return err
	}
	err = s.arrivals.add(id, &arrival{claim: claim, device: s.people.DeviceKind(r.UserAgent()), beside: r.Header.Get("Vault-Id") == anyVault, address: platform.AddressKey(r), expires: time.Now().Add(arrivalTTL)})
	if err != nil {
		return err
	}
	return platform.Answer(w, http.StatusCreated, nil, "")
}

// lookAtArrival is what the phone asks after scanning. From here on the arrival belongs to that account.
func (s *Service) lookAtArrival(c *call) error {
	id, err := readIDBody(c)
	if err != nil {
		return err
	}
	var device string
	var near, beside bool
	err = s.arrivals.with(string(id), func(a *arrival) error {
		if a.user == "" {
			a.user, a.expires = c.user, time.Now().Add(scannedTTL)
		}
		if a.user != c.user || a.box != nil {
			return errNoArrival() // as if there were none
		}
		device, near, beside = a.device, a.address == platform.AddressKey(c.r), a.beside
		return nil
	})
	if err != nil {
		return err
	}
	return platform.OK(c.w, map[string]any{"device": device, "near": near, "beside": beside}, "")
}

// turnAway is the phone's no. The new device then hears at once that this code is over.
func (s *Service) turnAway(c *call) error {
	id, err := readIDBody(c)
	if err != nil {
		return err
	}
	_ = s.arrivals.with(string(id), func(a *arrival) error {
		if a.user == c.user && a.box == nil {
			delete(s.arrivals.waiting, string(id))
		}
		return nil
	})
	return platform.OK(c.w, nil, "") // the same, whether there was one or not
}

// letIn takes the account key, locked for the new device. It asks for what a ten-minute code asks for.
func (s *Service) letIn(c *call) error {
	var body struct {
		ID  *string `json:"id"`
		Box *string `json:"box"`
	}
	if err := platform.ReadStrict(c.w, c.r, 8<<10, &body); err != nil {
		return err
	}
	if body.ID == nil {
		return platform.FieldProblem("id", "Is missing")
	}
	if body.Box == nil {
		return platform.FieldProblem("box", "Is missing")
	}
	id, ok := readID(*body.ID)
	if !ok {
		return platform.FieldProblem("id", "Must be 16 bytes in base64url")
	}
	box, ok := readLocked(*body.Box, arrivalShortest, arrivalLargest)
	if !ok {
		return platform.FieldProblem("box", "Must be a public key and a wrapped key: 93 to 400 bytes in base64")
	}
	mine := func(a *arrival) error {
		if a.user != c.user || a.box != nil {
			return errNoArrival()
		}
		return nil
	}
	if err := s.arrivals.with(string(id), mine); err != nil {
		return err
	}
	var vaultID string
	var keyNumber int
	err := s.inVault(c, func(_ pgx.Tx, v *vaultRow) error {
		if v == nil {
			return errNoVault
		}
		if err := checkToken(v, c.r.Header.Get(tokenHeader)); err != nil {
			return err
		}
		vaultID, keyNumber = v.id, v.keyNumber
		return c.needPassword()
	})
	if err != nil {
		return s.explain(c.ctx(), c.user, err)
	}
	err = s.arrivals.with(string(id), func(a *arrival) error {
		if err := mine(a); err != nil {
			return err
		}
		a.phone, a.box, a.vaultID, a.keyNumber = c.session, box, vaultID, keyNumber
		return nil
	})
	if err != nil {
		return err
	}
	return platform.OK(c.w, nil, "")
}

// collectArrival tells the new device how far it is, and gives it the box. It asks every two seconds while the QR shows.
func (s *Service) collectArrival(w http.ResponseWriter, r *http.Request) error {
	answer := map[string]any{"state": "waiting"}
	err := s.claimed(w, r, func(_ string, a *arrival) error {
		if a.box != nil {
			answer = map[string]any{"state": "ready", "box": a.box, "vaultId": a.vaultID, "keyNumber": a.keyNumber}
		} else if a.user != "" {
			answer["state"] = "scanned"
		}
		return nil
	})
	if err != nil {
		return err
	}
	return platform.OK(w, answer, "")
}

// enterArrival signs the new device in, after the person there said that the account is theirs.
func (s *Service) enterArrival(w http.ResponseWriter, r *http.Request) error {
	var a *arrival
	var id string
	err := s.claimed(w, r, func(key string, found *arrival) error {
		if found.box == nil {
			return errNoArrival()
		}
		id, a = key, found
		return nil
	})
	if err != nil {
		return err
	}
	a.entering.Lock()
	defer a.entering.Unlock()
	if a.answer == nil {
		// Asked again once the session is there: whoever signs their other devices out meanwhile means this one too.
		still := func() bool {
			return s.arrivals.with(id, func(now *arrival) error {
				if now != a {
					return errNoArrival()
				}
				return nil
			}) == nil
		}
		if a.answer, err = s.people.LetIn(r.Context(), a.user, a.phone, platform.Meta(r), still); err != nil {
			return err
		}
		if a.answer == nil {
			return errNoArrival()
		}
	}
	return platform.OK(w, a.answer, "")
}

// arrivalOver is said by the new device: it has everything, or that wasn't their account.
func (s *Service) arrivalOver(w http.ResponseWriter, r *http.Request) error {
	err := s.claimed(w, r, func(id string, _ *arrival) error {
		delete(s.arrivals.waiting, id)
		return nil
	})
	if p, ok := err.(*platform.Problem); ok && p.Code == "ARRIVAL_NOT_FOUND" {
		err = nil
	}
	if err != nil {
		return err
	}
	return platform.OK(w, nil, "")
}

// claimed finds the arrival of a device that isn't signed in yet. Without its claim there is none.
func (s *Service) claimed(w http.ResponseWriter, r *http.Request, fn func(id string, a *arrival) error) error {
	id, claim, err := readClaim(w, r)
	if err != nil {
		return err
	}
	return s.arrivals.with(id, func(a *arrival) error {
		if subtle.ConstantTimeCompare(claim[:], a.claim[:]) != 1 {
			return errNoArrival()
		}
		return fn(id, a)
	})
}

func readClaim(w http.ResponseWriter, r *http.Request) (id string, claim [sha256.Size]byte, err error) {
	var body struct {
		ID    *string `json:"id"`
		Claim *string `json:"claim"`
	}
	if err := platform.ReadStrict(w, r, 4<<10, &body); err != nil {
		return "", claim, err
	}
	if body.ID == nil {
		return "", claim, platform.FieldProblem("id", "Is missing")
	}
	if body.Claim == nil {
		return "", claim, platform.FieldProblem("claim", "Is missing")
	}
	raw, ok := readID(*body.ID)
	if !ok {
		return "", claim, platform.FieldProblem("id", "Must be 16 bytes in base64url")
	}
	secret, err := base64.StdEncoding.Strict().DecodeString(*body.Claim)
	if err != nil || len(secret) != 32 {
		return "", claim, platform.FieldProblem("claim", "Must be 32 bytes in base64")
	}
	return string(raw), sha256.Sum256(secret), nil
}

// newcomers is the part of People that arrivals need.
type newcomers interface {
	// DeviceKind says what kind of device it is, in words that the device can't choose.
	DeviceKind(userAgent string) string
	// LetIn signs a device in because phone, a session of this account, said yes to it. Nil when that phone or the account
	// is gone, or when still says no once the session is there.
	LetIn(ctx context.Context, userID, phone string, meta platform.ClientMeta, still func() bool) (any, error)
}
