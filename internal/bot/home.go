package bot

import (
	"context"
	_ "embed"
	"encoding/base64"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"boxdbot/internal/config"
	"boxdbot/internal/tmdb"
)

const (
	// Add Reactions, View Channel, Send Messages, Embed Links, Attach Files and
	// Read Message History, as in the README.
	invitePermissions = "117824"

	posterPages = 3 // of 20
	posterAge   = 24 * time.Hour
	posterRetry = 5 * time.Minute // after TMDB failed
)

//go:embed home.html
var homeHTML string

var homePage = template.Must(template.New("home").Funcs(template.FuncMap{"image": tmdb.ImageURL}).Parse(homeHTML))

// home is the public front page.
type home struct {
	tmdb   *tmdb.Client
	invite string
	prefix string

	mu      sync.Mutex
	posters []string // paths, see tmdb.ImageURL
	next    time.Time
}

// Home returns the public front page. It needs neither Discord nor the database,
// so it works while the bot is still starting.
func Home(cfg config.Config) http.Handler {
	return &home{tmdb: tmdb.New(cfg.TMDBKey), invite: inviteURL(cfg.Token), prefix: cfg.Prefix}
}

// inviteURL is where people add the bot to a server. A token starts with the bot's
// ID, which is public; nothing else of it may end up here. It is empty if the token
// has another form.
func inviteURL(token string) string {
	first, _, _ := strings.Cut(token, ".")
	id, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(first, "="))
	if err != nil {
		return ""
	}
	if _, err := strconv.ParseUint(string(id), 10, 64); err != nil {
		return ""
	}
	return "https://discord.com/oauth2/authorize?client_id=" + string(id) + "&scope=bot+applications.commands&permissions=" + invitePermissions
}

// wall returns the posters for the background, asking TMDB once a day. If that
// fails the page has older ones, or none.
func (h *home) wall(ctx context.Context) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.tmdb.Enabled() || time.Now().Before(h.next) {
		return h.posters
	}
	// Whoever asked may leave, but the next visitor needs the posters too.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	posters, err := h.tmdb.TopPosters(ctx, posterPages)
	if err != nil {
		slog.Warn("no new posters for the front page", "err", err)
		h.next = time.Now().Add(posterRetry)
		return h.posters
	}
	h.posters, h.next = posters, time.Now().Add(posterAge)
	return h.posters
}

func (h *home) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	type row struct{ Name, Desc string }
	v := struct {
		Invite, Prefix string
		Posters        []string
		Commands       []row
	}{Invite: h.invite, Prefix: h.prefix, Posters: h.wall(r.Context())}
	for _, c := range commands() {
		v.Commands = append(v.Commands, row{c.name, c.desc})
	}
	head := w.Header()
	head.Set("Content-Type", "text/html; charset=utf-8")
	head.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src https://image.tmdb.org; frame-ancestors 'none'; base-uri 'none'")
	head.Set("Referrer-Policy", "no-referrer")
	head.Set("X-Content-Type-Options", "nosniff")
	if err := homePage.Execute(w, v); err != nil {
		slog.Debug("writing front page", "err", err) // the browser went away
	}
}
