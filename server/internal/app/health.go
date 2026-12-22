package app

import (
	"context"
	"errors"
	"net/http"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5/pgxpool"
)

var errSettings = errors.New("a database address in the settings can't be read")

// health adds the requests that only ask whether the server is well. The hosting company uses the
// first one. It doesn't look at the database, so that a short database problem doesn't restart the
// server over and over.
func health(web *platform.Web, db *pgxpool.Pool) {
	started := time.Now()
	stamp := func() platform.Time { return platform.Time(time.Now()) }

	web.Handle("GET /health", func(w http.ResponseWriter, r *http.Request) error {
		return platform.WriteJSON(w, 200, map[string]any{"status": "ok", "timestamp": stamp()})
	})
	web.Handle("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) error {
		return platform.WriteJSON(w, 200, map[string]any{"status": "ok", "timestamp": stamp(), "uptime": time.Since(started).Seconds()})
	})
	web.Handle("GET /api/v1/health/db", func(w http.ResponseWriter, r *http.Request) error {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		if db.Ping(ctx) != nil {
			return platform.WriteJSON(w, 503, map[string]any{"status": "error", "database": "disconnected", "timestamp": stamp()})
		}
		return platform.WriteJSON(w, 200, map[string]any{"status": "ok", "database": "connected", "timestamp": stamp()})
	})
}
