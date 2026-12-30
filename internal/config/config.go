// Package config reads the bot's settings from the environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Token       string
	TMDBKey     string
	Prefix      string
	DatabaseURL string
	Port        string // serve the ping page here; empty means no web server
	Poll        time.Duration
	DevGuildID  string

	DashboardPassword string // empty means no dashboard
}

// Load reads .env (if there is one) and then the environment, which wins.
func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("reading .env: %w", err)
	}
	c := Config{
		Token:       strings.TrimSpace(os.Getenv("DISCORD_TOKEN")),
		TMDBKey:     strings.TrimSpace(os.Getenv("TMDB_KEY")),
		Prefix:      get("PREFIX", "b."),
		DatabaseURL: strings.TrimSpace(os.Getenv("DATABASE_URL")),
		Port:        strings.TrimSpace(os.Getenv("PORT")),
		DevGuildID:  strings.TrimSpace(os.Getenv("DEV_GUILD_ID")),

		DashboardPassword: strings.TrimSpace(os.Getenv("DASHBOARD_PASSWORD")),
	}
	if c.Token == "" {
		return c, errors.New("DISCORD_TOKEN is not set (copy .env.example to .env and fill it in)")
	}
	if c.DatabaseURL == "" {
		return c, errors.New("DATABASE_URL is not set (a Postgres connection string, see README.md)")
	}
	if n := len(c.DashboardPassword); n > 0 && n < 12 { // the page is on the public internet
		return c, errors.New("DASHBOARD_PASSWORD must be at least 12 characters")
	}
	mins, err := strconv.Atoi(get("POLL_MINUTES", "30"))
	if err != nil || mins < 5 {
		return c, errors.New("POLL_MINUTES must be a whole number, 5 or more")
	}
	c.Poll = time.Duration(mins) * time.Minute
	return c, nil
}

func get(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}
