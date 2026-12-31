package protocol

import (
	"encoding/binary"
	"hash/crc32"
	"unsafe"

	"github.com/hybridgroup/tinysdr"
)

// Bits per sample on the wire.
const (
	Bits16 = 16 // 8-bit I and Q
	Bits20 = 20 // 10-bit I and Q
	Bits32 = 32 // raw capture words
)

// Size returns the payload size in bytes of n samples.
func Size(n, bits int) int {
	return (n*bits + 7) / 8
}

// crcTable is a copy, so that crc32 does not allocate its 8 KB fast table.
var crcTable = *crc32.IEEETable

// Checksum returns the CRC32 of a payload.
func Checksum(p []byte) uint32 {
	return crc32.Update(0, &crcTable, p)
}

// pack converts samples to wire format in place and returns the payload.
func pack(samples []tinysdr.Sample, bits int) []byte {
	if len(samples) == 0 {
		return nil
	}
	buf := unsafe.Slice((*byte)(unsafe.Pointer(&samples[0])), len(samples)*4)
	switch bits {
	case Bits16:
		for n, s := range samples {
			i, q := wireIQ(s)
			buf[2*n] = byte(i >> 2)
			buf[2*n+1] = byte(q >> 2)
		}
	case Bits20:
		for n := 0; n < len(samples); n += 2 {
			a, b := pack20(samples[n]), uint32(0)
			last := n+1 == len(samples)
			if !last {
				b = pack20(samples[n+1])
			}
			out := buf[n/2*5:]
			out[0] = byte(a)
			out[1] = byte(a >> 8)
			out[2] = byte(a>>16 | b<<4)
			if !last {
				out[3] = byte(b >> 4)
				out[4] = byte(b >> 12)
			}
		}
	default:
		for n, s := range samples {
			binary.LittleEndian.PutUint32(buf[4*n:], uint32(s))
		}
	}
	return buf[:Size(len(samples), bits)]
}

func pack20(s tinysdr.Sample) uint32 {
	i, q := wireIQ(s)
	return uint32(i)&0x3FF | uint32(q)&0x3FF<<10
}

// wireIQ returns I and the negated Q that the protocol sends. -512 becomes 511.
func wireIQ(s tinysdr.Sample) (i, q int16) {
	i, q = s.IQ()
	return i, min(-q, 511)
}

// Unpack decodes a payload into samples scaled to -1..1 and restores the sign of Q.
// It decodes as many samples as fit in both dst and payload.
func Unpack(dst []complex64, payload []byte, bits int) {
	n := min(len(dst), len(payload)*8/bits)
	for k := range dst[:n] {
		switch bits {
		case Bits16:
			i, q := int8(payload[2*k]), int8(payload[2*k+1])
			dst[k] = complex(float32(i)/128, -float32(q)/128)
		case Bits20:
			at := k * 5 / 2
			v := uint32(payload[at]) | uint32(payload[at+1])<<8 | uint32(payload[at+2])<<16
			i, q := tinysdr.Sample(v >> (k % 2 * 4)).IQ()
			dst[k] = complex(float32(i)/512, -float32(q)/512)
		default:
			i, q := tinysdr.Sample(binary.LittleEndian.Uint32(payload[4*k:])).IQ()
			dst[k] = complex(float32(i)/512, float32(q)/512)
		}
	}
}
