package bot

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"boxdbot/internal/config"
)

func TestHome(t *testing.T) {
	asked, down := 0, true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if down {
			w.WriteHeader(500)
			return
		}
		fmt.Fprintf(w, `{"results":[{"poster_path":"/p%s.jpg"},{"poster_path":null}]}`, r.URL.Query().Get("page"))
	}))
	defer srv.Close()
	token := base64.RawStdEncoding.EncodeToString([]byte("123456789012345678")) + ".time.sekret"
	h := Home(config.Config{Token: token, TMDBKey: "tmdbkey", Prefix: "b."}).(*home)
	h.tmdb.Base = srv.URL
	get := func() string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != 200 {
			t.Fatalf("status %d", w.Code)
		}
		return w.Body.String()
	}

	got := get()
	for _, s := range []string{
		"https://discord.com/oauth2/authorize?client_id=123456789012345678&amp;scope=bot&#43;applications.commands&amp;permissions=117824",
		"Add to your server", `href="/terms"`, `href="/privacy"`, "<code>/iceberg</code>", "<code>b.recent</code>",
	} {
		if !strings.Contains(got, s) {
			t.Errorf("no %q in %s", s, got)
		}
	}
	for _, s := range []string{"sekret", token, "tmdbkey", "<img"} {
		if strings.Contains(got, s) {
			t.Errorf("%q in %s", s, got)
		}
	}
	if get(); asked != 1 {
		t.Errorf("asked TMDB %d times while it is down, want 1", asked)
	}

	down, asked, h.next = false, 0, time.Time{}
	got = get()
	if n := strings.Count(got, "<img"); n != posterPages || !strings.Contains(got, `src="https://image.tmdb.org/t/p/w185/p1.jpg"`) {
		t.Errorf("%d posters in %s", n, got)
	}
	if get(); asked != posterPages {
		t.Errorf("asked TMDB %d times, want %d", asked, posterPages)
	}
	down, h.next = true, time.Time{}
	if n := strings.Count(get(), "<img"); n != posterPages {
		t.Errorf("%d posters after TMDB went down, want the old ones", n)
	}

	for _, bad := range []string{"", "x", "sekret.a.b", base64.RawStdEncoding.EncodeToString([]byte("no number")) + ".a.b"} {
		if got := inviteURL(bad); got != "" {
			t.Errorf("token %q: %s", bad, got)
		}
	}
}
