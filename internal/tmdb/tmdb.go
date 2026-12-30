// Package tmdb fetches film metadata from The Movie Database.
package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	ErrNotFound    = errors.New("not on TMDB")
	ErrRateLimited = errors.New("TMDB rate limit reached")
	ErrAuth        = errors.New("TMDB rejected the key")
)

type Details struct {
	ID        int
	Type      string
	Title     string
	Year      int
	Poster    string // path, see ImageURL
	Backdrop  string // landscape still, likewise a path
	Genres    []string
	Countries []string
	Directors []string
	Actors    []string
	Runtime   int
	Votes     int
	Overview  string
}

type Client struct {
	HTTP *http.Client
	Base string
	key  string
}

func New(key string) *Client {
	return &Client{HTTP: &http.Client{Timeout: 15 * time.Second}, Base: "https://api.themoviedb.org/3", key: key}
}

func (c *Client) Enabled() bool { return c != nil && c.key != "" }

// ImageURL turns a poster path into a URL. Size is one of TMDB's, such as w342.
func ImageURL(path, size string) string {
	if path == "" {
		return ""
	}
	return "https://image.tmdb.org/t/p/" + size + path
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	if q == nil {
		q = url.Values{}
	}
	bearer := strings.HasPrefix(c.key, "eyJ") // v4 tokens are JWTs
	if !bearer {
		q.Set("api_key", c.key)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	if bearer {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		// url.Error includes the full URL, which would put the key in logs.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("TMDB request failed: %w", err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		return json.NewDecoder(res.Body).Decode(out)
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusTooManyRequests:
		return ErrRateLimited
	case http.StatusUnauthorized:
		return ErrAuth
	}
	return fmt.Errorf("TMDB returned HTTP %d", res.StatusCode)
}

type searchResult struct {
	ID       int    `json:"id"`
	Title    string `json:"title"`
	Name     string `json:"name"`
	Released string `json:"release_date"`
	Aired    string `json:"first_air_date"`
	Votes    int    `json:"vote_count"`
}

func (s searchResult) title() string { return s.Title + s.Name }
func (s searchResult) year() int     { return yearOf(s.Released + s.Aired) }

func yearOf(date string) int {
	if len(date) < 4 {
		return 0
	}
	y, _ := strconv.Atoi(date[:4])
	return y
}

// WellKnown is the number of votes from which a film with the right title and
// year is taken without looking for a better known one.
const WellKnown = 500

// Eclipses reports whether a film is so much better known than another of the
// same title that it is the likelier one, even if its year is one off.
func Eclipses(votes, other int) bool { return votes >= 10*(other+10) }

func (c *Client) results(ctx context.Context, kind, title string, year int) ([]searchResult, error) {
	q := url.Values{"query": {title}}
	if year > 0 {
		if kind == "movie" {
			q.Set("year", strconv.Itoa(year))
		} else {
			q.Set("first_air_date_year", strconv.Itoa(year))
		}
	}
	var out struct {
		Results []searchResult `json:"results"`
	}
	err := c.get(ctx, "/search/"+kind, q, &out)
	return out.Results, err
}

func (c *Client) search(ctx context.Context, kind, title string, year int) (int, error) {
	found, err := c.results(ctx, kind, title, year)
	if err != nil {
		return 0, err
	}
	if year > 0 {
		// The best known film of that title from that year, and from a year before or
		// after: Letterboxd goes by the first festival, TMDB often by the release.
		var exact, near searchResult
		look := func(rs []searchResult) {
			for _, r := range rs {
				if !strings.EqualFold(r.title(), title) {
					continue
				}
				switch r.year() {
				case year:
					if exact.ID == 0 || r.Votes > exact.Votes {
						exact = r
					}
				case year - 1, year + 1:
					if near.ID == 0 || r.Votes > near.Votes {
						near = r
					}
				}
			}
		}
		look(found)
		if exact.Votes < WellKnown {
			all, err := c.results(ctx, kind, title, 0) // the other may not be listed under this year
			if err != nil {
				return 0, err
			}
			look(all)
		}
		if near.ID != 0 && Eclipses(near.Votes, exact.Votes) {
			return near.ID, nil
		}
		if exact.ID != 0 {
			return exact.ID, nil
		}
	}
	if len(found) == 0 {
		return 0, ErrNotFound
	}
	for _, r := range found { // they come by relevance
		if strings.EqualFold(r.title(), title) {
			return r.ID, nil
		}
	}
	for _, r := range found {
		if year > 0 && r.year() == year {
			return r.ID, nil
		}
	}
	return found[0].ID, nil
}

// Find looks a film up by title and year, trying TV when no movie matches.
func (c *Client) Find(ctx context.Context, title string, year int) (*Details, error) {
	for _, kind := range []string{"movie", "tv"} {
		id, err := c.search(ctx, kind, title, year)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return c.Get(ctx, kind, id)
	}
	return nil, ErrNotFound
}

func (c *Client) Get(ctx context.Context, kind string, id int) (*Details, error) {
	if kind != "tv" {
		kind = "movie"
	}
	type named struct {
		Name string `json:"name"`
		Job  string `json:"job"`
	}
	var out struct {
		searchResult
		Poster   string  `json:"poster_path"`
		Backdrop string  `json:"backdrop_path"`
		Overview string  `json:"overview"`
		Runtime  int     `json:"runtime"`
		Episodes int     `json:"number_of_episodes"`
		EpTimes  []int   `json:"episode_run_time"`
		Votes    int     `json:"vote_count"`
		Genres   []named `json:"genres"`
		Places   []named `json:"production_countries"`
		Creators []named `json:"created_by"`
		Credits  struct {
			Cast []named `json:"cast"`
			Crew []named `json:"crew"`
		} `json:"credits"`
	}
	err := c.get(ctx, fmt.Sprintf("/%s/%d", kind, id), url.Values{"append_to_response": {"credits"}}, &out)
	if err != nil {
		return nil, err
	}
	d := &Details{
		ID: out.ID, Type: kind, Title: out.title(), Year: out.year(), Poster: out.Poster, Backdrop: out.Backdrop,
		Runtime: out.Runtime, Votes: out.Votes, Overview: out.Overview,
	}
	if kind == "tv" && len(out.EpTimes) > 0 {
		d.Runtime = out.EpTimes[0] * out.Episodes
	}
	for _, g := range out.Genres {
		d.Genres = append(d.Genres, g.Name)
	}
	for _, p := range out.Places {
		if p.Name == "United States of America" {
			p.Name = "United States"
		}
		d.Countries = append(d.Countries, p.Name)
	}
	for _, p := range out.Credits.Crew {
		if p.Job == "Director" {
			d.Directors = append(d.Directors, p.Name)
		}
	}
	if len(d.Directors) == 0 {
		for _, p := range out.Creators {
			d.Directors = append(d.Directors, p.Name)
		}
	}
	for i, p := range out.Credits.Cast {
		if i == 8 {
			break
		}
		d.Actors = append(d.Actors, p.Name)
	}
	return d, nil
}
