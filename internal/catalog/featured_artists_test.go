package catalog

import (
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestFeaturedArtistsChangeDailyAndEveryoneComesRound(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	var all []featuredArtist
	for i := range 80 {
		a := featuredArtist{artist: browsedArtist{ID: "art_" + strconv.Itoa(i), Verified: i < 73}, released: now.Add(-100 * 24 * time.Hour)}
		if i < 20 {
			a.released = now.Add(-5 * 24 * time.Hour)
		}
		if i >= 20 && i < 46 {
			a.listeners = 50 - i
		}
		all = append(all, a)
	}
	all[60].released = now.Add(-time.Hour) // just out

	seen, leads := map[string]bool{}, map[string]bool{}
	var before []string
	for day := range 5 {
		got := arrangeArtists(all, now.Add(time.Duration(day)*24*time.Hour))
		ids := []string{}
		for i, a := range got {
			ids = append(ids, a.ID)
			if a.Verified != (i < 73) {
				t.Fatalf("verified artists come first: place %d", i)
			}
		}
		sorted := slices.Clone(ids)
		slices.Sort(sorted)
		if len(slices.Compact(sorted)) != 80 {
			t.Fatalf("each artist once: %d", len(ids))
		}
		if day < 2 && ids[0] != "art_60" {
			t.Fatalf("a release just out leads: %v", ids[:4])
		}
		for _, id := range ids[:24] {
			seen[id] = true
		}
		leads[ids[0]] = true
		if slices.Equal(ids[:24], before) {
			t.Fatal("the screen must change from day to day")
		}
		before = ids[:24]
	}
	for i := range 73 {
		if !seen["art_"+strconv.Itoa(i)] {
			t.Fatalf("art_%d never reached the screen in five days", i)
		}
	}
	if len(leads) < 3 {
		t.Fatalf("leads = %v", leads)
	}
	again := arrangeArtists(all, now.Add(time.Minute))
	slices.Reverse(all)
	if !slices.Equal(again, arrangeArtists(all, now.Add(time.Minute))) {
		t.Fatal("the same all day, however they are read")
	}
	if len(arrangeArtists(nil, now)) != 0 {
		t.Fatal("none")
	}
}
