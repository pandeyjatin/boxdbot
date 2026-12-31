package bot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"boxdbot/internal/config"

	"github.com/bwmarrin/discordgo"
)

func TestPresence(t *testing.T) {
	start := time.Unix(0, 0).Add(presenceEvery * time.Duration(len(arthouse)*2000)) // where the list begins
	seen := map[string]bool{}
	for i := range arthouse {
		at := start.Add(time.Duration(i) * presenceEvery)
		now, later := presence(at).Activities, presence(at.Add(presenceEvery-time.Second)).Activities
		if len(now) != 1 || now[0].Name != later[0].Name {
			t.Fatalf("changed early: %+v, %+v", now, later)
		}
		if a := now[0]; utf8.RuneCountInString(a.Name) > 128 || utf8.RuneCountInString(a.State) > 128 {
			t.Errorf("too long: %+v", a)
		}
		seen[now[0].Name] = true
	}
	if len(seen) != len(arthouse) {
		t.Errorf("showed %d of %d films", len(seen), len(arthouse))
	}
}

func TestBanner(t *testing.T) {
	var pic bytes.Buffer
	png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 16, 9)))
	answer := func(r *http.Request, status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
	for _, tc := range []struct {
		name            string
		year            int
		backdrop        string
		stillUp, update bool
		status          int
		ok              bool
		pictures        string
	}{
		{"still", 1979, "/b.jpg", true, true, 200, true, "/t/p/w1280/b.jpg"},
		{"poster when there is no still", 1979, "", true, true, 200, true, "/t/p/w780/p.jpg"},
		{"poster when the still fails", 1980, "/b.jpg", false, true, 200, true, "/t/p/w1280/b.jpg /t/p/w780/p.jpg"},
		{"another film", 2012, "/b.jpg", true, false, 200, false, ""},
		{"rate limited", 1979, "/b.jpg", true, true, 429, false, "/t/p/w1280/b.jpg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBot(config.Config{TMDBKey: "k"}, nil)
			film := fmt.Sprintf(`"id":1,"title":"Stalker","release_date":"%d-05-25","vote_count":9000`, tc.year)
			b.tmdb.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				if strings.Contains(r.URL.Path, "/search/") {
					return answer(r, 200, `{"results":[{`+film+`}]}`)
				}
				return answer(r, 200, `{`+film+`,"poster_path":"/p.jpg","backdrop_path":"`+tc.backdrop+`"}`)
			})}
			var pictures []string
			b.http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				pictures = append(pictures, r.URL.Path)
				if !tc.stillUp && strings.Contains(r.URL.Path, "/b.jpg") {
					return answer(r, 500, "")
				}
				return answer(r, 200, pic.String())
			})}
			var sent []map[string]string
			b.dg, _ = discordgo.New("Bot x")
			b.dg.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodPatch || !strings.HasSuffix(r.URL.Path, "/users/@me") {
					t.Errorf("%s %s", r.Method, r.URL.Path)
				}
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				sent = append(sent, body)
				return answer(r, tc.status, `{"retry_after":600}`)
			})}

			err := b.setBanner(context.Background(), artFilm{title: "Stalker", year: 1979})
			if (err == nil) != tc.ok {
				t.Errorf("err = %v", err)
			}
			if got := strings.Join(pictures, " "); got != tc.pictures {
				t.Errorf("fetched %q, want %q", got, tc.pictures)
			}
			if !tc.update {
				if len(sent) != 0 {
					t.Error("changed the banner")
				}
				return
			}
			// Anything besides the banner would change the bot's name or avatar.
			if len(sent) != 1 || len(sent[0]) != 1 {
				t.Fatalf("sent %d updates: %.200v", len(sent), sent)
			}
			data, ok := strings.CutPrefix(sent[0]["banner"], "data:image/jpeg;base64,")
			raw, err := base64.StdEncoding.DecodeString(data)
			if !ok || err != nil || http.DetectContentType(raw) != "image/jpeg" {
				t.Errorf("not a JPEG data URI: %v", err)
			}
		})
	}
}
