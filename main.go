// Command boxdbot is a Discord bot for Letterboxd members.
package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"boxdbot/internal/bot"
	"boxdbot/internal/config"
	"boxdbot/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if cfg.Port != "" {
		if err := servePing(cfg.Port); err != nil {
			return err
		}
	}
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := bot.Run(ctx, cfg, st); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// servePing answers every request with "ok". Free web hosts need a listening port
// and put a service to sleep unless something requests a page regularly.
func servePing(port string) error {
	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return err
	}
	srv := &http.Server{
		ReadTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("ok\n"))
		}),
	}
	go func() { slog.Error("ping page stopped", "err", srv.Serve(ln)) }()
	return nil
}
