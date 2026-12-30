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

func TestCompareOrdering(t *testing.T) {
	me := lib(0, 40, 4, "Drama")
	twin := Compare(me, lib(0, 40, 4, "Drama"))
	near := Compare(me, lib(20, 40, 3.5, "Drama"))
	far := Compare(me, lib(30, 40, 0.5, "Horror"))
	one := Compare(me, lib(39, 40, 4, "Drama"))
	if !(twin.Score > near.Score && near.Score > far.Score && near.Score > one.Score) {
		t.Errorf("twin %.1f near %.1f far %.1f one %.1f", twin.Score, near.Score, far.Score, one.Score)
	}
	if twin.Score < 85 || twin.Score > 100 || twin.Shared != 40 {
		t.Errorf("twin: %.1f shared %d", twin.Score, twin.Shared)
	}
	if none := Compare(me, lib(100, 5, 4, "Drama")); none.Score != 0 {
		t.Errorf("nothing shared: %.1f", none.Score)
	}
	back := Compare(lib(20, 40, 3.5, "Drama"), me)
	if d := back.Score - near.Score; d > 1e-9 || d < -1e-9 {
		t.Error("not symmetric")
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
