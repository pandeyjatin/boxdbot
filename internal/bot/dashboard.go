package bot

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"boxdbot/internal/store"

	"github.com/bwmarrin/discordgo"
)

const (
	loginCookie  = "boxdbot_login"
	loginTime    = 7 * 24 * time.Hour
	loginTries   = 10 // wrong passwords allowed per loginWindow, from everyone together
	loginWindow  = 10 * time.Minute
	dashboardURL = "/dashboard"
)

//go:embed dashboard.html
var dashboardHTML string

var dashboardPage = template.Must(template.New("dashboard").Funcs(template.FuncMap{"comma": comma, "count": count}).Parse(dashboardHTML))

// dashboard is a page for the bot's owner with its servers and how much it is used.
type dashboard struct {
	b   *Bot
	key []byte // signs login cookies

	mu     sync.Mutex
	wrong  int
	window time.Time // when the count of wrong passwords starts again
}

// serverRow is a server on the dashboard.
type serverRow struct {
	ID      string
	Name    string
	Icon    string
	Members int
	Linked  int
	Uses    int // commands in the last 30 days
	Off     bool
	Here    bool // false for one that is turned off and that the bot has left
}

func (s serverRow) Initial() string {
	for _, r := range s.Name {
		return strings.ToUpper(string(r))
	}
	return "?"
}

type dashboardView struct {
	Login     bool
	Problem   string
	Connected bool
	Server    *serverRow // the one the page is about, nil for all
	Servers   []serverRow
	Here, Off int
	Tiles     []tile // empty if the database can't be reached
	Charts    []columns
	Rankings  []bars
}

type tile struct{ Label, Value, Note string }

// analyse fills in everything that comes from the database, for one server or all.
// It returns the page's status.
func (d *dashboard) analyse(r *http.Request, v *dashboardView, guildID string) int {
	a, err := d.b.analytics.get(guildID, func() (store.Analytics, error) {
		d.b.saveUses(r.Context())
		return d.b.store.Analytics(r.Context(), guildID)
	})
	if err != nil {
		slog.Error("reading analytics", "err", err)
		v.Problem = strings.TrimSpace(v.Problem + " I couldn't read the database, so the analytics are missing.")
		return http.StatusInternalServerError
	}
	for i := range v.Servers {
		s := &v.Servers[i]
		s.Linked, s.Uses = a.Linked[s.ID], a.Uses[s.ID]
	}
	counted := "Last 30 days"
	if since := a.CountedFrom; !since.IsZero() && time.Since(since) < 30*24*time.Hour {
		counted = "Counted since " + since.Format("2 January")
	}
	days := overTime(columns{Title: "Commands per day", Note: counted, Unit: "command", Head: "Day", Counts: "Commands"},
		a.Days, 7, func(t time.Time) string { return t.Format("Mon 2 Jan") })
	weeks := overTime(columns{Title: "Films logged per week", Note: "Diary logs of linked members, last 12 weeks", Unit: "log", Head: "Week", Counts: "Logs"},
		a.Weeks, 3, func(t time.Time) string { return "Week of " + t.Format("2 Jan") })
	v.Charts = []columns{weeks, days}
	v.Rankings = []bars{
		ranked(bars{Title: "Most seen films", Note: "By number of linked members", Empty: "No films yet."}, a.Popular, func(s string) string { return s }),
		ranked(bars{Title: "Most used commands", Note: counted, Empty: "No commands counted yet."}, a.Commands, func(s string) string { return "/" + s }),
	}
	v.Tiles = []tile{
		{"Linked members", comma(a.Users), comma(a.RecentUsers) + " new in 30 days, " + comma(a.Imported) + " with a full history"},
		{"Active members", comma(a.Active), "Logged a film in 30 days"},
		{"Different films", comma(a.Films), "Seen " + count(a.Seen, "time") + " in all"},
		{"Diary logs", comma(a.Logs), comma(a.RecentLogs) + " in 30 days"},
		{"Reviews", comma(a.Reviews), "Among those logs"},
		{"Commands used", comma(days.Total), counted},
	}
	return http.StatusOK
}

func (b *Bot) dashboard() http.Handler {
	// The token is in the key so that a stolen cookie can't be used to guess the password.
	mac := hmac.New(sha256.New, []byte(b.cfg.Token))
	mac.Write([]byte("dashboard:" + b.cfg.DashboardPassword))
	d := &dashboard{b: b, key: mac.Sum(nil)}

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+dashboardURL, d.show)
	mux.HandleFunc("GET "+dashboardURL+"/server/{id}", d.showServer)
	mux.HandleFunc("GET "+dashboardURL+"/", back)
	mux.HandleFunc("POST "+dashboardURL+"/login", d.login)
	mux.HandleFunc("POST "+dashboardURL+"/logout", d.logout)
	mux.HandleFunc("POST "+dashboardURL+"/server", d.change)
	safe := http.NewCrossOriginProtection().Handler(mux) // other sites can't press the buttons
	return http.MaxBytesHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src https://cdn.discordapp.com; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Content-Type-Options", "nosniff")
		safe.ServeHTTP(w, r)
	}), 4096)
}

func back(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, dashboardURL, http.StatusSeeOther)
}

func writePage(w http.ResponseWriter, status int, v dashboardView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := dashboardPage.Execute(w, v); err != nil {
		slog.Debug("writing dashboard", "err", err) // the browser went away
	}
}

// ---- login ----

func (d *dashboard) sign(expires string) string {
	mac := hmac.New(sha256.New, d.key)
	mac.Write([]byte(expires))
	return hex.EncodeToString(mac.Sum(nil))
}

func (d *dashboard) loggedIn(r *http.Request) bool {
	c, err := r.Cookie(loginCookie)
	if err != nil {
		return false
	}
	expires, sig, _ := strings.Cut(c.Value, ".")
	if !hmac.Equal([]byte(sig), []byte(d.sign(expires))) {
		return false
	}
	at, err := strconv.ParseInt(expires, 10, 64)
	return err == nil && time.Now().Unix() < at
}

func setLogin(w http.ResponseWriter, r *http.Request, value string, age time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: loginCookie, Value: value, Path: dashboardURL, MaxAge: int(age.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https", // hosts handle TLS in front of the bot
	})
}

func (d *dashboard) login(w http.ResponseWriter, r *http.Request) {
	given, want := sha256.Sum256([]byte(r.PostFormValue("password"))), sha256.Sum256([]byte(d.b.cfg.DashboardPassword))
	d.mu.Lock()
	now := time.Now()
	if now.After(d.window) {
		d.wrong, d.window = 0, now.Add(loginWindow)
	}
	wait := d.window.Sub(now)
	blocked := d.wrong >= loginTries // even for the right password, or guessing could go on
	right := subtle.ConstantTimeCompare(given[:], want[:]) == 1
	if !blocked && !right {
		d.wrong++
	}
	d.mu.Unlock()
	switch {
	case blocked:
		mins := int(wait.Minutes()) + 1
		writePage(w, http.StatusTooManyRequests, dashboardView{Login: true, Problem: "Too many wrong passwords. Try again in " + plural(mins, "minute") + "."})
	case !right:
		slog.Warn("wrong dashboard password")
		writePage(w, http.StatusUnauthorized, dashboardView{Login: true, Problem: "That password is wrong."})
	default:
		expires := strconv.FormatInt(now.Add(loginTime).Unix(), 10)
		setLogin(w, r, expires+"."+d.sign(expires), loginTime)
		back(w, r)
	}
}

func (d *dashboard) logout(w http.ResponseWriter, r *http.Request) {
	setLogin(w, r, "", -time.Second)
	back(w, r)
}

// ---- servers ----

func (d *dashboard) show(w http.ResponseWriter, r *http.Request) {
	if !d.loggedIn(r) {
		writePage(w, http.StatusOK, dashboardView{Login: true})
		return
	}
	d.list(w, r, http.StatusOK, "")
}

// showServer is the page with one server's analytics.
func (d *dashboard) showServer(w http.ResponseWriter, r *http.Request) {
	if !d.loggedIn(r) {
		back(w, r)
		return
	}
	servers, _ := d.b.servers()
	at := slices.IndexFunc(servers, func(s serverRow) bool { return s.Here && s.ID == r.PathValue("id") })
	if at < 0 {
		d.list(w, r, http.StatusNotFound, "The bot isn't in that server.")
		return
	}
	v := dashboardView{Server: &servers[at]}
	status := d.analyse(r, &v, v.Server.ID)
	writePage(w, status, v)
}

func (d *dashboard) list(w http.ResponseWriter, r *http.Request, status int, problem string) {
	v := dashboardView{Problem: problem}
	v.Servers, v.Connected = d.b.servers()
	if got := d.analyse(r, &v, ""); got != http.StatusOK {
		status = got
	}
	for _, s := range v.Servers {
		if s.Here {
			v.Here++
			if s.Off {
				v.Off++
			}
		}
	}
	writePage(w, status, v)
}

func (d *dashboard) change(w http.ResponseWriter, r *http.Request) {
	if !d.loggedIn(r) {
		back(w, r)
		return
	}
	id, do := r.PostFormValue("server"), r.PostFormValue("do")
	servers, _ := d.b.servers()
	at := slices.IndexFunc(servers, func(s serverRow) bool { return s.ID == id })
	if at < 0 {
		d.list(w, r, http.StatusNotFound, "The bot is no longer in that server.")
		return
	}
	s := servers[at]
	var err error
	switch do {
	case "off", "on":
		err = d.b.setOff(r.Context(), s.ID, s.Name, do == "off")
	case "leave":
		if err = d.b.dg.GuildLeave(s.ID); err == nil {
			// Discord confirms with an event, which also deletes the server's data.
			// Don't wait for it to update the list.
			_ = d.b.dg.State.GuildRemove(&discordgo.Guild{ID: s.ID})
		}
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if err != nil {
		slog.Error("changing server", "guild", s.ID, "do", do, "err", err)
		d.list(w, r, http.StatusInternalServerError, fmt.Sprintf("That didn't work for %s, so nothing changed. The bot's log has the details.", s.Name))
		return
	}
	slog.Info("server changed from dashboard", "guild", s.ID, "do", do)
	back(w, r)
}

// servers lists the servers the bot is in, largest first, then those it has left
// that are still turned off. It also reports whether Discord has sent the list yet.
func (b *Bot) servers() ([]serverRow, bool) {
	b.mu.Lock()
	off := make(map[string]string, len(b.off))
	for id, name := range b.off {
		off[id] = name
	}
	b.mu.Unlock()

	var out []serverRow
	st := b.dg.State
	st.RLock()
	connected := st.User != nil
	for _, g := range st.Guilds {
		_, isOff := off[g.ID]
		s := serverRow{ID: g.ID, Name: g.Name, Members: g.MemberCount, Off: isOff, Here: true}
		if g.Icon != "" {
			s.Icon = g.IconURL("64")
		}
		if s.Name == "" { // its details arrive just after connecting
			s.Name = off[g.ID]
		}
		delete(off, g.ID)
		out = append(out, s)
	}
	st.RUnlock()
	for id, name := range off {
		out = append(out, serverRow{ID: id, Name: name, Off: true})
	}
	for i := range out {
		if out[i].Name == "" {
			out[i].Name = "Server " + out[i].ID
		}
	}
	slices.SortFunc(out, func(x, y serverRow) int {
		switch {
		case x.Here != y.Here:
			if x.Here {
				return -1
			}
			return 1
		case x.Members != y.Members:
			return y.Members - x.Members
		}
		return strings.Compare(strings.ToLower(x.Name)+x.ID, strings.ToLower(y.Name)+y.ID)
	})
	return out, connected
}

// isOff reports whether the owner has turned the bot off in a server.
func (b *Bot) isOff(guildID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, off := b.off[guildID]
	return off
}

func (b *Bot) setOff(ctx context.Context, guildID, name string, off bool) error {
	if err := b.store.SetGuildOff(ctx, guildID, name, off); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if off {
		b.off[guildID] = name
	} else {
		delete(b.off, guildID)
	}
	return nil
}
