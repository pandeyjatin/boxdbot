package bot

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"boxdbot/internal/letterboxd"
	"boxdbot/internal/store"
	"boxdbot/internal/store/storetest"
	"boxdbot/internal/tmdb"
)

// A film that a search matched to an obscure namesake is corrected when it is
// fetched again, but not one whose ID came from Letterboxd.
func TestRematch(t *testing.T) {
	ctx := context.Background()
	st, exec := storetest.OpenRaw(t)
	w := newWorld(t)
	w.Bot.store = st
	votes, down := map[string]int{"1": 3, "2": 7193}, false
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		film := func(id, date string) string {
			return fmt.Sprintf(`{"id":%s,"title":"Obsession","release_date":%q,"vote_count":%d}`, id, date, votes[id])
		}
		one, two := film("1", "2025-03-28"), film("2", "2026-05-13")
		switch {
		case down:
			rw.WriteHeader(429)
		case r.URL.Path == "/movie/1":
			fmt.Fprint(rw, one)
		case r.URL.Path == "/movie/2":
			fmt.Fprint(rw, two)
		case strings.HasPrefix(r.URL.Path, "/search/movie"):
			fmt.Fprintf(rw, `{"results":[%s,%s]}`, one, two)
		default:
			rw.WriteHeader(404)
		}
	}))
	defer srv.Close()
	w.tmdb.Base = srv.URL
	if err := st.Link(ctx, "1", "dave", "Dave"); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveExport(ctx, "dave", &letterboxd.Export{Watched: []letterboxd.Rated{{Film: letterboxd.Film{Title: "Obsession", Year: 2025}}}}); err != nil {
		t.Fatal(err)
	}
	queued := func() store.QueuedFilm {
		t.Helper()
		fs, err := st.FilmsToFetch(ctx, 10)
		if err != nil || len(fs) != 1 {
			t.Fatalf("queue: %+v %v", fs, err)
		}
		return fs[0]
	}
	// matched is the film it has after being fetched again, having had the obscure one.
	matched := func(sure bool) store.Film {
		t.Helper()
		if err := st.SaveMeta(ctx, queued().ID, &tmdb.Details{ID: 1, Type: "movie", Votes: 2}); err != nil {
			t.Fatal(err)
		}
		exec(fmt.Sprintf(`UPDATE SCHEMA.films SET fetched_at = 0, tmdb_sure = %v`, sure))
		f := queued()
		if err := w.fetchMeta(ctx, f); err != nil {
			t.Fatal(err)
		}
		got, err := st.Film(ctx, f.ID)
		if err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE SCHEMA.films SET fetched_at = 0`)
		return got
	}

	if f := matched(false); f.TMDBID != 2 || f.Votes != 7193 {
		t.Errorf("not corrected: %+v", f)
	}
	if f := matched(true); f.TMDBID != 1 || f.Votes != 3 {
		t.Errorf("Letterboxd's own ID: %+v", f)
	}
	votes["2"] = 50
	if f := matched(false); f.TMDBID != 1 || f.Votes != 3 {
		t.Errorf("switched to one hardly better known: %+v", f)
	}
	down = true
	if err := w.fetchMeta(ctx, queued()); !errors.Is(err, tmdb.ErrRateLimited) {
		t.Errorf("while TMDB refuses: %v", err)
	}
}
