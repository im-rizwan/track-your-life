// Package app puts the parts together. It is the only place that knows all of them.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"muhasabah/server/internal/accounts"
	"muhasabah/server/internal/catalogue"
	"muhasabah/server/internal/mail"
	"muhasabah/server/internal/platform"
	"muhasabah/server/internal/vault"
	"muhasabah/server/migrations"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// App is the whole server, ready to answer.
type App struct {
	Handler http.Handler
	Jobs    *platform.Jobs
	Mail    *mail.Service

	web      *platform.Web
	log      *slog.Logger
	accounts *accounts.Service
	pools    []*pgxpool.Pool
	stop     context.CancelFunc
	loops    sync.WaitGroup
}

// New connects the parts. sender is how emails leave; nil means the service in the settings.
func New(ctx context.Context, cfg platform.Config, log *slog.Logger, sender mail.Sender) (*App, error) {
	a := &App{log: log}
	open := func(address string, most int32) *pgxpool.Pool {
		pool, err := platform.OpenDatabase(ctx, address, most)
		if err != nil {
			log.Error("database settings", "why", platform.SafeError(err))
			return nil
		}
		a.pools = append(a.pools, pool)
		return pool
	}
	accountsDB, vaultDB := open(cfg.Databases.Accounts, 8), open(cfg.Databases.Vault, 8)
	catalogueDB, mailDB, platformDB := open(cfg.Databases.Catalogue, 2), open(cfg.Databases.Mail, 4), open(cfg.Databases.Platform, 6)
	if len(a.pools) != 5 {
		a.Close()
		return nil, errSettings
	}
	for _, pool := range a.pools {
		if err := platform.WaitForDatabase(ctx, pool); err != nil {
			a.Close()
			return nil, err
		}
	}

	// A copy that was only put into a database would bring back deleted accounts and old passwords.
	var copied bool
	if err := platformDB.QueryRow(ctx, `SELECT copied_at IS NOT NULL FROM platform.meta`).Scan(&copied); err != nil || copied {
		a.Close()
		if err == nil {
			err = errors.New("this database is a copy that isn't ready. Run `backup play-back` first, see README.md")
		}
		return nil, err
	}

	// With a table or a column missing, a part of the requests would fail while the rest looks fine.
	missing, err := platform.NotRun(ctx, platformDB, migrations.Files)
	var refused *pgconn.PgError
	if errors.As(err, &refused) && refused.Code == "42501" { // not even the file that lets this user look has run
		missing, err = "010_newest.sql", nil
	}
	if err != nil || missing != "" {
		a.Close()
		if err == nil {
			err = fmt.Errorf("%s hasn't run in this database. Run `migrate` first, see README.md", missing)
		}
		return nil, err
	}

	if sender == nil {
		sender = mail.NewEmailJS(cfg.EmailJS)
		if cfg.EmailOff {
			sender = mail.Off{}
		}
	}
	limits := platform.NewLimiter(platformDB, cfg.JWTSecret, cfg.StrictLimits)
	a.Mail = mail.New(mailDB, log, sender, cfg.EmailsPerMonth, cfg.EmailEvery)
	locked := vault.New(cfg, vaultDB, log, limits, a.Mail.Wake)
	people := accounts.New(cfg, accountsDB, log, limits, a.Mail, locked)
	a.accounts = people
	locked.Connect(people)

	web := &platform.Web{Config: cfg, Log: log, Mux: http.NewServeMux(),
		General: platform.NewGeneralLimiter(cfg.LimitWindow, cfg.LimitSignedIn, cfg.LimitAddress, people.AccountOf)}
	health(web, platformDB)
	people.Routes(web)
	locked.Routes(web)
	same, err := catalogue.New(catalogueDB)
	if err != nil {
		a.Close()
		return nil, err
	}
	same.Routes(web)
	tooOld(web)
	web.Handle("/", func(w http.ResponseWriter, r *http.Request) error {
		platform.NotFoundPage(w, r)
		return nil
	})
	a.Handler, a.web = web, web

	a.Jobs = &platform.Jobs{Log: log, List: []platform.Job{
		{Name: "clean limits", Every: 20 * time.Hour, DB: platformDB, Run: limits.Clean},
		{Name: "watch size", Every: 6 * time.Hour, DB: platformDB, Run: func(ctx context.Context) error {
			return platform.WatchSize(ctx, platformDB, log, cfg.DatabaseMaxBytes)
		}},
		{Name: "clean journal", Every: 20 * time.Hour, DB: platformDB, Run: func(ctx context.Context) error { return platform.CleanJournal(ctx, platformDB) }},
		{Name: "clean mail", Every: 20 * time.Hour, DB: mailDB, Run: a.Mail.Clean},
		{Name: "clean accounts", Every: 20 * time.Hour, DB: accountsDB, Run: people.Clean},
		{Name: "clean vault", Every: 20 * time.Hour, DB: vaultDB, Run: locked.Clean},
		{Name: "waiting addresses", Every: 50 * time.Minute, DB: accountsDB, Run: people.ChangeWaitingEmails},
		{Name: "waiting removals", Every: 50 * time.Minute, DB: vaultDB, Run: locked.RemoveDue},
	}}
	return a, nil
}

// Start begins the work that isn't an answer to a request: notices and daily jobs.
func (a *App) Start() {
	ctx, stop := context.WithCancel(context.Background())
	a.stop = stop
	a.loops.Add(2)
	go a.Mail.Loop(ctx, &a.loops)
	go a.Jobs.Loop(ctx, &a.loops)
}

// Close lets running work finish and gives the connections back.
func (a *App) Close() {
	if a.Mail != nil {
		a.Mail.Finish()
	}
	if a.stop != nil {
		a.stop()
	}
	a.loops.Wait()
	for _, pool := range a.pools {
		pool.Close()
	}
}

// Settle waits for emails that are sent after an answer went out. For tests.
func (a *App) Settle() { a.Mail.Settle() }

// Patterns lists the requests that this server knows, for a test that compares them with openapi.yaml.
func (a *App) Patterns() []string { return a.web.Patterns }
