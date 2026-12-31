// Package spectrum turns captures into power spectra with integer math.
package spectrum

import (
	"errors"
	"math"
	"math/bits"

	"github.com/hybridgroup/tinysdr"
)

// FFT sizes.
const (
	MinBins = 256
	MaxBins = 2048
)

var ErrBins = errors.New("spectrum: FFT size not supported")

type point struct{ re, im int32 }

type twiddle struct{ re, im int16 }

// tables holds the constants for all FFT sizes. It is 8 KB.
type tables struct {
	twiddles [MaxBins * 3 / 4]twiddle // Q14
	window   [MaxBins / 2]uint16      // first half of a Hann window, Q15
}

// Workspace holds the data for one capture. It is 32 KB.
type Workspace struct {
	points [MaxBins]point
	power  [MaxBins]uint64
}

// Analyzer calculates power spectra.
type Analyzer struct {
	// Peak selects the maximum power instead of the mean.
	Peak bool
	// TrackDC removes a slow average of the DC offset, not the offset of each FFT.
	TrackDC bool

	tables  tables
	work    *Workspace
	dc      point // full scale is 1<<22
	dcValid bool
	bins    int
	count   int
}

// New returns an Analyzer that uses work. Its content is not kept between captures.
func New(work *Workspace) *Analyzer {
	a := &Analyzer{TrackDC: true, work: work}
	a.tables.init()
	return a
}

func (t *tables) init() {
	for i := range t.twiddles {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / MaxBins)
		t.twiddles[i] = twiddle{int16(math.Round(cos * 16384)), int16(math.Round(-sin * 16384))}
	}
	for i := range t.window {
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/MaxBins)
		t.window[i] = uint16(math.Round(w * 32768))
	}
}

func log2(bins int) (int, error) {
	for n := 8; n <= 11; n++ {
		if bins == 1<<n {
			return n, nil
		}
	}
	return 0, ErrBins
}

// load applies the window and stores the samples in bit-reversed order.
// It uses the raw Q sign, as SPEC frames do. Full scale is 1<<16.
// It returns the sum of the samples, where full scale is 1<<9.
func (w *Workspace) load(t *tables, samples []tinysdr.Sample, bits int) (sum point) {
	n := 1 << bits
	samples = samples[:n]
	points := w.points[:n]
	step := MaxBins >> bits
	rev := 0
	for i, s := range samples {
		k := i
		if k > n/2 {
			k = n - k
		}
		gain := int32(32768)
		if k < n/2 {
			gain = int32(t.window[k*step])
		}
		re, im := int32(int16(s<<6)>>6), int32(int16(s>>10<<6)>>6)
		sum.re += re
		sum.im += im
		points[rev] = point{re * gain >> 8, im * gain >> 8}
		bit := n >> 1
		for rev&bit != 0 {
			rev ^= bit
			bit >>= 1
		}
		rev |= bit
	}
	return sum
}

// transform divides the result by the FFT size, so it cannot overflow.
func (w *Workspace) transform(t *tables, bits int) {
	n := 1 << bits
	points := w.points[:n]
	quarter := 1
	if bits&1 != 0 {
		for i := 0; i+1 < n; i += 2 {
			a, b := points[i], points[i+1]
			points[i] = point{(a.re + b.re) >> 1, (a.im + b.im) >> 1}
			points[i+1] = point{(a.re - b.re) >> 1, (a.im - b.im) >> 1}
		}
		quarter = 2
	}
	for ; quarter < n; quarter *= 4 {
		step := MaxBins / (4 * quarter)
		for k := 0; k < quarter; k++ {
			w1, w2, w3 := t.twiddles[k*step], t.twiddles[2*k*step], t.twiddles[3*k*step]
			for i := k; i+3*quarter < n; i += 4 * quarter {
				a := points[i]
				b := points[i+quarter].mul(w2)
				c := points[i+2*quarter].mul(w1)
				d := points[i+3*quarter].mul(w3)
				s0, s1 := point{a.re + b.re, a.im + b.im}, point{a.re - b.re, a.im - b.im}
				s2, s3 := point{c.re + d.re, c.im + d.im}, point{c.re - d.re, c.im - d.im}
				points[i] = point{(s0.re + s2.re + 2) >> 2, (s0.im + s2.im + 2) >> 2}
				points[i+quarter] = point{(s1.re + s3.im + 2) >> 2, (s1.im - s3.re + 2) >> 2}
				points[i+2*quarter] = point{(s0.re - s2.re + 2) >> 2, (s0.im - s2.im + 2) >> 2}
				points[i+3*quarter] = point{(s1.re - s3.im + 2) >> 2, (s1.im + s3.re + 2) >> 2}
			}
		}
	}
}

func (p point) mul(w twiddle) point {
	re, im := int32(w.re), int32(w.im)
	return point{(p.re*re - p.im*im + 1<<13) >> 14, (p.re*im + p.im*re + 1<<13) >> 14}
}

// Analyze uses every complete FFT in samples and returns their number.
func (a *Analyzer) Analyze(samples []tinysdr.Sample, bins int) (int, error) {
	bits, err := log2(bins)
	if err != nil {
		return 0, err
	}
	w := a.work
	power := w.power[:bins]
	clear(power)
	a.bins, a.count = bins, 0
	// The offset changes between captures, so each one starts a new average.
	a.dcValid = false
	for ; len(samples) >= bins; samples = samples[bins:] {
		sum := w.load(&a.tables, samples, bits)
		w.transform(&a.tables, bits)
		a.removeDC(point{sum.re << (13 - bits), sum.im << (13 - bits)})
		for i, p := range w.points[:bins] {
			v := uint64(int64(p.re)*int64(p.re) + int64(p.im)*int64(p.im))
			if !a.Peak {
				power[i] += v
			} else if v > power[i] {
				power[i] = v
			}
		}
		a.count++
	}
	return a.count, nil
}

// removeDC subtracts the offset from the three bins that a Hann window spreads it to.
func (a *Analyzer) removeDC(mean point) {
	if a.TrackDC && a.dcValid {
		// 1/64 per FFT, from esp-sdr docs/spectrum.md.
		mean.re = a.dc.re + (mean.re-a.dc.re)>>6
		mean.im = a.dc.im + (mean.im-a.dc.im)>>6
	}
	a.dc, a.dcValid = mean, true
	half := point{(mean.re + 1<<6) >> 7, (mean.im + 1<<6) >> 7}
	quarter := point{(mean.re + 1<<7) >> 8, (mean.im + 1<<7) >> 8}
	points := a.work.points[:a.bins]
	points[0].re -= half.re
	points[0].im -= half.im
	for _, i := range [2]int{1, a.bins - 1} {
		points[i].re += quarter.re
		points[i].im += quarter.im
	}
}

// AppendCodes appends one power code per bin in FFT order. A code is 0.5 dB.
// Full scale input is 1<<15 in this scale, as in esp-sdr docs/spectrum.md.
func (a *Analyzer) AppendCodes(out []byte) []byte {
	if a.count == 0 {
		return out
	}
	// The FFT full scale is 1<<16, so its power is 4 times too high.
	offset := 2 << 12
	if !a.Peak {
		offset += log2Q12(uint64(a.count))
	}
	for _, p := range a.work.power[:a.bins] {
		code := 0
		if p != 0 {
			// 20*log10(2) is 6.0206, or 1541 in Q8. More bits overflow a 32-bit int.
			code = ((log2Q12(p)-offset)*1541 + 1<<19) >> 20
		}
		out = append(out, uint8(min(max(code, 0), 255)))
	}
	return out
}

// log2Q12 returns 4096*log2(v) with an error under 0.01*4096.
func log2Q12(v uint64) int {
	n := bits.Len64(v) - 1
	x := int(v << (63 - n) << 1 >> 52)
	// log2(1+x) is close to x + 0.344*x*(1-x) from 0 to 1.
	return n<<12 + x + x*(4096-x)>>12*1409>>12
}
