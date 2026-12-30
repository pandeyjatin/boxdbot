package bot

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// quota is how often one person may do something.
type quota struct {
	what string // shares a count with every quota of the same name
	max  int
	per  time.Duration

	refund bool // don't count uses that failed
}

const day = 24 * time.Hour // from a person's first use, not midnight

var (
	anything = quota{what: "commands or button presses", max: 20, per: time.Minute}
	heavy    = quota{what: "of the bigger commands (stats, comparisons and pictures)", max: 100, per: day, refund: true}
	games    = quota{what: "games of jumble", max: 30, per: day, refund: true}
	linking  = quota{what: "account changes", max: 5, per: day}
	imports  = quota{what: "imports", max: 10, per: day}
)

// dailyData is how much the database may send in a day before commands that need
// a lot of it stop until the next. Supabase's free plan includes 5 GB a month;
// this comes to 4.3 GB, which leaves room for everything small.
const dailyData = 140_000_000

type window struct {
	n    int
	ends time.Time
}

// take uses up one of a person's quota. If none are left it says so.
func (b *Bot) take(userID string, q quota) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if len(b.windows) > 10_000 {
		for k, w := range b.windows {
			if now.After(w.ends) {
				delete(b.windows, k)
			}
		}
	}
	k := [2]string{userID, q.what}
	w := b.windows[k]
	if now.After(w.ends) {
		w = window{0, now.Add(q.per)}
	}
	if w.n >= q.max {
		return fmt.Sprintf("That's your limit of %d %s for now. Try again <t:%d:R>.", q.max, q.what, w.ends.Unix()+1)
	}
	w.n++
	b.windows[k] = w
	return ""
}

// giveBack undoes take.
func (b *Bot) giveBack(userID string, q quota) {
	b.mu.Lock()
	defer b.mu.Unlock()
	k := [2]string{userID, q.what}
	if w := b.windows[k]; w.n > 0 {
		w.n--
		b.windows[k] = w
	}
}

// allow is asked before every command and button press. It returns why not, or "".
func (b *Bot) allow(userID string) string {
	b.mu.Lock()
	now := time.Now()
	fast := now.Sub(b.lastUse[userID]) < cooldown
	if !fast {
		if len(b.lastUse) > 10_000 {
			clear(b.lastUse)
		}
		b.lastUse[userID] = now
	}
	b.mu.Unlock()
	if fast {
		return "One moment, you're going a little fast."
	}
	return b.take(userID, anything)
}

// spend is asked before fetching a lot from the database.
func (b *Bot) spend() error {
	total := b.store.Received()
	date := time.Now().UTC().Format(time.DateOnly)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dataDay != date {
		b.dataDay, b.dataFrom, b.dataWarned = date, total, false
	}
	if total-b.dataFrom < dailyData {
		return nil
	}
	if !b.dataWarned {
		b.dataWarned = true
		slog.Warn("daily database traffic used up, big commands are off until midnight UTC", "bytes", total-b.dataFrom)
	}
	midnight := time.Now().UTC().Truncate(day).Add(day)
	return sorry("I've used up today's data allowance, so this has to wait. It works again <t:%d:R>. Smaller commands such as `recent`, `film` and `jumble` still work.", midnight.Unix())
}

// wait takes a slot, for work of which only so much may go on at once. Free hosts
// have little memory and a fraction of a processor. Call the result when done.
func wait(ctx context.Context, slots chan struct{}) (func(), error) {
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-ctx.Done():
		return nil, sorry("I'm busy with other people's requests. Try again in a minute.")
	}
}
