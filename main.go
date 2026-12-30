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
	"boxdbot/internal/legal"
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
	web := http.NewServeMux()
	web.HandleFunc("/", ping)
	web.Handle("GET /{$}", bot.Home(cfg))
	legal.Register(web)
	if cfg.Port != "" {
		if err := serve(cfg.Port, web); err != nil {
			return err
		}
	} else if cfg.DashboardPassword != "" {
		slog.Warn("DASHBOARD_PASSWORD is set but PORT is not, so there is no dashboard")
	}
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := bot.Run(ctx, cfg, st, web); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// ping answers "ok". Free web hosts need a listening port and put a service to
// sleep unless something requests a page regularly.
func ping(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte("ok\n"))
}

func serve(port string, h http.Handler) error {
	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return err
	}
	srv := &http.Server{ReadTimeout: 10 * time.Second, Handler: h}
	go func() { slog.Error("web server stopped", "err", srv.Serve(ln)) }()
	return nil
}
