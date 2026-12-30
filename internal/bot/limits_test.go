package bot

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestLimits(t *testing.T) {
	w := newWorld(t)
	w.set("dave", item{1, "Heat", 5, "", time.Now()})
	w.expect("1", "link dave", "Linked")
	w.fillMeta()
	perMinute := false
	do := func(user, command string) string { // like do, but keeps the daily counts
		w.Bot.mu.Lock()
		clear(w.lastUse)
		if !perMinute {
			delete(w.windows, [2]string{user, anything.what})
		}
		w.Bot.mu.Unlock()
		return w.execute(w.byName[command], &call{ctx: context.Background(), guildID: guild, channelID: "7", userID: user, args: map[string]string{}}, nil).text
	}
	over := func(s string) bool { return strings.Contains(s, "your limit") }
	for i := range heavy.max {
		do("1", "affinity") // fails, as nobody else is here, so it must not count
		if s := do("1", []string{"profile", "top"}[i%2]); over(s) {
			t.Fatalf("stopped after %d: %s", i, s)
		}
	}
	if s := do("1", "top"); !over(s) || !strings.Contains(s, "Try again <t:") {
		t.Errorf("no limit on heavy commands: %s", s)
	}
	if over(do("1", "help")) || over(do("2", "top")) {
		t.Error("the limit reaches small commands or other people")
	}
	for i := range games.max {
		if s := do("1", "jumble"); s != "" {
			t.Fatalf("game %d: %s", i, s)
		}
		if s := do("1", "jumble"); i < games.max-1 && !strings.Contains(s, "already a game") { // doesn't count either
			t.Fatal(s)
		}
		w.endJumble(w.jumbles.active["7"], "")
	}
	if s := do("1", "jumble"); !strings.Contains(s, "limit of 30 games of jumble") || len(w.jumbles.active) != 0 {
		t.Errorf("no limit on games: %s", s)
	}
	perMinute = true
	for range anything.max {
		do("1", "help")
	}
	if s := do("1", "help"); !over(s) {
		t.Errorf("no limit on commands: %s", s)
	}
	w.Bot.mu.Lock()
	for k, x := range w.windows {
		x.ends = time.Now().Add(-time.Second)
		w.windows[k] = x
	}
	w.Bot.mu.Unlock()
	if over(do("1", "top")) {
		t.Error("the limit doesn't end")
	}
}

func TestDailyData(t *testing.T) {
	w := newWorld(t)
	w.set("dave", item{1, "Heat", 5, "", time.Now()})
	w.expect("1", "link dave", "Linked")
	before := w.store.Received()
	w.expect("1", "profile", "Heat")
	if n := w.store.Received() - before; n < 100 || n > 100_000 {
		t.Errorf("counted %d bytes", n)
	}
	w.Bot.mu.Lock()
	w.dataFrom -= dailyData
	w.Bot.mu.Unlock()
	w.expect("1", "profile", "Heat") // from memory
	w.libraries.clear()
	for _, c := range []string{"profile", "top genres", "receipt month", "iceberg month", "watchlist"} {
		w.expect("1", c, "data allowance", "works again <t:")
	}
	w.expect("1", "recent", "Heat")
	w.expect("1", "top films", "Heat")
	w.Bot.mu.Lock()
	w.dataDay = "2020-01-01"
	w.Bot.mu.Unlock()
	w.expect("1", "profile", "Heat") // a new day
}
