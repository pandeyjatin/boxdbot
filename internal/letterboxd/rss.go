// Package letterboxd reads the two data sources Letterboxd offers its members:
// the public RSS feed of an account, and the ZIP a member can export.
package letterboxd

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	ErrNotFound = errors.New("letterboxd account not found")
	// ErrBlocked means Letterboxd refused or throttled us; callers should back off.
	ErrBlocked = errors.New("letterboxd refused the request")
)

const userAgent = "boxdbot/1.0 (Discord bot; RSS reader)"

// Entry is one logged film.
type Entry struct {
	ID       string // number shared by the "watch" and "review" forms of an entry
	GUID     string
	Title    string
	Year     int
	TMDBID   int
	TMDBType string // "movie" or "tv"
	Watched  string // YYYY-MM-DD, may be empty
	Logged   time.Time
	Rating   float64 // 0 means unrated
	Rewatch  bool
	Liked    bool
	Review   string
	Spoilers bool
	Link     string
	Poster   string
}

func (e Entry) IsReview() bool { return e.Review != "" }

type Feed struct {
	DisplayName string
	Entries     []Entry // oldest first
}

type Client struct {
	HTTP *http.Client
	Base string
}

func NewClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: 20 * time.Second}, Base: "https://letterboxd.com"}
}

var usernameRe = regexp.MustCompile(`^[a-z0-9_]{2,15}$`)

// ParseUsername accepts a bare name, an @name or a profile URL.
func ParseUsername(s string) (string, bool) {
	s = strings.ToLower(strings.Trim(strings.TrimSpace(s), "<>"))
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	s = strings.TrimPrefix(s, "www.")
	if rest, ok := strings.CutPrefix(s, "letterboxd.com/"); ok {
		s, _, _ = strings.Cut(rest, "/")
	}
	s = strings.TrimPrefix(s, "@")
	return s, usernameRe.MatchString(s)
}

func (c *Client) Feed(ctx context.Context, username string) (*Feed, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/"+username+"/rss/", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("%w (HTTP %d)", ErrBlocked, res.StatusCode)
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("letterboxd returned HTTP %d", res.StatusCode)
	}
	return ParseFeed(io.LimitReader(res.Body, 8<<20))
}

type rssDoc struct {
	Channel struct {
		Title string    `xml:"title"`
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	Title   string `xml:"title"`
	Link    string `xml:"link"`
	GUID    string `xml:"guid"`
	PubDate string `xml:"pubDate"`
	Desc    string `xml:"description"`
	Watched string `xml:"https://letterboxd.com watchedDate"`
	Rewatch string `xml:"https://letterboxd.com rewatch"`
	Film    string `xml:"https://letterboxd.com filmTitle"`
	Year    string `xml:"https://letterboxd.com filmYear"`
	Rating  string `xml:"https://letterboxd.com memberRating"`
	Like    string `xml:"https://letterboxd.com memberLike"`
	MovieID string `xml:"https://themoviedb.org movieId"`
	TVID    string `xml:"https://themoviedb.org tvId"`
}

func ParseFeed(r io.Reader) (*Feed, error) {
	var doc rssDoc
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, fmt.Errorf("parsing feed: %w", err)
	}
	f := &Feed{DisplayName: strings.TrimSpace(strings.TrimPrefix(doc.Channel.Title, "Letterboxd - "))}
	for _, it := range doc.Channel.Items {
		kind, id, ok := splitGUID(it.GUID)
		if !ok || it.Film == "" {
			continue // lists and other non-film items
		}
		e := Entry{
			ID: id, GUID: it.GUID, Title: strings.TrimSpace(it.Film), Link: it.Link,
			Watched: it.Watched, Rewatch: it.Rewatch == "Yes", Liked: it.Like == "Yes",
			Poster: firstMatch(imgRe, it.Desc),
		}
		e.Year, _ = strconv.Atoi(it.Year)
		e.Rating, _ = strconv.ParseFloat(it.Rating, 64)
		if n, err := strconv.Atoi(it.MovieID); err == nil {
			e.TMDBID, e.TMDBType = n, "movie"
		} else if n, err := strconv.Atoi(it.TVID); err == nil {
			e.TMDBID, e.TMDBType = n, "tv"
		}
		if t, err := time.Parse(time.RFC1123Z, it.PubDate); err == nil {
			e.Logged = t.UTC()
		}
		if kind == "review" {
			body := it.Desc
			if spoilerRe.MatchString(body) {
				e.Spoilers = true
				body = spoilerRe.ReplaceAllString(body, "")
			}
			e.Review = htmlToText(body)
		}
		f.Entries = append(f.Entries, e)
	}
	sort.SliceStable(f.Entries, func(i, j int) bool { return f.Entries[i].Logged.Before(f.Entries[j].Logged) })
	return f, nil
}

func splitGUID(g string) (kind, id string, ok bool) {
	for _, k := range []string{"watch", "review"} {
		if rest, found := strings.CutPrefix(g, "letterboxd-"+k+"-"); found && rest != "" {
			return k, rest, true
		}
	}
	return "", "", false
}

var (
	imgRe     = regexp.MustCompile(`<img src="([^"]+)"`)
	spoilerRe = regexp.MustCompile(`(?i)<p>\s*<em>\s*This review may contain spoilers\.?\s*</em>\s*</p>`)
	breakRe   = regexp.MustCompile(`(?i)<br\s*/?>`)
	paraRe    = regexp.MustCompile(`(?i)</p>|</blockquote>`)
	tagRe     = regexp.MustCompile(`<[^>]*>`)
	blankRe   = regexp.MustCompile(`\n\s*\n\s*`)
)

func firstMatch(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); m != nil {
		return html.UnescapeString(m[1])
	}
	return ""
}

func htmlToText(s string) string {
	s = breakRe.ReplaceAllString(s, "\n")
	s = paraRe.ReplaceAllString(s, "\n\n")
	s = html.UnescapeString(tagRe.ReplaceAllString(s, ""))
	return strings.TrimSpace(blankRe.ReplaceAllString(s, "\n\n"))
}
