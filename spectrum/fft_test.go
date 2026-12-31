package spectrum

import (
	"math"
	"math/cmplx"
	"math/rand"
	"testing"

	"github.com/hybridgroup/tinysdr"
)

func raw(i, q int) tinysdr.Sample {
	return tinysdr.Sample(uint32(i)&0x3ff | uint32(q)&0x3ff<<10)
}

// reference is a windowed DFT in floating point, divided by its size.
func reference(samples []tinysdr.Sample) []complex128 {
	n := len(samples)
	in := make([]complex128, n)
	for i, s := range samples {
		re, im := s.IQ()
		win := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
		in[i] = complex(float64(re), -float64(im)) * complex(win*128/float64(n), 0)
	}
	return dft(in)
}

func dft(in []complex128) []complex128 {
	n := len(in)
	if n == 1 {
		return in
	}
	even, odd := make([]complex128, n/2), make([]complex128, n/2)
	for i := range even {
		even[i], odd[i] = in[2*i], in[2*i+1]
	}
	even, odd = dft(even), dft(odd)
	out := make([]complex128, n)
	for k := range even {
		v := odd[k] * cmplx.Rect(1, -2*math.Pi*float64(k)/float64(n))
		out[k], out[k+n/2] = even[k]+v, even[k]-v
	}
	return out
}

func TestTransform(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	signals := map[string]func(i, n int) tinysdr.Sample{
		"noise": func(i, n int) tinysdr.Sample { return raw(r.Intn(1024)-512, r.Intn(1024)-512) },
		"tone": func(i, n int) tinysdr.Sample {
			sin, cos := math.Sincos(2 * math.Pi * float64(i*37) / float64(n))
			return raw(int(math.Round(511*cos)), int(math.Round(511*sin)))
		},
		"minimum": func(i, n int) tinysdr.Sample { return raw(-512, -512) },
		"nyquist": func(i, n int) tinysdr.Sample { return raw(-512+1023*(i&1), -512+1023*(i&1)) },
	}
	w := new(Workspace)
	a := New(w)
	for name, signal := range signals {
		for bits := 8; bits <= 11; bits++ {
			n := 1 << bits
			samples := make([]tinysdr.Sample, n)
			for i := range samples {
				samples[i] = signal(i, n)
			}
			w.load(&a.tables, samples, bits)
			w.transform(&a.tables, bits)
			worst := 0.0
			for k, want := range reference(samples) {
				got := complex(float64(w.points[k].re), float64(w.points[k].im))
				worst = max(worst, cmplx.Abs(got-want))
			}
			t.Logf("%s %d: worst error %.2f of 65536", name, n, worst)
			if worst > 8 {
				t.Errorf("%s %d: error %.2f", name, n, worst)
			}
		}
	}
}

func TestAnalyzeCount(t *testing.T) {
	samples := make([]tinysdr.Sample, tinysdr.MaxSamples)
	a := New(new(Workspace))
	for bins, want := range map[int]int{256: 63, 512: 31, 1024: 15, 2048: 7} {
		if got, err := a.Analyze(samples, bins); got != want || err != nil {
			t.Errorf("%d bins: got %d, %v, want %d", bins, got, err, want)
		}
	}
	for _, bins := range []int{0, 128, 300, 4096} {
		if _, err := a.Analyze(samples, bins); err != ErrBins {
			t.Errorf("%d bins: got %v", bins, err)
		}
	}
}

// tone has a frequency in FFT bins, with a DC offset added.
func tone(n, bins, bin int, amplitude, dc float64) []tinysdr.Sample {
	samples := make([]tinysdr.Sample, n)
	for i := range samples {
		sin, cos := math.Sincos(2 * math.Pi * float64(i*bin%bins) / float64(bins))
		samples[i] = raw(int(math.Round(amplitude*cos+dc)), int(math.Round(amplitude*sin-dc)))
	}
	return samples
}

func TestCodes(t *testing.T) {
	a := New(new(Workspace))
	for _, bins := range []int{256, 512, 1024, 2048} {
		for _, amplitude := range []float64{500, 50, 5} {
			// A tone loses half its amplitude in a Hann window.
			want := 40 * math.Log10(amplitude*64/2)
			for _, a.Peak = range []bool{false, true} {
				a.Analyze(tone(3*bins, bins, 40, amplitude, 0), bins)
				codes := a.AppendCodes(nil)
				if len(codes) != bins || math.Abs(float64(codes[40])-want) > 1 {
					t.Errorf("%d bins, amplitude %v: got %d of %d, want %.1f", bins, amplitude, codes[40], len(codes), want)
				}
				if codes[bins-40] > codes[40]-60 && amplitude == 500 {
					t.Errorf("%d bins: mirror image is %d", bins, codes[bins-40])
				}
			}
		}
	}
}

func TestPeakAndMean(t *testing.T) {
	const bins = 256
	samples := append(tone(bins, bins, 40, 400, 0), make([]tinysdr.Sample, 3*bins)...)
	a := New(new(Workspace))
	a.Analyze(samples, bins)
	mean := a.AppendCodes(nil)[40]
	a.Peak = true
	a.Analyze(samples, bins)
	peak := a.AppendCodes(nil)[40]
	// The tone is in one of four FFTs, which is 6 dB.
	if peak-mean != 12 {
		t.Errorf("got peak %d, mean %d", peak, mean)
	}
}

func TestDC(t *testing.T) {
	const bins = 512
	for _, track := range []bool{false, true} {
		a := New(new(Workspace))
		a.Analyze(tone(4*bins, bins, 40, 100, 0), bins)
		a.TrackDC = track
		a.Analyze(tone(4*bins, bins, 40, 100, 90), bins)
		codes := a.AppendCodes(nil)
		for _, i := range []int{0, 1, bins - 1} {
			if codes[i] > 20 {
				t.Errorf("track %v: bin %d is %d", track, i, codes[i])
			}
		}
		if codes[40] < 135 {
			t.Errorf("track %v: tone is %d", track, codes[40])
		}
	}
}

func TestLog2(t *testing.T) {
	for v := uint64(1); v < 1<<62; v += v/50 + 1 {
		if got, want := float64(log2Q12(v))/4096, math.Log2(float64(v)); math.Abs(got-want) > 0.01 {
			t.Fatalf("%d: got %f, want %f", v, got, want)
		}
	}
}

func TestAllocs(t *testing.T) {
	a := New(new(Workspace))
	samples := make([]tinysdr.Sample, 1024)
	out := make([]byte, 0, 1024)
	if n := testing.AllocsPerRun(5, func() {
		a.Analyze(samples, 1024)
		a.AppendCodes(out)
	}); n != 0 {
		t.Errorf("got %v allocations", n)
	}
}
