package tmdb

import (
	"context"
	"errors"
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
