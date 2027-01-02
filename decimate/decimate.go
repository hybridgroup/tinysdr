// Package decimate turns raw samples into a stream with a lower rate.
package decimate

import (
	"errors"
	"math"
	"unsafe"

	"github.com/hybridgroup/tinysdr"
)

// Limits of the decimation, which must be a power of two.
const (
	MinDecimation = 64
	MaxDecimation = 1024
)

const (
	block     = 8    // samples in a vector
	chunk     = 1024 // raw samples per step
	maxStages = 3
)

// Sizes of the stages. The samples are the input of one step and less than one
// vector more than the taps. All are multiples of block to keep the arrays aligned.
const (
	firstTaps, firstSamples   = 32, chunk + 48
	middleTaps, middleSamples = 112, chunk/8 + 48
	finalTaps, finalSamples   = 320, chunk/8 + 336
)

// ErrDecimation is returned by Init.
var ErrDecimation = errors.New("decimate: decimation not supported")

// Memory holds a Filter.
type Memory struct {
	filter Filter
	_      [vectorSize]byte
}

const vectorSize = 16

// New returns a filter that needs Init.
func New() *Filter { return new(Memory).Filter() }

// Filter returns the filter in m, which needs Init. Vector instructions need the alignment.
func (m *Memory) Filter() *Filter {
	p := unsafe.Pointer(&m.filter)
	return (*Filter)(unsafe.Add(p, -uintptr(p)&(vectorSize-1)))
}

// Filter reduces the sample rate. Get one from New or from Memory, then call Init.
type Filter struct {
	memory  [firstTaps + middleTaps + finalTaps + 2*(firstSamples+middleSamples+finalSamples)]int16
	stages  [maxStages]stage
	pending [block]tinysdr.Sample
	count   int
	rotate  bool
	waiting int
}

// stage is a low pass filter that keeps one of every step samples.
type stage struct {
	i, q []int16
	// taps has a copy for each start position in a vector, 16 words per position apart.
	taps   []int16
	length int32
	step   int32
	shift  int32
	n, pos int32
}

// Init prepares the filter. With rotate, the output is centered a quarter of the
// input rate from the receiver frequency, away from the peak at zero.
func (f *Filter) Init(decimation int, rotate bool) error {
	if decimation < MinDecimation || decimation > MaxDecimation || decimation&(decimation-1) != 0 {
		return ErrDecimation
	}
	f.rotate, f.waiting, f.count = rotate, 0, 0
	free := f.memory[:]
	// The first stage divides by 8 and the last one by 8 or 16.
	free = f.stages[0].use(free, firstTaps, firstSamples)
	f.stages[0].boxcar(8, 16)
	f.count = 1
	rest := decimation / 8
	last := 8
	if rest == 16 || rest == 128 {
		last = 16
	}
	if rest > last {
		free = f.stages[1].use(free, middleTaps, middleSamples)
		f.stages[1].boxcar(rest/last, 15)
		f.count = 2
	}
	f.stages[f.count].use(free, finalTaps, finalSamples)
	f.stages[f.count].final(last)
	f.count++
	return nil
}

// use gives a stage its arrays and returns the rest of the memory.
func (s *stage) use(free []int16, taps, samples int) []int16 {
	clear(free[:taps+2*samples])
	s.taps, free = free[:taps], free[taps:]
	s.i, free = free[:samples], free[samples:]
	s.q, free = free[:samples], free[samples:]
	return free
}

// Start enables the vector instructions. Call it on the core that calls Process.
func (f *Filter) Start() { enableVectors() }

// Reset forgets earlier samples.
func (f *Filter) Reset() {
	f.waiting = 0
	for k := range f.stages[:f.count] {
		f.stages[k].n, f.stages[k].pos = 0, 0
	}
}

// boxcar sets a filter of four averages over step samples. It has deep notches
// at all frequencies that end up at zero.
func (s *stage) boxcar(step, shift int) {
	var taps [4*8 - 3]int32
	taps[0] = 1
	n := 1
	for range 4 {
		for k := n + step - 2; k >= 0; k-- {
			var sum int32
			for j := max(0, k-step+1); j <= min(k, n-1); j++ {
				sum += taps[j]
			}
			taps[k] = sum
		}
		n += step - 1
	}
	scale := int32(32768 / (step * step * step * step))
	s.set(n, step, shift, func(k int) int16 { return int16(taps[k] * scale) })
}

// final sets the filter for the output. It passes 0.4 of the output rate and stops
// at 0.6, with a Kaiser window for 65 dB.
func (s *stage) final(step int) {
	const beta = 6.2
	length := 20 * step
	middle := float64(length-1) / 2
	tap := func(k int) float64 {
		x := float64(k) - middle
		r := x / middle
		return math.Sin(math.Pi*x/float64(step)) / (math.Pi * x) * bessel(beta*math.Sqrt(1-r*r))
	}
	sum := 0.0
	for k := range length {
		sum += tap(k)
	}
	s.set(length, step, 15, func(k int) int16 { return int16(math.Round(tap(k) / sum * 32768)) })
}

// bessel is the modified Bessel function of order zero.
func bessel(x float64) float64 {
	sum, term := 1.0, 1.0
	for k := 1.0; k < 30; k++ {
		term *= x / (2 * k) * (x / (2 * k))
		sum += term
	}
	return sum
}

func (s *stage) set(length, step, shift int, tap func(k int) int16) {
	s.length, s.step, s.shift = int32(length), int32(step), int32(shift)
	s.n, s.pos = 0, 0
	for start := 0; start < block; start += step {
		for k := range length {
			s.taps[start*16+start+k] = tap(k)
		}
	}
}

// Process filters samples and appends the results to i and q, which must have
// room for len(samples)/decimation+1 more. Samples are fastest from an address
// that is a multiple of 16.
//
//go:section .iram1
func (f *Filter) Process(samples []tinysdr.Sample, i, q []int16) (outI, outQ []int16) {
	for len(samples) > 0 {
		if f.waiting > 0 || len(samples) < block {
			n := copy(f.pending[f.waiting:], samples)
			f.waiting += n
			samples = samples[n:]
			if f.waiting < block {
				break
			}
			f.waiting = 0
			i, q = f.run(f.pending[:], i, q)
			continue
		}
		n := min(len(samples)&^(block-1), chunk)
		i, q = f.run(samples[:n], i, q)
		samples = samples[n:]
	}
	return i, q
}

// run filters up to chunk samples. It is in RAM on the ESP32-S3, because both cores
// share the cache for code in flash.
//
//go:section .iram1
func (f *Filter) run(samples []tinysdr.Sample, i, q []int16) (outI, outQ []int16) {
	s := &f.stages[0]
	unpack(samples, s.i[s.n:], s.q[s.n:], f.rotate)
	s.n += int32(len(samples))
	for k := 1; k < f.count; k++ {
		next := &f.stages[k]
		next.n += int32(s.filter(next.i[next.n:], next.q[next.n:]))
		s = next
	}
	n, m := len(i), len(q)
	c := s.filter(i[n:cap(i)], q[m:cap(q)])
	return i[:n+c], q[:m+c]
}

// filter uses the samples that are ready and keeps the rest for the next time.
//
//go:section .iram1
func (s *stage) filter(i, q []int16) int {
	total := int32(0)
	if s.pos+s.length <= s.n {
		total = (s.n-s.pos-s.length)/s.step + 1
	}
	// Results that are a whole number of vectors apart use the same copy of the taps.
	phases := max(1, block/s.step)
	hop := int(phases * s.step)
	for p := int32(0); p < min(phases, total); p++ {
		at := s.pos + p*s.step
		start := at % block
		vectors := int((start + s.length + block - 1) / block)
		n := int((total - p + phases - 1) / phases)
		taps := s.taps[start*16:]
		fir(s.i[at-start:], taps, i[p:], vectors, n, hop, int(phases), int(s.shift))
		fir(s.q[at-start:], taps, q[p:], vectors, n, hop, int(phases), int(s.shift))
	}
	s.pos += total * s.step
	from := s.pos &^ (block - 1)
	move(s.i, int(from), int(s.n))
	move(s.q, int(from), int(s.n))
	s.n -= from
	s.pos -= from
	return int(total)
}

// unpackGo splits samples into I and Q, 64 times larger. Q keeps the sign of the raw samples.
func unpackGo(samples []tinysdr.Sample, i, q []int16, rotate bool) {
	for k, w := range samples {
		a, b := int16(w<<6), int16(w>>4)&^63
		if rotate {
			switch k & 3 {
			case 1:
				a, b = -b, a
			case 2:
				a, b = -a, -b
			case 3:
				a, b = b, -a
			}
		}
		i[k], q[k] = a, b
	}
}

// firGo writes count results, each from samples hop further than the one before.
// The results are stride apart.
func firGo(x, taps, out []int16, vectors, count, hop, stride, shift int) {
	for c := range count {
		var sum int32
		for k, t := range taps[:vectors*block] {
			sum += int32(t) * int32(x[c*hop+k])
		}
		out[c*stride] = int16(max(-32768, min(32767, (sum+1<<(shift-1))>>shift)))
	}
}
