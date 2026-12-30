// Package stats turns film libraries into comparisons and summaries.
package stats

import (
	"math"
	"sort"

	"boxdbot/internal/store"
)

type Pair struct {
	Film store.Film
	A, B float64
}

func (p Pair) Gap() float64 { return math.Abs(p.A - p.B) }

type Affinity struct {
	Score  float64 // 0 to 100
	Shared int     // films both have seen
	Rated  []Pair  // films both have rated
}

const (
	weightRatings = 0.60
	weightOverlap = 0.25
	weightGenres  = 0.15
	// Rating agreement counts half once this many films are rated by both.
	halfConfidence = 10
)

// Compare scores how alike two libraries are. It blends how closely the two rate
// the same films, how much they have seen in common, and how alike their genre
// mixes are. With few shared ratings, agreement is pulled towards neutral so one
// matching film does not read as a soulmate.
func Compare(a, b []store.LibraryFilm) Affinity {
	var r Affinity
	if len(a) == 0 || len(b) == 0 {
		return r
	}
	mine := make(map[int64]store.LibraryFilm, len(a))
	for _, f := range a {
		mine[f.ID] = f
	}
	gap := 0.0
	for _, f := range b {
		m, ok := mine[f.ID]
		if !ok {
			continue
		}
		r.Shared++
		if m.Rating > 0 && f.Rating > 0 {
			p := Pair{f.Film, m.Rating, f.Rating}
			r.Rated = append(r.Rated, p)
			gap += p.Gap()
		}
	}
	if r.Shared == 0 {
		return r
	}
	r.Score = Score(r.Shared, len(r.Rated), gap, len(a), len(b), counts(a, genres), counts(b, genres))
	return r
}

// Score rates two libraries from 0 to 100, given how many films they share, how
// many both rated and the total gap between those ratings, their sizes, and how
// many films of each genre they hold.
func Score(shared, rated int, gap float64, sizeA, sizeB int, genresA, genresB map[string]float64) float64 {
	if shared == 0 {
		return 0
	}
	agree := 0.5
	if n := float64(rated); n > 0 {
		conf := n / (n + halfConfidence)
		// An average gap of two stars or more counts as no agreement.
		agree = conf*math.Max(0, 1-gap/n/2) + (1-conf)*0.5
	}
	overlap := float64(shared) / math.Sqrt(float64(sizeA)*float64(sizeB))
	score, weight := weightRatings*agree+weightOverlap*overlap, weightRatings+weightOverlap
	if len(genresA) > 0 && len(genresB) > 0 {
		score += weightGenres * cosine(genresA, genresB)
		weight += weightGenres
	}
	return 100 * score / weight
}

func genres(f store.Film) []string { return f.Genres }

func counts(lib []store.LibraryFilm, of func(store.Film) []string) map[string]float64 {
	m := map[string]float64{}
	for _, f := range lib {
		for _, k := range of(f.Film) {
			m[k]++
		}
	}
	return m
}

func cosine(a, b map[string]float64) float64 {
	var dot, na, nb float64
	for k, v := range a {
		dot += v * b[k]
		na += v * v
	}
	for _, v := range b {
		nb += v * v
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

type Tally struct {
	Name  string
	Count int
	Avg   float64 // of rated films, 0 if none
}

// Top counts films by whatever of returns, most films first.
func Top(lib []store.LibraryFilm, of func(store.Film) []string) []Tally {
	type acc struct {
		n, rated int
		sum      float64
	}
	m := map[string]*acc{}
	for _, f := range lib {
		for _, k := range of(f.Film) {
			a := m[k]
			if a == nil {
				a = &acc{}
				m[k] = a
			}
			a.n++
			if f.Rating > 0 {
				a.rated++
				a.sum += f.Rating
			}
		}
	}
	out := make([]Tally, 0, len(m))
	for k, a := range m {
		t := Tally{Name: k, Count: a.n}
		if a.rated > 0 {
			t.Avg = a.sum / float64(a.rated)
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if out[i].Avg != out[j].Avg {
			return out[i].Avg > out[j].Avg
		}
		return out[i].Name < out[j].Name
	})
	return out
}

type Summary struct {
	Films, Rated, Liked int
	Avg                 float64
	Minutes             int
}

func Summarise(lib []store.LibraryFilm) Summary {
	s := Summary{Films: len(lib)}
	sum := 0.0
	for _, f := range lib {
		s.Minutes += f.Runtime
		if f.Liked {
			s.Liked++
		}
		if f.Rating > 0 {
			s.Rated++
			sum += f.Rating
		}
	}
	if s.Rated > 0 {
		s.Avg = sum / float64(s.Rated)
	}
	return s
}

// TierFloors are the TMDB vote counts at which each iceberg tier starts, from the
// tip down. Vote counts track how widely seen a film is.
var TierFloors = []int{15000, 6000, 2000, 600, 120, 0}

// Iceberg sorts films into tiers by obscurity, best rated first within each.
// Films without TMDB data are left out.
func Iceberg(lib []store.LibraryFilm) [][]store.LibraryFilm {
	tiers := make([][]store.LibraryFilm, len(TierFloors))
	for _, f := range lib {
		if !f.HasMeta {
			continue
		}
		for i, floor := range TierFloors {
			if f.Votes >= floor {
				tiers[i] = append(tiers[i], f)
				break
			}
		}
	}
	for _, t := range tiers {
		sort.SliceStable(t, func(i, j int) bool {
			if t[i].Rating != t[j].Rating {
				return t[i].Rating > t[j].Rating
			}
			return t[i].Liked && !t[j].Liked
		})
	}
	return tiers
}
