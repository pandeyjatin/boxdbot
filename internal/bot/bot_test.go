package bot

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"boxdbot/internal/config"
	"boxdbot/internal/stats"
	"boxdbot/internal/store/storetest"

	"github.com/bwmarrin/discordgo"
	"github.com/gorilla/websocket"
)

const guild = "900"

type item struct {
	id     int
	title  string
	rating float64
	review string
	at     time.Time
}

// world is a bot wired to fake versions of Letterboxd, TMDB and Discord.
type world struct {
	*Bot
	t     *testing.T
	srv   *httptest.Server
	mu    sync.Mutex
	feeds map[string][]item
	sent  []*discordgo.MessageSend
	calls []string // "METHOD path body" of Discord requests
	files map[string][]byte
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newWorld(t *testing.T) *world {
	st := storetest.Open(t)
	w := &world{t: t, feeds: map[string][]item{}, files: map[string][]byte{}}
	w.srv = httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(w.srv.Close)
	b := newBot(config.Config{Prefix: ".", TMDBKey: "k", Poll: time.Minute}, st)
	b.lb.Base, b.tmdb.Base = w.srv.URL, w.srv.URL+"/tmdb"
	b.isMember = func(_, id string) bool { return id != "404" }
	b.checkChannel = func(_, ch string) error {
		if ch == "404" {
			return sorry("no such channel")
		}
		return nil
	}
	b.send = func(_ string, m *discordgo.MessageSend) (string, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.sent = append(w.sent, m)
		return fmt.Sprint("sent", len(w.sent)), nil
	}
	b.dg, _ = discordgo.New("Bot x")
	b.dg.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		var body []byte
		if r.Body != nil {
			body, _ = io.ReadAll(r.Body)
		}
		w.mu.Lock()
		w.calls = append(w.calls, r.Method+" "+r.URL.Path+" "+string(body))
		w.mu.Unlock()
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
	})}
	w.Bot = b
	return w
}

func (w *world) serve(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	defer w.mu.Unlock()
	path := r.URL.Path
	if f, ok := w.files[path]; ok {
		rw.Write(f)
		return
	}
	if strings.HasPrefix(path, "/tmdb/search/movie") {
		q := r.URL.Query().Get("query")
		if q == "Nothing" {
			fmt.Fprint(rw, `{"results":[]}`)
			return
		}
		fmt.Fprintf(rw, `{"results":[{"id":%d,"title":%q}]}`, len(q), q)
		return
	}
	if strings.HasPrefix(path, "/tmdb/search/tv") {
		fmt.Fprint(rw, `{"results":[]}`)
		return
	}
	if strings.HasPrefix(path, "/tmdb/movie/") {
		fmt.Fprint(rw, `{"id":5,"title":"Found Film","release_date":"1999-01-01","runtime":100,"vote_count":3000,"genres":[{"name":"Drama"}],"production_countries":[{"name":"Japan"}],"credits":{"cast":[{"name":"Actor A"}],"crew":[{"name":"Director D","job":"Director"}]}}`)
		return
	}
	user := strings.Trim(strings.TrimSuffix(path, "/rss/"), "/")
	items, ok := w.feeds[user]
	if !ok {
		rw.WriteHeader(404)
		return
	}
	fmt.Fprintf(rw, `<rss xmlns:letterboxd="https://letterboxd.com" xmlns:tmdb="https://themoviedb.org"><channel><title>Letterboxd - %s</title>`, strings.ToUpper(user))
	for _, it := range items {
		kind := "watch"
		if it.review != "" {
			kind = "review"
		}
		fmt.Fprintf(rw, `<item><title>x</title><link>https://letterboxd.com/%s/film/x/</link><guid>letterboxd-%s-%d</guid><pubDate>%s</pubDate><letterboxd:watchedDate>%s</letterboxd:watchedDate><letterboxd:filmTitle>%s</letterboxd:filmTitle><letterboxd:filmYear>2001</letterboxd:filmYear><letterboxd:memberRating>%.1f</letterboxd:memberRating><tmdb:movieId>%d</tmdb:movieId><description><![CDATA[<p>%s</p>]]></description></item>`,
			user, kind, it.id, it.at.Format(time.RFC1123Z), it.at.Format(time.DateOnly), it.title, it.rating, 1000+len(it.title), it.review)
	}
	fmt.Fprint(rw, `</channel></rss>`)
}

func (w *world) set(user string, items ...item) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.feeds[user] = items
}

// skipWaits clears the request spacing so tests do not sleep.
func (w *world) skipWaits() {
	w.Bot.mu.Lock()
	defer w.Bot.mu.Unlock()
	w.nextRequest = time.Time{}
	clear(w.lastUse)
	clear(w.windows)
}

func (w *world) do(user, line string) *reply {
	w.t.Helper()
	w.skipWaits()
	words := strings.Fields(line)
	cmd := w.byName[words[0]]
	args, err := parseArgs(cmd, words[1:])
	if err != nil {
		return &reply{text: err.Error()}
	}
	return w.execute(cmd, &call{ctx: context.Background(), guildID: guild, channelID: "7", userID: user, args: args}, func() bool { return user == "1" })
}

func (r *reply) all() string {
	s := r.text
	if r.embed != nil {
		j, _ := json.Marshal(r.embed)
		var buf bytes.Buffer
		_ = json.Compact(&buf, j)
		s += strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(buf.String())
	}
	return s
}

func (w *world) expect(user, line string, wants ...string) *reply {
	w.t.Helper()
	r := w.do(user, line)
	for _, s := range wants {
		if !strings.Contains(r.all(), s) {
			w.t.Errorf("%s: want %q in %s", line, s, r.all())
		}
	}
	if strings.Contains(r.all(), "Something went wrong") {
		w.t.Errorf("%s failed", line)
	}
	return r
}

func (w *world) fillMeta() {
	films, err := w.store.FilmsWithoutMeta(context.Background(), 100)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, f := range films {
		if err := w.fetchMeta(context.Background(), f); err != nil {
			w.t.Fatal(err)
		}
	}
}

func TestCommands(t *testing.T) {
	w := newWorld(t)
	now := time.Now().Add(-time.Hour)
	w.set("dave", item{1, "Heat", 5, "", now}, item{2, "Ran", 4, "so *good*", now})
	w.set("sam", item{3, "Heat", 4.5, "", now}, item{4, "Ran", 1, "", now})

	w.expect("1", "recent", "haven't linked")
	w.expect("1", "link nobody", "couldn't find")
	w.expect("1", "link !!", "doesn't look like")
	w.expect("1", "link", "Usage")
	w.expect("1", "link https://letterboxd.com/dave/", "Linked to DAVE", "2 logs", "/import")
	w.expect("1", "iceberg", "don't have film details")
	w.expect("2", "link sam", "Linked to SAM")
	w.fillMeta()

	w.expect("1", "profile", `"value":"2"`, "4.50 ★", "Director D", "Drama", "Heat")
	w.expect("1", "recent <@2>", "SAM", "Heat", "★★★★½")
	w.expect("1", "review", `so \\*good\\*`, "★★★★")
	w.expect("2", "review", "hasn't written")
	w.expect("1", "top", "1. **Heat (2001)** ★★★★★")
	for _, by := range []string{"directors", "actors", "genres", "decades"} {
		w.expect("1", "top "+by, "2 films")
	}
	w.expect("1", "affinity", "Server neighbours", "<@2>", "%` films", "%` directors", "%` genres", "%` countries")
	w.expect("1", "affinity <@2>", "SAM", "<@1>")
	w.expect("1", "taste <@2>", "affinity", "You both love", "Heat", "You disagree on", "Ran", "All time: 2 films in common")
	w.expect("1", "taste <@2> 6 months", "Last 6 months: 2 films in common")
	w.expect("1", "taste <@1>", "someone else")
	w.expect("1", "taste <@404>", "in this server")
	w.expect("1", "taste <@3>", "hasn't linked")
	w.expect("1", "film heat", "<@1> ★★★★★", "<@2> ★★★★½", "average 4.8", "Directed by Director D")
	w.expect("1", "film unseen thing 1999", "Found Film (1999)", "Nobody here")
	w.expect("1", "film Nothing", "couldn't find")
	w.expect("1", "director director d", "2 films seen by 2 members", "1. <@1> 2 films · 4.5 ★", "2. <@2> 2 films · 2.8 ★", "**Heat (2001)** 2 members · 4.8 ★")
	w.expect("1", "director somebody else", "Nobody here has seen")
	w.expect("1", "leaderboard", "1. <@1> 2 films")
	w.expect("1", "leaderboard hours", "3 hours")
	w.expect("1", "leaderboard year", "this year")
	w.expect("1", "watchlist", "no watchlist")
	w.expect("1", "recent nonsense", "didn't understand")
	w.expect("1", "help", ".receipt [week|month|year|all] [@user]")
	for _, l := range []string{"iceberg", "iceberg month", "iceberg 6 months <@2>", "iceberg 6m", "iceberg year", "receipt all", "receipt week <@2>", "grid", "grid top 2"} {
		if r := w.expect("1", l); r.image == nil {
			t.Errorf("%s: no image: %s", l, r.all())
		}
	}
	w.expect("1", "unlink", "Unlinked `dave`")
	w.expect("1", "profile", "haven't linked")
}

func TestFeedAnnouncements(t *testing.T) {
	w := newWorld(t)
	old := time.Now().Add(-48 * time.Hour)
	w.set("dave", item{1, "Old", 3, "", old})
	w.expect("1", "link dave", "Linked")
	w.expect("2", "feed all <#7>", "Manage Server")
	w.expect("1", "feed", "feed is off")
	w.expect("1", "feed all", "which channel")
	w.expect("1", "feed all <#404>", "no such channel")
	w.expect("1", "feed all <#7> <@&900>", "won't ping everyone")
	w.expect("2", "follow <@1>", "You'll be pinged", "no feed yet")
	w.expect("1", "feed all <#7> <@&55>", "Posting new logs and reviews in <#7>, pinging <@&55>")

	poll := func() []*discordgo.MessageSend {
		t.Helper()
		w.skipWaits()
		w.sent = nil
		if _, err := w.update(context.Background(), "dave"); err != nil {
			t.Fatal(err)
		}
		return w.sent
	}
	if got := poll(); len(got) != 0 {
		t.Fatalf("announced old logs: %+v", got)
	}
	soon := time.Now().Add(time.Second)
	fresh := item{2, "New", 4, "", soon}
	w.set("dave", item{1, "Old", 3, "", old}, fresh)
	got := poll()
	if len(got) != 1 || got[0].Content != "<@&55> <@2>" || !strings.Contains(got[0].Embeds[0].Description, "watched") {
		t.Fatalf("new log: %+v", got)
	}
	if am := got[0].AllowedMentions; am.Parse == nil || len(am.Parse) != 0 || am.Users[0] != "2" || am.Roles[0] != "55" {
		t.Errorf("mentions: %+v", am)
	}
	if got := poll(); len(got) != 0 {
		t.Fatal("announced twice")
	}
	w.expect("1", "feed reviews", "new reviews")
	w.set("dave", fresh, item{3, "Silent", 4, "", soon})
	if got := poll(); len(got) != 0 {
		t.Fatal("posted a plain log in reviews mode")
	}
	fresh.review = "changed my mind @everyone"
	w.set("dave", fresh)
	if got := poll(); len(got) != 1 || !strings.Contains(got[0].Embeds[0].Description, "reviewed") {
		t.Fatalf("review: %+v", got)
	}
	w.expect("1", "announce off", "won't be posted")
	w.set("dave", item{9, "Quiet", 4, "shh", soon})
	if got := poll(); len(got) != 0 {
		t.Fatal("posted after opting out")
	}
	w.expect("1", "announce on", "will be posted")
	var many []item
	for i := range 8 {
		many = append(many, item{20 + i, fmt.Sprintf("Film %d", i), 4, "x", soon.Add(time.Duration(i) * time.Second)})
	}
	w.set("dave", many...)
	if got := poll(); len(got) != 1 || len(got[0].Embeds) != 5 || got[0].Embeds[0].Footer.Text != "and 3 earlier films" {
		t.Fatalf("burst: %+v", got)
	}
}

func TestImport(t *testing.T) {
	w := newWorld(t)
	w.set("dave")
	w.expect("1", "link dave", "Linked")
	export := func(user string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for n, s := range map[string]string{
			"profile.csv":   "Date Joined,Username,Email Address\n2020-01-01," + user + ",a@example.com\n",
			"watched.csv":   "Date,Name,Year,Letterboxd URI\n2024-01-01,Heat,1995,u\n",
			"ratings.csv":   "Date,Name,Year,Letterboxd URI,Rating\n2024-01-01,Heat,1995,u,4.5\n",
			"watchlist.csv": "Date,Name,Year,Letterboxd URI\n2024-01-01,Ran,1985,u\n",
		} {
			f, _ := zw.Create(n)
			f.Write([]byte(s))
		}
		zw.Close()
		return buf.Bytes()
	}
	w.files["/dave.zip"], w.files["/sam.zip"], w.files["/junk.zip"] = export("Dave"), export("sam"), []byte("junk")
	send := func(name string) string {
		w.skipWaits()
		return w.execute(w.byName["import"], &call{ctx: context.Background(), userID: "1", args: map[string]string{},
			file: &discordgo.MessageAttachment{URL: w.srv.URL + "/" + name}}, func() bool { return false }).all()
	}
	if s := send("sam.zip"); !strings.Contains(s, "belongs to `sam`") {
		t.Error(s)
	}
	if s := send("junk.zip"); !strings.Contains(s, "isn't a Letterboxd export") {
		t.Error(s)
	}
	if s := send("dave.zip"); !strings.Contains(s, "Imported 1 film") {
		t.Error(s)
	}
	w.expect("1", "top", "Heat (1995)", "★★★★½")
	w.expect("1", "watchlist", "Ran (1985)")
}

func TestButtons(t *testing.T) {
	w := newWorld(t)
	now := time.Now().Add(-time.Hour)
	var films []item
	for i := range 3 {
		films = append(films, item{i, fmt.Sprintf("Film %d", i), 4, "", now})
	}
	for i := range 14 {
		name := fmt.Sprintf("member%d", i)
		w.set(name, films...)
		w.expect(strconv.Itoa(i+1), "link "+name, "Linked")
	}
	w.fillMeta()
	// click presses a button the way Discord does, and returns the answer.
	click := func(x button, by string) string {
		t.Helper()
		if len(x.id) > maxButtonID {
			t.Errorf("%s: button ID is %d characters", x.id, len(x.id))
		}
		w.skipWaits()
		w.calls = nil
		w.handleInteraction(context.Background(), &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
			ID: "i", AppID: "a", Token: "tok", GuildID: guild, Type: discordgo.InteractionMessageComponent,
			Member: &discordgo.Member{User: &discordgo.User{ID: by}},
			Data:   discordgo.MessageComponentInteractionData{CustomID: x.id, ComponentType: discordgo.ButtonComponent}}})
		if len(w.calls) != 2 || !strings.Contains(w.calls[0], `"type":6`) {
			t.Fatalf("%s: %q", x.id, w.calls)
		}
		return w.calls[1]
	}

	r := w.expect("1", "affinity", "Page 1/2", "13 neighbours")
	back, next := r.buttons[0][0], r.buttons[0][1]
	if !back.off || next.off {
		t.Errorf("first page: %+v", r.buttons)
	}
	// Someone else turning the page still sees the first person's neighbours.
	if s := click(next, "5"); !strings.HasPrefix(s, "PATCH") || !strings.Contains(s, "Page 2/2") || !strings.Contains(s, "MEMBER0") {
		t.Error(s)
	}

	r = w.expect("1", "taste <@2> year", "Last year: 3 films in common")
	ids := map[string]bool{}
	for _, x := range r.buttons[0] {
		if ids[x.id] {
			t.Errorf("two buttons share the ID %s", x.id)
		}
		ids[x.id] = true
		if x.off != (x.label == "Films") {
			t.Errorf("%+v", x)
		}
	}
	for i, want := range []string{"affinity", "Director D", "Actor A", "Drama", "Japan"} {
		if s := click(r.buttons[0][i], "1"); !strings.Contains(s, want) || !strings.Contains(s, "components") {
			t.Errorf("%s: %s", r.buttons[0][i].label, s)
		}
	}
	if s := click(r.buttons[0][1], "1"); !strings.Contains(s, "1 match, 100.0% of member0's 1 director · Last year") {
		t.Error(s)
	}
	// Discord snowflakes are up to 20 digits, so check the longest ID there can be.
	long := &call{userID: strings.Repeat("9", 20), args: map[string]string{"user": strings.Repeat("9", 20), "period": "6months", "more": "1"}}
	if x := long.again("taste", "", false, "tab", "countries"); len(x.id) > maxButtonID {
		t.Errorf("%s is %d characters", x.id, len(x.id))
	}

	// A failed click tells only the clicker, and leaves the message alone.
	w.expect("2", "unlink", "Unlinked")
	if s := click(r.buttons[0][1], "1"); !strings.HasPrefix(s, "POST") || !strings.Contains(s, "hasn't linked") || !strings.Contains(s, `"flags":64`) {
		t.Error(s)
	}
}

func TestTable(t *testing.T) {
	got := table("Directors", "papatintin", "sam", []stats.Match{{Name: "Hirokazu Kore-eda and more", A: 12, B: 3}, {Name: "Agnès Varda", A: 2, B: 2}, {Name: "Ozu", A: 1, B: 10}})
	want := "```\n" +
		"Directors          papatin…   sam\n" +
		"Hirokazu Kore-eda…       12 > 3\n" +
		"Agnès Varda               2 • 2\n" +
		"Ozu                       1 < 10\n```"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Both entry points, through the real Discord library's request encoding.
func TestDiscordEntryPoints(t *testing.T) {
	w := newWorld(t)
	w.set("dave", item{1, "Heat", 5, "", time.Now()})
	w.expect("1", "link dave", "Linked")
	msg := func(content string, files ...*discordgo.MessageAttachment) {
		w.skipWaits()
		w.sent, w.calls = nil, nil
		w.handleMessage(context.Background(), &discordgo.MessageCreate{Message: &discordgo.Message{
			ID: "m", ChannelID: "7", GuildID: guild, Content: content, Author: &discordgo.User{ID: "1"}, Attachments: files}})
	}
	msg(".r")
	if len(w.sent) != 1 || !strings.Contains(w.sent[0].Embeds[0].Description, "Heat") {
		t.Fatalf("prefix command: %+v", w.sent)
	}
	for _, s := range []string{"...", ". r", "hello", ".unknowncmd", "."} {
		if msg(s); len(w.sent) != 0 {
			t.Errorf("%q got an answer", s)
		}
	}
	w.cfg.Prefix = "b."
	for _, s := range []string{"b.recent", "B.recent"} {
		if msg(s); len(w.sent) != 1 {
			t.Errorf("%q: %d answers", s, len(w.sent))
		}
	}
	for _, s := range []string{".recent", "b.", "b", "be.recent"} {
		if msg(s); len(w.sent) != 0 {
			t.Errorf("%q got an answer", s)
		}
	}
	msg("b.import", &discordgo.MessageAttachment{URL: "http://127.0.0.1:1/"})
	if len(w.sent) != 1 || !strings.Contains(w.sent[0].Content, "/import") || !strings.HasPrefix(w.calls[0], "DELETE") {
		t.Errorf("public import: %+v %v", w.sent, w.calls)
	}

	w.skipWaits()
	w.calls = nil
	w.handleInteraction(context.Background(), &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID: "i", AppID: "a", Token: "tok", GuildID: guild, Type: discordgo.InteractionApplicationCommand,
		Member: &discordgo.Member{User: &discordgo.User{ID: "1"}},
		Data: discordgo.ApplicationCommandInteractionData{Name: "receipt", Options: []*discordgo.ApplicationCommandInteractionDataOption{
			{Name: "period", Type: discordgo.ApplicationCommandOptionString, Value: "all"}}},
	}})
	if len(w.calls) != 2 || !strings.Contains(w.calls[0], `"type":5`) || !strings.HasPrefix(w.calls[1], "PATCH") ||
		!strings.Contains(w.calls[1], `filename="boxdbot.png"`) || !strings.Contains(w.calls[1], "\x89PNG") {
		t.Errorf("slash command: %d calls", len(w.calls))
	}
}

// Discord rejects the whole batch if any command breaks these limits.
func TestSlashDefinitions(t *testing.T) {
	for _, c := range commands() {
		if len(c.desc) == 0 || len(c.desc) > 100 {
			t.Errorf("%s: description is %d characters", c.name, len(c.desc))
		}
		optional := false
		for _, o := range c.opts {
			if o.desc == "" || len(o.desc) > 100 {
				t.Errorf("%s %s: bad description", c.name, o.name)
			}
			if o.required && optional {
				t.Errorf("%s: required option after an optional one", c.name)
			}
			optional = optional || !o.required
		}
		if _, err := json.Marshal(c.slash()); err != nil {
			t.Error(err)
		}
	}
	w := newWorld(t)
	if n := len(w.do("1", "help").embed.Description); n > 4096 {
		t.Errorf("help is %d characters", n)
	}
}

func TestSince(t *testing.T) {
	now := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
	for p, want := range map[string]string{"week": "2026-02-27", "month": "2026-03-01", "year": "2026-01-01", "all": ""} {
		if got := since(p, now); got != want {
			t.Errorf("%s: %q", p, got)
		}
	}
}

func TestConnectStopsOnBadSettings(t *testing.T) {
	for _, code := range []int{4004, 4014} {
		if err := connect(context.Background(), func() error { return &websocket.CloseError{Code: code} }); err == nil {
			t.Errorf("code %d: no error", code)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	tries := 0
	err := connect(ctx, func() error { tries++; cancel(); return io.ErrUnexpectedEOF })
	if err == nil || tries != 1 {
		t.Errorf("cancelled: %v after %d tries", err, tries)
	}
}

func TestLookback(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for p, want := range map[string]string{"month": "2026-11-30", "6months": "2026-06-30", "year": "2025-12-30"} {
		if got := lookback(p, now); got != want {
			t.Errorf("%s: %q", p, got)
		}
	}
}
