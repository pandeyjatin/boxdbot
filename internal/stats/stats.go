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

// Compare lists what two libraries share: the number of films both have seen, and
// the films both have rated.
func Compare(a, b []store.LibraryFilm) (seen int, rated []Pair) {
	mine := make(map[int64]store.LibraryFilm, len(a))
	for _, f := range a {
		mine[f.ID] = f
	}
	for _, f := range b {
		m, ok := mine[f.ID]
		if !ok {
			continue
		}
		seen++
		if m.Rating > 0 && f.Rating > 0 {
			rated = append(rated, Pair{f.Film, m.Rating, f.Rating})
		}
	}
	return seen, rated
}

// Part is one ingredient of an affinity score.
type Part struct {
	Kind    string
	Percent float64
}

type Affinity struct {
	Percent float64
	Parts   []Part // leaves out kinds there is no data for
}

// Films and directors tell people apart. Nearly everyone shares genres and
// countries, so those only nudge the score.
var weights = []struct {
	kind   string
	weight float64
	narrow bool
}{{"films", 0.6, true}, {"directors", 0.3, true}, {"genres", 0.05, false}, {"countries", 0.05, false}}

const (
	// What both watched lately counts double on top of all time, as in .fmbot.
	recentWeight = 2
	// Even close friends share a minority of films and directors, so half counts
	// as a full match.
	narrowScale = 2
	// Films and directors count half when only this many are shared, so that one
	// film in common does not read as a soulmate.
	halfConfidence = 3
)

// Score rates how alike two tastes are, the same whichever way round. Both
// come from one call of Store.Overlaps, made for me.
func Score(me, them *store.Overlap) Affinity {
	var a Affinity
	if me == nil || them == nil || them.All["films"].Shared == 0 {
		return a
	}
	// Someone who has been away is compared on all time alone.
	recent := float64(recentWeight)
	if me.Recent["films"].Items == 0 || them.Recent["films"].Items == 0 {
		recent = 0
	}
	total := 0.0
	for _, w := range weights {
		mine := me.All[w.kind].Own + recent*me.Recent[w.kind].Own
		theirs := them.All[w.kind].Own + recent*them.Recent[w.kind].Own
		if mine == 0 || theirs == 0 {
			continue
		}
		p := (them.All[w.kind].Both + recent*them.Recent[w.kind].Both) / math.Sqrt(mine*theirs)
		if w.narrow {
			n := float64(them.All[w.kind].Shared)
			p = math.Min(1, p*narrowScale) * n / (n + halfConfidence)
		}
		p = 100 * math.Min(1, p)
		a.Parts = append(a.Parts, Part{w.kind, p})
		a.Percent += w.weight * p
		total += w.weight
	}
	a.Percent /= total
	return a
}

type Match struct {
	Name string
	A, B int // films each has
}

// Matches lists the names on both sides, most of A's first. It keeps the limit
// that the two have most of between them, judged by whoever has fewer. It also
// returns how many there were.
func Matches(a, b []Tally, limit int) ([]Match, int) {
	theirs := make(map[string]int, len(b))
	for _, t := range b {
		theirs[t.Name] = t.Count
	}
	var out []Match
	for _, t := range a {
		if n := theirs[t.Name]; n > 0 {
			out = append(out, Match{t.Name, t.Count, n})
		}
	}
	all := len(out)
	sort.SliceStable(out, func(i, j int) bool { return min(out[i].A, out[i].B) > min(out[j].A, out[j].B) })
	out = out[:min(limit, all)]
	sort.SliceStable(out, func(i, j int) bool { return out[i].A > out[j].A })
	return out, all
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
