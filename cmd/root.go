// Package cmd implements the announce command line: `serve` (the default)
// and `version`.
package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/RPCU/announce/internal/auth"
	"github.com/RPCU/announce/internal/config"
	"github.com/RPCU/announce/internal/discord"
	"github.com/RPCU/announce/internal/message"
	"github.com/RPCU/announce/internal/server"
)

// Version and Commit are set at build time with -ldflags -X.
var (
	Version = "dev"
	Commit  = "unknown"
)

// Execute runs the command named by args and returns the process exit code.
func Execute(args []string) int {
	command := "serve"
	if len(args) > 0 {
		command = args[0]
	}
	switch command {
	case "serve":
		log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
		if err := serve(log); err != nil {
			log.Error("stopped", "error", err)
			return 1
		}
		return 0
	case "version":
		fmt.Printf("announce %s (%s)\n", Version, Commit)
		return 0
	default:
		fmt.Fprintln(os.Stderr, "Usage: announce [serve|version]\n\nSettings are ANNOUNCE_* environment variables, see the README.")
		return 2
	}
}

func newServer(ctx context.Context, cfg config.Config, log *slog.Logger) (*server.Server, error) {
	if cfg.Demo {
		// Nothing runs the poster: the demo sends nothing.
		store := message.Demo(time.Now())
		return server.New(cfg, log, store, discord.New(store, log), nil)
	}
	store, err := message.Open(cfg.DataFile)
	if err != nil {
		return nil, err
	}
	a, err := auth.New(cfg, log)
	if err != nil {
		return nil, err
	}
	if cfg.Webhook != "" {
		if address, err := discord.Hook(cfg.Webhook); err != nil {
			// The homepage's messages matter more than Discord: keep going.
			log.Warn("ANNOUNCE_DISCORD_WEBHOOK is ignored", "error", err)
			cfg.Webhook = ""
		} else if err := store.Update(func(d *message.Data) error { d.SetWebhook(address); return nil }); err != nil {
			return nil, err
		}
	}
	chat := discord.New(store, log)
	go chat.Run(ctx)
	return server.New(cfg, log, store, chat, a)
}

func serve(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	srv, err := newServer(ctx, cfg, log)
	if err != nil {
		return err
	}
	h := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errCh := make(chan error, 1)
	go func() { errCh <- h.ListenAndServe() }()
	log.Info("serving", "addr", h.Addr, "demo", cfg.Demo, "version", Version, "commit", Commit)
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdown, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	return h.Shutdown(shutdown)
}
