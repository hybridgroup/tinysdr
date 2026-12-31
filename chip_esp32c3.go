//go:build esp32c3

package tinysdr

/*
#include <stdint.h>

extern volatile uint32_t _rf_dump_mem_needed;

static uint32_t capture_memory_reserved(void) { return _rf_dump_mem_needed; }
*/
import "C"

import (
	"device/riscv"
	"unsafe"

	"tinygo.org/x/espradio"
)

// Names of the receiver in the esp-sdr serial protocol.
const (
	Family  = "C3SDR"
	Profile = "esp32c3"
)

// Analog bandwidth in MHz that SetBandwidth accepts, at -3 dB.
const (
	MinBandwidth = 13
	MaxBandwidth = 60
)

var filterCodes = filterC3

// The CPU cannot use 0x3FCA0000 to 0x3FCBFFFF during a capture. See
// https://github.com/ESPARGOS/esp-sdr/blob/main/docs/how-it-works.md
const (
	ownerAddr    = 0x600C1020
	ownerMask    = 7
	ownerCapture = 1<<1 | 1<<3

	scratchAddr uintptr = 0x3FCA0000
	bankAddr    uintptr = 0x3FCB0000
)

func fence() { riscv.Asm("fence") }

//go:extern _spare_ram_start
var spareRAMStart [0]byte

//go:extern _spare_ram_end
var spareRAMEnd [0]byte

// spareRAM returns the memory below the capture bank. The Go heap is above the bank.
func spareRAM() []byte {
	start := unsafe.Pointer(&spareRAMStart)
	return unsafe.Slice((*byte)(start), uintptr(unsafe.Pointer(&spareRAMEnd))-uintptr(start))
}

func enableRadio() error {
	if C.capture_memory_reserved() == 0 {
		return errNoMemory
	}
	arena := spareRAM()
	if len(arena) == 0 {
		return errNoMemory
	}
	return espradio.Enable(espradio.Config{ArenaPool: arena})
}

// Scratch returns at least 32 KB of RAM that programs can use between captures.
// Capture destroys its content. Call it after Enable.
func Scratch() unsafe.Pointer {
	return unsafe.Pointer(scratchAddr)
}
