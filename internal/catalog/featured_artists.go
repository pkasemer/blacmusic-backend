package catalog

import (
	"cmp"
	"hash/fnv"
	"slices"
	"time"

	"github.com/blacmusic/backend/internal/rotate"
)

// The featured artists change every day. Verified artists come first, as before. Among them, the first places
// alternate between a highlight and an artist taking their turn:
//   - highlights: up to four with new music (released in the last two days first, then turns among the last two
//     weeks') and up to four taken in turn from the twelve most listened to in the week before today;
//   - turns: everyone else, in a fixed shuffled order that moves on by a screenful less the highlights each day, so
//     every artist comes round.
const (
	newWithin  = 14 * 24 * time.Hour
	newPlaces  = 4
	hotPlaces  = 4
	hotPool    = 12
	turnPlaces = 16 // the app shows 24
)

type featuredArtist struct {
	artist    browsedArtist
	released  time.Time // the latest release
	listeners int       // in the week before today
}

// shuffled is a fixed order that has nothing to do with names or age.
func shuffled(a, b featuredArtist) int {
	sum := func(id string) uint64 {
		h := fnv.New64a()
		h.Write([]byte(id)) //nolint:errcheck
		return h.Sum64()
	}
	return cmp.Or(cmp.Compare(sum(a.artist.ID), sum(b.artist.ID)), cmp.Compare(a.artist.ID, b.artist.ID))
}

// arrangeArtists orders all featured artists for the day of now.
func arrangeArtists(all []featuredArtist, now time.Time) []browsedArtist {
	var verified, others []featuredArtist
	for _, a := range all {
		if a.artist.Verified {
			verified = append(verified, a)
		} else {
			others = append(others, a)
		}
	}
	return append(arrangeGroup(verified, now), arrangeGroup(others, now)...)
}

func arrangeGroup(group []featuredArtist, now time.Time) []browsedArtist {
	day := rotate.Day(now)
	ring := slices.Clone(group)
	slices.SortFunc(ring, shuffled)

	taken := map[string]bool{}
	take := func(from []featuredArtist, most int) (out []featuredArtist) {
		for _, a := range from {
			if len(out) < most && !taken[a.artist.ID] {
				taken[a.artist.ID] = true
				out = append(out, a)
			}
		}
		return out
	}
	var dropped, recent, hot []featuredArtist
	for _, a := range ring {
		switch age := now.Sub(a.released); {
		case age < rotate.Fresh:
			dropped = append(dropped, a)
		case age < newWithin:
			recent = append(recent, a)
		}
		if a.listeners > 0 {
			hot = append(hot, a)
		}
	}
	slices.SortStableFunc(dropped, func(a, b featuredArtist) int { return b.released.Compare(a.released) })
	fresh := take(dropped, newPlaces)
	fresh = append(fresh, take(rotate.Turn(recent, day*newPlaces), newPlaces-len(fresh))...)
	slices.SortStableFunc(hot, func(a, b featuredArtist) int { return cmp.Compare(b.listeners, a.listeners) })
	hot = take(rotate.Turn(hot[:min(len(hot), hotPool)], day*hotPlaces), hotPlaces)

	var highlights []featuredArtist
	for i := range max(len(fresh), len(hot)) {
		if i < len(fresh) {
			highlights = append(highlights, fresh[i])
		}
		if i < len(hot) {
			highlights = append(highlights, hot[i])
		}
	}
	turns := take(rotate.Turn(ring, day*turnPlaces), len(ring))
	out := make([]browsedArtist, 0, len(group))
	for i := range max(len(highlights), len(turns)) {
		if i < len(highlights) {
			out = append(out, highlights[i].artist)
		}
		if i < len(turns) {
			out = append(out, turns[i].artist)
		}
	}
	return out
}
