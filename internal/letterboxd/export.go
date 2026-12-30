package letterboxd

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

const (
	MaxExportSize  = 25 << 20
	maxCSVSize     = 16 << 20 // per file once unpacked
	maxCSVRows     = 50_000   // several times the largest real libraries
	exportDateForm = "2006-01-02"
)

// Film is a film as the export names it. The export carries no TMDB ID.
type Film struct {
	Title string
	Year  int
}

type Rated struct {
	Film
	Rating float64
	Date   string
}

// Export is the part of a member's Letterboxd export the bot uses.
type Export struct {
	Username  string
	Watched   []Rated // Rating is unset here
	Ratings   []Rated
	Likes     []Film
	Watchlist []Film
	Entries   []Entry // diary and reviews, merged
}

var ErrNotExport = errors.New("that ZIP is not a Letterboxd export")

// ParseExport reads an export ZIP. Only the username is read from profile.csv,
// which also holds the member's email address.
func ParseExport(data []byte) (*Export, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, ErrNotExport
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[strings.ToLower(f.Name)] = f
	}
	if files["profile.csv"] == nil || files["watched.csv"] == nil {
		return nil, ErrNotExport
	}

	ex := &Export{}
	each := func(name string, fn func(row)) error {
		f := files[name]
		if f == nil {
			return nil
		}
		if err := readCSV(f, fn); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}
	type key struct {
		Film
		watched string
	}
	index := map[key]int{}
	entry := func(r row, review bool) {
		film, ok := r.film()
		if !ok {
			return
		}
		k := key{film, r.get("watched date")}
		i, seen := index[k]
		if !seen {
			i = len(ex.Entries)
			index[k] = i
			ex.Entries = append(ex.Entries, Entry{
				Title: film.Title, Year: film.Year, Watched: k.watched, Link: r.get("letterboxd uri"),
			})
		}
		e := &ex.Entries[i]
		e.Rating = r.rating()
		e.Rewatch = strings.EqualFold(r.get("rewatch"), "yes")
		if t, err := time.Parse(exportDateForm, r.get("date")); err == nil {
			e.Logged = t
		}
		if review {
			e.Review = htmlToText(r.get("review"))
			e.Link = r.get("letterboxd uri")
		}
	}

	err = errors.Join(
		each("profile.csv", func(r row) { ex.Username = strings.ToLower(r.get("username")) }),
		each("watched.csv", func(r row) {
			if f, ok := r.film(); ok {
				ex.Watched = append(ex.Watched, Rated{Film: f, Date: r.get("date")})
			}
		}),
		each("ratings.csv", func(r row) {
			if f, ok := r.film(); ok {
				ex.Ratings = append(ex.Ratings, Rated{Film: f, Rating: r.rating(), Date: r.get("date")})
			}
		}),
		each("likes/films.csv", func(r row) {
			if f, ok := r.film(); ok {
				ex.Likes = append(ex.Likes, f)
			}
		}),
		each("watchlist.csv", func(r row) {
			if f, ok := r.film(); ok {
				ex.Watchlist = append(ex.Watchlist, f)
			}
		}),
		each("diary.csv", func(r row) { entry(r, false) }),
		each("reviews.csv", func(r row) { entry(r, true) }),
	)
	if err != nil {
		return nil, err
	}
	if ex.Username == "" {
		return nil, ErrNotExport
	}
	return ex, nil
}

// row looks columns up by header name, so column order does not matter.
type row struct {
	cols map[string]int
	rec  []string
}

func (r row) get(col string) string {
	if i, ok := r.cols[col]; ok && i < len(r.rec) {
		// Databases reject text with NULs or broken UTF-8.
		return strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(r.rec[i], ""), "\x00", ""))
	}
	return ""
}

func (r row) film() (Film, bool) {
	y, _ := strconv.Atoi(r.get("year"))
	f := Film{Title: r.get("name"), Year: y}
	return f, f.Title != ""
}

func (r row) rating() float64 {
	v, err := strconv.ParseFloat(r.get("rating"), 64)
	if err != nil || v < 0.5 || v > 5 {
		return 0
	}
	return v
}

func readCSV(f *zip.File, fn func(row)) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	lr := &io.LimitedReader{R: rc, N: maxCSVSize}
	cr := csv.NewReader(lr)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	head, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	cols := map[string]int{}
	for i, h := range head {
		cols[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))] = i
	}
	for n := 0; ; n++ {
		rec, err := cr.Read()
		if lr.N <= 0 || n >= maxCSVRows {
			return errors.New("file is too large")
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		fn(row{cols, rec})
	}
}
