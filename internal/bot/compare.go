package bot

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"boxdbot/internal/stats"
	"boxdbot/internal/store"

	"github.com/bwmarrin/discordgo"
)

var (
	periods     = []string{"month", "6months", "year", "all"}
	periodNames = map[string]string{"month": "Last month", "6months": "Last 6 months", "year": "Last year", "all": "All time"}
)

// filmsIn lists what a member saw in one of the periods above.
func (b *Bot) filmsIn(ctx context.Context, u store.User, period string) ([]store.LibraryFilm, error) {
	if period == "all" {
		return b.library(ctx, u)
	}
	return b.watchedSince(ctx, u, lookback(period, time.Now()))
}

// overlaps compares someone with others, counting the last 90 days as recent.
func (b *Bot) overlaps(ctx context.Context, me store.User, others []string) (map[string]*store.Overlap, error) {
	key := me.Username + " " + strings.Join(others, " ")
	return b.overlap.get(key, func() (map[string]*store.Overlap, error) {
		return b.store.Overlaps(ctx, me.Username, others, time.Now().AddDate(0, 0, -90).Format(time.DateOnly))
	})
}

func breakdown(a stats.Affinity) string {
	var s []string
	for _, p := range a.Parts {
		s = append(s, fmt.Sprintf("`%.0f%%` %s", p.Percent, p.Kind))
	}
	return strings.Join(s, ", ")
}

const neighboursPerPage = 12

func (b *Bot) affinity(c *call) (*reply, error) {
	me, err := b.member(c)
	if err != nil {
		return nil, err
	}
	users, err := b.store.GuildUsers(c.ctx, c.guildID)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, u := range users {
		names = append(names, u.Username)
	}
	laps, err := b.overlaps(c.ctx, me, names)
	if err != nil {
		return nil, err
	}
	mine := laps[me.Username]
	if mine == nil {
		return nil, sorry("`%s` has no films logged yet.", me.Username)
	}
	type neighbour struct {
		id string
		a  stats.Affinity
	}
	var ns []neighbour
	for _, u := range users {
		if o := laps[u.Username]; o != nil && u.Username != me.Username && o.All["films"].Shared > 0 {
			ns = append(ns, neighbour{u.DiscordID, stats.Score(mine, o)})
		}
	}
	if len(ns) == 0 {
		return nil, sorry("Nobody else here shares a film with `%s` yet. Get people to `/link` and `/import`.", me.Username)
	}
	sort.SliceStable(ns, func(i, j int) bool { return ns[i].a.Percent > ns[j].a.Percent })

	pages := (len(ns) + neighboursPerPage - 1) / neighboursPerPage
	page := min(max(c.int("page", 1), 1), pages)
	from := (page - 1) * neighboursPerPage
	var lines []string
	for _, n := range ns[from:min(from+neighboursPerPage, len(ns))] {
		lines = append(lines, fmt.Sprintf("**%.0f%%** <@%s> — %s", n.a.Percent, n.id, breakdown(n.a)))
	}
	r := &reply{embed: &discordgo.MessageEmbed{Author: byline(me), Title: "Server neighbours", Description: strings.Join(lines, "\n")}}
	var foot []string
	if pages > 1 {
		foot = append(foot, fmt.Sprintf("Page %d/%d · %s", page, pages, plural(len(ns), "neighbour")))
		r.buttons = [][]button{{
			c.again("affinity", "◀", page == 1, "page", strconv.Itoa(page-1)),
			c.again("affinity", "▶", page == pages, "page", strconv.Itoa(page+1)),
		}}
	}
	if f := partial(me); f != nil {
		foot = append(foot, f.Text)
	}
	if len(foot) > 0 {
		r.embed.Footer = &discordgo.MessageEmbedFooter{Text: strings.Join(foot, "\n")}
	}
	return r, nil
}

var tasteTabs = []struct {
	name, label, one string
	of               func(store.Film) []string // nil for the films tab
}{
	{"films", "Films", "", nil},
	{"directors", "Directors", "director", directorsOf},
	{"actors", "Actors", "actor", actorsOf},
	{"genres", "Genres", "genre", genresOf},
	{"countries", "Countries", "country", countriesOf},
}

const tableRows, tableRowsMore = 14, 28

func (b *Bot) taste(c *call) (*reply, error) {
	them, err := b.member(c)
	if err != nil {
		return nil, err
	}
	me, err := b.member(&call{ctx: c.ctx, userID: c.userID})
	if err != nil {
		return nil, err
	}
	if me.Username == them.Username {
		return nil, sorry("Pick someone else to compare with. You match yourself perfectly.")
	}
	period := c.or("period", "all")
	mine, err := b.filmsIn(c.ctx, me, period)
	if err != nil {
		return nil, err
	}
	theirs, err := b.filmsIn(c.ctx, them, period)
	if err != nil {
		return nil, err
	}

	tab := tasteTabs[0]
	var tabs []button
	for _, t := range tasteTabs {
		on := t.name == c.or("tab", "films")
		if on {
			tab = t
		}
		tabs = append(tabs, c.again("taste", t.label, on, "tab", t.name))
	}
	em := &discordgo.MessageEmbed{
		Title: clip(fmt.Sprintf("%s and %s · %s", me.Username, them.Username, tab.label), 250), Footer: partial(me, them),
	}
	r := &reply{embed: em, buttons: [][]button{tabs}}
	if tab.of == nil {
		laps, err := b.overlaps(c.ctx, me, []string{them.Username})
		if err != nil {
			return nil, err
		}
		filmsTab(em, stats.Score(laps[me.Username], laps[them.Username]), mine, theirs, period)
		return r, nil
	}

	rows := tableRows
	if c.args["more"] != "" {
		rows = tableRowsMore
	}
	own := stats.Top(mine, tab.of)
	matches, all := stats.Matches(own, stats.Top(theirs, tab.of), rows)
	if all == 0 {
		em.Description = "Nothing in common here. New films take a few minutes to get their details."
		return r, nil
	}
	word := "matches"
	if all == 1 {
		word = "match"
	}
	many := strings.ToLower(tab.label)
	if len(own) == 1 {
		many = tab.one
	}
	em.Description = fmt.Sprintf("%d %s, %.1f%% of %s's %d %s · %s\n%s", all, word, 100*float64(all)/float64(len(own)),
		escape(me.Username), len(own), many, periodNames[period], table(tab.label, me.Username, them.Username, matches))
	if rows == tableRowsMore {
		r.buttons = append(r.buttons, []button{c.again("taste", "Show fewer", false, "more", "")})
	} else if all > rows {
		r.buttons = append(r.buttons, []button{c.again("taste", "Show more", false, "more", "1")})
	}
	return r, nil
}

// filmsTab shows the score, and the films behind it.
func filmsTab(em *discordgo.MessageEmbed, a stats.Affinity, mine, theirs []store.LibraryFilm, period string) {
	seen, rated := stats.Compare(mine, theirs)
	em.Description = fmt.Sprintf("**%.0f%% affinity**\n", a.Percent)
	if len(a.Parts) > 0 {
		em.Description += breakdown(a) + "\n"
	}
	em.Description += fmt.Sprintf("\n%s: %s in common, %d rated by both", periodNames[period], plural(seen, "film"), len(rated))
	var love, clash []stats.Pair
	for _, p := range rated {
		if p.A >= 4 && p.B >= 4 {
			love = append(love, p)
		}
		if p.Gap() >= 1.5 {
			clash = append(clash, p)
		}
	}
	sort.SliceStable(love, func(i, j int) bool { return love[i].A+love[i].B > love[j].A+love[j].B })
	sort.SliceStable(clash, func(i, j int) bool { return clash[i].Gap() > clash[j].Gap() })
	for _, x := range []struct {
		name string
		ps   []stats.Pair
	}{{"You both love", love}, {"You disagree on", clash}} {
		var lines []string
		for _, p := range x.ps[:min(5, len(x.ps))] {
			lines = append(lines, fmt.Sprintf("**%s** %s / %s", escape(clip(p.Film.Name(), 70)), stars(p.A), stars(p.B)))
		}
		if len(lines) > 0 {
			em.Fields = append(em.Fields, &discordgo.MessageEmbedField{Name: x.name, Value: clip(strings.Join(lines, "\n"), 1024)})
		}
	}
}

// table lines up both people's counts, with a sign for who has more. It is kept
// narrow enough not to wrap on a phone.
func table(what, a, b string, ms []stats.Match) string {
	a, b = clip(a, 8), clip(b, 8)
	nameW, aW, bW := len(what), max(len([]rune(a)), 3), max(len([]rune(b)), 3)
	for _, m := range ms {
		nameW = max(nameW, len([]rune(clip(m.Name, 18))))
	}
	var s strings.Builder
	fmt.Fprintf(&s, "```\n%-*s %*s   %-*s\n", nameW, what, aW, a, bW, b)
	for _, m := range ms {
		sign := "•"
		if m.A > m.B {
			sign = ">"
		} else if m.A < m.B {
			sign = "<"
		}
		fmt.Fprintf(&s, "%-*s %*d %s %d\n", nameW, strings.ReplaceAll(clip(m.Name, 18), "`", "'"), aW, m.A, sign, m.B)
	}
	return s.String() + "```"
}
