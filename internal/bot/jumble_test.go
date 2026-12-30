package bot

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

func TestScramble(t *testing.T) {
	sorted := func(s string) string {
		r := strings.Split(strings.ToUpper(s), "")
		sort.Strings(r)
		return strings.Join(r, "")
	}
	for _, s := range []string{"Heat", "Spider-Man: No Way Home", "Amélie", "Ran Up a", "AAA Aaa", "2001: A Space Odyssey"} {
		for range 50 {
			got := scramble(s)
			if sorted(got) != sorted(s) {
				t.Fatalf("%q became %q", s, got)
			}
			if s != "AAA Aaa" && got == strings.ToUpper(s) {
				t.Fatalf("%q was not scrambled", s)
			}
		}
	}
	if got := scramble("Spider-Man: Home"); got[6] != '-' || got[10] != ':' {
		t.Errorf("punctuation moved: %s", got)
	}
}

func TestJudge(t *testing.T) {
	for _, x := range []struct{ title, guess, want string }{
		{"Heat", "heat", right}, {"Heat", " HEAT! ", right}, {"Heat", "hear", nearly}, {"Heat", "ran", wrong},
		{"The Matrix", "matrix", right}, {"The Matrix", "teh matrix", nearly}, {"Matrix", "the matrix", right},
		{"Amélie", "amelie", right}, {"Pride & Prejudice", "pride and prejudice", right},
		{"Interstellar", "intersteller", right}, {"Parasite", "parasiet", right},
		{"Toy Story 2", "toy story 2", right}, {"Toy Story 2", "toy story 3", nearly}, {"Toy Story 2", "toy story", nearly},
		{"Alien³", "alien 3", right}, {"The", "the", right}, {"Dune", "lol", wrong}, {"Dune", "", wrong},
	} {
		if got := judge(x.title, x.guess); got != x.want {
			t.Errorf("%q for %q: got %s, want %s", x.guess, x.title, got, x.want)
		}
	}
}

func TestJumble(t *testing.T) {
	w := newWorld(t)
	w.set("dave", item{1, "Heat", 5, "", time.Now()})
	w.set("sam", item{2, "Parasite", 4, "", time.Now()})
	w.expect("1", "jumble", "haven't linked")
	w.expect("1", "link dave", "Linked")
	w.expect("2", "link sam", "Linked")
	w.expect("1", "jumble", "need a few films")
	w.fillMeta()

	say := func(by, text string) {
		w.skipWaits()
		w.sent, w.calls = nil, nil
		w.handleMessage(context.Background(), &discordgo.MessageCreate{Message: &discordgo.Message{
			ID: "m", ChannelID: "7", GuildID: guild, Content: text, Author: &discordgo.User{ID: by}}})
	}
	click := func(by string, x discordgo.MessageComponent) string {
		w.skipWaits()
		w.calls = nil
		w.handleInteraction(context.Background(), &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
			ID: "i", AppID: "a", Token: "tok", GuildID: guild, ChannelID: "7", Type: discordgo.InteractionMessageComponent,
			Member: &discordgo.Member{User: &discordgo.User{ID: by}},
			Data:   discordgo.MessageComponentInteractionData{CustomID: x.(discordgo.Button).CustomID, ComponentType: discordgo.ButtonComponent}}})
		return strings.Join(w.calls, "\n")
	}
	buttons := func() []discordgo.MessageComponent {
		t.Helper()
		if len(w.sent) != 1 || len(w.sent[0].Components) != 1 {
			t.Fatalf("no buttons: %+v", w.sent)
		}
		return w.sent[0].Components[0].(discordgo.ActionsRow).Components
	}
	has := func(got string, wants ...string) {
		t.Helper()
		got = strings.NewReplacer(`\u003c`, "<", `\u003e`, ">").Replace(got)
		for _, s := range wants {
			if !strings.Contains(got, s) {
				t.Errorf("want %q in %s", s, got)
			}
		}
	}

	say("1", ".jumble")
	desc := w.sent[0].Embeds[0].Description
	if strings.Contains(strings.ToLower(desc), "heat") || strings.Count(desc, "\n- ") != 3 {
		t.Errorf("start: %s", desc)
	}
	bs := buttons()
	say("2", ".jumble")
	has(w.sent[0].Content, "already a game")
	has(click("2", bs[0]), `"type":7`, "made in **Japan**")
	has(click("2", bs[1]), `"type":7`, "Guess the film")
	has(click("2", bs[2]), `"flags":64`, "Only the person who started")

	say("2", "hear")
	has(strings.Join(w.calls, ""), "PUT", nearly)
	say("2", "what a long conversation we are having in here today, everybody")
	if len(w.calls) != 0 {
		t.Errorf("reacted to chat: %v", w.calls)
	}
	say("2", "Heat")
	calls := strings.Join(w.calls, "")
	has(calls, right, "PATCH", "Guess the film", "Solved by <@2> in", `"components":[]`)
	if strings.Contains(calls, "Time runs out") || strings.Contains(calls, "Heat (2001)") {
		t.Errorf("the puzzle still counts down, or shows the film a second time: %s", calls)
	}
	has(w.sent[0].Embeds[0].Title, "Heat (2001)")
	has(w.sent[0].Embeds[0].Description, "<@2> got it in", "Directed by Director D", "100 min")
	again := buttons()[0]
	say("1", "Heat")
	if len(w.calls)+len(w.sent) != 0 {
		t.Errorf("answered after the end: %v %v", w.calls, w.sent)
	}
	has(click("1", bs[0]), "That game is over")

	// Playing again uses the clicker's own films, and giving up ends it.
	has(click("2", again), `"type":5`, "Guess the film", "<@2> gave it")
	g := w.jumbles.active["7"]
	if g == nil || g.film.Title != "Parasite" {
		t.Fatalf("second game: %+v", g)
	}
	stop := discordgo.Button{CustomID: g.button("", "stop", false).id}
	has(click("2", stop), `"type":7`, "<@2> gave up", "Parasite", "Play again")

	// Time running out edits the message.
	say("1", ".j")
	g, w.calls = w.jumbles.active["7"], nil
	g.timer.Reset(0)
	for i := 0; i < 100; i++ {
		time.Sleep(10 * time.Millisecond)
		w.mu.Lock()
		n := len(w.calls)
		w.mu.Unlock()
		if n > 0 {
			break
		}
	}
	w.mu.Lock()
	has(strings.Join(w.calls, ""), "PATCH", "Time's up", "Heat")
	w.mu.Unlock()
	if len(w.jumbles.active) != 0 {
		t.Error("game still on")
	}
	w.sent, w.calls = nil, nil

	// An answer can arrive before the bot knows its own message's ID.
	r := w.do("1", "jumble")
	say("2", "heat")
	w.calls = nil
	r.sent("late")
	has(strings.Join(w.calls, ""), "PATCH", "/messages/late", "Solved by <@2> in", `"components":[]`)

	// So can the end of the game, and then the message has to say so.
	r = w.do("1", "jumble")
	w.endJumble(w.jumbles.active["7"], "Time's up, nobody got it.")
	r.sent("late")
	has(strings.Join(w.calls, ""), "PATCH", "/messages/late", "Time's up")
}
