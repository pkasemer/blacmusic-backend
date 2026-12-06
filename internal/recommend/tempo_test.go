package recommend

import (
	"slices"
	"testing"
)

func bpm(v float64) func(*Track) { return func(t *Track) { t.Tempo = v } }

func TestTempoCloseness(t *testing.T) {
	same, near, off, far := tempoCloseness(100, 100), tempoCloseness(100, 103), tempoCloseness(100, 110), tempoCloseness(100, 125)
	if same != 1 || near != 1 || !(off > 0 && off < 1) || far != 0 {
		t.Fatalf("same %v, 3%% %v, 10%% %v, 25%% %v", same, near, off, far)
	}
	if double, half := tempoCloseness(70, 140), tempoCloseness(140, 70); double != tempoOctaveShare || half != double {
		t.Fatalf("double %v, half %v", double, half)
	}
	if tempoCloseness(0, 100) != 0 || tempoCloseness(100, 0) != 0 || tempoCloseness(0, 0) != 0 {
		t.Fatal("an unknown speed is like nothing")
	}
}

func TestAMixPrefersTheStartingSongsSpeed(t *testing.T) {
	seed := song("seed", "s", "afrobeats", bpm(100))
	got := still(profile(Stated{}), []Track{
		song("fast", "a", "afrobeats", bpm(135)),
		song("close", "b", "afrobeats", bpm(101)),
		song("doubled", "c", "afrobeats", bpm(200)),
		song("unknown", "d", "afrobeats"),
	}, Request{Seed: &seed, PerArtist: 5})
	close, doubled, fast, unknown := scoreOf(got, "close"), scoreOf(got, "doubled"), scoreOf(got, "fast"), scoreOf(got, "unknown")
	// another speed and no known speed count alike: nothing is held against either
	if !(close > doubled && doubled > unknown && fast == unknown) {
		t.Fatalf("close %v, double %v, fast %v, unknown %v", close, doubled, fast, unknown)
	}
	for _, p := range got {
		if said := slices.Contains(p.Reasons, "similar_tempo"); said != (p.TrackID == "close" || p.TrackID == "doubled") {
			t.Errorf("%s reasons = %v", p.TrackID, p.Reasons)
		}
	}
}

func TestTheSpeedsAListenerEnjoysCountALittle(t *testing.T) {
	songs := map[string]Track{}
	history := map[string]History{}
	for _, id := range []string{"h1", "h2", "h3"} {
		songs[id] = song(id, "x"+id, "gospel", bpm(96))
		history[id] = History{Listens: 4, Completes: 4, CompletesW: 4, LastHeard: daysAgo(30)}
	}
	// a fast song passed over says nothing either way about speed
	songs["no"] = song("no", "y", "rock", bpm(150))
	history["no"] = History{Listens: 3, Skips: 3, SkipsW: 3, LastHeard: daysAgo(30)}
	got := still(NewProfile(Stated{}, history, songs), []Track{
		song("theirs", "a", "gospel", bpm(97)),
		song("other", "b", "gospel", bpm(135)),
		song("unknown", "c", "gospel"),
	}, Request{PerArtist: 5})
	if !(scoreOf(got, "theirs") > scoreOf(got, "other") && scoreOf(got, "other") == scoreOf(got, "unknown")) {
		t.Fatalf("scores = %v", got)
	}
	for _, p := range got {
		if said := slices.Contains(p.Reasons, "tempo_you_play"); said != (p.TrackID == "theirs") {
			t.Errorf("%s reasons = %v", p.TrackID, p.Reasons)
		}
	}
}
