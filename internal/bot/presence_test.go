package bot

import (
	"testing"
	"time"
	"unicode/utf8"
)

func TestPresence(t *testing.T) {
	start := time.Unix(0, 0).Add(presenceEvery * time.Duration(len(arthouse)*len(quotes)*50)) // where both lists begin
	films, lines := map[string]bool{}, map[string]bool{}
	for i := range max(len(arthouse), len(quotes)) {
		at := start.Add(time.Duration(i) * presenceEvery)
		a, b := presence(at).Activities[0], presence(at.Add(presenceEvery - time.Second)).Activities[0]
		if a.Name != b.Name || a.State != b.State {
			t.Fatalf("changed early: %+v, %+v", a, b)
		}
		if utf8.RuneCountInString(a.Name) > 128 || utf8.RuneCountInString(a.State) > 128 {
			t.Errorf("too long: %+v", a)
		}
		films[a.Name], lines[a.State] = true, true
	}
	if len(films) != len(arthouse) || len(lines) != len(quotes) {
		t.Errorf("showed %d of %d films and %d of %d quotes", len(films), len(arthouse), len(lines), len(quotes))
	}
}
