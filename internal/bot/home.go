package bot

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"boxdbot/internal/config"
)

// Add Reactions, View Channel, Send Messages, Embed Links, Attach Files and
// Read Message History, as in the README.
const invitePermissions = "117824"

var (
	//go:embed home.html
	homeHTML string
	//go:embed collage.webp
	collage []byte

	homePage = template.Must(template.New("home").Parse(homeHTML))
)

// AddHome adds the public front page to web. It needs neither Discord nor the
// database, so it works while the bot is still starting.
func AddHome(web *http.ServeMux, cfg config.Config) {
	type row struct{ Name, Desc string }
	v := struct {
		Invite, Prefix string
		Commands       []row
	}{Invite: inviteURL(cfg.Token), Prefix: cfg.Prefix}
	for _, c := range commands() {
		v.Commands = append(v.Commands, row{c.name, c.desc})
	}
	var page bytes.Buffer // rendered once, since it can't change while the bot runs
	if err := homePage.Execute(&page, v); err != nil {
		panic(err) // the page is built in, so the tests would have caught it
	}
	web.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		w.Write(page.Bytes())
	})
	web.HandleFunc("GET /collage.webp", func(w http.ResponseWriter, _ *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "image/webp")
		h.Set("Content-Length", strconv.Itoa(len(collage)))
		h.Set("Cache-Control", "public, max-age=604800")
		w.Write(collage)
	})
}

// inviteURL is where people add the bot to a server. A token starts with the bot's
// ID, which is public; nothing else of it may end up here. It is empty if the token
// has another form.
func inviteURL(token string) string {
	first, _, _ := strings.Cut(token, ".")
	id, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(first, "="))
	if err != nil {
		return ""
	}
	if _, err := strconv.ParseUint(string(id), 10, 64); err != nil {
		return ""
	}
	return "https://discord.com/oauth2/authorize?client_id=" + string(id) + "&scope=bot+applications.commands&permissions=" + invitePermissions
}
