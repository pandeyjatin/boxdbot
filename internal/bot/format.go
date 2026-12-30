package bot

import (
	"fmt"
	"strings"

	"boxdbot/internal/store"

	"github.com/bwmarrin/discordgo"
)

const green = 0x00E054

func stars(r float64) string {
	if r <= 0 {
		return ""
	}
	s := strings.Repeat("★", int(r))
	if r != float64(int(r)) {
		s += "½"
	}
	return s
}

// verdict is a rating and like, as Letterboxd shows them.
func verdict(rating float64, liked bool) string {
	s := stars(rating)
	if liked {
		s = strings.TrimSpace(s + " ♥")
	}
	return s
}

var escaper = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `_`, `\_`, "`", "\\`", `~`, `\~`, `|`, `\|`, `[`, `\[`, `]`, `\]`, `>`, `\>`, `#`, `\#`, `<`, `\<`)

func escape(s string) string { return escaper.Replace(s) }

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func accountURL(username string) string { return "https://letterboxd.com/" + username + "/" }

func filmURL(f store.Film) string {
	if f.TMDBID > 0 && f.TMDBType == "movie" {
		return fmt.Sprintf("https://letterboxd.com/tmdb/%d", f.TMDBID)
	}
	return ""
}

func byline(u store.User) *discordgo.MessageEmbedAuthor {
	name := u.DisplayName
	if name == "" {
		name = u.Username
	}
	return &discordgo.MessageEmbedAuthor{Name: name, URL: accountURL(u.Username)}
}

func field(name, value string) *discordgo.MessageEmbedField {
	if value == "" {
		value = "–"
	}
	return &discordgo.MessageEmbedField{Name: name, Value: clip(value, 1024), Inline: true}
}

// reviewText hides reviews marked as spoilers behind a click.
func reviewText(s string, spoilers bool, limit int) string {
	s = escape(clip(s, limit))
	if spoilers {
		return "||" + s + "||"
	}
	return s
}
