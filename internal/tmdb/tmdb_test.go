package tmdb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFindPrefersExactTitleAndYear(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api_key") != "k" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/search/movie":
			w.Write([]byte(`{"results":[{"id":1,"title":"Heat Wave","release_date":"1995-01-01"},{"id":2,"title":"Heat","release_date":"1995-12-15"}]}`))
		case "/movie/2":
			w.Write([]byte(`{"id":2,"title":"Heat","release_date":"1995-12-15","runtime":170,"vote_count":9000,"genres":[{"name":"Crime"}],"backdrop_path":"/still.jpg","production_countries":[{"name":"United States of America"}],"credits":{"cast":[{"name":"Al Pacino"}],"crew":[{"name":"Michael Mann","job":"Director"},{"name":"X","job":"Editor"}]}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c := New("k")
	c.Base = srv.URL
	d, err := c.Find(context.Background(), "Heat", 1995)
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != 2 || d.Year != 1995 || d.Runtime != 170 || len(d.Directors) != 1 || d.Directors[0] != "Michael Mann" || d.Genres[0] != "Crime" ||
		d.Backdrop != "/still.jpg" || len(d.Countries) != 1 || d.Countries[0] != "United States" {
		t.Errorf("%+v", d)
	}
	bad := New("wrong")
	bad.Base = srv.URL
	if _, err := bad.Find(context.Background(), "Heat", 1995); !errors.Is(err, ErrAuth) {
		t.Errorf("got %v", err)
	}
}

func TestErrorsDoNotLeakKey(t *testing.T) {
	c := New("sekret")
	c.Base = "http://127.0.0.1:1"
	if _, err := c.Get(context.Background(), "movie", 1); err == nil || strings.Contains(err.Error(), "sekret") {
		t.Errorf("got %v", err)
	}
}

// Letterboxd and TMDB can disagree by a year, and then an obscure film of the same
// title may have the year asked for.
func TestFindNearYears(t *testing.T) {
	film := func(id int, title, date string, votes int) string {
		return fmt.Sprintf(`{"id":%d,"title":%q,"release_date":%q,"vote_count":%d}`, id, title, date, votes)
	}
	for name, x := range map[string]struct {
		listed, all []string // what a search finds with and without the year
		want        int      // 0 for not found
		searches    int
	}{
		"famous one a year later": {[]string{film(1, "Obsession", "2025-03-28", 0)}, []string{film(2, "Obsession", "2026-05-13", 7193), film(3, "Obsession", "1976-08-01", 9000)}, 2, 2},
		"famous one listed too":   {[]string{film(1, "Obsession", "2025-03-28", 0), film(2, "Obsession", "2026-05-13", 7193)}, nil, 2, 2},
		"both obscure":            {[]string{film(1, "Obsession", "2025-03-28", 20)}, []string{film(2, "Obsession", "2026-05-13", 60)}, 1, 2},
		"only nearly the title":   {[]string{film(1, "Obsession", "2025-03-28", 0)}, []string{film(2, "Obsessions", "2026-05-13", 7193)}, 1, 2},
		"well known already":      {[]string{film(1, "Obsession", "2025-03-28", WellKnown)}, []string{film(2, "Obsession", "2026-05-13", 90000)}, 1, 1},
		"two from that year":      {[]string{film(1, "Obsession", "2025-03-28", 3), film(2, "Obsession", "2025-05-01", 800)}, nil, 2, 1},
		"nothing under that year": {nil, []string{film(2, "Obsession", "2026-05-13", 7193)}, 2, 2},
		"nothing close":           {nil, []string{film(3, "Obsession", "1976-08-01", 9000)}, 0, 4}, // looks for a series too
	} {
		searches := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if id, ok := strings.CutPrefix(r.URL.Path, "/movie/"); ok {
				fmt.Fprintf(w, `{"id":%s}`, id)
				return
			}
			searches++
			found := x.all
			if r.URL.Query().Has("year") {
				found = x.listed
			}
			if r.URL.Path == "/search/tv" {
				found = nil
			}
			fmt.Fprintf(w, `{"results":[%s]}`, strings.Join(found, ","))
		}))
		c := New("k")
		c.Base = srv.URL
		d, err := c.Find(context.Background(), "Obsession", 2025)
		srv.Close()
		switch {
		case x.want == 0 && !errors.Is(err, ErrNotFound), x.want != 0 && (err != nil || d.ID != x.want):
			t.Errorf("%s: %+v %v", name, d, err)
		case searches != x.searches:
			t.Errorf("%s: %d searches, want %d", name, searches, x.searches)
		}
	}
}
