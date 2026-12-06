package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"math/cmplx"
	"os/exec"
)

// Tempo is the speed of a song's beat, estimated from its audio.
type Tempo struct {
	BPM float64
	// Confidence is how clearly the audio repeats at that speed, 0..1. Speech, free rhythm and very sparse music
	// score low. It cannot say whether a listener would count the beat at half or double the speed.
	Confidence float64
}

const (
	tempoRate      = 11025 // samples a second the audio is read at: enough to find where notes start
	tempoFrame     = 1024  // samples in one spectrum
	tempoHop       = 128   // samples between spectra: about 86 a second
	tempoSeconds   = 480   // of a song, at most
	tempoBands     = 36    // frequency bands whose rises mark the start of a note
	tempoMinBPM    = 55.0
	tempoMaxBPM    = 210.0
	tempoStep      = 0.1
	tempoWindow    = 12.0  // seconds of onsets compared with themselves at a time
	tempoPreferred = 112.0 // where people most often count a beat
	tempoSpread    = 0.9   // octaves
	// tempoClear is the repetition, above what the audio shows at any speed, that counts as certain.
	tempoClear = 0.30
)

// MeasureTempo decodes a file with ffmpeg and estimates its tempo. It returns (nil, nil) for audio with no
// measurable beat at all (silence, or too short). Only the "file" protocol is allowed, as everywhere else.
func MeasureTempo(ctx context.Context, ffmpeg, path string) (*Tempo, error) {
	cmd := exec.CommandContext(ctx, ffmpeg,
		"-nostdin", "-hide_banner", "-nostats", "-loglevel", "error",
		"-protocol_whitelist", "file",
		"-i", path,
		"-map", "0:a:0", "-vn", "-sn", "-dn",
		"-t", fmt.Sprint(tempoSeconds), "-ac", "1", "-ar", fmt.Sprint(tempoRate),
		"-f", "f32le", "pipe:1")
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg decode: %w: %s", err, truncate(stderr.String(), 300))
	}
	raw := out.Bytes()
	samples := make([]float64, len(raw)/4)
	for i := range samples {
		v := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:])))
		if math.IsNaN(v) || math.IsInf(v, 0) {
			v = 0
		}
		samples[i] = v
	}
	return EstimateTempo(ctx, samples)
}

// EstimateTempo estimates the tempo of mono audio at 11025 samples a second. It finds where notes start (rises in
// the spectrum), then the speed at which that pattern best repeats.
func EstimateTempo(ctx context.Context, samples []float64) (*Tempo, error) {
	onsets, err := onsetStrength(ctx, samples)
	if err != nil || onsets == nil {
		return nil, err
	}
	perSecond := float64(tempoRate) / tempoHop
	longest := int(math.Ceil(4*60/tempoMinBPM*perSecond)) + 2 // four beats at the slowest speed
	repeat := selfSimilarity(onsets, int(tempoWindow*perSecond), longest)
	if repeat == nil {
		return nil, nil
	}
	at := func(lag float64) float64 {
		i := int(lag)
		if i+1 >= len(repeat) {
			return 0
		}
		f := lag - float64(i)
		return repeat[i]*(1-f) + repeat[i+1]*f
	}
	// the repetition at the beat and at two, three and four beats: the far ones place the speed more exactly
	comb := func(bpm float64) float64 {
		lag := 60 / bpm * perSecond
		return (at(lag) + 0.8*at(2*lag) + 0.6*at(3*lag) + 0.5*at(4*lag)) / 2.9
	}
	best, bestScore, sum, n := 0.0, math.Inf(-1), 0.0, 0
	for bpm := tempoMinBPM; bpm <= tempoMaxBPM; bpm += tempoStep {
		v := comb(bpm)
		sum += v
		n++
		d := math.Log2(bpm/tempoPreferred) / tempoSpread
		if score := math.Max(v, 0) * math.Exp(-0.5*d*d); score > bestScore {
			best, bestScore = bpm, score
		}
	}
	if bestScore <= 0 {
		return nil, nil
	}
	clear := (comb(best) - sum/float64(n)) / tempoClear
	return &Tempo{BPM: round1(best), Confidence: math.Round(math.Max(0, math.Min(clear, 1))*100) / 100}, nil
}

// onsetStrength says, for each moment, how much louder the sound became across the frequency bands. It returns nil
// for audio too short or too quiet to judge.
func onsetStrength(ctx context.Context, samples []float64) ([]float64, error) {
	frames := (len(samples)-tempoFrame)/tempoHop + 1
	if len(samples) < tempoRate*8 || frames < 2 {
		return nil, nil
	}
	window := make([]float64, tempoFrame)
	for i := range window {
		window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/tempoFrame)
	}
	// band edges spaced evenly in pitch, from the second bin up
	edges := make([]int, 0, tempoBands+1)
	for i := 0; i <= tempoBands; i++ {
		e := int(math.Round(math.Pow(tempoFrame/2, float64(i)/tempoBands)))
		if len(edges) == 0 || e > edges[len(edges)-1] {
			edges = append(edges, e)
		}
	}
	fft := newFFT(tempoFrame)
	buf := make([]complex128, tempoFrame)
	last := make([]float64, len(edges)-1)
	out := make([]float64, frames)
	for f := 0; f < frames; f++ {
		if f%2048 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		from := f * tempoHop
		for i := range buf {
			buf[i] = complex(samples[from+i]*window[i], 0)
		}
		fft.transform(buf)
		rise := 0.0
		for b := range last {
			energy := 0.0
			for i := edges[b]; i < edges[b+1]; i++ {
				energy += cmplx.Abs(buf[i])
			}
			level := math.Log1p(10 * energy / float64(edges[b+1]-edges[b]))
			if f > 0 && level > last[b] {
				rise += level - last[b]
			}
			last[b] = level
		}
		out[f] = rise / float64(len(last))
	}
	// keep what stands out from the half second around it
	const half = 21
	running := make([]float64, frames+1)
	for i, v := range out {
		running[i+1] = running[i] + v
	}
	peaks, total := make([]float64, frames), 0.0
	for i, v := range out {
		lo, hi := max(i-half, 0), min(i+half+1, frames)
		if d := v - (running[hi]-running[lo])/float64(hi-lo); d > 0 {
			peaks[i] = d
			total += d
		}
	}
	if total/float64(frames) < 1e-5 {
		return nil, nil
	}
	return peaks, nil
}

// selfSimilarity is how alike the onsets are to themselves a given number of frames later (1 is identical), taken
// window by window and averaged, so that a change of speed or a quiet passage does not blur the rest.
func selfSimilarity(onsets []float64, window, longest int) []float64 {
	window = min(window, len(onsets))
	longest = min(longest, window*3/4)
	if longest < 2 {
		return nil
	}
	sum := make([]float64, longest)
	weight := 0.0
	part := make([]float64, window)
	for from := 0; ; from += window / 2 {
		from = min(from, len(onsets)-window)
		mean := 0.0
		for _, v := range onsets[from : from+window] {
			mean += v
		}
		mean /= float64(window)
		power := 0.0
		for i, v := range onsets[from : from+window] {
			part[i] = v - mean
			power += part[i] * part[i]
		}
		power /= float64(window)
		if power > 1e-12 {
			w := math.Sqrt(power) // passages with more going on say more
			for lag := range sum {
				s := 0.0
				for i := lag; i < window; i++ {
					s += part[i] * part[i-lag]
				}
				sum[lag] += w * s / float64(window-lag) / power
			}
			weight += w
		}
		if from == len(onsets)-window {
			break
		}
	}
	if weight == 0 {
		return nil
	}
	for i := range sum {
		sum[i] /= weight
	}
	return sum
}

// fft is a radix-2 Fourier transform for one size (a power of two).
type fft struct {
	twiddle []complex128
	swap    []int
}

func newFFT(n int) *fft {
	f := &fft{twiddle: make([]complex128, n/2), swap: make([]int, n)}
	for i := range f.twiddle {
		f.twiddle[i] = cmplx.Rect(1, -2*math.Pi*float64(i)/float64(n))
	}
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j |= bit
		f.swap[i] = j
	}
	return f
}

func (f *fft) transform(x []complex128) {
	n := len(x)
	for i, j := range f.swap {
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half, step := size/2, n/size
		for start := 0; start < n; start += size {
			for k := 0; k < half; k++ {
				v := x[start+half+k] * f.twiddle[k*step]
				x[start+half+k] = x[start+k] - v
				x[start+k] += v
			}
		}
	}
}
