package bot

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"boxdbot/internal/config"
	"boxdbot/internal/store/storetest"
	"boxdbot/internal/tmdb"

	"github.com/bwmarrin/discordgo"
)

func TestCache(t *testing.T) {
	c := cache[string, string]{ttl: time.Hour, max: 10, size: func(s string) int { return len(s) }}
	loads := 0
	get := func(k, v string) string {
		got, _ := c.get(k, func() (string, error) { loads++; return v, nil })
		return got
	}
	if get("a", "1234") != "1234" || get("a", "other") != "1234" || loads != 1 {
		t.Error("not kept")
	}
	get("b", "1234")
	get("c", "1234") // 12 in all, so the oldest goes
	if _, ok := c.peek("a"); ok || c.total != 8 || len(c.items) != 2 {
		t.Errorf("not limited: %d in %v", c.total, c.items)
	}
	if get("big", "12345678901"); len(c.items) != 2 {
		t.Error("made room for something that can't fit")
	}
	c.drop(func(k string) bool { return k == "b" })
	if _, ok := c.peek("b"); ok || c.total != 4 {
		t.Errorf("not dropped: %d in %v", c.total, c.items)
	}
	c.put("c", "12")
	if v, _ := c.peek("c"); v != "12" || c.total != 2 {
		t.Errorf("not replaced: %q, %d", v, c.total)
	}
	if _, err := c.get("d", func() (string, error) { return "x", errors.New("no") }); err == nil || len(c.items) != 1 {
		t.Error("kept a failure")
	}
	// Something loaded before a change must not be kept after it.
	if v, _ := c.get("e", func() (string, error) { c.clear(); return "old", nil }); v != "old" || len(c.items) != 0 {
		t.Errorf("kept a stale value: %v", c.items)
	}
	c.ttl = -time.Second
	if get("f", "1"); get("f", "2") != "2" {
		t.Error("kept for too long")
	}
}

// rawWorld is newWorld with a way to change the database behind the bot's back.
func rawWorld(t *testing.T) (*world, func(string)) {
	w := newWorld(t)
	st, raw := storetest.OpenRaw(t)
	w.store = st
	return w, raw
}

func (w *world) check(user string) int {
	w.t.Helper()
	w.skipWaits()
	n, err := w.update(context.Background(), user)
	if err != nil {
		w.t.Fatal(err)
	}
	return n
}

func TestUnchangedFeedIsNotSaved(t *testing.T) {
	w, raw := rawWorld(t)
	ctx := context.Background()
	old := item{1, "Heat", 3, "", time.Now().Add(-time.Hour)}
	w.set("dave", old)
	w.expect("1", "link dave", "Linked")
	rating := func() float64 {
		t.Helper()
		lib, err := w.store.Library(ctx, "dave")
		if err != nil || len(lib) == 0 {
			t.Fatal(lib, err)
		}
		return lib[len(lib)-1].Rating
	}
	w.check("dave")
	raw(`UPDATE SCHEMA.library SET rating = 1; UPDATE SCHEMA.accounts SET polled_at = 5`)
	if w.check("dave"); rating() != 1 {
		t.Error("saved a feed that had not changed")
	}
	if due, err := w.store.DuePolls(ctx, time.Minute); err != nil || len(due) != 0 {
		t.Errorf("checking did not count: %v %v", due, err)
	}
	w.set("dave", old, item{2, "Alien", 5, "", time.Now().Add(time.Minute)})
	if n := w.check("dave"); n != 1 || rating() != 3 {
		t.Errorf("a changed feed: %d new, rating %v", n, rating())
	}

	// An import must be followed by a full save, whether or not the feed changed.
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, text := range map[string]string{"profile.csv": "Date Joined,Username\n2020-01-01,dave\n",
		"watched.csv": "Date,Name,Year,Letterboxd URI\n2020-01-01,Heat,2001,x\n", "ratings.csv": "Date,Name,Year,Letterboxd URI,Rating\n2020-01-01,Heat,2001,x,0.5\n"} {
		f, _ := z.Create(name)
		io.WriteString(f, text)
	}
	z.Close()
	w.files["/export.zip"] = buf.Bytes()
	w.skipWaits()
	if r := w.execute(w.byName["import"], &call{ctx: ctx, userID: "1", args: map[string]string{}, file: &discordgo.MessageAttachment{URL: w.srv.URL + "/export.zip"}}, nil); !strings.Contains(r.text, "Imported") {
		t.Fatal(r.text)
	}
	if rating() != 3 {
		t.Errorf("the export's old rating won: %v", rating())
	}
	if r := w.do("1", "recent"); r.embed.Footer != nil {
		t.Errorf("still says history is missing: %v", r.embed.Footer)
	}
}

func TestCachedAnswersStayRight(t *testing.T) {
	w, raw := rawWorld(t)
	old := time.Now().Add(-48 * time.Hour)
	heat := item{1, "Heat", 5, "", old}
	w.set("dave", heat)
	w.set("sam", heat)
	w.expect("1", "link dave", "Linked")
	w.expect("2", "link sam", "Linked")
	w.fillMeta()

	w.expect("1", "top genres", "Drama")
	w.expect("1", "taste <@2>", "Heat")
	w.expect("1", "affinity", "<@2>")
	raw(`DELETE FROM SCHEMA.library`)
	w.expect("1", "top genres", "Drama") // from memory
	w.expect("1", "top films", "Heat")
	w.expect("1", "taste <@2>", "Heat")
	w.expect("1", "affinity", "<@2>")

	// A new log shows at once.
	w.set("dave", heat, item{2, "Parasite", 5, "", time.Now().Add(time.Minute)})
	if n := w.check("dave"); n != 1 {
		t.Fatalf("%d new", n)
	}
	w.expect("1", "top films", "Parasite")
	w.fillMeta()
	w.expect("1", "top directors", "Director D")

	// So does unlinking.
	w.expect("2", "unlink", "Unlinked")
	w.expect("2", "recent", "haven't linked")
	w.expect("1", "recent <@2>", "hasn't linked")
	w.expect("1", "affinity", "Nobody else here")
	w.expect("2", "link sam", "Linked")
	w.expect("1", "recent <@2>", "Heat")

	// Someone who used the bot here before linking elsewhere is still met here.
	w.expect("3", "recent", "haven't linked")
	w.skipWaits()
	w.execute(w.byName["link"], &call{ctx: context.Background(), userID: "3", args: map[string]string{"username": "sam"}}, nil)
	w.expect("3", "recent", "Heat")
	if us, err := w.store.GuildUsers(context.Background(), guild); err != nil || len(us) != 3 {
		t.Errorf("met %+v %v", us, err)
	}
}

func TestUsesAreSavedLater(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	total := func() int {
		a, err := w.store.Analytics(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		return a.Uses[guild]
	}
	w.do("1", "help")
	w.do("1", "help")
	if n := total(); n != 0 {
		t.Errorf("saved %d at once", n)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	w.saveUses(gone) // fails, and must not lose them
	w.do("1", "help")
	w.saveUses(ctx)
	w.saveUses(ctx)
	if n := total(); n != 3 {
		t.Errorf("counted %d, want 3", n)
	}
}

func TestGridIsKept(t *testing.T) {
	w := newWorld(t)
	w.set("dave", item{1, "Heat", 5, "", time.Now()})
	w.expect("1", "link dave", "Linked")
	films, _ := w.store.FilmsWithoutMeta(context.Background(), 1)
	if err := w.store.SaveMeta(context.Background(), films[0].ID, &tmdb.Details{ID: 5, Type: "movie", Backdrop: "/b.jpg", Poster: "/p.jpg"}); err != nil {
		t.Fatal(err)
	}
	var pic bytes.Buffer
	png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 8, 4)))
	var gets atomic.Int32
	down := true
	w.http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		gets.Add(1)
		if down {
			return nil, errors.New("down")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(pic.Bytes())), Request: r}, nil
	})}
	draw := func() []byte {
		t.Helper()
		r := w.do("1", "grid")
		if len(r.image) == 0 {
			t.Fatal(r.text)
		}
		return r.image
	}
	draw() // without pictures, so not worth keeping
	down = false
	before := gets.Load()
	a, b := draw(), draw()
	if n := gets.Load() - before; n != 1 || !bytes.Equal(a, b) {
		t.Errorf("%d downloads for two grids", n)
	}
}

func TestDrawWaitsForASlot(t *testing.T) {
	w := newBot(config.Config{}, nil)
	w.drawing <- struct{}{}
	w.drawing <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := w.draw(ctx, func() ([]byte, error) { t.Error("drew a third at once"); return nil, nil }); err == nil {
		t.Error("no message about being busy")
	}
	<-w.drawing
	if _, err := w.draw(context.Background(), func() ([]byte, error) { return nil, nil }); err != nil || len(w.drawing) != 1 {
		t.Errorf("slot not used and given back: %v, %d", err, len(w.drawing))
	}
}

func TestRefresh(t *testing.T) {
	w := newWorld(t)
	soon := time.Now().Add(time.Minute)
	heat := item{1, "Heat", 5, "", time.Now().Add(-time.Hour)}
	w.set("dave", heat)
	w.set("sam", heat)
	w.expect("1", "refresh", "haven't linked")
	w.expect("1", "refresh server", "Nobody here")
	w.expect("1", "link dave", "Linked")
	w.expect("2", "link sam", "Linked")
	stale := func() {
		w.Bot.mu.Lock()
		defer w.Bot.mu.Unlock()
		clear(w.lastFetch)
	}

	w.expect("1", "refresh", "up to date")
	stale()
	w.expect("1", "refresh", "nothing new")
	w.set("dave", heat, item{2, "Alien", 4, "", soon})
	w.expect("1", "refresh", "up to date") // checked a moment ago
	stale()
	r := w.expect("2", "refresh <@1>", "Checked `dave`: 1 new log.")
	if len(r.buttons) != 1 || r.buttons[0][0].id != "refresh:2:user=1" {
		t.Errorf("button: %+v", r.buttons)
	}
	for _, c := range []string{"recent", "profile"} {
		if r := w.do("1", c); len(r.buttons) != 1 || r.buttons[0][0].label != "Refresh" || r.buttons[0][0].id != c+":1:" {
			t.Errorf("%s: %+v", c, r.buttons)
		}
	}

	// The whole server.
	edits := func() string {
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, c := range w.calls {
			if strings.HasPrefix(c, "PATCH") && strings.Contains(c, "/channels/7/messages/sent9") {
				return c
			}
		}
		return ""
	}
	w.expect("1", "refresh <@2>", "nothing new")
	w.expect("1", "refresh server", "less than a minute ago")
	stale()
	w.set("dave", heat, item{2, "Alien", 4, "", soon}, item{3, "Tron", 4, "", soon})
	w.set("sam", heat, item{4, "Tron", 4, "", soon}, item{5, "Jaws", 4, "", soon})
	r = w.expect("1", "refresh server", "Checking 2 members", "about 4 seconds")
	r.sent("sent9")
	for deadline := time.Now().Add(10 * time.Second); edits() == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
	}
	if got := edits(); !strings.Contains(got, "Checked 2 members: 3 new logs from 2 of them.") || !strings.Contains(got, "Refresh server") {
		t.Errorf("result: %q", got)
	}
	stale()
	w.expect("2", "refresh server", "was refreshed", "again")
	if r := w.execute(w.byName["refresh"], &call{ctx: context.Background(), userID: "9", args: map[string]string{"who": "server"}}, nil); !strings.Contains(r.text, "only works in a server") {
		t.Errorf("in a direct message: %s", r.text)
	}

	// Trouble with single feeds, and with Letterboxd as a whole.
	w.skipWaits()
	if got := w.refreshAll(context.Background(), []string{"nobody", "dave"}); got != "Checked 1 member: nothing new. I couldn't read 1 feed." {
		t.Error(got)
	}
	w.Bot.mu.Lock()
	w.blockedUntil = time.Now().Add(time.Hour)
	w.Bot.mu.Unlock()
	if got := w.refreshAll(context.Background(), []string{"dave"}); !strings.Contains(got, "slow down") {
		t.Error(got)
	}
	w.expect("1", "refresh", "up to date")
	stale()
	w.expect("1", "refresh", "isn't answering")
}
