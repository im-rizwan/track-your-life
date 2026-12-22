// The server. It reads its settings from the environment (see README.md), starts the parts and
// answers until it is told to stop.
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"muhasabah/server/internal/app"
	"muhasabah/server/internal/platform"
)

func main() {
	log := platform.NewLogger(os.Stdout)
	cfg, err := platform.LoadConfig()
	if err != nil {
		log.Error("the settings are not right", "why", err.Error())
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	a, err := app.New(ctx, cfg, log, nil)
	if err != nil {
		log.Error("the server can't start", "why", platform.SafeError(err))
		os.Exit(1)
	}
	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           a.Handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      150 * time.Second, // the old server may need a minute to wake up
		IdleTimeout:       65 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	a.Start()
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	log.Info("started", "mode", cfg.Mode, "port", cfg.Port)

	select {
	case err := <-failed:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("the server stopped by itself", "why", platform.SafeError(err))
			os.Exit(1)
		}
	case <-ctx.Done():
	}
	// Finish what is being answered, then what is being sent, then stop. Render waits 30 seconds.
	enough, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = server.Shutdown(enough)
	a.Close()
	log.Info("stopped")
}
