// load lets made-up people log and read for a while, as the app does, and says how long the answers took:
// of 30 requests 10 replace Now, one is a day's save of ten records, and the rest read.
//
//	go run ./tests/load URL DATABASE_URL PEOPLE SECONDS REQUESTS_A_SECOND
//
// JWT_SECRET must be the server's. The database's name must end in _test, because it adds people there.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type person struct {
	access, token, cursor string
	tag                   any        // of Now
	mu                    sync.Mutex // one phone, one request at a time
}

var (
	address string
	client  = &http.Client{Timeout: time.Minute, Transport: &http.Transport{MaxIdleConnsPerHost: 200}}
	text    = base64.StdEncoding.EncodeToString
)

func random(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

func (p *person) call(method, path string, body any) (int, map[string]any) {
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest(method, address+"/api/v2"+path, bytes.NewReader(raw))
	if err != nil {
		return 0, nil
	}
	for name, value := range map[string]string{"Authorization": "Bearer " + p.access, "Vault-Write-Token": p.token, "Vault-After": p.cursor, "Content-Type": "application/json"} {
		req.Header.Set(name, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil
	}
	defer resp.Body.Close()
	raw, _ = io.ReadAll(resp.Body)
	var answer struct{ Data map[string]any }
	_ = json.Unmarshal(raw, &answer)
	return resp.StatusCode, answer.Data
}

func main() {
	if len(os.Args) != 6 || !strings.HasSuffix(os.Args[2], "_test") {
		fmt.Fprintln(os.Stderr, "use: load URL DATABASE_URL PEOPLE SECONDS REQUESTS_A_SECOND, with a database that ends in _test")
		os.Exit(1)
	}
	address = os.Args[1]
	count, _ := strconv.Atoi(os.Args[3])
	seconds, _ := strconv.Atoi(os.Args[4])
	rate, _ := strconv.Atoi(os.Args[5])
	people, err := makePeople(os.Args[2], max(count, 1))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	var mu sync.Mutex
	var took []time.Duration
	failed := map[int]int{}
	var wait sync.WaitGroup
	tick := time.NewTicker(time.Second / time.Duration(max(rate, 1)))
	end := time.Now().Add(time.Duration(seconds) * time.Second)
	for i := 0; time.Now().Before(end); i++ {
		<-tick.C
		p := people[i%len(people)]
		wait.Go(func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			at := time.Now()
			var status int
			var data map[string]any
			switch {
			case i%30 == 1:
				changes := []any{}
				for range 10 {
					changes = append(changes, map[string]any{"id": base64.RawURLEncoding.EncodeToString(random(16)), "base": 0, "keyNumber": 1, "box": text(random(4096))})
				}
				status, _ = p.call("POST", "/records", map[string]any{"changes": changes})
			case i%3 == 0:
				if status, data = p.call("PUT", "/now", map[string]any{"base": p.tag, "keyNumber": 1, "box": text(random(16384))}); status == 200 {
					p.tag = data["tag"]
				}
			default:
				if status, data = p.call("GET", "/records", nil); status == 200 {
					p.cursor, _ = data["cursor"].(string)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			took = append(took, time.Since(at))
			if status != 200 {
				failed[status]++
			}
		})
	}
	wait.Wait()
	slices.Sort(took)
	at := func(percent int) time.Duration { return took[(len(took)-1)*percent/100].Round(time.Millisecond) }
	fmt.Printf("%d requests, failed %v, half under %v, 95%% under %v, slowest %v\n", len(took), failed, at(50), at(95), at(100))
}

// makePeople adds them straight to the database, because signing up is slow on purpose.
func makePeople(database string, count int) ([]*person, error) {
	ctx := context.Background()
	db, err := pgxpool.New(ctx, database)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	people := make([]*person, count)
	for i := range people {
		id, session := platform.NewUUID(), platform.NewUUID()
		if _, err := db.Exec(ctx, `INSERT INTO accounts.account (id, email, password, email_verified) VALUES ($1, $1 || '@example.com', 'x', true)`, id); err != nil {
			return nil, err
		}
		if _, err := db.Exec(ctx, `INSERT INTO accounts.session (id, user_id, token_hash, expires_at) VALUES ($1, $2, $3, now() + interval '7 days')`, session, id, random(32)); err != nil {
			return nil, err
		}
		access, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"userId": id, "sid": session, "tv": 0, "exp": time.Now().Add(time.Hour).Unix()}).
			SignedString([]byte(os.Getenv("JWT_SECRET")))
		if err != nil {
			return nil, err
		}
		token := random(32)
		hash := sha256.Sum256(token)
		people[i] = &person{access: access, token: text(token), cursor: "0"}
		if status, _ := people[i].call("PUT", "/vault", map[string]any{"replaces": nil, "vaultId": platform.NewUUID(), "keyNumber": 1,
			"recoveryWrap": text(random(61)), "previousWrap": nil, "writeTokenHash": text(hash[:])}); status != 201 {
			return nil, fmt.Errorf("a vault wasn't made: %d", status)
		}
	}
	return people, nil
}
