package server

import (
	"math"
	"testing"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/host"
	"github.com/hybridgroup/tinysdr/protocol"
	"github.com/hybridgroup/tinysdr/spectrum"
)

func strongest(power []float64) int {
	best := 0
	for i, p := range power {
		if p > power[best] {
			best = i
		}
	}
	return best
}

func TestFFT(t *testing.T) {
	for bins := 256; bins <= maxBins; bins *= 2 {
		for _, k := range []int{1, bins / 8, -bins / 4, bins/2 - 1, -bins / 2} {
			x := make([]complex64, bins)
			for i := range x {
				sin, cos := math.Sincos(2 * math.Pi * float64(k) * float64(i) / float64(bins))
				x[i] = complex(float32(cos), float32(sin))
			}
			sum := newCombiner(bins, false)
			sum.add(newFFT(bins, false).run(x), 1)
			s := sum.take(2440, 80e6)
			if best := strongest(s.Power); best != bins/2+k || math.Abs(s.Power[best]) > 0.01 {
				t.Errorf("%d bins: tone %d at %d, %.2f dBFS", bins, k, best-bins/2, s.Power[best])
			}
		}
	}
}

func TestFFTRemovesDC(t *testing.T) {
	x := make([]complex64, 256)
	for i := range x {
		x[i] = 0.5 - 0.25i
	}
	if p := newFFT(256, true).run(x)[128]; p > 1e-9 {
		t.Errorf("power %v is left", p)
	}
	if p := newFFT(256, false).run(x)[128]; math.Abs(p-0.3125) > 1e-6 {
		t.Errorf("got power %v, want 0.3125", p)
	}
}

// The page must show the same level in both modes.
func TestFFTMatchesBoard(t *testing.T) {
	const bins = 1024
	raw := make([]tinysdr.Sample, bins)
	x := make([]complex64, bins)
	for i := range raw {
		sin, cos := math.Sincos(2 * math.Pi * 100 / bins * float64(i))
		re, im := int(math.Round(50*cos)), int(math.Round(-50*sin))
		raw[i] = tinysdr.Sample(re&0x3ff | im&0x3ff<<10)
		a, b := raw[i].IQ()
		x[i] = complex(float32(a)/512, float32(b)/512)
	}
	a := spectrum.New(new(spectrum.Workspace))
	if _, err := a.Analyze(raw, bins); err != nil {
		t.Fatal(err)
	}
	// Bins of the board go down in frequency.
	board := protocol.PowerDBFS(a.AppendCodes(nil)[bins-100])
	page := 10 * math.Log10(newFFT(bins, true).run(x)[bins/2+100])
	if math.Abs(board-page) > 1 {
		t.Errorf("board %.1f dBFS, page %.1f dBFS", board, page)
	}
}

func TestCombiner(t *testing.T) {
	for _, tt := range []struct {
		peak bool
		want float64
	}{{false, 10 * math.Log10(0.325)}, {true, 10 * math.Log10(0.4)}} {
		c := newCombiner(2, tt.peak)
		c.add([]float64{0.1, 0}, 1)
		c.add([]float64{0.4, 0}, 3)
		var s *host.Spectrum = c.take(2412, 80e6)
		if math.Abs(s.Power[0]-tt.want) > 1e-9 || s.Power[1] != minDBFS || s.FFTs != 4 {
			t.Errorf("peak %v: got %+v", tt.peak, s)
		}
	}
}
