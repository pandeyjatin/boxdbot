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
		now, later := presence(at).Activities, presence(at.Add(presenceEvery-time.Second)).Activities
		for k, x := range now {
			if x.Name != later[k].Name || x.State != later[k].State {
				t.Fatalf("changed early: %+v, %+v", x, later[k])
			}
			if utf8.RuneCountInString(x.Name) > 128 || utf8.RuneCountInString(x.State) > 128 {
				t.Errorf("too long: %+v", x)
			}
		}
		lines[now[0].State], films[now[1].Name] = true, true
	}
	if len(films) != len(arthouse) || len(lines) != len(quotes) {
		t.Errorf("showed %d of %d films and %d of %d quotes", len(films), len(arthouse), len(lines), len(quotes))
	}
}
