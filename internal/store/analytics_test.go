package store_test

import (
	"fmt"
	"testing"
	"time"

	"boxdbot/internal/letterboxd"
	. "boxdbot/internal/store"
	"boxdbot/internal/store/storetest"
)

func TestAnalytics(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	must(t, s.Link(ctx, "1", "dave", "Dave"))
	must(t, s.Link(ctx, "2", "sam", "Sam"))
	must(t, s.Link(ctx, "3", "sam", "Sam")) // shares an account
	must(t, s.Meet(ctx, "g", "1"))
	must(t, s.Meet(ctx, "g", "2"))
	now := time.Now().UTC()
	monday := now.Truncate(24*time.Hour).AddDate(0, 0, -(int(now.Weekday())+6)%7)
	_, err := s.SaveFeed(ctx, "dave", &letterboxd.Feed{DisplayName: "Dave", Entries: []letterboxd.Entry{
		entry("1", "Ancient", "x", now.AddDate(-1, 0, 0)), entry("2", "Sunday", "", monday.Add(-time.Second)), entry("3", "Monday", "", monday)}})
	must(t, err)
	must(t, s.SaveExport(ctx, "sam", &letterboxd.Export{Watched: []letterboxd.Rated{{Film: letterboxd.Film{Title: "Monday", Year: 2000}}}}))
	raw(`UPDATE SCHEMA.accounts SET linked_at = 1000 WHERE username = 'dave'`)
	today := now.Format(time.DateOnly)
	must(t, s.CountUses(ctx, map[Use]int{{today, "g", "taste"}: 2, {today, "", "recent"}: 1}))
	must(t, s.CountUses(ctx, map[Use]int{{today, "g", "taste"}: 1}))
	raw(`INSERT INTO SCHEMA.usage SELECT (now() AT TIME ZONE 'utc')::date - n, 'g', 'grid', 100 + n FROM unnest(ARRAY[29, 30]) n`)

	a, err := s.Analytics(ctx, "")
	must(t, err)
	got := fmt.Sprint(a.Users, a.RecentUsers, a.Imported, a.Active, a.Films, a.Seen, a.Logs, a.RecentLogs, a.Reviews)
	if want := "3 2 2 1 3 4 3 2 1"; got != want {
		t.Errorf("totals: got %s, want %s", got, want)
	}
	if n := len(a.Weeks); n != 12 || a.Weeks[11].N != 1 || a.Weeks[10].N != 1 || !a.Weeks[11].Day.Equal(monday) {
		t.Errorf("weeks: %+v", a.Weeks)
	}
	if n := len(a.Days); n != 30 || a.Days[29].N != 4 || a.Days[0].N != 129 || a.Days[1].N != 0 || !a.Days[29].Day.Equal(now.Truncate(24*time.Hour)) {
		t.Errorf("days: %+v", a.Days)
	}
	if len(a.Commands) != 3 || a.Commands[0].Name != "grid" || a.Commands[0].N != 129 || a.Commands[1].Name != "taste" {
		t.Errorf("commands: %+v", a.Commands)
	}
	if len(a.Popular) != 3 || a.Popular[0].Name != "Monday (2000)" || a.Popular[0].N != 2 {
		t.Errorf("popular: %+v", a.Popular)
	}
	if a.Linked["g"] != 2 || a.Uses["g"] != 132 || a.Uses[""] != 1 {
		t.Errorf("servers: %v %v", a.Linked, a.Uses)
	}
	if want := now.Truncate(24*time.Hour).AddDate(0, 0, -30); !a.CountedFrom.Equal(want) {
		t.Errorf("counted from %v, want %v", a.CountedFrom, want)
	}

	// One server: h has only Dave, g has Dave and one of the two who share an account.
	must(t, s.Meet(ctx, "h", "1"))
	must(t, s.CountUses(ctx, map[Use]int{{today, "h", "film"}: 1}))
	for guild, want := range map[string]string{
		"g": "2 1 1 1 3 4 3 2 1 | 1 1 | 3 129 | grid taste | Monday (2000) 2 | 1",
		"h": "1 0 0 1 3 3 3 2 1 | 1 1 | 1 0 | film | Ancient (2000) 1 | 1",
		"x": "0 0 0 0 0 0 0 0 0 | 0 0 | 0 0 | | | 1",
	} {
		a, err := s.Analytics(ctx, guild)
		must(t, err)
		names := ""
		for _, c := range a.Commands {
			names += c.Name + " "
		}
		top := ""
		if len(a.Popular) > 0 {
			top = fmt.Sprint(a.Popular[0].Name, " ", a.Popular[0].N, " ")
		}
		got := fmt.Sprintf("%v %v %v %v %v %v %v %v %v | %v %v | %v %v | %s| %s| %v", a.Users, a.RecentUsers, a.Imported, a.Active, a.Films, a.Seen, a.Logs,
			a.RecentLogs, a.Reviews, a.Weeks[11].N, a.Weeks[10].N, a.Days[29].N, a.Days[0].N, names, top, a.Uses["h"])
		if got != want {
			t.Errorf("server %s:\n got %s\nwant %s", guild, got, want)
		}
	}
}
