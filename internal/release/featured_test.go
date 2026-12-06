package release

import (
	"slices"
	"testing"
	"time"
)

func TestFeaturedPicksTakeTurns(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	list := []*Release{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "new"}, {ID: "newer"}}
	at := map[string]time.Time{"a": now.Add(-200 * time.Hour), "new": now.Add(-30 * time.Hour), "newer": now.Add(-time.Hour)}
	leads := map[string]bool{}
	for day := range 3 {
		got := []string{}
		for _, r := range arrangeFeatured(list, at, now.Add(time.Duration(day)*time.Minute)) {
			got = append(got, r.ID)
		}
		if got[0] != "newer" || got[1] != "new" || len(got) != 5 {
			t.Fatalf("new picks lead, newest first: %v", got)
		}
	}
	for day := range 3 { // after their two days, everyone is in the turns
		later := now.Add(time.Duration(100+24*day) * time.Hour)
		got := []string{}
		for _, r := range arrangeFeatured(list[:3], at, later) {
			got = append(got, r.ID)
		}
		leads[got[0]] = true
		i := slices.Index([]string{"a", "b", "c"}, got[0])
		if !slices.Equal(got, []string{"a", "b", "c", "a", "b"}[i:i+3]) {
			t.Fatalf("the team's order is kept: %v", got)
		}
	}
	if len(leads) != 3 {
		t.Fatalf("each leads one day in three: %v", leads)
	}
}
