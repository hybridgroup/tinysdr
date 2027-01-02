package decimate

import (
	"math"
	"math/cmplx"
	"math/rand"
	"slices"
	"testing"

	"github.com/hybridgroup/tinysdr"
)

// tone makes raw samples with a frequency in cycles per sample. Random noise below
// one step spreads the rounding error.
func tone(n int, freq, amplitude float64) []tinysdr.Sample {
	r := rand.New(rand.NewSource(1))
	out := make([]tinysdr.Sample, n)
	for k := range out {
		s, c := math.Sincos(2 * math.Pi * freq * float64(k))
		i := int32(math.Floor(amplitude*c + r.Float64()))
		q := int32(math.Floor(amplitude*s + r.Float64()))
		out[k] = tinysdr.Sample(uint32(i)&1023 | uint32(q)&1023<<10 | 0x0AB00000)
	}
	return out
}

func run(t *testing.T, decimation int, rotate bool, in []tinysdr.Sample, part int) []complex128 {
	t.Helper()
	f := New()
	if err := f.Init(decimation, rotate); err != nil {
		t.Fatal(err)
	}
	size := len(in)/decimation + 1
	i, q := make([]int16, 0, size), make([]int16, 0, size)
	for len(in) > 0 {
		n := min(part, len(in))
		i, q = f.Process(in[:n], i, q)
		in = in[n:]
	}
	out := make([]complex128, len(i))
	for k := range out {
		out[k] = complex(float64(i[k]), float64(q[k]))
	}
	return out
}

// level is the strength in dB of a frequency in cycles per output sample, where
// 0 dB is the amplitude of the input.
func level(x []complex128, freq, amplitude float64) float64 {
	var sum complex128
	weight := 0.0
	for k, v := range x {
		w := 0.5 - 0.5*math.Cos(2*math.Pi*(float64(k)+0.5)/float64(len(x)))
		sum += v * cmplx.Rect(w, -2*math.Pi*freq*float64(k))
		weight += w
	}
	return 20 * math.Log10(cmplx.Abs(sum)/weight/(amplitude*32)+1e-9)
}

func TestResponse(t *testing.T) {
	const amplitude = 500
	for d := MinDecimation; d <= MaxDecimation; d *= 2 {
		for _, rotate := range []bool{false, true} {
			center := 0.0
			if rotate {
				center = -0.25
			}
			check := func(freq, low, high float64) {
				x := run(t, d, rotate, tone(d*300, center+freq/float64(d), amplitude), 1<<20)[40:]
				if got := level(x, freq, amplitude); got < low || got > high {
					t.Errorf("decimation %d rotate %v: %.3f of the output rate is %.1f dB, want %.1f to %.1f", d, rotate, freq, got, low, high)
				}
			}
			for _, freq := range []float64{0, 0.05, -0.2, 0.3, -0.4} {
				check(freq, -0.4, 0.1)
			}
			// Each of these ends up inside the output.
			for _, freq := range []float64{0.6, -0.62, 1, 3.3, 7.6, 8, -8.3, 16.4, 24, 32.2, float64(d) / 2, float64(d)/2 - 0.3} {
				check(freq, -200, -60)
			}
		}
	}
}

func TestSplitInput(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	in := make([]tinysdr.Sample, 20000)
	for k := range in {
		in[k] = tinysdr.Sample(r.Uint32())
	}
	for d := MinDecimation; d <= MaxDecimation; d *= 2 {
		want := run(t, d, true, in, len(in))
		for _, part := range []int{1, 7, 8, 13, 257, 1000} {
			if !slices.Equal(run(t, d, true, in, part), want) {
				t.Errorf("decimation %d: parts of %d samples give another result", d, part)
			}
		}
	}
}

func TestFullScale(t *testing.T) {
	in := make([]tinysdr.Sample, 64*100)
	for k := range in {
		in[k] = 512 | 511<<10
	}
	x := run(t, 64, false, in, len(in))
	if got := x[len(x)-1]; math.Abs(real(got)+16384) > 8 || math.Abs(imag(got)-16352) > 8 {
		t.Errorf("full scale is %v", got)
	}
}

func TestInit(t *testing.T) {
	f := New()
	for _, d := range []int{0, 32, 63, 65, 96, 2048} {
		if f.Init(d, false) != ErrDecimation {
			t.Errorf("decimation %d is accepted", d)
		}
	}
}

func TestNoAllocations(t *testing.T) {
	f := New()
	in := tone(4096, 0.001, 100)
	i, q := make([]int16, 0, 100), make([]int16, 0, 100)
	if err := f.Init(64, false); err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(10, func() { f.Process(in, i, q) }); n != 0 {
		t.Errorf("%v allocations", n)
	}
}
