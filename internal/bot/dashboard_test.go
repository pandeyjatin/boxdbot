package bot

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

const testPassword = "correct horse battery"

// browser visits the dashboard as a person would, keeping cookies.
type browser struct {
	t    *testing.T
	w    *world
	url  string
	http *http.Client
}

func (w *world) browser() *browser {
	w.cfg.Token, w.cfg.DashboardPassword = "token", testPassword
	srv := httptest.NewServer(w.dashboard())
	w.t.Cleanup(srv.Close)
	return newBrowser(w, srv.URL)
}

func newBrowser(w *world, url string) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{w.t, w, url, &http.Client{Jar: jar}}
}

func (b *browser) do(r *http.Request) (int, string) {
	b.t.Helper()
	b.w.analytics.clear() // it is kept for a minute
	res, err := b.http.Do(r)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(body)
}

func (b *browser) get() string {
	b.t.Helper()
	_, body := b.open("")
	return body
}

func (b *browser) open(path string) (int, string) {
	b.t.Helper()
	r, _ := http.NewRequest("GET", b.url+"/dashboard"+path, nil)
	return b.do(r)
}

func (b *browser) post(path string, form ...string) (int, string) {
	b.t.Helper()
	v := url.Values{}
	for i := 0; i < len(form); i += 2 {
		v.Set(form[i], form[i+1])
	}
	r, _ := http.NewRequest("POST", b.url+"/dashboard/"+path, strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return b.do(r)
}

func (w *world) join(id, name string, members int) {
	if err := w.dg.State.GuildAdd(&discordgo.Guild{ID: id, Name: name, MemberCount: members}); err != nil {
		w.t.Fatal(err)
	}
}

func TestDashboardLogin(t *testing.T) {
	w := newWorld(t)
	b := w.browser()
	w.dg.State.User = &discordgo.User{ID: "bot"}
	w.join(guild, "Film Club", 40)

	if got := b.get(); strings.Contains(got, "Film Club") || !strings.Contains(got, "Dashboard password") {
		t.Fatalf("not asked to log in: %s", got)
	}
	if _, got := b.post("server", "server", guild, "do", "off"); strings.Contains(got, "Film Club") || w.isOff(guild) {
		t.Fatal("changed a server without logging in")
	}
	if code, got := b.post("login", "password", "nope"); code != 401 || !strings.Contains(got, "password is wrong") {
		t.Fatalf("wrong password: %d %s", code, got)
	}
	if _, got := b.post("login", "password", testPassword); !strings.Contains(got, "Film Club") {
		t.Fatalf("logging in: %s", got)
	}

	// Another site can't use the login.
	r, _ := http.NewRequest("POST", b.url+"/dashboard/server", strings.NewReader("do=off&server="+guild))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://evil.example")
	if code, _ := b.do(r); code != 403 || w.isOff(guild) {
		t.Errorf("request from another site: %d", code)
	}

	// Cookies that were altered, have expired or were made with another password.
	d := &dashboard{b: w.Bot, key: []byte("other")}
	u, _ := url.Parse(b.url + "/dashboard")
	good := b.http.Jar.Cookies(u)[0].Value
	_, sig, _ := strings.Cut(good, ".")
	for _, v := range []string{"", ".", "99999999999." + sig, "99999999999." + d.sign("99999999999")} {
		x := newBrowser(w, b.url)
		x.http.Jar.SetCookies(u, []*http.Cookie{{Name: loginCookie, Value: v}})
		if strings.Contains(x.get(), "Film Club") {
			t.Errorf("cookie %q let someone in", v)
		}
	}
	old := httptest.NewRequest("GET", "/dashboard", nil)
	old.AddCookie(&http.Cookie{Name: loginCookie, Value: "1000." + d.sign("1000")})
	if d.loggedIn(old) {
		t.Error("an expired cookie works")
	}

	if _, got := b.post("logout"); strings.Contains(got, "Film Club") {
		t.Error("still logged in after logging out")
	}
	for range loginTries {
		b.post("login", "password", "nope")
	}
	if code, _ := b.post("login", "password", testPassword); code != 429 {
		t.Errorf("guessing is not limited: %d", code)
	}
}

func TestAxisTop(t *testing.T) {
	for n, want := range map[int]int{0: 2, 2: 2, 3: 4, 9: 10, 10: 10, 11: 20, 41: 60, 100: 100, 101: 200, 850: 1000, 2001: 4000} {
		if got := axisTop(n); got != want {
			t.Errorf("%d: got %d, want %d", n, got, want)
		}
	}
	if comma(1) != "1" || comma(999) != "999" || comma(1000) != "1,000" || comma(1234567) != "1,234,567" {
		t.Error(comma(1000), comma(1234567))
	}
}

func TestDashboardAnalytics(t *testing.T) {
	w := newWorld(t)
	b := w.browser()
	b.post("login", "password", testPassword)
	got := b.get()
	for _, s := range []string{"No films yet", "No commands counted yet", "Linked members"} { // nothing to divide by
		if !strings.Contains(got, s) {
			t.Errorf("empty: no %q in %s", s, got)
		}
	}
	w.set("dave", item{1, "Heat &lt;3", 5, "great", time.Now()}, item{2, "Alien", 5, "", time.Now()})
	w.set("sam", item{3, "Alien", 5, "", time.Now()})
	w.expect("1", "link dave", "Linked")
	w.expect("2", "link sam", "Linked")
	w.do("1", "recent")
	w.do("1", "recent")
	got = b.get()
	for _, s := range []string{
		`<dt>Linked members</dt><dd class="value">2</dd><dd>2 new in 30 days, 0 with a full history</dd>`,
		`<dt>Active members</dt><dd class="value">2</dd>`,
		`<dt>Different films</dt><dd class="value">2</dd><dd>Seen 3 times in all</dd>`,
		`<dt>Diary logs</dt><dd class="value">3</dd><dd>3 in 30 days</dd>`,
		`<dt>Reviews</dt><dd class="value">1</dd>`,
		`<dt>Commands used</dt><dd class="value">4</dd><dd>Counted since`,
		`<dt>Alien (2001)</dt><dd><span class="track"><i style="width:100%"></i>2</span>`,
		`<dt>Heat &lt;3 (2001)</dt><dd><span class="track"><i style="width:50%"></i>1</span>`,
		`<dt>/link</dt><dd><span class="track"><i style="width:100%"></i>2</span>`, `<dt>/recent</dt>`,
		`<b>4 commands</b>`, `<b>3 logs</b>`, `<i style="height:75%"></i>`,
	} {
		if !strings.Contains(got, s) {
			t.Errorf("no %q in %s", s, got)
		}
	}

	// One server's page. Only Sam has been in 901.
	w.dg.State.User = &discordgo.User{ID: "bot"}
	w.join(guild, "Film Club", 40)
	w.join("901", "Small <one>", 5)
	if err := w.store.Meet(context.Background(), "901", "2"); err != nil {
		t.Fatal(err)
	}
	if got := b.get(); !strings.Contains(got, `<a href="/dashboard/server/901">Small &lt;one&gt;</a>`) {
		t.Errorf("no link to the server: %s", got)
	}
	code, got := b.open("/server/901")
	for _, s := range []string{
		"<h1>Small &lt;one&gt;</h1>", "5 members. The bot is turned on here.", `<a href="/dashboard">All servers</a>`,
		`<dt>Linked members</dt><dd class="value">1</dd>`, `<dt>Diary logs</dt><dd class="value">1</dd>`,
		`<dt>Commands used</dt><dd class="value">0</dd>`, "No commands counted yet", `<dt>Alien (2001)</dt>`,
	} {
		if !strings.Contains(got, s) {
			t.Errorf("server page: no %q in %s", s, got)
		}
	}
	if code != 200 || strings.Contains(got, "Heat") || strings.Contains(got, "Film Club") || strings.Contains(got, "/link") {
		t.Errorf("server page shows other servers: %d %s", code, got)
	}
	if _, got := b.open("/server/" + guild); !strings.Contains(got, "Heat") || !strings.Contains(got, `<dt>Commands used</dt><dd class="value">4</dd>`) {
		t.Errorf("other server: %s", got)
	}
	if code, got := b.open("/server/12345"); code != 404 || !strings.Contains(got, "isn&#39;t in that server") {
		t.Errorf("unknown server: %d %s", code, got)
	}
	if _, got := newBrowser(w, b.url).open("/server/901"); strings.Contains(got, "Small") || !strings.Contains(got, "Dashboard password") {
		t.Errorf("server page without logging in: %s", got)
	}

	w.store.Close()
	if code, got := b.open("/server/901"); code != 500 || !strings.Contains(got, "analytics are missing") {
		t.Errorf("server page without a database: %d %s", code, got)
	}
	if got := b.get(); !strings.Contains(got, "analytics are missing") || strings.Contains(got, "Linked members") {
		t.Errorf("without a database: %s", got)
	}
}

func TestDashboardServers(t *testing.T) {
	w := newWorld(t)
	b := w.browser()
	ctx := context.Background()
	w.set("dave", item{1, "Heat", 5, "", time.Now()})
	w.expect("1", "link dave", "Linked")
	w.expect("1", "feed all <#7>", "Posting")

	b.post("login", "password", testPassword)
	if got := b.get(); !strings.Contains(got, "Not connected to Discord yet") {
		t.Errorf("before connecting: %s", got)
	}
	w.dg.State.User = &discordgo.User{ID: "bot"}
	w.join(guild, "Film <Club>", 40)
	w.join("901", "Big", 500)
	got := b.get()
	for _, s := range []string{"On 2 servers", "Turned on in all", "Film &lt;Club&gt;", "40 members, 1 linked, 2 commands in 30 days", "500 members, 0 linked, 0 commands in 30 days"} {
		if !strings.Contains(got, s) {
			t.Errorf("no %q in %s", s, got)
		}
	}
	if strings.Index(got, "Big") > strings.Index(got, "Film &lt;") {
		t.Error("largest server is not first")
	}

	say := func(guildID string) {
		w.skipWaits()
		w.sent, w.calls = nil, nil
		w.handleMessage(ctx, &discordgo.MessageCreate{Message: &discordgo.Message{
			ID: "m", ChannelID: "7", GuildID: guildID, Content: ".recent", Author: &discordgo.User{ID: "1"}}})
	}
	slash := func() string {
		w.skipWaits()
		w.calls = nil
		w.handleInteraction(ctx, &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
			ID: "i", AppID: "a", Token: "tok", GuildID: guild, Type: discordgo.InteractionApplicationCommand,
			Member: &discordgo.Member{User: &discordgo.User{ID: "1"}},
			Data:   discordgo.ApplicationCommandInteractionData{Name: "recent"}}})
		return strings.Join(w.calls, "\n")
	}
	news := func(id int, title string) int {
		t.Helper()
		w.skipWaits()
		w.sent = nil
		w.set("dave", item{id, title, 5, "", time.Now().Add(time.Minute)})
		if _, err := w.update(ctx, "dave"); err != nil {
			t.Fatal(err)
		}
		return len(w.sent)
	}

	if say(guild); len(w.sent) != 1 {
		t.Fatal("no answer while on")
	}
	if n := news(2, "Alien"); n != 1 {
		t.Fatalf("%d feed posts while on", n)
	}

	if _, got := b.post("server", "server", guild, "do", "off"); !strings.Contains(got, "Turned off in 1 of them") {
		t.Fatalf("turning off: %s", got)
	}
	if say(guild); len(w.sent)+len(w.calls) != 0 {
		t.Error("answered a message while off")
	}
	if say("901"); len(w.sent) != 1 {
		t.Error("turned off in the wrong server")
	}
	if say(""); len(w.sent) != 1 {
		t.Error("turned off in direct messages")
	}
	if got := slash(); !strings.Contains(got, "turned off in this server") || strings.Contains(got, "PATCH") {
		t.Errorf("slash command while off: %s", got)
	}
	if n := news(3, "Tron"); n != 0 {
		t.Errorf("%d feed posts while off", n)
	}

	// Being removed, invited again and restarted leaves it off.
	w.handleRemoval(ctx, &discordgo.GuildDelete{Guild: &discordgo.Guild{ID: guild}})
	if off, err := w.store.GuildsOff(ctx); err != nil || len(off) != 1 || off[guild] != "Film <Club>" {
		t.Errorf("saved: %v %v", off, err)
	}
	w.expect("1", "feed all <#7>", "Posting") // removing it dropped the feed

	b.post("server", "server", guild, "do", "on")
	if say(guild); len(w.sent) != 1 {
		t.Error("no answer after turning on again")
	}
	if n := news(4, "Jaws"); n != 1 {
		t.Errorf("%d feed posts after turning on, want only the new film", n)
	}
	if off, _ := w.store.GuildsOff(ctx); len(off) != 0 {
		t.Errorf("still saved as off: %v", off)
	}

	// Leaving.
	b.post("server", "server", guild, "do", "off")
	w.calls = nil
	_, got = b.post("server", "server", guild, "do", "leave")
	if len(w.calls) != 1 || !strings.HasPrefix(w.calls[0], "DELETE") || !strings.Contains(w.calls[0], "/users/@me/guilds/900") {
		t.Errorf("leaving: %q", w.calls)
	}
	if !strings.Contains(got, "On 1 server<") || !strings.Contains(got, "stays off if it is invited again") {
		t.Errorf("after leaving: %s", got)
	}
	w.calls = nil
	if code, _ := b.post("server", "server", "12345", "do", "leave"); code != 404 || len(w.calls) != 0 {
		t.Errorf("unknown server: %d %q", code, w.calls)
	}
	w.dg.Client = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("down") })}
	if code, got := b.post("server", "server", "901", "do", "leave"); code != 500 || !strings.Contains(got, "nothing changed") || !strings.Contains(got, "On 1 server<") {
		t.Errorf("Discord failing: %d %s", code, got)
	}
}
