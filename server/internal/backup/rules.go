package backup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// What a restore gives, for every kind of record. This is the whole of it, in the order in which it is worked
// out. "The copy" is the database that was brought back, "the present one" is what it takes the place of.
//
// One idea stands behind all of it: the last thing that somebody did on purpose counts, in whichever of the two
// they did it. What nobody did on purpose, such as a row that is simply missing, is not taken over.
//
//	 1. People       Whoever deleted their account, in either, is gone. The others in the copy stay. Whoever is
//	                 only in the present one, with a confirmed address, comes over.
//	 2. Password     The newest.
//	 3. Address      The newest, looked at only when it is settled who is there and who moves where. If two want
//	                 the same: one who has it in the copy and never left it, before one who took it later; of two
//	                 who took it, the later one; and somebody new only if nobody else has it. Who loses goes back
//	                 to their address in the copy. Somebody new has none, and doesn't come over. All are named.
//	 4. Vault        One that was erased stays erased. Of the others the one with the newest keys counts, with
//	                 those keys, and the others end. Boxes in the copy of another vault, or of a key that isn't
//	                 there any more, go.
//	 5. Boxes        Those of the copy. What is newer comes back from the phones, which read everything again.
//	 6. Hold         The longer one: for 30 days after a device stopped something, nothing waits without its key.
//	 7. Waiting      A wish to erase or to delete waits on if its vault is still the one that counts and there is no
//	                 hold. A wish to change the address waits on if there is no hold and no newer change, and if
//	                 it wasn't dropped because somebody else had that address. Of two the newer one counts, but
//	                 deleting the account goes before erasing. The 14 days begin again, with a new notice. If
//	                 what ends a wish was done where nobody could know of it, the wish is named. So is whoever
//	                 erased one vault and has another here.
//	 8. Journal      What of both still says something about the result. So the next restore sees one history.
//	 9. Emails       Those that wait in the present database, and of each day's count the higher one.
//	10. Beside       A vault beside the account's (internal/vault/beside.go) is looked at by itself: what was erased or
//	                 joined stays gone, of the others the newest keys count, and one that only the present database has
//	                 comes over with its keys. A wish to erase it waits on, too. If it has taken its account's place in
//	                 the present one, it does so here.
//	11. The rest     The list of app versions and the notices in the app: as in the copy. Everybody signs in again.
//
// Without a present database there is only the copy, and the last thing done since is lost.

// side is what one of the two databases says about people. No box is read.
type side struct {
	people  map[string]*person
	lines   []line
	holds   map[string]time.Time
	removal map[string]wish // erase the vault, or delete the account
	address map[string]wish
	beside  map[string]*beside   // vaults beside the account's, by their own id
	kept    map[string]time.Time // for one whose own device stopped its erasing: until when, by place, also when it has moved since
}

// beside is a vault that stands beside its account's. Place is what it has in place of the account's id.
type beside struct {
	ID, Account, Place string
	Turn               int
	Keys               json.RawMessage // as a vault_put line has it
}

// accountOf takes the vault's own part off a place.
func accountOf(place string) string { account, _, _ := strings.Cut(place, "+"); return account }

type person struct {
	ID, Email, Password string
	Confirmed, Active   bool
	TokenVersion        int
	CreatedAt           time.Time
	Agreed              *string // the version of the Terms they agreed to. It is only ever set when the account is made
	VaultID             *string
	WriteTokenHash      []byte
	Keys                json.RawMessage // the vault as a vault_put line has it
}

// wish is something that waits 14 days.
type wish struct {
	User, What string // "vault" or "account", or the new address
	AskedAt    time.Time
}

// line is one line of the journal.
type line struct {
	User, Kind string
	State      json.RawMessage
	CreatedAt  time.Time
	present    bool // only the present database has it
}

func (x line) text(name string) string {
	var state map[string]any
	_ = json.Unmarshal(x.State, &state)
	s, _ := state[name].(string)
	return s
}

func (x line) onPurpose() bool {
	var state struct {
		OnPurpose bool `json:"on_purpose"`
	}
	return json.Unmarshal(x.State, &state) == nil && state.OnPurpose
}

// result is what has to be done to the copy.
type result struct {
	delete  []string           // accounts of the copy that go
	come    []*person          // accounts of the present database that come over
	changed map[string]*person // email, password and confirmed, of accounts of the copy
	vaults  map[string]line    // the vault_put of the present database that counts
	noVault []string           // accounts of the copy whose vault goes, also when another one comes
	erased  []line             // vault_removed lines that hold
	holds   map[string]time.Time
	removal []wish
	address []wish
	journal []line

	besideGone []string          // vaults beside of the copy that go, by their id
	besidePut  map[string]beside // those that come over, or have newer keys in the present one
	kept       map[string]time.Time
	turns      map[string]int // of those beside, by place, as in the present database

	hidden []string // addresses whose entries could be lost without a word, see lives.go
	notes  []string
}

func (r *result) say(n int, format string, names []string) {
	if n == 0 {
		return
	}
	text := fmt.Sprintf(format, n)
	if len(names) > 0 {
		slices.Sort(names)
		text += "\n  " + strings.Join(names, "\n  ")
	}
	r.notes = append(r.notes, text)
}

// decide works out the rules above. It changes nothing. common is the last moment up to which both
// know what people did.
func decide(here, there *side, common, now time.Time) *result {
	r := &result{changed: map[string]*person{}, vaults: map[string]line{}, holds: map[string]time.Time{}, besidePut: map[string]beside{}, kept: map[string]time.Time{}, turns: map[string]int{}}
	lines := oneHistory(here.lines, there.lines)
	newest := map[string]line{} // by kind and account
	for _, x := range lines {
		newest[x.Kind+" "+x.User] = x
	}

	// 1. People
	final := map[string]*person{}
	deleted := func(id string) bool { _, is := newest["account_deleted "+id]; return is }
	gone := 0
	for id, p := range here.people {
		if deleted(id) {
			r.delete, gone = append(r.delete, id), gone+1
			continue
		}
		q := *p
		if other := there.people[id]; other != nil {
			q.TokenVersion = max(q.TokenVersion, other.TokenVersion) // or a sign-in from since the copy could count again
		}
		final[id] = &q
	}
	var usedAgain []string
	for id, p := range there.people {
		switch {
		case here.people[id] != nil || !p.Confirmed:
		case deleted(id):
			if slices.ContainsFunc(lines, func(x line) bool { return x.User == id && x.CreatedAt.After(newest["account_deleted "+id].CreatedAt) }) {
				usedAgain = append(usedAgain, p.Email)
			}
		default:
			q := *p
			r.come = append(r.come, &q)
		}
	}
	slices.SortFunc(r.come, func(a, b *person) int { return a.CreatedAt.Compare(b.CreatedAt) })

	// A vault that the copy doesn't have may be older than the journal: its owner was left out once, and forgotten here.
	removed := map[string]bool{}
	for _, x := range lines {
		if x.Kind == "vault_removed" {
			removed[x.User+" "+x.text("vault_id")] = true
		}
	}
	for id, p := range there.people {
		old := here.people[id]
		if _, ok := newest["vault_put "+id]; ok || p.VaultID == nil || removed[id+" "+*p.VaultID] || old != nil && old.VaultID != nil {
			continue
		}
		x := line{User: id, Kind: "vault_put", State: p.Keys, CreatedAt: now, present: true}
		lines, newest["vault_put "+id] = append(lines, x), x
	}

	// 2. Password
	passwords := 0
	for id, p := range final {
		x, ok := newest["password_changed "+id]
		if !ok {
			continue
		}
		if password := x.text("password"); password != p.Password {
			p.Password, passwords = password, passwords+1
		}
		var state struct{ Verified bool }
		if json.Unmarshal(x.State, &state) == nil && state.Verified {
			p.Confirmed = true
		}
	}

	// 3. Address
	moved, kept := r.addresses(here, final, newest)
	var left []string
	taken := map[string]bool{}
	for _, p := range final {
		taken[p.Email] = p.Confirmed || taken[p.Email]
	}
	r.come = slices.DeleteFunc(r.come, func(p *person) bool {
		if taken[p.Email] {
			left = append(left, p.Email)
			return true
		}
		taken[p.Email], final[p.ID] = true, p
		return false
	})
	for id, p := range final {
		if !p.Confirmed && taken[p.Email] { // a sign-up that nobody confirmed gives way
			r.delete = append(r.delete, id)
			delete(final, id)
		} else if here.people[id] != nil {
			r.changed[id] = p
		}
	}

	// 4. Vault
	lines = underOnePlace(lines)
	lastOf := map[string]line{} // by account and vault: the last line about it
	puts := map[string][]line{} // by account, in order of time
	for _, x := range lines {
		if x.Kind == "vault_put" {
			puts[x.User] = append(puts[x.User], x)
		}
		if x.Kind == "vault_put" || x.Kind == "vault_removed" {
			lastOf[x.User+" "+x.text("vault_id")] = x
		}
	}
	erased := func(id, vault string) bool { return lastOf[id+" "+vault].Kind == "vault_removed" }
	vaultOf := map[string]string{} // the vault that counts, by account
	keys, without := 0, 0
	var replaced []line
	ended := map[string]bool{} // the vaults of those lines
	for id, p := range final {
		old := here.people[id]
		if old != nil && old.VaultID != nil {
			vaultOf[id] = *old.VaultID
			if erased(id, *old.VaultID) {
				delete(vaultOf, id)
			}
		}
		put, ok := line{}, false
		for _, x := range puts[id] {
			if !erased(id, x.text("vault_id")) {
				put, ok = x, true
			}
		}
		if ok { // whatever another vault still has to say ends here, also for the next restore
			ends := map[string]bool{}
			if old != nil && old.VaultID != nil {
				ends[*old.VaultID] = true
			}
			for _, x := range puts[id] {
				ends[x.text("vault_id")] = true
			}
			for _, vault := range slices.Sorted(maps.Keys(ends)) {
				if vault != put.text("vault_id") && !erased(id, vault) {
					state, _ := json.Marshal(map[string]any{"vault_id": vault, "on_purpose": false})
					ended[vault] = true
					replaced = append(replaced, line{User: id, Kind: "vault_removed", State: state, CreatedAt: put.CreatedAt})
				}
			}
		}
		if ok && put.present {
			vaultOf[id], r.vaults[id] = put.text("vault_id"), put
			keys++
			var state struct {
				Token []byte `json:"write_token_hash"`
			}
			_ = json.Unmarshal(put.State, &state)
			if old != nil && old.VaultID != nil && (*old.VaultID != vaultOf[id] || !bytes.Equal(state.Token, old.WriteTokenHash)) {
				r.hidden = append(r.hidden, p.Email)
			}
		}
		if old != nil && old.VaultID != nil && vaultOf[id] != *old.VaultID {
			r.noVault = append(r.noVault, id)
			if vaultOf[id] == "" {
				without++
			}
		}
	}

	// 6. Hold
	for _, s := range []*side{here, there} {
		for id, until := range s.holds {
			if final[id] != nil && until.After(r.holds[id]) {
				r.holds[id] = until
			}
		}
	}
	held := func(id string) bool { return r.holds[id].After(now) }

	// 7. Waiting
	removals, addresses := map[string]wish{}, map[string]wish{}
	var dropped []string
	// Whoever ended a wish knew of it, unless it was asked for in the other database after the two had parted.
	// A wish that both had was announced once more when the wrong copy came back.
	unknown := func(s *side, w wish) bool { return s == there || w.AskedAt.After(common) }
	for _, s := range []*side{here, there} {
		for id, w := range s.removal {
			p := final[id]
			if p == nil || s.people[id] == nil || s.people[id].VaultID == nil {
				continue
			}
			if held(id) || vaultOf[id] != *s.people[id].VaultID {
				if unknown(s, w) && (w.What == "account" || vaultOf[id] != "") {
					dropped = append(dropped, p.Email+wants[w.What])
				}
				continue
			}
			if old, ok := removals[id]; !ok || old.What == "vault" && (w.What == "account" || w.AskedAt.After(old.AskedAt)) {
				removals[id] = w
			}
		}
		for id, w := range s.address {
			p := final[id]
			if p == nil || w.What == p.Email {
				continue
			}
			ended := newest["email_changed "+id].CreatedAt.After(w.AskedAt) || newest["email_change_dropped "+id].CreatedAt.After(w.AskedAt)
			if ended || held(id) {
				if unknown(s, w) && (s == here || !ended) {
					dropped = append(dropped, p.Email+", who wanted another address")
				}
				continue
			}
			if old, ok := addresses[id]; !ok || w.AskedAt.After(old.AskedAt) {
				addresses[id] = w
			}
		}
	}
	for id, p := range final { // who erased one vault and has another here
		if q := there.people[id]; q == nil || q.VaultID != nil || vaultOf[id] == "" {
			continue
		}
		if x := newest["vault_removed "+id]; x.present && x.onPurpose() && x.CreatedAt.After(newest["vault_put "+id].CreatedAt) {
			dropped = append(dropped, p.Email+", who erased their entries")
		}
	}
	r.removal, r.address = slices.Collect(maps.Values(removals)), slices.Collect(maps.Values(addresses))

	// 10. Beside
	remains := r.besides(here, there, final, vaultOf, ended, lines)
	for _, s := range []*side{here, there} {
		for place, w := range s.removal {
			account, id, isBeside := strings.Cut(place, "+")
			if !isBeside || r.kept[place].After(now) {
				continue
			}
			if vaultOf[account] == id { // it has taken its account's place in the other
				w.User = account
			}
			if w.User == account && held(account) || w.User == place && !remains[place] {
				continue
			}
			if old, ok := removals[w.User]; !ok || old.What == "vault" && w.AskedAt.After(old.AskedAt) {
				removals[w.User] = w
			}
		}
	}
	r.removal = slices.Collect(maps.Values(removals))

	// 8. Journal
	for _, x := range lines {
		if place := x.User; place != accountOf(place) { // about one beside: only the last line of each says anything
			last := lastOf[place+" "+x.text("vault_id")]
			if final[accountOf(place)] != nil && x.CreatedAt.Equal(last.CreatedAt) && x.Kind == last.Kind && (x.Kind == "vault_removed" || remains[place]) {
				if x.Kind == "vault_removed" {
					r.erased = append(r.erased, x)
				}
				r.journal = append(r.journal, x)
			}
			continue
		}
		p, last := final[x.User], newest[x.Kind+" "+x.User]
		keep := p != nil && x.CreatedAt.Equal(last.CreatedAt)
		switch x.Kind {
		case "account_deleted":
			keep = keep || deleted(x.User) && x.CreatedAt.Equal(last.CreatedAt)
		case "email_changed":
			if keep && x.text("email") != p.Email {
				x.State, _ = json.Marshal(map[string]string{"email": p.Email})
				x.CreatedAt = x.CreatedAt.Add(time.Microsecond) // after the one that couldn't be
			}
		case "vault_removed":
			if keep = p != nil && erased(x.User, x.text("vault_id")); keep {
				r.erased = append(r.erased, x)
			}
		case "vault_put":
			keep = p != nil && x.text("vault_id") == vaultOf[x.User] && x.CreatedAt.Equal(lastOf[x.User+" "+vaultOf[x.User]].CreatedAt)
		}
		if keep {
			r.journal = append(r.journal, x)
		}
	}
	r.journal = append(r.journal, replaced...)

	r.say(gone, "%d accounts were deleted since the copy, and are gone.", nil)
	r.say(len(r.come), "%d accounts signed up since, and are taken over. Their entries come back from their phones.", nil)
	r.say(passwords, "%d accounts have a newer password than in the copy.", nil)
	r.say(moved, "%d accounts have a newer address than in the copy.", nil)
	r.say(without, "%d accounts erased their vault since.", nil)
	r.say(keys, "%d accounts have newer keys than in the copy, or a new vault.", nil)
	r.say(len(r.removal)+len(r.address), "%d wishes to erase, to delete or to change an address are waiting. Their 14 days begin again, with a new notice.", nil)
	r.say(len(left), "CHECK: %d accounts signed up since with an address that another account has. They are NOT taken over. If it is one person with two accounts, their entries are on their phone. Write to:", left)
	r.say(len(kept), "CHECK: %d accounts keep their address from the copy, because the newer one belongs to another account now. Write to both addresses:", kept)
	r.say(len(dropped), "CHECK: %d things that people asked for in one of the two don't hold, because in the other they stopped it, or have another vault or address. They were told that it would happen, or that it had. Write to:", dropped)
	r.say(len(usedAgain), "CHECK: %d accounts had been deleted before this copy, and were used again on the wrong one. They stay deleted. Write to:", usedAgain)
	return r
}

// underOnePlace writes a vault that has taken its account's place, in either of the two, under the account's id throughout.
// Its newest keys may have been written down in the other, where it still stood beside.
func underOnePlace(lines []line) []line {
	own := map[string]bool{}
	for _, x := range lines {
		if x.Kind == "vault_put" && x.User == accountOf(x.User) {
			own[x.User+"+"+x.text("vault_id")] = true
		}
	}
	lines = slices.Clone(lines)
	for i, x := range lines {
		if own[x.User] {
			lines[i].User = accountOf(x.User)
		}
	}
	return lines
}

// besides decides about the vaults beside the accounts'. It gives the places of those that stay beside.
func (r *result) besides(here, there *side, final map[string]*person, vaultOf map[string]string, ended map[string]bool, lines []line) map[string]bool {
	last, put := map[string]line{}, map[string]line{} // by the vault's id, under whichever place it was written down
	for _, x := range lines {
		switch id := x.text("vault_id"); x.Kind {
		case "vault_removed":
			last[id] = x
		case "vault_put":
			last[id], put[id] = x, x
		}
	}
	remains := map[string]bool{}
	for _, s := range []*side{here, there} {
		for id, b := range s.beside {
			if final[b.Account] == nil || vaultOf[b.Account] == id {
				continue // the account is gone, or this is its own vault by now
			}
			if last[id].Kind == "vault_removed" || ended[id] {
				if s == here {
					r.besideGone = append(r.besideGone, id)
				}
				continue
			}
			remains[b.Place] = true
			if s == there {
				r.turns[b.Place] = b.Turn
			}
			x, noted := put[id]
			switch {
			case noted && x.present:
				if old := here.beside[id]; old != nil && tokenIn(old.Keys) != tokenIn(x.State) {
					r.hidden = append(r.hidden, final[b.Account].Email)
				}
				b := *b
				b.Keys = x.State
				r.besidePut[id] = b
			case s == there && here.beside[id] == nil:
				r.besidePut[id] = *b
			}
		}
		for place, until := range s.kept {
			if until.After(r.kept[place]) {
				r.kept[place] = until
			}
		}
	}
	return remains
}

func tokenIn(keys json.RawMessage) string {
	var state struct {
		Token []byte `json:"write_token_hash"`
	}
	_ = json.Unmarshal(keys, &state)
	return string(state.Token)
}

var wants = map[string]string{"account": ", who wanted the account deleted", "vault": ", who wanted the entries erased"}

// addresses gives everybody in final their address (rule 3). Whoever can't have the newer one goes back to that of
// the copy, and those are all different. So each round sends at least one more back, and it ends.
func (r *result) addresses(here *side, final map[string]*person, newest map[string]line) (moved int, kept []string) {
	want, back := map[string]string{}, map[string]bool{}
	for id, p := range final {
		want[id] = p.Email
		if x, ok := newest["email_changed "+id]; ok {
			want[id], p.Confirmed = x.text("email"), true
		}
	}
	ids := slices.Sorted(maps.Keys(final))
	for again := true; again; {
		again = false
		owner := map[string]string{}
		for _, id := range ids {
			p := final[id]
			if !p.Confirmed {
				continue
			}
			address := want[id]
			if back[id] {
				address = here.people[id].Email
			}
			other, isTaken := owner[address]
			if !isTaken {
				owner[address] = id
				continue
			}
			loser := id
			if address == p.Email || address != final[other].Email && newest["email_changed "+id].CreatedAt.After(newest["email_changed "+other].CreatedAt) {
				owner[address], loser = id, other
			}
			back[loser], again = true, true
		}
	}
	for _, id := range ids {
		p := final[id]
		switch {
		case back[id]:
			kept = append(kept, p.Email+" (and not "+want[id]+")")
		case want[id] != p.Email:
			p.Email, moved = want[id], moved+1
		}
	}
	return moved, kept
}

// oneHistory puts the two journals together, in order of time. What both have is there once.
func oneHistory(here, there []line) []line {
	same := func(x line) string {
		return x.Kind + " " + x.User + " " + x.text("vault_id") + " " + x.CreatedAt.UTC().Format(time.RFC3339Nano)
	}
	known := map[string]bool{}
	list := slices.Clone(here)
	for _, x := range here {
		known[same(x)] = true
	}
	for _, x := range there {
		if !known[same(x)] {
			x.present = true
			list = append(list, x)
		}
	}
	slices.SortStableFunc(list, func(a, b line) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return list
}
