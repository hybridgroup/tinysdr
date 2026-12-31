//go:build esp32c3

package tinysdr

/*
#include <stdint.h>

extern volatile uint32_t _rf_dump_mem_needed;
extern void stop_tx_tone(int);
extern void rom_pbus_workmode(void);
extern void rom_pbus_xpd_tx_off(void);
extern void rom_pbus_xpd_rx_on(int);
extern void rom_set_rxclk_en(int);
extern uint8_t rom1_chip_i2c_readReg(uint8_t block, uint8_t host, uint8_t reg);
extern void rom1_chip_i2c_writeReg(uint8_t block, uint8_t host, uint8_t reg, uint8_t data);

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

	controlAddr = 0x60033D5C
	laneAddr    = 0x60033D90
	gainAddr    = 0x6001C02C

	controlDiv2 = 1 << 15
	controlDiv5 = 1 << 16

	dividerBlock = 0x65
	dividerReg   = 0
	dividerBit   = 1 << 4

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

// This chip starts a capture without a dump mode.
func setDumpMode(Rate) uint32 { return 0 }

func restoreDumpMode(uint32) {}

func stopTransmitter() {
	C.stop_tx_tone(1)
	C.rom_pbus_workmode()
	C.rom_pbus_xpd_tx_off()
}

func startReceiver() {
	C.rom_pbus_xpd_rx_on(1)
	C.rom_set_rxclk_en(1)
}

func readReg(block, host, reg uint8) uint8 {
	return uint8(C.rom1_chip_i2c_readReg(C.uint8_t(block), C.uint8_t(host), C.uint8_t(reg)))
}

func writeReg(block, host, reg, data uint8) {
	C.rom1_chip_i2c_writeReg(C.uint8_t(block), C.uint8_t(host), C.uint8_t(reg), C.uint8_t(data))
}
