package media

import (
	"context"
	"math"
	"math/rand"
	"testing"
)

// beat makes audio with a drum on each beat and a quieter one halfway between, plus a held chord, so the tempo is
// known. offbeats moves some of the quieter hits, as syncopated rhythms do.
func beat(bpm float64, seconds int, offbeats bool) []float64 {
	r := rand.New(rand.NewSource(1))
	out := make([]float64, tempoRate*seconds)
	for i := range out {
		at := float64(i) / tempoRate
		out[i] = 0.05*math.Sin(2*math.Pi*220*at) + 0.04*math.Sin(2*math.Pi*277*at) + 0.003*r.NormFloat64()
	}
	hit := func(at, loud, pitch, decay float64) {
		from := int(at * tempoRate)
		for i := 0; i < tempoRate/5 && from+i < len(out); i++ {
			t := float64(i) / tempoRate
			out[from+i] += loud * math.Exp(-t*decay) * (math.Sin(2*math.Pi*pitch*t) + 0.5*r.NormFloat64())
		}
	}
	period := 60 / bpm
	for n := 0; float64(n)*period < float64(seconds); n++ {
		at := float64(n) * period
		switch n % 2 {
		case 0:
			hit(at, 0.7, 60, 25) // kick
		case 1:
			hit(at, 0.5, 190, 30) // snare
		}
		hit(at+period/2, 0.12, 3000, 60) // hat
		if offbeats && n%2 == 0 {
			hit(at+period*0.75, 0.3, 320, 45)
		}
	}
	return out
}

func TestTempoOfKnownBeats(t *testing.T) {
	for _, offbeats := range []bool{false, true} {
		for _, bpm := range []float64{72, 85, 96, 100, 104, 112, 120, 128, 140, 156} {
			got, err := EstimateTempo(context.Background(), beat(bpm, 60, offbeats))
			if err != nil || got == nil {
				t.Fatalf("%v bpm: %v %v", bpm, got, err)
			}
			close := func(want float64) bool { return math.Abs(got.BPM-want) <= want*0.01 }
			// a fast beat that repeats every two beats may be counted at half the speed
			if !(close(bpm) || (bpm >= 140 && close(bpm/2))) || got.Confidence < 0.5 {
				t.Errorf("%v bpm (offbeats %v) read as %v with confidence %v", bpm, offbeats, got.BPM, got.Confidence)
			}
		}
	}
}

func TestTempoIsUnsureWithoutABeat(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	noise := make([]float64, tempoRate*60)
	for i := range noise {
		noise[i] = 0.2 * r.NormFloat64()
	}
	// hits at times with no pattern, like speech
	scattered := make([]float64, tempoRate*60)
	for at := 0; at < len(scattered)-3000; at += 1500 + r.Intn(9000) {
		for i := 0; i < 2000; i++ {
			scattered[at+i] += 0.5 * math.Exp(-float64(i)/300) * r.NormFloat64()
		}
	}
	for name, audio := range map[string][]float64{"noise": noise, "scattered hits": scattered} {
		got, err := EstimateTempo(context.Background(), audio)
		if err != nil {
			t.Fatal(err)
		}
		if got != nil && got.Confidence >= 0.3 {
			t.Errorf("%s read as %v bpm with confidence %v", name, got.BPM, got.Confidence)
		}
	}
	for name, audio := range map[string][]float64{"silence": make([]float64, tempoRate*30), "too short": beat(120, 5, false)} {
		if got, err := EstimateTempo(context.Background(), audio); err != nil || got != nil {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
}
