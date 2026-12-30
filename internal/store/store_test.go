package store_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"boxdbot/internal/letterboxd"
	. "boxdbot/internal/store"
	"boxdbot/internal/store/storetest"
	"boxdbot/internal/tmdb"
)

var ctx = context.Background()

func open(t *testing.T) *Store {
	t.Helper()
	return storetest.Open(t)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func entry(id, title, review string, at time.Time) letterboxd.Entry {
	return letterboxd.Entry{ID: id, Title: title, Year: 2000, Watched: at.Format("2006-01-02"), Logged: at, Rating: 4, Review: review, TMDBID: 7, TMDBType: "movie"}
}

func TestSaveFeedNews(t *testing.T) {
	s := open(t)
	must(t, s.Link(ctx, "1", "dave", "Dave"))
	past, soon := time.Now().Add(-48*time.Hour), time.Now().Add(time.Minute)
	save := func(es ...letterboxd.Entry) []News {
		t.Helper()
		n, err := s.SaveFeed(ctx, "dave", &letterboxd.Feed{DisplayName: "Dave", Entries: es})
		must(t, err)
		return n
	}
	if n := save(entry("1", "Old", "", past)); len(n) != 0 {
		t.Fatalf("baseline announced: %+v", n)
	}
	if n := save(entry("1", "Old", "", past), entry("2", "New", "", soon)); len(n) != 1 || n[0].Title != "New" || n[0].FilmID == 0 {
		t.Fatalf("new log: %+v", n)
	}
	if n := save(entry("1", "Old", "", past), entry("2", "New", "", soon)); len(n) != 0 {
		t.Fatalf("repeated: %+v", n)
	}
	if n := save(entry("1", "Old", "now reviewed", past)); len(n) != 1 || !n[0].IsReview() {
		t.Fatalf("review added later: %+v", n)
	}
	if n := save(entry("0", "Older", "", past)); len(n) != 0 {
		t.Fatalf("resurfaced entry announced: %+v", n)
	}
	revs, err := s.Entries(ctx, "dave", EntryFilter{ReviewsOnly: true})
	must(t, err)
	if len(revs) != 1 || revs[0].Review != "now reviewed" {
		t.Fatalf("reviews: %+v", revs)
	}
	if _, err := s.SaveFeed(ctx, "ghost", &letterboxd.Feed{}); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("unlinked account: %v", err)
	}
}

func TestExportMergesWithFeed(t *testing.T) {
	s := open(t)
	must(t, s.Link(ctx, "1", "dave", "Dave"))
	day := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	_, err := s.SaveFeed(ctx, "dave", &letterboxd.Feed{Entries: []letterboxd.Entry{entry("1", "Heat", "", day)}})
	must(t, err)
	heat, ran := letterboxd.Film{Title: "Heat", Year: 2000}, letterboxd.Film{Title: "Ran", Year: 1985}
	must(t, s.SaveExport(ctx, "dave", &letterboxd.Export{
		Username: "dave",
		Watched:  []letterboxd.Rated{{Film: heat, Date: "2024-01-02"}},
		Ratings:  []letterboxd.Rated{{Film: heat, Rating: 5}},
		Likes:    []letterboxd.Film{heat}, Watchlist: []letterboxd.Film{ran},
		Entries: []letterboxd.Entry{{Title: "Heat", Year: 2000, Watched: "2024-01-02", Rating: 5, Logged: day}},
	}))
	lib, err := s.Library(ctx, "dave")
	must(t, err)
	if len(lib) != 1 || lib[0].Rating != 5 || !lib[0].Liked || lib[0].TMDBID != 7 {
		t.Fatalf("library: %+v", lib)
	}
	es, err := s.Entries(ctx, "dave", EntryFilter{})
	must(t, err)
	wl, err := s.Watchlist(ctx, "dave")
	must(t, err)
	if len(es) != 1 || len(wl) != 1 || wl[0].Title != "Ran" {
		t.Fatalf("entries %+v watchlist %+v", es, wl)
	}
}

func TestMetaAndSearch(t *testing.T) {
	s := open(t)
	must(t, s.Link(ctx, "1", "dave", "Dave"))
	must(t, s.SaveExport(ctx, "dave", &letterboxd.Export{Watched: []letterboxd.Rated{
		{Film: letterboxd.Film{Title: "Heat Wave", Year: 1990}}, {Film: letterboxd.Film{Title: "Heat", Year: 1995}}, {Film: letterboxd.Film{Title: "100% Wolf", Year: 2020}},
	}}))
	f, ok, err := s.SearchFilm(ctx, "heat", 0)
	must(t, err)
	if !ok || f.Title != "Heat" {
		t.Fatalf("search: %+v", f)
	}
	if _, ok, _ := s.SearchFilm(ctx, "%", 1995); ok {
		t.Error("% treated as a wildcard")
	}
	must(t, s.SaveMeta(ctx, f.ID, &tmdb.Details{ID: 949, Type: "movie", Genres: []string{"Crime", "Drama"}, Runtime: 170}))
	f, err = s.Film(ctx, f.ID)
	must(t, err)
	if !f.HasMeta || len(f.Genres) != 2 || f.Directors != nil {
		t.Fatalf("meta: %+v", f)
	}
	todo, err := s.FilmsToFetch(ctx, 10)
	must(t, err)
	if len(todo) != 2 {
		t.Fatalf("queue: %+v", todo)
	}
}

func TestUnlinkForgets(t *testing.T) {
	s := open(t)
	must(t, s.Link(ctx, "1", "dave", "Dave"))
	must(t, s.Link(ctx, "2", "dave", "Dave"))
	must(t, s.Meet(ctx, "g", "1"))
	must(t, s.Meet(ctx, "g", "stranger"))
	if us, _ := s.GuildUsers(ctx, "g"); len(us) != 1 {
		t.Fatalf("guild users: %+v", us)
	}
	on, err := s.ToggleFollow(ctx, "g", "2", "1")
	must(t, err)
	off, err := s.ToggleFollow(ctx, "g", "2", "1")
	must(t, err)
	if !on || off {
		t.Error("follow toggle")
	}
	_, err = s.SaveFeed(ctx, "dave", &letterboxd.Feed{Entries: []letterboxd.Entry{entry("1", "Heat", "", time.Now())}})
	must(t, err)
	must(t, s.Unlink(ctx, "1"))
	if lib, _ := s.Library(ctx, "dave"); len(lib) != 1 {
		t.Error("data dropped while another member is still linked")
	}
	must(t, s.Unlink(ctx, "2"))
	if lib, _ := s.Library(ctx, "dave"); len(lib) != 0 {
		t.Error("data kept after the last member unlinked")
	}
	if _, err := s.User(ctx, "1"); !errors.Is(err, ErrNotLinked) {
		t.Errorf("got %v", err)
	}
}

// Rows repeated within one save must not upset the batched statements.
func TestDuplicatesInOneSave(t *testing.T) {
	s := open(t)
	must(t, s.Link(ctx, "1", "dave", "Dave"))
	at := time.Now()
	a, b := entry("1", "Heat", "loved it", at), entry("2", "HEAT", "", at.Add(time.Minute))
	b.Rating = 0
	_, err := s.SaveFeed(ctx, "dave", &letterboxd.Feed{Entries: []letterboxd.Entry{a, b, b}})
	must(t, err)
	lib, err := s.Library(ctx, "dave")
	must(t, err)
	es, err := s.Entries(ctx, "dave", EntryFilter{})
	must(t, err)
	if len(lib) != 1 || lib[0].Rating != 4 || len(es) != 1 || es[0].Review != "loved it" {
		t.Fatalf("library %+v entries %+v", lib, es)
	}
	f := letterboxd.Film{Title: "Ran", Year: 1985}
	must(t, s.SaveExport(ctx, "dave", &letterboxd.Export{
		Watched: []letterboxd.Rated{{Film: f}, {Film: f}}, Likes: []letterboxd.Film{f, f}, Watchlist: []letterboxd.Film{f, f},
	}))
	must(t, s.SaveExport(ctx, "dave", &letterboxd.Export{}))
}

func TestOverlaps(t *testing.T) {
	s := open(t)
	add := func(id, name string, films map[string]float64) {
		must(t, s.Link(ctx, id, name, name))
		ex := &letterboxd.Export{}
		for title, rating := range films {
			ex.Ratings = append(ex.Ratings, letterboxd.Rated{Film: letterboxd.Film{Title: title}, Rating: rating})
		}
		must(t, s.SaveExport(ctx, name, ex))
	}
	add("1", "dave", map[string]float64{"A": 5, "B": 3, "C": 0})
	add("2", "sam", map[string]float64{"A": 4, "B": 3.5, "C": 2, "D": 1})
	add("3", "kim", map[string]float64{"Z": 1})
	films, err := s.FilmsToFetch(ctx, 10)
	must(t, err)
	for _, f := range films {
		must(t, s.SaveMeta(ctx, f.ID, &tmdb.Details{ID: 1, Genres: []string{"Drama", "War"}, Directors: []string{"D"}}))
	}
	near := func(got, want float64) bool { return math.Abs(got-want) < 1e-9 }
	pt := func(place float64) float64 { return 1 + 300/(place+9) }
	o, err := s.Overlaps(ctx, "dave", []string{"sam", "kim", "dave"}, "2024-01-01")
	must(t, err)
	// Dave ranks A, B, C and Sam ranks A, B, C, D. A is a star apart, B half a
	// star, and Dave did not rate C.
	x := o["sam"].All["films"]
	if x.Items != 4 || x.Shared != 3 || !near(x.Own, pt(1)+pt(2)+pt(3)+pt(4)) || !near(x.Both, pt(1)*0.5+pt(2)*0.75+pt(3)*0.5) {
		t.Errorf("sam: %+v", x)
	}
	if g := o["sam"].All["genres"]; g.Items != 2 || g.Shared != 2 || !near(g.Own, 2*pt(2)) || !near(g.Both, 2*pt(2)) { // tied, so both second
		t.Errorf("sam's genres: %+v", g)
	}
	if d := o["kim"].All; d["films"].Shared != 0 || d["films"].Both != 0 || d["directors"].Shared != 1 {
		t.Errorf("kim: %+v", d)
	}
	if len(o["sam"].All) != 3 || len(o["sam"].Recent) != 0 {
		t.Errorf("sam has countries or recent films: %+v", o["sam"])
	}
	back, err := s.Overlaps(ctx, "sam", []string{"dave"}, "2024-01-01")
	must(t, err)
	if y := back["dave"].All["films"]; !near(y.Both, x.Both) {
		t.Errorf("not symmetric: %v and %v", x.Both, y.Both)
	}

	at, _ := time.Parse(time.DateOnly, "2024-05-01")
	for _, n := range []string{"dave", "sam"} {
		_, err := s.SaveFeed(ctx, n, &letterboxd.Feed{Entries: []letterboxd.Entry{entry(n, "A", "", at)}})
		must(t, err)
	}
	for since, want := range map[string]int{"2024-01-01": 1, "2025-01-01": 0} {
		o, err := s.Overlaps(ctx, "dave", []string{"sam"}, since)
		must(t, err)
		if got := o["sam"].Recent["films"].Shared; got != want {
			t.Errorf("since %s: %d recent films shared, want %d", since, got, want)
		}
	}
}

func TestJumbleFilm(t *testing.T) {
	s := open(t)
	must(t, s.Link(ctx, "1", "dave", "Dave"))
	ex := &letterboxd.Export{}
	titles := map[string]int{"Heat": 9000, "Obscure": 1, "Up": 9000, "1917": 9000, "Se7en": 9000, "No Details": -1,
		"The Lord of the Rings: The Fellowship of the Ring": 9000}
	for title := range titles {
		ex.Ratings = append(ex.Ratings, letterboxd.Rated{Film: letterboxd.Film{Title: title}, Rating: 4})
	}
	must(t, s.SaveExport(ctx, "dave", ex))
	films, err := s.FilmsToFetch(ctx, 10)
	must(t, err)
	for _, f := range films {
		if v := titles[f.Title]; v >= 0 {
			must(t, s.SaveMeta(ctx, f.ID, &tmdb.Details{ID: 1, Votes: v}))
		}
	}
	got := map[string]int{}
	var heat int64
	for range 100 {
		f, ok, err := s.JumbleFilm(ctx, "dave", nil)
		must(t, err)
		if !ok || f.Rating != 4 {
			t.Fatalf("%v %+v", ok, f)
		}
		got[f.Title]++
		if f.Title == "Heat" {
			heat = f.ID
		}
	}
	if len(got) > 2 || got["Heat"] < 80 {
		t.Errorf("picked %v", got)
	}
	f, ok, err := s.JumbleFilm(ctx, "dave", []int64{heat})
	must(t, err)
	if !ok || f.Title != "Obscure" {
		t.Errorf("skipping Heat gave %q", f.Title)
	}
	if _, ok, err := s.JumbleFilm(ctx, "nobody", nil); ok || err != nil {
		t.Errorf("empty library: %v %v", ok, err)
	}
}

func TestDirector(t *testing.T) {
	s := open(t)
	add := func(id string, films ...string) {
		must(t, s.Link(ctx, id, "user"+id, id))
		ex := &letterboxd.Export{}
		for _, title := range films {
			ex.Ratings = append(ex.Ratings, letterboxd.Rated{Film: letterboxd.Film{Title: title}, Rating: 4})
		}
		must(t, s.SaveExport(ctx, "user"+id, ex))
	}
	add("1", "Cleo", "Vagabond", "Life of Pi")
	add("2", "Cleo", "Ashlee")
	add("3", "Elsewhere")
	for _, id := range []string{"1", "2"} {
		must(t, s.Meet(ctx, "g", id))
	}
	by := map[string][]string{"Cleo": {"Agnès Varda"}, "Vagabond": {"Agnès Varda", "Co Director"}, "Life of Pi": {"Ang Lee"}, "Ashlee": {"Ashlee 100%"}, "Elsewhere": {"Not Here"}}
	films, err := s.FilmsToFetch(ctx, 10)
	must(t, err)
	for _, f := range films {
		must(t, s.SaveMeta(ctx, f.ID, &tmdb.Details{ID: 1, Directors: by[f.Title]}))
	}
	for q, want := range map[string]string{"agnes varda": "Agnès Varda", "VARDA": "Agnès Varda", " varda ": "Agnès Varda", "lee": "Ang Lee",
		"ashl": "Ashlee 100%", "0%": "Ashlee 100%", "not here": "", "%": "Ashlee 100%", "_": ""} {
		got, ok, err := s.DirectorInGuild(ctx, "g", q)
		must(t, err)
		if got != want || ok != (want != "") {
			t.Errorf("%q: got %q", q, got)
		}
	}
	fans, seen, err := s.DirectorFans(ctx, "g", "Agnès Varda")
	must(t, err)
	if len(fans) != 2 || fans[0] != (DirectorFan{"1", 2, 4}) || fans[1] != (DirectorFan{"2", 1, 4}) {
		t.Errorf("fans: %+v", fans)
	}
	if len(seen) != 2 || seen[0].Title != "Cleo" || seen[0].Watchers != 2 {
		t.Errorf("films: %+v", seen)
	}
}

// Films saved before countries and stills were kept are fetched again, and stay
// usable meanwhile and if TMDB has since dropped them.
func TestMetaBackfill(t *testing.T) {
	s, exec := storetest.OpenRaw(t)
	must(t, s.Link(ctx, "1", "dave", "Dave"))
	must(t, s.SaveExport(ctx, "dave", &letterboxd.Export{Watched: []letterboxd.Rated{{Film: letterboxd.Film{Title: "A"}}, {Film: letterboxd.Film{Title: "B"}}}}))
	queue := func() []QueuedFilm {
		t.Helper()
		fs, err := s.FilmsToFetch(ctx, 10)
		must(t, err)
		return fs
	}
	for _, f := range queue() {
		must(t, s.SaveMeta(ctx, f.ID, &tmdb.Details{ID: 1, Genres: []string{"War"}, Countries: []string{"Japan", "France"}, Backdrop: "/b.jpg"}))
	}
	if n := len(queue()); n != 0 {
		t.Fatalf("%d films still queued", n)
	}
	lib, err := s.Library(ctx, "dave")
	must(t, err)
	if f := lib[0]; len(f.Countries) != 2 || f.Backdrop != "/b.jpg" {
		t.Errorf("%+v", f)
	}
	exec(`UPDATE SCHEMA.films SET countries = NULL, backdrop = NULL`)
	old := queue()
	if len(old) != 2 || !old[0].HasMeta || len(old[0].Genres) != 1 {
		t.Fatalf("old films: %+v", old)
	}
	for _, f := range old {
		must(t, s.SaveMeta(ctx, f.ID, nil))
	}
	f, err := s.Film(ctx, old[0].ID)
	must(t, err)
	if n := len(queue()); n != 0 || !f.HasMeta {
		t.Errorf("%d still queued, details kept: %v", n, f.HasMeta)
	}
}

// Two saves of one feed at once, as when a check and a command coincide or two
// copies of the bot overlap during a deploy, must announce an entry only once.
func TestConcurrentSaves(t *testing.T) {
	s := open(t)
	var names []string
	for i := range 4 {
		n := fmt.Sprintf("user%d", i)
		names = append(names, n)
		must(t, s.Link(ctx, n, n, n))
		_, err := s.SaveFeed(ctx, n, &letterboxd.Feed{})
		must(t, err)
	}
	var es []letterboxd.Entry
	for i := range 10 {
		es = append(es, entry(fmt.Sprint(i), fmt.Sprintf("Film %d", i), "", time.Now().Add(time.Minute)))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := map[string]int{}
	for i := range 24 {
		wg.Go(func() {
			n := names[i%len(names)]
			news, err := s.SaveFeed(ctx, n, &letterboxd.Feed{Entries: es})
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			got[n] += len(news)
			mu.Unlock()
		})
	}
	wg.Wait()
	for _, n := range names {
		if got[n] != 10 {
			t.Errorf("%s: %d announced, want 10", n, got[n])
		}
	}
}

func TestLargeExport(t *testing.T) {
	s := open(t)
	must(t, s.Link(ctx, "1", "dave", "Dave"))
	ex := &letterboxd.Export{}
	for i := range 5000 {
		f := letterboxd.Film{Title: fmt.Sprintf("Film %d", i), Year: 1950 + i%70}
		ex.Watched = append(ex.Watched, letterboxd.Rated{Film: f, Date: "2024-01-01"})
		ex.Ratings = append(ex.Ratings, letterboxd.Rated{Film: f, Rating: 3})
		ex.Entries = append(ex.Entries, letterboxd.Entry{Title: f.Title, Year: f.Year, Watched: "2024-01-01", Review: strings.Repeat("x", 300)})
	}
	start := time.Now()
	must(t, s.SaveExport(ctx, "dave", ex))
	t.Logf("saved 5000 films in %s", time.Since(start))
	if n, err := s.CountEntries(ctx, "dave", "2024-01-01"); err != nil || n != 5000 {
		t.Errorf("%d entries, %v", n, err)
	}
}

func TestOpenRejectsTransactionPooler(t *testing.T) {
	_, err := Open(ctx, "postgres://u:hunter2@example.com:6543/postgres")
	if err == nil || !strings.Contains(err.Error(), "Session pooler") || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("got %v", err)
	}
	if _, err := Open(ctx, "postgres://u:hunter2@bad host/x"); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("got %v", err)
	}
}

// Vote counts grow, so metadata is fetched again: weekly for recent films, every
// three months for others, including those TMDB didn't have.
func TestMetaRefresh(t *testing.T) {
	s, exec := storetest.OpenRaw(t)
	must(t, s.Link(ctx, "1", "dave", "Dave"))
	must(t, s.SaveExport(ctx, "dave", &letterboxd.Export{Watched: []letterboxd.Rated{
		{Film: letterboxd.Film{Title: "Old", Year: 1995}}, {Film: letterboxd.Film{Title: "New", Year: time.Now().Year()}}, {Film: letterboxd.Film{Title: "Missing", Year: 1960}},
	}}))
	queue := func() string {
		t.Helper()
		fs, err := s.FilmsToFetch(ctx, 10)
		must(t, err)
		var names []string
		for _, f := range fs {
			names = append(names, f.Title)
		}
		sort.Strings(names)
		return strings.Join(names, " ")
	}
	fs, err := s.FilmsToFetch(ctx, 10)
	must(t, err)
	for _, f := range fs {
		if f.Sure {
			t.Errorf("%s came from an export, which has no TMDB IDs", f.Title)
		}
		d := &tmdb.Details{ID: 1, Type: "movie"}
		if f.Title == "Missing" {
			d = nil
		}
		must(t, s.SaveMeta(ctx, f.ID, d))
	}
	for _, x := range []struct {
		days int
		want string
	}{{0, ""}, {6, ""}, {8, "New"}, {89, "New"}, {91, "Missing New Old"}} {
		exec(fmt.Sprintf(`UPDATE SCHEMA.films SET fetched_at = %d`, time.Now().AddDate(0, 0, -x.days).Unix()))
		if got := queue(); got != x.want {
			t.Errorf("after %d days: %q, want %q", x.days, got, x.want)
		}
	}
	for _, f := range fs { // even if it fails, once is enough for now
		must(t, s.SaveMeta(ctx, f.ID, nil))
	}
	if got := queue(); got != "" {
		t.Errorf("still queued: %q", got)
	}

	// A feed has TMDB IDs. The same one again changes nothing but how sure it is.
	e := entry("1", "Old", "", time.Now())
	e.Year, e.TMDBID, e.TMDBType = 1995, 1, "movie"
	_, err = s.SaveFeed(ctx, "dave", &letterboxd.Feed{Entries: []letterboxd.Entry{e}})
	must(t, err)
	if got := queue(); got != "" {
		t.Errorf("queued for the ID it had: %q", got)
	}
	exec(`UPDATE SCHEMA.films SET fetched_at = 0`)
	must(t, s.SaveExport(ctx, "dave", &letterboxd.Export{Watched: []letterboxd.Rated{{Film: letterboxd.Film{Title: "Old", Year: 1995}}}}))
	fs, err = s.FilmsToFetch(ctx, 10)
	must(t, err)
	for _, f := range fs {
		if f.Sure != (f.Title == "Old") {
			t.Errorf("%s: sure %v", f.Title, f.Sure)
		}
	}
}
