// Package catalogue answers with what is the same for everyone: surahs, countries, the app's own
// lists, the oldest app version that still works, and notices. No session is needed.
//
// The lists are in catalogue.json. Raise its version with every change. A key never changes, also
// when the name does, because the entries on people's phones hold the key.
package catalogue

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed catalogue.json
var file []byte

type item struct {
	Key                string   `json:"key"`
	Name               string   `json:"name"`
	ArabicText         *string  `json:"arabicText,omitempty"`
	RequiresRakahCount *bool    `json:"requiresRakahCount,omitempty"`
	Retired            bool     `json:"retired,omitempty"`
	FormerNames        []string `json:"formerNames,omitempty"`
	FormerIDs          []string `json:"formerIds,omitempty"`
}

type lists struct {
	Version   int               `json:"version"`
	Surahs    json.RawMessage   `json:"surahs"`
	Juzz      json.RawMessage   `json:"juzz"`
	Countries json.RawMessage   `json:"countries"`
	Choices   map[string][]item `json:"choices"`
	Lists     map[string][]item `json:"lists"`
}

// Service is this part of the server.
type Service struct {
	db   *pgxpool.Pool
	body []byte
	etag string

	mu     sync.Mutex
	info   *appInfo
	infoAt time.Time
}

// New reads the file, and the ids that the old server gave the same items.
func New(ctx context.Context, db *pgxpool.Pool, log *slog.Logger) (*Service, error) {
	var all lists
	if err := json.Unmarshal(file, &all); err != nil {
		return nil, err
	}
	if err := addFormerIDs(ctx, db, &all); err != nil {
		// Only a move needs them, so everything else goes on without.
		log.Error("the catalogue has no former ids", "why", platform.SafeError(err))
	}
	for _, group := range all.Lists {
		for i := range group {
			group[i].FormerNames = nil // only needed to find the ids
		}
	}
	body, err := json.Marshal(map[string]any{"success": true, "data": all})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	return &Service{db: db, body: body, etag: `"` + hex.EncodeToString(sum[:12]) + `"`}, nil
}

// formerItems reads the built-in items of the old server's tables. Temporary: goes away with them.
const formerItems = `SELECT list, id, name FROM catalogue.former_item`

func addFormerIDs(ctx context.Context, db *pgxpool.Pool, all *lists) error {
	rows, err := db.Query(ctx, formerItems)
	if err != nil {
		return err
	}
	type former struct{ List, ID, Name string }
	olds, err := pgx.CollectRows(rows, pgx.RowToStructByPos[former])
	if err != nil {
		return err
	}
	for _, old := range olds {
		for _, group := range []map[string][]item{all.Choices, all.Lists} {
			for i := range group[old.List] {
				x := &group[old.List][i]
				if x.called(old.Name) {
					x.FormerIDs = append(x.FormerIDs, old.ID)
				}
			}
		}
	}
	return nil
}

// called says whether the old server had this item under a name. Choices are named by their key there.
func (x *item) called(name string) bool {
	if name == x.Key || strings.EqualFold(name, x.Name) {
		return true
	}
	for _, n := range x.FormerNames {
		if strings.EqualFold(name, n) {
			return true
		}
	}
	return false
}

// Routes adds this part's requests to the server.
func (s *Service) Routes(web *platform.Web) {
	web.Handle("GET /api/v2/catalogue", s.catalogue)
	web.Handle("GET /api/v2/app", s.app)
}

func (s *Service) catalogue(w http.ResponseWriter, r *http.Request) error {
	h := w.Header()
	h.Set("Cache-Control", "public, max-age=3600")
	h.Set("ETag", s.etag)
	for _, tag := range strings.Split(r.Header.Get("If-None-Match"), ",") {
		if tag = strings.TrimPrefix(strings.TrimSpace(tag), "W/"); tag == s.etag || tag == "*" {
			w.WriteHeader(http.StatusNotModified)
			return nil
		}
	}
	h.Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(s.body)
	return nil
}

type notice struct {
	ID    string         `json:"id"`
	Text  string         `json:"text"`
	Until *platform.Time `json:"until"`
}

type appInfo struct {
	OldestAllowed map[string]string `json:"oldestAllowed"`
	ServerTime    platform.Time     `json:"serverTime"`
	Notices       []notice          `json:"notices"`
}

// Every app asks this at every start, so the answer is kept for a few minutes.
const infoAge = 5 * time.Minute

func (s *Service) app(w http.ResponseWriter, r *http.Request) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.info == nil || time.Since(s.infoAt) > infoAge {
		info, err := s.readInfo(r.Context())
		if err != nil {
			return err
		}
		s.info, s.infoAt = info, time.Now()
	}
	answer := *s.info
	answer.ServerTime = platform.Time(time.Now())
	return platform.OK(w, answer, "")
}

func (s *Service) readInfo(ctx context.Context) (*appInfo, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var ios, android, web string
	if err := s.db.QueryRow(ctx, `SELECT oldest_ios, oldest_android, oldest_web FROM catalogue.app_info`).Scan(&ios, &android, &web); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `SELECT id, body, shown_until FROM catalogue.notice
		WHERE shown_from <= now() AND (shown_until IS NULL OR shown_until > now()) ORDER BY shown_from, id`)
	if err != nil {
		return nil, err
	}
	notices := []notice{}
	var id, text string
	var until *time.Time
	if _, err := pgx.ForEachRow(rows, []any{&id, &text, &until}, func() error {
		notices = append(notices, notice{id, text, platform.TimeOrNull(until)})
		return nil
	}); err != nil {
		return nil, err
	}
	return &appInfo{OldestAllowed: map[string]string{"ios": ios, "android": android, "web": web}, Notices: notices}, nil
}
