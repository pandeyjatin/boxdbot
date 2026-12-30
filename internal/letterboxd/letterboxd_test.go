package letterboxd

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const feedXML = `<?xml version='1.0' encoding='utf-8'?>
<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:letterboxd="https://letterboxd.com" xmlns:tmdb="https://themoviedb.org"><channel>
<title>Letterboxd - Some One</title>
<item><title>Dune: Part Three, 2026 - ★★★★ (contains spoilers)</title><link>https://letterboxd.com/x/film/dune-part-three/</link><guid isPermaLink="false">letterboxd-review-20</guid><pubDate>Thu, 17 Dec 2026 18:20:49 +1300</pubDate><letterboxd:watchedDate>2026-12-16</letterboxd:watchedDate><letterboxd:rewatch>No</letterboxd:rewatch><letterboxd:filmTitle>Dune: Part Three</letterboxd:filmTitle><letterboxd:filmYear>2026</letterboxd:filmYear><letterboxd:memberRating>4.0</letterboxd:memberRating><letterboxd:memberLike>Yes</letterboxd:memberLike><tmdb:movieId>1170608</tmdb:movieId><description><![CDATA[ <p><img src="https://a.ltrbxd.com/p.jpg?v=1"/></p> <p><em>This review may contain spoilers.</em></p> <p>One &amp; two<br />three</p><p>four</p> ]]></description></item>
<item><title>Show, 2020</title><guid isPermaLink="false">letterboxd-watch-10</guid><pubDate>Tue, 15 Dec 2026 18:20:49 +1300</pubDate><letterboxd:watchedDate>2026-12-15</letterboxd:watchedDate><letterboxd:rewatch>Yes</letterboxd:rewatch><letterboxd:filmTitle>Show</letterboxd:filmTitle><letterboxd:filmYear>2020</letterboxd:filmYear><tmdb:tvId>55</tmdb:tvId><description><![CDATA[ <p>Watched on Tuesday December 15, 2026.</p> ]]></description></item>
<item><title>A list</title><guid isPermaLink="false">letterboxd-list-1</guid><description>x</description></item>
</channel></rss>`

func TestParseFeed(t *testing.T) {
	f, err := ParseFeed(strings.NewReader(feedXML))
	if err != nil {
		t.Fatal(err)
	}
	if f.DisplayName != "Some One" || len(f.Entries) != 2 {
		t.Fatalf("got %q with %d entries", f.DisplayName, len(f.Entries))
	}
	watch, review := f.Entries[0], f.Entries[1]
	if watch.ID != "10" || watch.TMDBType != "tv" || watch.TMDBID != 55 || !watch.Rewatch || watch.IsReview() || watch.Rating != 0 {
		t.Errorf("watch entry: %+v", watch)
	}
	if review.Review != "One & two\nthree\n\nfour" || !review.Spoilers {
		t.Errorf("review text %q spoilers %v", review.Review, review.Spoilers)
	}
	if review.Rating != 4 || !review.Liked || review.TMDBID != 1170608 || review.Poster != "https://a.ltrbxd.com/p.jpg?v=1" {
		t.Errorf("review entry: %+v", review)
	}
}

func TestFeedStatus(t *testing.T) {
	for code, want := range map[int]error{404: ErrNotFound, 403: ErrBlocked, 429: ErrBlocked} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
		c := &Client{HTTP: srv.Client(), Base: srv.URL}
		if _, err := c.Feed(context.Background(), "x"); !errors.Is(err, want) {
			t.Errorf("HTTP %d: got %v", code, err)
		}
		srv.Close()
	}
}

func TestParseUsername(t *testing.T) {
	for in, want := range map[string]string{
		"Dave": "dave", "@dave": "dave", "https://letterboxd.com/Dave/films/": "dave", "<https://www.letterboxd.com/a_b>": "a_b",
	} {
		if got, ok := ParseUsername(in); !ok || got != want {
			t.Errorf("%q: got %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "a", "../admin", "two words", "https://example.com/dave"} {
		if got, ok := ParseUsername(in); ok {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
}

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseExport(t *testing.T) {
	ex, err := ParseExport(makeZip(t, map[string]string{
		"profile.csv":     "Date Joined,Username,Given Name,Family Name,Email Address\n2020-01-01,SomeOne,,,a@example.com\n",
		"watched.csv":     "Date,Name,Year,Letterboxd URI\n2024-01-01,Heat,1995,https://boxd.it/1\n2024-01-02,\"Good, the Bad\",1966,https://boxd.it/2\n",
		"ratings.csv":     "Date,Name,Year,Letterboxd URI,Rating\n2024-01-01,Heat,1995,https://boxd.it/1,4.5\n",
		"likes/films.csv": "Date,Name,Year,Letterboxd URI\n2024-01-01,Heat,1995,https://boxd.it/1\n",
		"watchlist.csv":   "Date,Name,Year,Letterboxd URI\n2024-01-01,Ran,1985,https://boxd.it/3\n",
		"diary.csv":       "Date,Name,Year,Letterboxd URI,Rating,Rewatch,Tags,Watched Date\n2024-01-01,Heat,1995,https://boxd.it/a,4.5,Yes,,2023-12-31\n",
		"reviews.csv":     "Date,Name,Year,Letterboxd URI,Rating,Rewatch,Review,Tags,Watched Date\n2024-01-01,Heat,1995,https://boxd.it/a,4.5,Yes,\"Great\nfilm\",,2023-12-31\n",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if ex.Username != "someone" || len(ex.Watched) != 2 || len(ex.Likes) != 1 || len(ex.Watchlist) != 1 {
		t.Fatalf("export: %+v", ex)
	}
	if ex.Watched[1].Title != "Good, the Bad" || ex.Ratings[0].Rating != 4.5 {
		t.Errorf("rows: %+v %+v", ex.Watched, ex.Ratings)
	}
	if len(ex.Entries) != 1 {
		t.Fatalf("diary and review should merge: %+v", ex.Entries)
	}
	if e := ex.Entries[0]; e.Review != "Great\nfilm" || !e.Rewatch || e.Watched != "2023-12-31" {
		t.Errorf("entry: %+v", e)
	}
}

func TestParseExportRejects(t *testing.T) {
	for name, data := range map[string][]byte{
		"not a zip": []byte("hello"),
		"other zip": makeZip(t, map[string]string{"a.txt": "x"}),
	} {
		if _, err := ParseExport(data); !errors.Is(err, ErrNotExport) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
