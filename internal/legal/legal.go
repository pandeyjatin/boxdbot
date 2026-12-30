// Package legal serves the bot's terms of service and privacy policy as web pages.
package legal

import (
	"bytes"
	_ "embed"
	"html/template"
	"net/http"

	"github.com/yuin/goldmark"
)

const (
	TermsURL   = "/terms"
	PrivacyURL = "/privacy"
)

var (
	//go:embed terms.md
	terms []byte
	//go:embed privacy.md
	privacy []byte
	//go:embed page.html
	pageHTML string

	page = template.Must(template.New("legal").Parse(pageHTML))
)

// Register adds both pages to web.
func Register(web *http.ServeMux) {
	web.Handle("GET "+TermsURL, document("Terms of Service", terms))
	web.Handle("GET "+PrivacyURL, document("Privacy Policy", privacy))
}

// document renders a page once, since it can't change while the bot runs.
func document(title string, markdown []byte) http.Handler {
	var body, out bytes.Buffer
	if err := goldmark.Convert(markdown, &body); err != nil {
		panic(err) // the documents are built in, so the tests would have caught it
	}
	if err := page.Execute(&out, struct {
		Title string
		Body  template.HTML
	}{title, template.HTML(body.String())}); err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		w.Write(out.Bytes())
	})
}
