package bot

import (
	"testing"
	"time"
	"unicode/utf8"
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
