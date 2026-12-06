package recommend

import (
	"math"
	"slices"
)

// tempoCloseness is how alike two speeds feel, 0..1. A speed that is not known is like nothing.
func tempoCloseness(a, b float64) float64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	apart, share := math.Abs(math.Log2(a/b)), 1.0
	if apart > 0.5 { // nearer to half or double than to the same
		apart, share = math.Abs(apart-1), tempoOctaveShare
	}
	return share * math.Max(0, math.Min((tempoFar-apart)/(tempoFar-tempoNear), 1))
}

// Speeds are gathered in steps of about 1.4%, so a long history is no more work than a short one.
const tempoBinsPerOctave = 50

func tempoBin(bpm float64) int { return int(math.Round(math.Log2(bpm) * tempoBinsPerOctave)) }

type tempoShare struct{ bpm, share float64 }

// tempoShares turns how much was enjoyed at each speed into shares of it all.
func tempoShares(bins map[int]float64) []tempoShare {
	keys := make([]int, 0, len(bins))
	total := 0.0
	for k := range bins {
		keys = append(keys, k)
	}
	slices.Sort(keys) // the same sums every time
	for _, k := range keys {
		total += bins[k]
	}
	out := make([]tempoShare, len(keys))
	for i, k := range keys {
		// a few listens are not yet a taste
		out[i] = tempoShare{bpm: math.Pow(2, float64(k)/tempoBinsPerOctave), share: bins[k] / math.Max(total, 8)}
	}
	return out
}

// tempoMatch is the share of what the listener enjoys that moves at about this song's speed.
func (p *Profile) tempoMatch(t Track) float64 {
	if t.Tempo <= 0 {
		return 0
	}
	sum := 0.0
	for _, s := range p.tempos {
		sum += s.share * tempoCloseness(t.Tempo, s.bpm)
	}
	return math.Min(sum, 1)
}
