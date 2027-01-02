package server

import (
	"math"
	"math/bits"
	"math/cmplx"

	"github.com/hybridgroup/tinysdr/host"
)

// fft turns samples into power per frequency.
type fft struct {
	removeDC bool

	window  []float64
	twiddle []complex128
	points  []complex128
	power   []float64
	scale   float64 // makes the power of a full scale tone 1
}

func newFFT(bins int, removeDC bool) *fft {
	f := &fft{
		removeDC: removeDC,
		window:   make([]float64, bins),
		twiddle:  make([]complex128, bins/2),
		points:   make([]complex128, bins),
		power:    make([]float64, bins),
	}
	sum := 0.0
	for i := range f.window {
		f.window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(bins))
		sum += f.window[i]
	}
	for i := range f.twiddle {
		f.twiddle[i] = cmplx.Rect(1, -2*math.Pi*float64(i)/float64(bins))
	}
	f.scale = 1 / (sum * sum)
	return f
}

// run returns the power from the lowest to the highest frequency. It needs one sample
// for each bin, and the result is only valid until the next call.
func (f *fft) run(samples []complex64) []float64 {
	n := len(f.points)
	var mean complex128
	if f.removeDC {
		for _, s := range samples[:n] {
			mean += complex128(s)
		}
		mean /= complex(float64(n), 0)
	}
	shift := 64 - bits.TrailingZeros(uint(n))
	for i, s := range samples[:n] {
		f.points[bits.Reverse64(uint64(i))>>shift] = (complex128(s) - mean) * complex(f.window[i], 0)
	}
	for half := 1; half < n; half *= 2 {
		step := n / 2 / half
		for start := 0; start < n; start += 2 * half {
			for k := range half {
				a := f.points[start+k]
				b := f.points[start+k+half] * f.twiddle[k*step]
				f.points[start+k], f.points[start+k+half] = a+b, a-b
			}
		}
	}
	for i := range f.power {
		p := f.points[(i+n/2)%n]
		f.power[i] = (real(p)*real(p) + imag(p)*imag(p)) * f.scale
	}
	return f.power
}

// combiner joins spectra into one.
type combiner struct {
	peak bool
	sums []float64
	ffts int
}

func newCombiner(bins int, peak bool) *combiner {
	return &combiner{peak: peak, sums: make([]float64, bins)}
}

// add combines the mean or peak power of a number of FFTs.
func (c *combiner) add(power []float64, ffts int) {
	c.ffts += ffts
	for i, p := range power {
		if c.peak {
			c.sums[i] = max(c.sums[i], p)
		} else {
			c.sums[i] += p * float64(ffts)
		}
	}
}

// minDBFS replaces the level of a bin without any power.
const minDBFS = -200

// take returns the result and starts again.
func (c *combiner) take(centerMHz, rate int) *host.Spectrum {
	s := &host.Spectrum{CenterMHz: centerMHz, Rate: rate, FFTs: c.ffts, Power: make([]float64, len(c.sums))}
	for i, p := range c.sums {
		if !c.peak {
			p /= float64(c.ffts)
		}
		s.Power[i] = max(10*math.Log10(p), minDBFS)
	}
	clear(c.sums)
	c.ffts = 0
	return s
}
