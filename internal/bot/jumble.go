package bot

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"boxdbot/internal/store"

	"github.com/bwmarrin/discordgo"
	"golang.org/x/text/unicode/norm"
)

const (
	jumbleTime   = 30 * time.Second
	jumbleHints  = 3  // shown at the start
	jumbleRepeat = 50 // films before one can come up again in a channel
)

// jumble is one game. Games live only in memory: they are over in seconds, and
// keeping score of every guess in the database would cost more than it is worth.
type jumble struct {
	id      string
	channel string
	starter string
	started time.Time
	film    store.LibraryFilm
	letters string
	hints   []string
	shown   int
	message string // ID, empty until it has been sent
	timer   *time.Timer
	result  *reply // what the message becomes once the game is over
}

type jumbles struct {
	mu     sync.Mutex
	active map[string]*jumble // by channel; nil while a film is being picked
	recent map[string][]int64 // films already used, by channel
}

func (b *Bot) jumble(c *call) (*reply, error) {
	u, err := b.member(&call{ctx: c.ctx, userID: c.userID})
	if err != nil {
		return nil, err
	}
	if c.guildID != "" { // without these, guesses would go unseen
		if err := b.checkChannel(c.guildID, c.channelID); err != nil {
			return nil, err
		}
	}
	js := &b.jumbles
	js.mu.Lock()
	if _, busy := js.active[c.channelID]; busy {
		js.mu.Unlock()
		return nil, sorry("There's already a game going in this channel.")
	}
	js.active[c.channelID] = nil
	recent := js.recent[c.channelID]
	js.mu.Unlock()

	f, ok, err := b.store.JumbleFilm(c.ctx, u.Username, recent)
	if err == nil && !ok && len(recent) > 0 {
		f, ok, err = b.store.JumbleFilm(c.ctx, u.Username, nil)
	}
	js.mu.Lock()
	defer js.mu.Unlock()
	if err != nil || !ok {
		delete(js.active, c.channelID)
		if err == nil {
			err = sorry("I need a few films from your library first. Their details fill in a few minutes after `/link` or `/import`.")
		}
		return nil, err
	}
	g := &jumble{
		id: strconv.FormatInt(rand.Int64(), 36), channel: c.channelID, starter: c.userID, started: time.Now(),
		film: f, letters: scramble(f.Title), hints: hintsFor(f, c.userID), shown: jumbleHints,
	}
	js.active[c.channelID] = g
	js.recent[c.channelID] = append(recent[max(0, len(recent)-jumbleRepeat+1):len(recent):len(recent)], f.ID)
	g.timer = time.AfterFunc(jumbleTime, func() { b.endJumble(g, "Time's up, nobody got it.") })
	r := g.view()
	r.sent = func(messageID string) {
		js.mu.Lock()
		g.message = messageID
		result := g.result
		js.mu.Unlock()
		if result != nil { // it ended while the message was on its way
			b.edit(g.channel, messageID, result)
		}
	}
	return r, nil
}

func (g *jumble) button(label, do string, off bool) button {
	c := &call{userID: g.starter}
	return c.again("jumble", label, off, "do", do, "game", g.id)
}

// puzzle is the letters and the hints so far, with a line below them.
func (g *jumble) puzzle(below string) *discordgo.MessageEmbed {
	g.shown = min(g.shown, len(g.hints))
	var s strings.Builder
	fmt.Fprintf(&s, "### `%s`\n", strings.ReplaceAll(g.letters, "`", "'"))
	for _, h := range g.hints[:g.shown] {
		s.WriteString("- " + h + "\n")
	}
	s.WriteString("\n" + below)
	return &discordgo.MessageEmbed{Title: "Guess the film", Description: s.String()}
}

// view is the message during the game.
func (g *jumble) view() *reply {
	return &reply{
		embed: g.puzzle(fmt.Sprintf("Type your answer in this channel. Time runs out <t:%d:R>.", g.started.Add(jumbleTime).Unix())),
		buttons: [][]button{{
			g.button("Add hint", "hint", g.shown == len(g.hints)), g.button("Reshuffle", "shuffle", false), g.button("Give up", "stop", false),
		}},
	}
}

func (g *jumble) reveal(how string) *reply {
	f := g.film.Film
	f.Overview = clip(f.Overview, 180) // a taste of it, not the whole film card
	em := filmEmbed(f)
	em.Description = strings.TrimSpace(how + "\n\n" + em.Description)
	return &reply{embed: em, buttons: [][]button{{g.button("Play again", "again", false)}}}
}

// close ends a game, unless it is over already. The caller holds the lock.
func (js *jumbles) close(g *jumble, result *reply) bool {
	if g.result != nil {
		return false
	}
	g.result = result
	g.timer.Stop()
	delete(js.active, g.channel)
	return true
}

func (b *Bot) endJumble(g *jumble, how string) {
	b.jumbles.mu.Lock()
	r := g.reveal(how)
	ended, message := b.jumbles.close(g, r), g.message
	b.jumbles.mu.Unlock()
	if ended && message != "" {
		b.edit(g.channel, message, r)
	}
}

// guess treats a message as an answer if a game is on in its channel.
func (b *Bot) guess(m *discordgo.MessageCreate) {
	js := &b.jumbles
	js.mu.Lock()
	g := js.active[m.ChannelID]
	if g == nil || len(m.Content) > 3*len(g.film.Title)+10 { // people may be chatting
		js.mu.Unlock()
		return
	}
	mark := judge(g.film.Title, m.Content)
	if mark != right {
		js.mu.Unlock()
		b.react(m.Message, mark)
		return
	}
	took := time.Since(g.started).Seconds()
	how := fmt.Sprintf("<@%s> got it in %.1f seconds.", m.Author.ID, took)
	// The winner's message shows the film. The puzzle only loses its countdown,
	// which Discord would keep running, and its buttons.
	solved := &reply{embed: g.puzzle(fmt.Sprintf("Solved by <@%s> in %.1f seconds.", m.Author.ID, took))}
	js.close(g, solved)
	message := g.message
	js.mu.Unlock()

	b.react(m.Message, mark)
	r := g.reveal(how)
	if _, err := b.send(m.ChannelID, &discordgo.MessageSend{
		Embeds: r.embeds(), Components: r.components(), AllowedMentions: noMentions(), Reference: m.SoftReference(),
	}); err != nil {
		slog.Error("announcing winner", "err", err)
	}
	if message != "" { // otherwise it is edited as soon as it has been sent
		b.edit(g.channel, message, solved)
	}
}

func (b *Bot) react(m *discordgo.Message, emoji string) {
	if err := b.dg.MessageReactionAdd(m.ChannelID, m.ID, emoji); err != nil {
		slog.Debug("reacting to guess", "err", err) // the game works without
	}
}

// clickJumble handles the buttons under a game.
func (b *Bot) clickJumble(ctx context.Context, i *discordgo.InteractionCreate, cmd *command, userID string, args map[string]string) {
	if args["do"] == "again" { // a new game from the clicker's own films
		b.respond(ctx, i, cmd, userID, map[string]string{}, nil, false)
		return
	}
	js := &b.jumbles
	js.mu.Lock()
	g := js.active[i.ChannelID]
	var r *reply
	sorry := ""
	switch {
	case g == nil || g.id != args["game"]:
		sorry = "That game is over."
	case args["do"] == "hint":
		g.shown++
		r = g.view()
	case args["do"] == "shuffle":
		g.letters = scramble(g.film.Title)
		r = g.view()
	case userID != g.starter:
		sorry = "Only the person who started the game can give up."
	default:
		r = g.reveal(fmt.Sprintf("<@%s> gave up.", userID))
		js.close(g, r)
	}
	js.mu.Unlock()

	answer := &discordgo.InteractionResponse{Type: discordgo.InteractionResponseUpdateMessage}
	if r != nil {
		answer.Data = &discordgo.InteractionResponseData{Embeds: r.embeds(), Components: r.components(), AllowedMentions: noMentions()}
	} else {
		answer.Type = discordgo.InteractionResponseChannelMessageWithSource
		answer.Data = &discordgo.InteractionResponseData{Content: sorry, Flags: discordgo.MessageFlagsEphemeral}
	}
	if err := b.dg.InteractionRespond(i.Interaction, answer); err != nil {
		slog.Error("answering click", "command", cmd.name, "err", err)
	}
}

// ---- words ----

// scramble shuffles the letters within each word, leaving punctuation in place.
func scramble(title string) string {
	words := strings.Fields(strings.ToUpper(title))
	for i, w := range words {
		r := []rune(w)
		var at []int
		differ := false
		for j, c := range r {
			if unicode.IsLetter(c) || unicode.IsDigit(c) {
				differ = differ || (len(at) > 0 && c != r[at[0]])
				at = append(at, j)
			}
		}
		for differ && string(r) == w {
			rand.Shuffle(len(at), func(x, y int) { r[at[x]], r[at[y]] = r[at[y]], r[at[x]] })
		}
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

const right, nearly, wrong = "✅", "🤔", "❌"

// judge compares a guess with a title, forgiving case, accents, punctuation, a
// leading article and small typos. Numbers must match, since they tell sequels apart.
func judge(title, guess string) string {
	t, g := squash(title), squash(guess)
	d := distance(t, g)
	slips := len(t) / 6
	switch {
	case d == 0 || (d <= slips && digits(t) == digits(g)):
		return right
	case d <= 2*slips+1 && d < len(t):
		return nearly
	}
	return wrong
}

func squash(s string) []rune {
	s = strings.ReplaceAll(strings.ToLower(s), "&", " and ")
	words := strings.Fields(s)
	if len(words) > 1 && (words[0] == "the" || words[0] == "a" || words[0] == "an") {
		words = words[1:]
	}
	var out []rune
	for _, c := range norm.NFKD.String(strings.Join(words, "")) {
		if unicode.IsLetter(c) || unicode.IsDigit(c) {
			out = append(out, c)
		}
	}
	return out
}

func digits(r []rune) string {
	var s strings.Builder
	for _, c := range r {
		if unicode.IsDigit(c) {
			s.WriteRune(c)
		}
	}
	return s.String()
}

// distance is how many letters must be added, dropped, changed or swapped with
// their neighbour to turn a into b.
func distance(a, b []rune) int {
	var before []int
	last := make([]int, len(b)+1)
	for j := range last {
		last[j] = j
	}
	for i := 1; i <= len(a); i++ {
		row := make([]int, len(b)+1)
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			row[j] = min(last[j]+1, row[j-1]+1, last[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				row[j] = min(row[j], before[j-2]+1)
			}
		}
		before, last = last, row
	}
	return last[len(b)]
}

// hintsFor lists what there is to say about a film, vague hints first.
func hintsFor(f store.LibraryFilm, starter string) []string {
	var hs []string
	add := func(ok bool, format string, a ...any) {
		if ok {
			hs = append(hs, fmt.Sprintf(format, a...))
		}
	}
	list := func(s []string, n int) string { return "**" + escape(strings.Join(s[:min(n, len(s))], ", ")) + "**" }
	add(len(f.Genres) > 0, "Its genres are %s", list(f.Genres, 3))
	add(f.Year > 0, "It came out in the **%ds**", f.Year/10*10)
	add(f.Rating > 0, "<@%s> gave it **%s**", starter, stars(f.Rating))
	add(len(f.Countries) > 0, "It was made in %s", list(f.Countries, 2))
	add(f.Runtime > 0, "It runs for **%d minutes**", f.Runtime)
	add(f.Year > 0, "To be exact, it came out in **%d**", f.Year)
	add(len(f.Directors) > 0, "It was directed by %s", list(f.Directors, 2))
	add(len(f.Actors) > 0, "It stars %s", list(f.Actors, 2))
	for _, c := range f.Title {
		add(true, "It starts with **%s**", escape(string(unicode.ToUpper(c))))
		break
	}
	return hs
}
