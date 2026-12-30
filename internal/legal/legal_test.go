package legal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPages(t *testing.T) {
	web := http.NewServeMux()
	web.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) }) // as in main
	Register(web)
	for path, want := range map[string][]string{
		TermsURL:   {"<title>Terms of Service - boxdbot</title>", "<h1>Terms of Service for boxdbot</h1>", `<a href="https://discord.com/terms">`, "<h2>9. Contact</h2>"},
		PrivacyURL: {"<title>Privacy Policy - boxdbot</title>", "<h1>Privacy Policy for boxdbot</h1>", "<code>/unlink</code>", "<h2>8. Contact</h2>"},
	} {
		w := httptest.NewRecorder()
		web.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		got := w.Body.String()
		if w.Code != 200 || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Errorf("%s: %d %s", path, w.Code, w.Header())
		}
		for _, s := range want {
			if !strings.Contains(got, s) {
				t.Errorf("%s: no %q in %s", path, s, got)
			}
		}
		if strings.Contains(got, "raw HTML omitted") || strings.Contains(got, "**") {
			t.Errorf("%s: something was not rendered: %s", path, got)
		}
	}
	w := httptest.NewRecorder()
	web.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Body.String() != "ok\n" {
		t.Errorf("health check: %q", w.Body)
	}
}
