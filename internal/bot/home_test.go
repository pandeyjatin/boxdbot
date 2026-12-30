package bot

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"boxdbot/internal/config"
)

func TestHome(t *testing.T) {
	token := base64.RawStdEncoding.EncodeToString([]byte("123456789012345678")) + ".time.sekret"
	web := http.NewServeMux()
	web.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) }) // as in main
	AddHome(web, config.Config{Token: token, TMDBKey: "tmdbkey", Prefix: "b."})
	get := func(path string) (string, string) {
		w := httptest.NewRecorder()
		web.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Errorf("%s: status %d", path, w.Code)
		}
		return w.Body.String(), w.Header().Get("Content-Type")
	}

	got, _ := get("/")
	for _, s := range []string{
		"https://discord.com/oauth2/authorize?client_id=123456789012345678&amp;scope=bot&#43;applications.commands&amp;permissions=117824",
		"Add to your server", `href="/terms"`, `href="/privacy"`, "/collage.webp", "<code>/iceberg</code>", "<code>b.recent</code>",
	} {
		if !strings.Contains(got, s) {
			t.Errorf("no %q in %s", s, got)
		}
	}
	for _, s := range []string{"sekret", token, "tmdbkey"} {
		if strings.Contains(got, s) {
			t.Errorf("%q in %s", s, got)
		}
	}
	if img, kind := get("/collage.webp"); kind != "image/webp" || !strings.HasPrefix(img, "RIFF") {
		t.Errorf("collage: %s, %d bytes", kind, len(img))
	}
	if got, _ := get("/healthz"); got != "ok\n" {
		t.Errorf("health check: %q", got)
	}

	for _, bad := range []string{"", "x", "sekret.a.b", base64.RawStdEncoding.EncodeToString([]byte("no number")) + ".a.b"} {
		if got := inviteURL(bad); got != "" {
			t.Errorf("token %q: %s", bad, got)
		}
	}
}
