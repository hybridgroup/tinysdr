//go:build esp32s3

package decimate

/*
#include <stdint.h>

extern void decimate_enable(void);
extern void decimate_unpack(uint32_t *in, int16_t *i, int16_t *q, int32_t blocks);
extern void decimate_unpack_rotate(uint32_t *in, int16_t *i, int16_t *q, int32_t blocks);
extern void decimate_move(int16_t *to, int16_t *from, int32_t vectors);
extern void decimate_fir(int16_t *x, int16_t *taps, int16_t *out, int32_t vectors, int32_t count, int32_t hop, int32_t stride, int32_t shift);
*/
import "C"

import (
	"unsafe"

	"github.com/hybridgroup/tinysdr"
)

// The arrays stay aligned because the size of a stage is a multiple of 16.
const _ = -(unsafe.Sizeof(stage{}) % 16)

// New returns a filter that needs Init.
func New() *Filter {
	// The linker does not align a global variable for the vector loads.
	b := make([]byte, unsafe.Sizeof(Filter{})+15)
	p := unsafe.Pointer(&b[0])
	return (*Filter)(unsafe.Add(p, -uintptr(p)&15))
}

func enableVectors() { C.decimate_enable() }

func unpack(samples []tinysdr.Sample, i, q []int16, rotate bool) {
	in := (*C.uint32_t)(unsafe.Pointer(&samples[0]))
	// The vector loads ignore the low bits of an address.
	if uintptr(unsafe.Pointer(in))%16 != 0 || len(samples)%block != 0 {
		unpackGo(samples, i, q, rotate)
		return
	}
	n := C.int32_t(len(samples) / block)
	if rotate {
		C.decimate_unpack_rotate(in, ptr(i), ptr(q), n)
	} else {
		C.decimate_unpack(in, ptr(i), ptr(q), n)
	}
}

func fir(x, taps, out []int16, vectors, count, hop, stride, shift int) {
	C.decimate_fir(ptr(x), ptr(taps), ptr(out), C.int32_t(vectors), C.int32_t(count), C.int32_t(hop), C.int32_t(stride), C.int32_t(shift))
}

// move copies whole vectors. The memmove of the ROM copies bytes when the areas overlap.
func move(x *[maxTaps + chunk]int16, from, to int) {
	if from < to && from > 0 {
		C.decimate_move(ptr(x[:]), ptr(x[from:]), C.int32_t((to-from+block-1)/block))
	}
}

func ptr(x []int16) *C.int16_t { return (*C.int16_t)(unsafe.Pointer(&x[0])) }
