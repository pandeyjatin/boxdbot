package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"boxdbot/internal/letterboxd"
)

const serverRefreshGap = 15 * time.Minute

// refreshNow is the refresh command: it checks Letterboxd without waiting for the
// next automatic check.
func (b *Bot) refreshNow(c *call) (*reply, error) {
	if c.args["who"] == "server" {
		return b.refreshServer(c)
	}
	u, err := b.member(c)
	if err != nil {
		return nil, err
	}
	r := &reply{buttons: [][]button{{c.again("refresh", "Refresh", false)}}}
	if b.fetchedRecently(u.Username) {
		r.text = fmt.Sprintf("`%s` is up to date. I checked less than a minute ago.", u.Username)
		return r, nil
	}
	news, err := b.update(c.ctx, u.Username)
	if err != nil {
		slog.Warn("refreshing", "account", u.Username, "err", err)
		return nil, sorry("Letterboxd isn't answering right now. Try again in a little while.")
	}
	r.text = fmt.Sprintf("Checked `%s`: nothing new.", u.Username)
	if news > 0 {
		r.text = fmt.Sprintf("Checked `%s`: %s.", u.Username, plural(news, "new log"))
	}
	return r, nil
}

// refreshServer checks everyone in a server. Requests are spaced out, so it
// answers at once and edits its message when done.
func (b *Bot) refreshServer(c *call) (*reply, error) {
	if c.guildID == "" {
		return nil, sorry("That only works in a server.")
	}
	if err := b.checkChannel(c.guildID, c.channelID); err != nil { // without these it can't edit the message
		return nil, err
	}
	users, err := b.store.GuildUsers(c.ctx, c.guildID)
	if err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return nil, sorry("Nobody here has linked a Letterboxd account yet.")
	}
	var names []string
	seen := map[string]bool{}
	for _, u := range users {
		if !seen[u.Username] && !b.fetchedRecently(u.Username) {
			names = append(names, u.Username)
		}
		seen[u.Username] = true
	}
	again := [][]button{{c.again("refresh", "Refresh server", false)}}
	if len(names) == 0 {
		return &reply{text: "Everyone here was checked less than a minute ago.", buttons: again}, nil
	}

	b.mu.Lock()
	last := b.serverRefresh[c.guildID]
	early := time.Since(last) < serverRefreshGap
	if !early {
		b.serverRefresh[c.guildID] = time.Now()
	}
	b.mu.Unlock()
	if early {
		return nil, sorry("This server was refreshed <t:%d:R>. You can do it again <t:%d:R>.", last.Unix(), last.Add(serverRefreshGap).Unix())
	}

	wait := time.Duration(len(names)) * requestGap
	took := plural(max(1, int(wait.Seconds())), "second")
	if wait > 90*time.Second {
		took = plural(int(wait.Minutes()+0.5), "minute")
	}
	return &reply{
		text: fmt.Sprintf("Checking %s on Letterboxd. This takes about %s.", plural(len(names), "member"), took),
		sent: func(messageID string) {
			go func() {
				if text := b.refreshAll(b.life, names); text != "" {
					b.edit(c.channelID, messageID, &reply{text: text, buttons: again})
				}
			}()
		},
	}, nil
}

// refreshAll checks accounts one by one and says how it went, or nothing if the
// bot is shutting down.
func (b *Bot) refreshAll(ctx context.Context, names []string) string {
	checked, failed, logs, people := 0, 0, 0, 0
	blocked := false
	for _, name := range names {
		news, err := b.update(ctx, name)
		if ctx.Err() != nil {
			return ""
		}
		if errors.Is(err, letterboxd.ErrBlocked) {
			blocked = true
			break
		}
		if err != nil {
			slog.Warn("refreshing", "account", name, "err", err)
			failed++
			continue
		}
		checked++
		if news > 0 {
			logs += news
			people++
		}
	}
	s := []string{fmt.Sprintf("Checked %s: nothing new.", plural(checked, "member"))}
	if logs > 0 {
		s[0] = fmt.Sprintf("Checked %s: %s from %d of them.", plural(checked, "member"), plural(logs, "new log"), people)
	}
	if failed > 0 {
		s = append(s, fmt.Sprintf("I couldn't read %s.", plural(failed, "feed")))
	}
	if blocked {
		s = append(s, "Letterboxd asked me to slow down, so I stopped early. I'll check the others later.")
	}
	return strings.Join(s, " ")
}
