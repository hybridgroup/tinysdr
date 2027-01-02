//go:build !esp32s3

package decimate

import "github.com/hybridgroup/tinysdr"

// New returns a filter that needs Init.
func New() *Filter { return new(Filter) }

func enableVectors() {}

func unpack(samples []tinysdr.Sample, i, q []int16, rotate bool) { unpackGo(samples, i, q, rotate) }

func move(x *[maxTaps + chunk]int16, from, to int) { copy(x[:], x[from:to]) }

func fir(x, taps, out []int16, vectors, count, hop, stride, shift int) {
	firGo(x, taps, out, vectors, count, hop, stride, shift)
}
