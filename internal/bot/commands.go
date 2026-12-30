package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"boxdbot/internal/letterboxd"
	"boxdbot/internal/render"
	"boxdbot/internal/stats"
	"boxdbot/internal/store"
	"boxdbot/internal/tmdb"

	"github.com/bwmarrin/discordgo"
)

func commands() []*command {
	who := option{name: "user", desc: "Whose? Defaults to you", kind: optUser}
	other := option{name: "user", desc: "Who to compare with", kind: optUser}
	return []*command{
		{name: "help", aliases: []string{"h", "commands"}, desc: "List what I can do", private: true, run: (*Bot).help},
		{name: "link", aliases: []string{"set", "login"}, desc: "Link your Letterboxd account",
			opts: []option{{name: "username", desc: "Your Letterboxd username or profile link", kind: optText, required: true}}, quota: linking, run: (*Bot).link},
		{name: "import", desc: "Add your full history from a Letterboxd export", private: true, secret: true,
			opts: []option{{name: "file", desc: "ZIP from letterboxd.com/settings/data", kind: optFile, required: true}}, quota: imports, run: (*Bot).importData},
		{name: "unlink", desc: "Unlink your account and delete your data", private: true, run: (*Bot).unlink},
		{name: "announce", desc: "Choose whether your logs are posted in server feeds", private: true,
			opts: []option{{name: "state", desc: "on or off", kind: optChoice, choices: []string{"on", "off"}, required: true}}, run: (*Bot).setAnnounce},
		{name: "profile", aliases: []string{"p"}, desc: "Show a member's film stats", opts: []option{who}, quota: heavy, run: (*Bot).profile},
		{name: "recent", aliases: []string{"r", "rc", "diary"}, desc: "Show the latest logged films", opts: []option{who}, run: (*Bot).recent},
		{name: "review", aliases: []string{"rv"}, desc: "Show the latest review", opts: []option{who}, run: (*Bot).review},
		{name: "refresh", aliases: []string{"update"}, desc: "Check Letterboxd for new logs now", opts: []option{
			{name: "who", desc: "Only you, or everyone here. Defaults to me", kind: optChoice, choices: []string{"me", "server"}},
			{name: "user", desc: "Someone else to check", kind: optUser}}, run: (*Bot).refreshNow},
		{name: "top", desc: "Rank what a member watches most", opts: []option{
			{name: "by", desc: "What to rank", kind: optChoice, choices: []string{"films", "directors", "actors", "genres", "decades"}}, who}, quota: heavy, run: (*Bot).top},
		{name: "affinity", aliases: []string{"aff", "n", "neighbours", "neighbors", "soulmates"}, desc: "Rank who here has the closest taste in films",
			guild: true, opts: []option{who}, quota: heavy, run: (*Bot).affinity},
		{name: "taste", aliases: []string{"t", "compare"}, desc: "Compare your films, directors, actors, genres and countries with someone's", guild: true,
			opts: []option{{name: "user", desc: "Who to compare with", kind: optUser, required: true},
				{name: "period", desc: "Defaults to all time", kind: optChoice, choices: periods}}, quota: heavy, run: (*Bot).taste},
		{name: "iceberg", aliases: []string{"ice"}, desc: "Draw a film iceberg, from blockbusters to deep cuts", opts: []option{
			{name: "period", desc: "Defaults to all time", kind: optChoice, choices: periods}, who}, quota: heavy, run: (*Bot).iceberg},
		{name: "receipt", aliases: []string{"rcpt"}, desc: "Print a receipt of watched films", opts: []option{
			{name: "period", desc: "Defaults to month", kind: optChoice, choices: []string{"week", "month", "year", "all"}}, who}, quota: heavy, run: (*Bot).receipt},
		{name: "grid", aliases: []string{"chart", "c"}, desc: "Lay films out as a strip of film", opts: []option{
			{name: "of", desc: "Defaults to recent", kind: optChoice, choices: []string{"recent", "top"}},
			{name: "size", desc: "Frames per side, 2 to 5", kind: optInt, min: 2, max: 5}, who}, quota: heavy, run: (*Bot).grid},
		{name: "film", aliases: []string{"f", "movie", "whoknows", "wk"}, desc: "Look up a film and who here has seen it",
			opts: []option{{name: "title", desc: "Film title, with a year if needed", kind: optText, required: true}}, run: (*Bot).film},
		{name: "director", aliases: []string{"dir", "whoknowsdirector", "wkd"}, desc: "Show who here has seen a director's films, and which ones", guild: true,
			opts: []option{{name: "name", desc: "Director's name, or part of it", kind: optText, required: true}}, quota: heavy, run: (*Bot).director},
		{name: "jumble", aliases: []string{"j", "jum"}, desc: "Guess a film from your library by its scrambled title", quota: games, run: (*Bot).jumble, click: (*Bot).clickJumble},
		{name: "watchlist", aliases: []string{"wl", "pick"}, desc: "Pick a film from your watchlist, or one you share with someone", opts: []option{other}, quota: heavy, run: (*Bot).watchlist},
		{name: "leaderboard", aliases: []string{"lb"}, desc: "Rank this server's members", guild: true, opts: []option{
			{name: "by", desc: "Defaults to films", kind: optChoice, choices: []string{"films", "hours", "year"}}}, run: (*Bot).leaderboard},
		{name: "follow", desc: "Get pinged when someone logs a film here; repeat to stop", guild: true,
			opts: []option{{name: "user", desc: "Who to follow", kind: optUser, required: true}}, run: (*Bot).follow},
		{name: "feed", desc: "Post members' new logs and reviews in a channel", guild: true, manage: true, opts: []option{
			{name: "mode", desc: "What to post", kind: optChoice, choices: []string{"all", "reviews", "off"}},
			{name: "channel", desc: "Where to post", kind: optChannel},
			{name: "role", desc: "Role to ping for each post", kind: optRole}}, run: (*Bot).feed},
	}
}

func (b *Bot) help(c *call) (*reply, error) {
	var s strings.Builder
	fmt.Fprintf(&s, "Every command works as `/name` or `%sname`.\n\n", b.cfg.Prefix)
	for _, cmd := range commands() {
		fmt.Fprintf(&s, "`%s` %s\n", cmd.usage(b.cfg.Prefix), cmd.desc)
	}
	return &reply{embed: &discordgo.MessageEmbed{Title: "boxdbot", Description: s.String(),
		Footer: &discordgo.MessageEmbedFooter{Text: "Not affiliated with Letterboxd. Uses the TMDB API but is not endorsed or certified by TMDB."}}}, nil
}

// ---- account ----

func (b *Bot) link(c *call) (*reply, error) {
	name, ok := letterboxd.ParseUsername(c.args["username"])
	if !ok {
		return nil, sorry("That doesn't look like a Letterboxd username.")
	}
	feed, err := b.fetch(c.ctx, name)
	switch {
	case errors.Is(err, letterboxd.ErrNotFound):
		return nil, sorry("I couldn't find `%s` on Letterboxd.", name)
	case err != nil:
		return nil, sorry("Letterboxd isn't answering right now. Try again in a little while.")
	}
	if err := b.store.Link(c.ctx, c.userID, name, feed.DisplayName); err != nil {
		return nil, err
	}
	b.forget(c.userID, name)
	if _, err := b.store.SaveFeed(c.ctx, name, feed); err != nil {
		return nil, err
	}
	b.changed(name)
	if c.guildID != "" {
		if err := b.meet(c.ctx, c.guildID, c.userID); err != nil {
			return nil, err
		}
	}
	b.wakeMeta()
	return &reply{embed: &discordgo.MessageEmbed{
		Title: "Linked to " + escape(feed.DisplayName), URL: accountURL(name),
		Description: fmt.Sprintf("I can see your latest %s. Letterboxd's feed doesn't go back further, so for good "+
			"affinity, iceberg and top lists, add your full history:\n\n"+
			"1. Open [letterboxd.com/settings/data](https://letterboxd.com/settings/data/) and choose **Export your data**.\n"+
			"2. Give me the ZIP with `/import`. Only you will see it.", plural(len(feed.Entries), "log")),
	}}, nil
}

func (b *Bot) importData(c *call) (*reply, error) {
	u, err := b.member(c)
	if err != nil {
		return nil, err
	}
	if c.file.Size > letterboxd.MaxExportSize {
		return nil, sorry("That file is too large to be a Letterboxd export.")
	}
	done, err := wait(c.ctx, b.importing)
	if err != nil {
		return nil, err
	}
	defer done()
	data, err := b.download(c.ctx, c.file.URL, letterboxd.MaxExportSize)
	if err != nil {
		return nil, fmt.Errorf("downloading export: %w", err)
	}
	ex, err := letterboxd.ParseExport(data)
	if errors.Is(err, letterboxd.ErrNotExport) {
		return nil, sorry("That isn't a Letterboxd export. I need the ZIP from letterboxd.com/settings/data, unmodified.")
	}
	if err != nil {
		return nil, sorry("I couldn't read that export: %s", err)
	}
	if ex.Username != u.Username {
		return nil, sorry("That export belongs to `%s`, but you're linked to `%s`.", ex.Username, u.Username)
	}
	if err := b.store.SaveExport(c.ctx, u.Username, ex); err != nil {
		return nil, err
	}
	b.forget(c.userID, u.Username) // also makes the next line save the feed even if it is unchanged
	// The feed is newer than the export, so let it have the last word.
	if _, err := b.update(c.ctx, u.Username); err != nil && c.ctx.Err() != nil {
		return nil, err
	}
	b.wakeMeta()
	text := fmt.Sprintf("Imported %s, %s and a watchlist of %d.", plural(len(ex.Watched), "film"), plural(len(ex.Entries), "diary log"), len(ex.Watchlist))
	if b.tmdb.Enabled() {
		text += " Genres, runtimes and posters fill in over the next few minutes."
	}
	return &reply{text: text}, nil
}

func (b *Bot) download(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := b.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errors.New("file too large")
	}
	return data, err
}

func (b *Bot) unlink(c *call) (*reply, error) {
	u, err := b.member(c)
	if err != nil {
		return nil, err
	}
	if err := b.store.Unlink(c.ctx, c.userID); err != nil {
		return nil, err
	}
	b.forget(c.userID, u.Username)
	return &reply{text: fmt.Sprintf("Unlinked `%s` and deleted your data.", u.Username)}, nil
}

func (b *Bot) setAnnounce(c *call) (*reply, error) {
	if _, err := b.member(c); err != nil {
		return nil, err
	}
	on := c.args["state"] == "on"
	if err := b.store.SetAnnounce(c.ctx, c.userID, on); err != nil {
		return nil, err
	}
	b.users.drop(func(k string) bool { return k == c.userID })
	if on {
		return &reply{text: "Your new logs will be posted in servers that have a feed."}, nil
	}
	return &reply{text: "Your logs won't be posted in any server feed."}, nil
}

// ---- stats ----

func (b *Bot) library(ctx context.Context, u store.User) ([]store.LibraryFilm, error) {
	lib, err := b.libraries.get(u.Username, func() ([]store.LibraryFilm, error) {
		if err := b.spend(); err != nil {
			return nil, err
		}
		return b.store.Library(ctx, u.Username)
	})
	if err == nil && len(lib) == 0 {
		err = sorry("`%s` has no films logged yet.", u.Username)
	}
	return lib, err
}

// best is the first n films of a member's library. It fetches no more than those.
func (b *Bot) best(ctx context.Context, u store.User, n int) ([]store.LibraryFilm, error) {
	lib, ok := b.libraries.peek(u.Username)
	if !ok {
		var err error
		if lib, err = b.store.BestFilms(ctx, u.Username, n); err != nil {
			return nil, err
		}
	}
	if len(lib) == 0 {
		return nil, sorry("`%s` has no films logged yet.", u.Username)
	}
	return lib[:min(n, len(lib))], nil
}

// partial explains thin results for members who have not imported.
func partial(us ...store.User) *discordgo.MessageEmbedFooter {
	for _, u := range us {
		if !u.Imported {
			return &discordgo.MessageEmbedFooter{Text: "Based on recent logs only for " + u.Username + ". /import adds full history."}
		}
	}
	return nil
}

func (b *Bot) profile(c *call) (*reply, error) {
	u, err := b.member(c)
	if err != nil {
		return nil, err
	}
	b.refresh(c.ctx, u.Username)
	lib, err := b.library(c.ctx, u)
	if err != nil {
		return nil, err
	}
	year, err := b.store.CountEntries(c.ctx, u.Username, since("year", time.Now()))
	if err != nil {
		return nil, err
	}
	s := stats.Summarise(lib)
	avg := ""
	if s.Rated > 0 {
		avg = fmt.Sprintf("%.2f ★", s.Avg)
	}
	hours := ""
	if s.Minutes > 0 {
		hours = strconv.Itoa(s.Minutes / 60)
	}
	name := func(t []stats.Tally) string {
		if len(t) == 0 {
			return ""
		}
		return escape(t[0].Name)
	}
	var favs []string
	for _, f := range lib[:min(5, len(lib))] {
		favs = append(favs, filmLine(f.Film, f.Rating, f.Liked))
	}
	em := &discordgo.MessageEmbed{Author: byline(u), Fields: []*discordgo.MessageEmbedField{
		field("Films", strconv.Itoa(s.Films)), field("Logged this year", strconv.Itoa(year)), field("Average rating", avg),
		field("Hours", hours), field("Liked", strconv.Itoa(s.Liked)), field("Top decade", name(stats.Top(lib, decade))),
		field("Top genre", name(stats.Top(lib, genresOf))), field("Top director", name(stats.Top(lib, directorsOf))), field("Top actor", name(stats.Top(lib, actorsOf))),
		{Name: "Highest rated", Value: clip(strings.Join(favs, "\n"), 1024)},
	}, Footer: partial(u)}
	if p := tmdb.ImageURL(lib[0].Poster, "w342"); p != "" {
		em.Thumbnail = &discordgo.MessageEmbedThumbnail{URL: p}
	}
	return &reply{embed: em, buttons: [][]button{{c.again("profile", "Refresh", false)}}}, nil
}

func genresOf(f store.Film) []string    { return f.Genres }
func directorsOf(f store.Film) []string { return f.Directors }
func actorsOf(f store.Film) []string    { return f.Actors }
func countriesOf(f store.Film) []string { return f.Countries }
func decade(f store.Film) []string {
	if f.Year == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%ds", f.Year/10*10)}
}

func filmLine(f store.Film, rating float64, liked bool) string {
	s := "**" + escape(clip(f.Name(), 80)) + "**"
	if v := verdict(rating, liked); v != "" {
		s += " " + v
	}
	return s
}

func (b *Bot) recent(c *call) (*reply, error) {
	u, err := b.member(c)
	if err != nil {
		return nil, err
	}
	b.refresh(c.ctx, u.Username)
	es, err := b.store.Entries(c.ctx, u.Username, store.EntryFilter{Limit: 10})
	if err != nil {
		return nil, err
	}
	if len(es) == 0 {
		return nil, sorry("`%s` has no diary entries yet.", u.Username)
	}
	var lines []string
	for _, e := range es {
		l := filmLine(e.Film, e.Rating, e.Liked)
		if e.Rewatch {
			l += " (rewatch)"
		}
		if t, err := time.Parse(time.DateOnly, e.Watched); err == nil {
			l += t.Format(" · Jan 2")
		}
		if e.Review != "" && e.Link != "" {
			l += " · [review](" + e.Link + ")"
		}
		lines = append(lines, l)
	}
	em := &discordgo.MessageEmbed{Author: byline(u), Title: "Recently watched", Description: strings.Join(lines, "\n")}
	if p := tmdb.ImageURL(es[0].Poster, "w342"); p != "" {
		em.Thumbnail = &discordgo.MessageEmbedThumbnail{URL: p}
	}
	return &reply{embed: em, buttons: [][]button{{c.again("recent", "Refresh", false)}}}, nil
}

func (b *Bot) review(c *call) (*reply, error) {
	u, err := b.member(c)
	if err != nil {
		return nil, err
	}
	b.refresh(c.ctx, u.Username)
	es, err := b.store.Entries(c.ctx, u.Username, store.EntryFilter{ReviewsOnly: true, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(es) == 0 {
		return nil, sorry("`%s` hasn't written any reviews that I know of.", u.Username)
	}
	e := es[0]
	desc := reviewText(e.Review, e.Spoilers, 2500)
	if v := verdict(e.Rating, e.Liked); v != "" {
		desc = "**" + v + "**\n\n" + desc
	}
	em := &discordgo.MessageEmbed{Author: byline(u), Title: clip(e.Name(), 250), URL: e.Link, Description: desc}
	if p := tmdb.ImageURL(e.Poster, "w342"); p != "" {
		em.Thumbnail = &discordgo.MessageEmbedThumbnail{URL: p}
	}
	return &reply{embed: em}, nil
}

func (b *Bot) top(c *call) (*reply, error) {
	u, err := b.member(c)
	if err != nil {
		return nil, err
	}
	by := c.or("by", "films")
	var lines []string
	if by == "films" {
		lib, err := b.best(c.ctx, u, 10)
		if err != nil {
			return nil, err
		}
		for i, f := range lib {
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, filmLine(f.Film, f.Rating, f.Liked)))
		}
	} else {
		lib, err := b.library(c.ctx, u)
		if err != nil {
			return nil, err
		}
		of := map[string]func(store.Film) []string{"directors": directorsOf, "actors": actorsOf, "genres": genresOf, "decades": decade}[by]
		tally := stats.Top(lib, of)
		if len(tally) == 0 {
			return nil, errNoMeta
		}
		for i, t := range tally[:min(10, len(tally))] {
			l := fmt.Sprintf("%d. **%s** %s", i+1, escape(t.Name), plural(t.Count, "film"))
			if t.Avg > 0 {
				l += fmt.Sprintf(" · %.1f ★ average", t.Avg)
			}
			lines = append(lines, l)
		}
	}
	return &reply{embed: &discordgo.MessageEmbed{Author: byline(u), Title: "Top " + by, Description: strings.Join(lines, "\n"), Footer: partial(u)}}, nil
}

const errNoMeta = userError("I don't have film details for that yet. They fill in a few minutes after linking or importing.")

// ---- server ranking ----

func (b *Bot) leaderboard(c *call) (*reply, error) {
	by := c.or("by", "films")
	from, title := "", "Most films watched"
	switch by {
	case "year":
		from, title = since("year", time.Now()), "Most films logged this year"
	case "hours":
		title = "Most hours watched"
	}
	rows, err := b.store.Leaderboard(c.ctx, c.guildID, from)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, sorry("Nobody here has films to rank yet. Start with `/link`.")
	}
	if by == "hours" {
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Minutes > rows[j].Minutes })
	}
	var lines []string
	for i, r := range rows[:min(15, len(rows))] {
		n := plural(r.Films, "film")
		if by == "hours" {
			n = plural(r.Minutes/60, "hour")
		}
		lines = append(lines, fmt.Sprintf("%d. <@%s> %s", i+1, r.DiscordID, n))
	}
	return &reply{embed: &discordgo.MessageEmbed{Title: title, Description: strings.Join(lines, "\n")}}, nil
}

// ---- images ----

func (b *Bot) iceberg(c *call) (*reply, error) {
	u, err := b.member(c)
	if err != nil {
		return nil, err
	}
	period := c.or("period", "all")
	lib, err := b.filmsIn(c.ctx, u, period)
	if err != nil {
		return nil, err
	}
	tiers := stats.Iceberg(lib)
	names := make([][]string, len(tiers))
	known := 0
	for i, t := range tiers {
		known += len(t)
		for _, f := range t[:min(30, len(t))] {
			names[i] = append(names[i], f.Title)
		}
	}
	if known == 0 {
		return nil, errNoMeta
	}
	img, err := b.draw(c.ctx, func() ([]byte, error) { return render.Iceberg(u.Username, periodNames[period], names) })
	if err != nil {
		return nil, err
	}
	return picture(u, "film iceberg", img), nil
}

// lookback is the start of a period that ends today, unlike since, which starts
// with the calendar month or year.
func lookback(period string, now time.Time) string {
	months := map[string]int{"month": 1, "6months": 6, "year": 12}[period]
	return now.AddDate(0, -months, 0).Format(time.DateOnly)
}

// watchedSince lists the films logged since a date, each once.
func (b *Bot) watchedSince(ctx context.Context, u store.User, from string) ([]store.LibraryFilm, error) {
	b.refresh(ctx, u.Username)
	if err := b.spend(); err != nil {
		return nil, err
	}
	es, err := b.store.Entries(ctx, u.Username, store.EntryFilter{Since: from})
	if err != nil {
		return nil, err
	}
	if len(es) == 0 {
		return nil, sorry("`%s` has nothing logged for that period.", u.Username)
	}
	var lib []store.LibraryFilm
	seen := map[int64]bool{}
	for _, e := range es { // newest first, so a rewatch's rating wins
		if !seen[e.ID] {
			seen[e.ID] = true
			lib = append(lib, store.LibraryFilm{Film: e.Film, Rating: e.Rating, Liked: e.Liked})
		}
	}
	return lib, nil
}

// picture is a reply whose image stands on its own. Discord shows it larger than
// one inside an embed.
func picture(u store.User, what string, img []byte) *reply {
	text := fmt.Sprintf("**[%s](<%s>)** · %s", escape(byline(u).Name), accountURL(u.Username), what)
	if f := partial(u); f != nil {
		text += "\n-# " + escape(f.Text)
	}
	return &reply{text: text, image: img}
}

// since is the first day of a period that includes now.
func since(period string, now time.Time) string {
	switch period {
	case "week":
		now = now.AddDate(0, 0, -6)
	case "month":
		now = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	case "year":
		now = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
	default:
		return ""
	}
	return now.Format(time.DateOnly)
}

func (b *Bot) receipt(c *call) (*reply, error) {
	u, err := b.member(c)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	period := c.or("period", "month")
	r := render.Receipt{Name: u.Username, Date: now}
	var lib []store.LibraryFilm
	if period == "all" {
		r.Period = "Top films of all time"
		if lib, err = b.library(c.ctx, u); err != nil {
			return nil, err
		}
	} else {
		r.Period = map[string]string{"week": "Last 7 days", "month": now.Format("January 2006"), "year": now.Format("2006")}[period]
		b.refresh(c.ctx, u.Username)
		if err := b.spend(); err != nil {
			return nil, err
		}
		es, err := b.store.Entries(c.ctx, u.Username, store.EntryFilter{Since: since(period, now)})
		if err != nil {
			return nil, err
		}
		if len(es) == 0 {
			return nil, sorry("`%s` has nothing logged for that period.", u.Username)
		}
		for _, e := range es {
			lib = append(lib, store.LibraryFilm{Film: e.Film, Rating: e.Rating, Liked: e.Liked})
		}
	}
	s := stats.Summarise(lib)
	r.Films, r.Total, r.Avg = s.Films, s.Minutes, s.Avg
	for _, f := range lib[:min(12, len(lib))] {
		r.Items = append(r.Items, render.Item{Title: f.Title, Rating: f.Rating, Minutes: f.Runtime})
	}
	img, err := b.draw(c.ctx, func() ([]byte, error) { return render.DrawReceipt(r) })
	if err != nil {
		return nil, err
	}
	return picture(u, "receipt", img), nil
}

func (b *Bot) grid(c *call) (*reply, error) {
	u, err := b.member(c)
	if err != nil {
		return nil, err
	}
	size := c.int("size", 3)
	want := size * size
	var frames []render.Frame
	var films []store.Film
	add := func(f store.Film, rating float64) {
		frames = append(frames, render.Frame{Title: f.Title, Rating: rating})
		films = append(films, f)
	}
	of := c.or("of", "recent")
	if of == "top" {
		lib, err := b.best(c.ctx, u, want)
		if err != nil {
			return nil, err
		}
		for _, f := range lib {
			add(f.Film, f.Rating)
		}
	} else {
		b.refresh(c.ctx, u.Username)
		es, err := b.store.Entries(c.ctx, u.Username, store.EntryFilter{Limit: want * 3})
		if err != nil {
			return nil, err
		}
		seen := map[int64]bool{}
		for _, e := range es {
			if !seen[e.ID] && len(frames) < want {
				seen[e.ID] = true
				add(e.Film, e.Rating)
			}
		}
	}
	if len(frames) == 0 {
		return nil, sorry("`%s` has no diary entries yet.", u.Username)
	}
	key := strconv.Itoa(size)
	for i, f := range films {
		key += fmt.Sprintf("|%q %v %s %s", f.Title, frames[i].Rating, f.Backdrop, f.Poster)
	}
	img, ok := b.grids.peek(key)
	if !ok {
		complete := true
		img, err = b.draw(c.ctx, func() ([]byte, error) {
			var wg sync.WaitGroup
			slots := make(chan struct{}, 6)
			for i, f := range films {
				wg.Go(func() {
					slots <- struct{}{}
					defer func() { <-slots }()
					if frames[i].Still = b.fetchImage(c.ctx, f.Backdrop, "w780"); frames[i].Still == nil {
						frames[i].Poster = b.fetchImage(c.ctx, f.Poster, "w342")
					}
				})
			}
			wg.Wait()
			for i, f := range films {
				if x := frames[i]; x.Still == nil && (f.Backdrop != "" || (x.Poster == nil && f.Poster != "")) {
					complete = false // a download failed, which may work next time
				}
			}
			return render.Filmstrip(frames, min(size, len(frames)))
		})
		if err != nil {
			return nil, err
		}
		if complete {
			b.grids.put(key, img)
		}
	}
	return picture(u, of+" films", img), nil
}

// draw makes a picture once a slot is free.
func (b *Bot) draw(ctx context.Context, f func() ([]byte, error)) ([]byte, error) {
	done, err := wait(ctx, b.drawing)
	if err != nil {
		return nil, err
	}
	defer done()
	return f()
}

// fetchImage gets a picture from TMDB, or nil if there is none to be had.
func (b *Bot) fetchImage(ctx context.Context, path, size string) image.Image {
	if path == "" {
		return nil
	}
	data, err := b.download(ctx, tmdb.ImageURL(path, size), 5<<20)
	if err != nil {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return img
}

// ---- films ----

var yearRe = regexp.MustCompile(`^(.+?)\s+\(?((?:18|19|20)\d\d)\)?$`)

// findFilm tries the whole text as a title, then reads a trailing year, so both
// "blade runner 2049" and "dune 1984" work. Films nobody here has seen come from
// TMDB and have no ID.
func (b *Bot) findFilm(ctx context.Context, text string) (store.Film, error) {
	type try struct {
		title string
		year  int
	}
	tries := []try{{text, 0}}
	if m := yearRe.FindStringSubmatch(text); m != nil {
		y, _ := strconv.Atoi(m[2])
		tries = append(tries, try{m[1], y})
	}
	for _, t := range tries {
		if f, ok, err := b.store.SearchFilm(ctx, t.title, t.year); err != nil || ok {
			return f, err
		}
	}
	if b.tmdb.Enabled() {
		for i := len(tries) - 1; i >= 0; i-- {
			d, err := b.tmdb.Find(ctx, tries[i].title, tries[i].year)
			if errors.Is(err, tmdb.ErrNotFound) {
				continue
			}
			if err != nil {
				return store.Film{}, err
			}
			return store.Film{Title: d.Title, Year: d.Year, TMDBID: d.ID, TMDBType: d.Type, Poster: d.Poster, Genres: d.Genres,
				Directors: d.Directors, Actors: d.Actors, Overview: d.Overview, Runtime: d.Runtime, Votes: d.Votes, HasMeta: true}, nil
		}
	}
	return store.Film{}, sorry("I couldn't find a film called “%s”.", escape(clip(text, 100)))
}

func filmEmbed(f store.Film) *discordgo.MessageEmbed {
	var facts []string
	if len(f.Directors) > 0 {
		facts = append(facts, "Directed by "+escape(strings.Join(f.Directors[:min(3, len(f.Directors))], ", ")))
	}
	if len(f.Genres) > 0 {
		facts = append(facts, escape(strings.Join(f.Genres, ", ")))
	}
	if f.Runtime > 0 {
		facts = append(facts, fmt.Sprintf("%d min", f.Runtime))
	}
	em := &discordgo.MessageEmbed{Title: clip(f.Name(), 250), URL: filmURL(f), Description: strings.Join(facts, " · ")}
	if f.Overview != "" {
		em.Description += "\n\n" + escape(clip(f.Overview, 500))
	}
	if p := tmdb.ImageURL(f.Poster, "w342"); p != "" {
		em.Thumbnail = &discordgo.MessageEmbedThumbnail{URL: p}
	}
	return em
}

func (b *Bot) film(c *call) (*reply, error) {
	f, err := b.findFilm(c.ctx, c.args["title"])
	if err != nil {
		return nil, err
	}
	em := filmEmbed(f)
	if c.guildID == "" {
		return &reply{embed: em}, nil
	}
	var ws []store.Watcher
	if f.ID > 0 {
		if ws, err = b.store.WatchersInGuild(c.ctx, c.guildID, f.ID); err != nil {
			return nil, err
		}
	}
	value := "Nobody here has seen it."
	if len(ws) > 0 {
		var lines []string
		sum, rated := 0.0, 0
		for i, w := range ws {
			if w.Rating > 0 {
				sum += w.Rating
				rated++
			}
			if i < 15 {
				lines = append(lines, strings.TrimSpace(fmt.Sprintf("<@%s> %s", w.DiscordID, verdict(w.Rating, w.Liked))))
			}
		}
		if len(ws) > 15 {
			lines = append(lines, fmt.Sprintf("and %d more", len(ws)-15))
		}
		if rated > 0 {
			lines = append(lines, fmt.Sprintf("**Server average %.1f ★**", math.Round(sum/float64(rated)*10)/10))
		}
		value = strings.Join(lines, "\n")
	}
	em.Fields = append(em.Fields, &discordgo.MessageEmbedField{Name: "Seen by", Value: clip(value, 1024)})
	return &reply{embed: em}, nil
}

func (b *Bot) director(c *call) (*reply, error) {
	name, ok, err := b.store.DirectorInGuild(c.ctx, c.guildID, c.args["name"])
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, sorry("Nobody here has seen a film by “%s” that I know of. New films take a few minutes to get their details.", escape(clip(c.args["name"], 100)))
	}
	fans, films, err := b.store.DirectorFans(c.ctx, c.guildID, name)
	if err != nil {
		return nil, err
	}
	average := func(avg float64) string {
		if avg == 0 {
			return ""
		}
		return fmt.Sprintf(" · %.1f ★", avg)
	}
	var who, what []string
	for i, f := range fans[:min(15, len(fans))] {
		who = append(who, fmt.Sprintf("%d. <@%s> %s%s", i+1, f.DiscordID, plural(f.Films, "film"), average(f.Avg)))
	}
	if more := len(fans) - 15; more > 0 {
		who = append(who, fmt.Sprintf("and %d more", more))
	}
	for _, f := range films[:min(8, len(films))] {
		what = append(what, fmt.Sprintf("**%s** %s%s", escape(clip(f.Name(), 70)), plural(f.Watchers, "member"), average(f.Avg)))
	}
	em := &discordgo.MessageEmbed{Title: clip(name, 250),
		Description: fmt.Sprintf("%s seen by %s here", plural(len(films), "film"), plural(len(fans), "member")),
		Fields: []*discordgo.MessageEmbedField{
			{Name: "Seen by", Value: clip(strings.Join(who, "\n"), 1024)},
			{Name: "Most seen here", Value: clip(strings.Join(what, "\n"), 1024)},
		}}
	if p := tmdb.ImageURL(films[0].Poster, "w342"); p != "" {
		em.Thumbnail = &discordgo.MessageEmbedThumbnail{URL: p}
	}
	return &reply{embed: em}, nil
}

func (b *Bot) watchlist(c *call) (*reply, error) {
	me, err := b.member(&call{ctx: c.ctx, userID: c.userID})
	if err != nil {
		return nil, err
	}
	list, err := b.watchlistOf(c.ctx, me)
	if err != nil {
		return nil, err
	}
	note := "From your watchlist of " + strconv.Itoa(len(list))
	if id := c.args["user"]; id != "" && id != c.userID {
		them, err := b.member(c)
		if err != nil {
			return nil, err
		}
		theirs, err := b.watchlistOf(c.ctx, them)
		if err != nil {
			return nil, err
		}
		want := map[int64]bool{}
		for _, f := range theirs {
			want[f.ID] = true
		}
		var both []store.Film
		for _, f := range list {
			if want[f.ID] {
				both = append(both, f)
			}
		}
		if len(both) == 0 {
			return nil, sorry("You and `%s` have no watchlist films in common.", them.Username)
		}
		list, note = both, fmt.Sprintf("One of %s on both your watchlist and %s's", plural(len(both), "film"), them.Username)
	}
	em := filmEmbed(list[rand.IntN(len(list))])
	em.Footer = &discordgo.MessageEmbedFooter{Text: note}
	return &reply{embed: em}, nil
}

func (b *Bot) watchlistOf(ctx context.Context, u store.User) ([]store.Film, error) {
	if err := b.spend(); err != nil {
		return nil, err
	}
	l, err := b.store.Watchlist(ctx, u.Username)
	if err == nil && len(l) == 0 {
		err = sorry("I have no watchlist for `%s`. It comes with `/import`.", u.Username)
	}
	return l, err
}

// ---- server feed ----

func (b *Bot) follow(c *call) (*reply, error) {
	if c.args["user"] == c.userID {
		return nil, sorry("You can't follow yourself.")
	}
	them, err := b.member(c)
	if err != nil {
		return nil, err
	}
	on, err := b.store.ToggleFollow(c.ctx, c.guildID, c.userID, them.DiscordID)
	if err != nil {
		return nil, err
	}
	if !on {
		return &reply{text: fmt.Sprintf("You won't be pinged for <@%s> any more.", them.DiscordID)}, nil
	}
	text := fmt.Sprintf("You'll be pinged here when <@%s> logs a film.", them.DiscordID)
	if feed, err := b.store.GuildFeed(c.ctx, c.guildID); err == nil && feed.Mode == "off" {
		text += " This server has no feed yet, so someone with Manage Server needs to run `/feed` first."
	}
	return &reply{text: text}, nil
}

func (b *Bot) feed(c *call) (*reply, error) {
	f, err := b.store.GuildFeed(c.ctx, c.guildID)
	if err != nil {
		return nil, err
	}
	mode, channel, role := c.args["mode"], c.args["channel"], c.args["role"]
	if mode == "" && channel == "" && role == "" {
		if f.Mode == "off" {
			return &reply{text: fmt.Sprintf("The feed is off. Turn it on with `%sfeed all #channel`, or `reviews` for reviews only.", b.cfg.Prefix)}, nil
		}
		return &reply{text: feedStatus(f)}, nil
	}
	if role == c.guildID {
		return nil, sorry("I won't ping everyone. Pick another role.")
	}
	if channel != "" {
		f.Channel = channel
	}
	if mode == "" && f.Mode == "off" {
		mode = "all"
	}
	if mode != "" {
		f.Mode = mode
		f.Role = role // naming a mode sets the feed up afresh, so this also clears the role
	} else if role != "" {
		f.Role = role
	}
	if f.Mode != "off" {
		if f.Channel == "" {
			return nil, sorry("Tell me which channel to post in, for example `%sfeed all #films`.", b.cfg.Prefix)
		}
		if err := b.checkChannel(c.guildID, f.Channel); err != nil {
			return nil, err
		}
	}
	if err := b.store.SetGuildFeed(c.ctx, f); err != nil {
		return nil, err
	}
	return &reply{text: feedStatus(f)}, nil
}

func feedStatus(f store.GuildFeed) string {
	if f.Mode == "off" {
		return "The feed is off."
	}
	what := "new logs and reviews"
	if f.Mode == "reviews" {
		what = "new reviews"
	}
	s := fmt.Sprintf("Posting %s in <#%s>", what, f.Channel)
	if f.Role != "" {
		s += fmt.Sprintf(", pinging <@&%s>", f.Role)
	}
	return s + "."
}
