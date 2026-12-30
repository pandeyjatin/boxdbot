package stats

import (
	"testing"

	"boxdbot/internal/store"
)

func lib(from, n int, rating float64, genre string) []store.LibraryFilm {
	var out []store.LibraryFilm
	for i := from; i < from+n; i++ {
		out = append(out, store.LibraryFilm{Film: store.Film{ID: int64(i), Genres: []string{genre}, HasMeta: true}, Rating: rating})
	}
	return out
}

func TestCompare(t *testing.T) {
	seen, rated := Compare(lib(0, 40, 4, "Drama"), append(lib(20, 40, 3.5, "Drama"), lib(0, 5, 0, "Drama")...))
	if seen != 25 || len(rated) != 20 || rated[0].Gap() != 0.5 {
		t.Errorf("seen %d rated %+v", seen, rated)
	}
}

func overlap(shared int, both, own float64) *store.Overlap {
	o := &store.Overlap{All: map[string]store.Common{}, Recent: map[string]store.Common{}}
	for _, k := range []string{"films", "directors", "genres", "countries"} {
		o.All[k] = store.Common{Items: 40, Shared: shared, Own: own, Both: both}
	}
	return o
}

func TestScore(t *testing.T) {
	me := overlap(40, 200, 200)
	twin, near, one := Score(me, me), Score(me, overlap(20, 60, 200)), Score(me, overlap(1, 5, 200))
	if !(twin.Percent > near.Percent && near.Percent > one.Percent && one.Percent > 0) {
		t.Errorf("twin %+v near %+v one %+v", twin, near, one)
	}
	if twin.Percent < 90 || twin.Percent > 100 || len(twin.Parts) != 4 {
		t.Errorf("twin: %+v", twin)
	}
	if none := Score(me, overlap(0, 0, 200)); none.Percent != 0 || len(none.Parts) != 0 {
		t.Errorf("nothing shared: %+v", none)
	}
	if gone := Score(me, nil); gone.Percent != 0 {
		t.Errorf("no films: %+v", gone)
	}

	// Without details from TMDB there are only films to go by.
	bare := overlap(20, 60, 200)
	for _, k := range []string{"directors", "genres", "countries"} {
		delete(bare.All, k)
	}
	if a := Score(me, bare); len(a.Parts) != 1 || a.Percent != a.Parts[0].Percent {
		t.Errorf("films only: %+v", a)
	}

	// Recent films count only when both have some.
	mine, theirs := overlap(20, 60, 200), overlap(20, 60, 200)
	before := Score(mine, theirs).Percent
	mine.Recent["films"] = store.Common{Items: 5, Shared: 5, Own: 90, Both: 90}
	if a := Score(mine, theirs); a.Percent != before {
		t.Errorf("one-sided recent films changed %.1f to %.1f", before, a.Percent)
	}
	theirs.Recent["films"] = mine.Recent["films"]
	if a := Score(mine, theirs); a.Percent <= before {
		t.Errorf("shared recent films took %.1f to %.1f", before, a.Percent)
	}
}

func TestMatches(t *testing.T) {
	a := []Tally{{Name: "Mann", Count: 9}, {Name: "Varda", Count: 5}, {Name: "Ozu", Count: 4}, {Name: "Lynch", Count: 1}}
	b := []Tally{{Name: "Ozu", Count: 7}, {Name: "Varda", Count: 5}, {Name: "Mann", Count: 1}}
	got, all := Matches(a, b, 2)
	if all != 3 || len(got) != 2 || got[0] != (Match{"Varda", 5, 5}) || got[1] != (Match{"Ozu", 4, 7}) {
		t.Errorf("%d %+v", all, got)
	}
}

func TestTopAndIceberg(t *testing.T) {
	l := append(lib(0, 3, 4, "Drama"), lib(3, 1, 0, "Horror")...)
	top := Top(l, func(f store.Film) []string { return f.Genres })
	if top[0] != (Tally{"Drama", 3, 4}) || top[1] != (Tally{"Horror", 1, 0}) {
		t.Errorf("%+v", top)
	}
	l[0].Votes, l[1].Votes, l[2].Votes, l[3].HasMeta = 15000, 14999, 0, false
	tiers := Iceberg(l)
	if len(tiers[0]) != 1 || len(tiers[1]) != 1 || len(tiers[5]) != 1 {
		t.Errorf("%+v", tiers)
	}
}
