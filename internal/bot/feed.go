package bot

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"boxdbot/internal/letterboxd"
	"boxdbot/internal/store"
	"boxdbot/internal/tmdb"

	"github.com/bwmarrin/discordgo"
)

const (
	requestGap   = 2 * time.Second // between any two requests to Letterboxd
	blockedPause = 30 * time.Minute
	refreshGap   = time.Minute // per account, for refreshes caused by commands
	maxPosts     = 5           // per account, server and check
	maxPings     = 50
)

// fetch reads a feed, spacing requests out and pausing if Letterboxd objects.
func (b *Bot) fetch(ctx context.Context, username string) (*letterboxd.Feed, error) {
	b.mu.Lock()
	now := time.Now()
	if now.Before(b.blockedUntil) {
		b.mu.Unlock()
		return nil, letterboxd.ErrBlocked
	}
	at := b.nextRequest
	if at.Before(now) {
		at = now
	}
	b.nextRequest = at.Add(requestGap)
	b.lastFetch[username] = at
	b.mu.Unlock()
	if !sleep(ctx, time.Until(at)) {
		return nil, ctx.Err()
	}
	feed, err := b.lb.Feed(ctx, username)
	if errors.Is(err, letterboxd.ErrBlocked) {
		b.mu.Lock()
		b.blockedUntil = time.Now().Add(blockedPause)
		b.mu.Unlock()
		slog.Warn("Letterboxd refused a request, pausing", "for", blockedPause)
	}
	return feed, err
}

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// update fetches an account's feed, stores it and announces what is new. It
// returns how much that was.
func (b *Bot) update(ctx context.Context, username string) (int, error) {
	feed, err := b.fetch(ctx, username)
	if err != nil {
		return 0, err
	}
	// Most checks find nothing new. Saving would then rewrite every entry as it is.
	j, err := json.Marshal(feed)
	if err != nil {
		return 0, err
	}
	hash := sha256.Sum256(j)
	b.mu.Lock()
	old, known := b.feeds[username]
	b.mu.Unlock()
	if known && old == hash {
		return 0, b.store.Touch(ctx, username)
	}
	news, err := b.store.SaveFeed(ctx, username, feed)
	if err != nil {
		return 0, err
	}
	b.mu.Lock()
	b.feeds[username] = hash
	b.mu.Unlock()
	b.changed(username)
	b.wakeMeta()
	if len(news) > 0 {
		b.announce(ctx, username, news)
	}
	return len(news), nil
}

func (b *Bot) fetchedRecently(username string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return time.Since(b.lastFetch[username]) < refreshGap
}

// refresh brings an account up to date before a command shows it. Failure is
// fine: the command then shows what is stored.
func (b *Bot) refresh(ctx context.Context, username string) {
	if b.fetchedRecently(username) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := b.update(ctx, username); err != nil {
		slog.Warn("refreshing", "account", username, "err", err)
	}
}

func (b *Bot) pollLoop(ctx context.Context) {
	for wait := 30 * time.Second; sleep(ctx, wait); wait = 5 * time.Minute {
		due, err := b.store.DuePolls(ctx, b.cfg.Poll)
		if err != nil {
			slog.Error("listing accounts to check", "err", err)
			continue
		}
		for _, username := range due {
			_, err := b.update(ctx, username)
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, letterboxd.ErrBlocked) {
				break // the accounts stay due for when the pause ends
			}
			if err != nil {
				slog.Warn("checking feed", "account", username, "err", err)
				if err := b.store.Touch(ctx, username); err != nil {
					slog.Error("marking account", "err", err)
				}
			}
		}
	}
}

func (b *Bot) announce(ctx context.Context, username string, news []store.News) {
	users, err := b.store.UsersOf(ctx, username)
	if err != nil {
		slog.Error("announcing", "err", err)
		return
	}
	done := map[string]bool{} // two members may share an account
	for _, u := range users {
		if !u.Announce {
			continue
		}
		guilds, err := b.store.GuildsOf(ctx, u.DiscordID)
		if err != nil {
			slog.Error("announcing", "err", err)
			return
		}
		for _, g := range guilds {
			if b.isOff(g) {
				continue
			}
			feed, err := b.store.GuildFeed(ctx, g)
			if err != nil {
				slog.Error("announcing", "err", err)
				continue
			}
			if done[g] || feed.Mode == "off" || !b.isMember(g, u.DiscordID) {
				continue
			}
			done[g] = true
			b.post(ctx, feed, u, news)
		}
	}
}

func (b *Bot) post(ctx context.Context, feed store.GuildFeed, u store.User, news []store.News) {
	var show []store.News
	for _, n := range news {
		if feed.Mode == "all" || n.IsReview() {
			show = append(show, n)
		}
	}
	if len(show) == 0 {
		return
	}
	skipped := max(0, len(show)-maxPosts)
	show = show[skipped:]

	followers, err := b.store.Followers(ctx, feed.GuildID, u.DiscordID)
	if err != nil {
		slog.Error("listing followers", "err", err)
	}
	followers = followers[:min(len(followers), maxPings)]
	allowed := noMentions()
	var pings []string
	if feed.Role != "" {
		allowed.Roles = []string{feed.Role}
		pings = append(pings, "<@&"+feed.Role+">")
	}
	for _, id := range followers {
		allowed.Users = append(allowed.Users, id)
		pings = append(pings, "<@"+id+">")
	}

	msg := &discordgo.MessageSend{Content: strings.Join(pings, " "), AllowedMentions: allowed}
	for _, n := range show {
		msg.Embeds = append(msg.Embeds, newsEmbed(u, n.Entry))
	}
	if skipped > 0 {
		msg.Embeds[0].Footer = &discordgo.MessageEmbedFooter{Text: "and " + plural(skipped, "earlier film")}
	}
	if _, err := b.send(feed.Channel, msg); err != nil {
		slog.Warn("posting to feed", "guild", feed.GuildID, "err", err)
		if restCode(err) == discordgo.ErrCodeUnknownChannel {
			feed.Mode = "off"
			if err := b.store.SetGuildFeed(ctx, feed); err != nil {
				slog.Error("turning feed off", "err", err)
			}
		}
	}
}

func newsEmbed(u store.User, e letterboxd.Entry) *discordgo.MessageEmbed {
	verb := "watched"
	if e.Rewatch {
		verb = "rewatched"
	}
	if e.IsReview() {
		verb = "reviewed"
	}
	desc := fmt.Sprintf("<@%s> %s this", u.DiscordID, verb)
	if v := verdict(e.Rating, e.Liked); v != "" {
		desc += "\n**" + v + "**"
	}
	if e.IsReview() {
		desc += "\n\n" + reviewText(e.Review, e.Spoilers, 800)
	}
	em := &discordgo.MessageEmbed{
		Author: byline(u), Title: clip(store.Film{Title: e.Title, Year: e.Year}.Name(), 250), URL: e.Link, Description: desc, Color: green,
	}
	if e.Poster != "" {
		em.Thumbnail = &discordgo.MessageEmbedThumbnail{URL: e.Poster}
	}
	return em
}

// ---- metadata ----

const metaWorkers = 4

func (b *Bot) wakeMeta() {
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

// metaLoop fills in genres, runtimes and so on for films that lack them.
func (b *Bot) metaLoop(ctx context.Context) {
	if !b.tmdb.Enabled() {
		return
	}
	failures := map[int64]int{}
	for {
		films, err := b.store.FilmsToFetch(ctx, 100)
		if err != nil && ctx.Err() == nil {
			slog.Error("listing films to fetch", "err", err)
		}
		if len(films) == 0 {
			select {
			case <-ctx.Done():
				return
			case <-b.kick:
			case <-time.After(5 * time.Minute):
			}
			continue
		}
		var (
			wg    sync.WaitGroup
			mu    sync.Mutex
			pause time.Duration
			queue = make(chan store.QueuedFilm)
		)
		for range metaWorkers {
			wg.Go(func() {
				for f := range queue {
					err := b.fetchMeta(ctx, f)
					mu.Lock()
					switch {
					case err == nil || ctx.Err() != nil:
					case errors.Is(err, tmdb.ErrAuth):
						pause = time.Hour
						slog.Error("TMDB rejected TMDB_KEY, check it and restart")
					case errors.Is(err, tmdb.ErrRateLimited):
						pause = max(pause, 10*time.Second)
					default:
						pause = max(pause, 30*time.Second)
						slog.Warn("fetching metadata", "film", f.Name(), "err", err)
						if failures[f.ID]++; failures[f.ID] >= 5 {
							delete(failures, f.ID)
							if err := b.store.SaveMeta(ctx, f.ID, nil); err != nil {
								slog.Error("saving metadata", "err", err)
							}
						}
					}
					mu.Unlock()
					sleep(ctx, 250*time.Millisecond) // about 30 requests a second in all
				}
			})
		}
		for _, f := range films {
			mu.Lock()
			stop := pause > 0 || ctx.Err() != nil
			mu.Unlock()
			if stop {
				break
			}
			queue <- f
		}
		close(queue)
		wg.Wait()
		if !sleep(ctx, pause) {
			return
		}
	}
}

func (b *Bot) fetchMeta(ctx context.Context, f store.QueuedFilm) error {
	var d *tmdb.Details
	var err error
	switch {
	case f.TMDBID == 0:
		d, err = b.tmdb.Find(ctx, f.Title, f.Year)
	case f.HasMeta && !f.Sure && f.Votes < tmdb.WellKnown:
		d, err = b.rematch(ctx, f.Film)
	default:
		d, err = b.tmdb.Get(ctx, f.TMDBType, f.TMDBID)
	}
	if errors.Is(err, tmdb.ErrNotFound) {
		d, err = nil, nil
	}
	if err != nil {
		return err
	}
	if err := b.store.SaveMeta(ctx, f.ID, d); err != nil {
		return err
	}
	if !f.HasMeta || (d != nil && d.ID != f.TMDBID) { // new vote counts can wait until the caches expire
		b.libraries.clear() // any of them may hold this film
		b.overlap.clear()
	}
	return nil
}

// rematch fetches a little known film that was found by searching. If there is a
// far better known one by now, the search had probably picked the wrong film.
func (b *Bot) rematch(ctx context.Context, f store.Film) (*tmdb.Details, error) {
	d, err := b.tmdb.Find(ctx, f.Title, f.Year)
	if err != nil && !errors.Is(err, tmdb.ErrNotFound) {
		return nil, err
	}
	switch {
	case err != nil:
	case d.ID == f.TMDBID && d.Type == f.TMDBType:
		return d, nil
	case tmdb.Eclipses(d.Votes, f.Votes):
		slog.Info("film matched again", "film", f.Name(), "from", f.TMDBID, "to", d.ID)
		return d, nil
	}
	return b.tmdb.Get(ctx, f.TMDBType, f.TMDBID)
}
