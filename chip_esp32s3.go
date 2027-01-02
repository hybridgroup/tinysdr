//go:build esp32s3

package tinysdr

/*
#include <stdint.h>

extern void stop_tx_tone(int);
extern void rom_pbus_workmode(void);
extern void rom_pbus_xpd_tx_off(void);
extern void rom_pbus_xpd_rx_on(int);
extern void rom_set_rxclk_en(int);
extern uint8_t rom_chip_i2c_readReg(uint8_t block, uint8_t host, uint8_t reg);
extern void rom_chip_i2c_writeReg(uint8_t block, uint8_t host, uint8_t reg, uint8_t data);
*/
import "C"

import (
	"runtime"
	"unsafe"

	"tinygo.org/x/espradio"
)

// Names of the receiver in the esp-sdr serial protocol.
const (
	Family  = "S3SDR"
	Profile = "esp32s3"
)

// Analog bandwidth in MHz that SetBandwidth accepts, at -3 dB.
const (
	MinBandwidth = 13
	MaxBandwidth = 69
)

var filterCodes = filterS3

// SENSITIVE_INTERNAL_SRAM_USAGE_3_REG in the ESP32-S3 technical reference manual.
const (
	ownerAddr = 0x600C101C
	ownerMask = 15

	controlAddr = 0x60033D5C
	laneAddr    = 0x60033D90
	gainAddr    = 0x6001C02C

	controlDiv2 = 1 << 15
	controlDiv5 = 1 << 16

	dividerBlock = 0x65
	dividerReg   = 0
	dividerBit   = 1 << 4
)

// The owner bits were measured on a XIAO ESP32S3, the esp-sdr docs do not give them.
// Bit n lends bank n to the capture hardware. The CPU can use the other banks.
const (
	bankAddr     uintptr = 0x3FCB0000
	bankSize             = bankWords * 4
	banks                = 3
	ownerCapture         = 1 << 0
)

// The WiFi driver uses 30.3 KB of this. The rest of the heap needs room for an 8 KB stack.
const arenaSize = 33 * 1024

// memory holds the banks and then the arena of the WiFi driver.
var memory []byte

// The compiler adds memw to each volatile access.
func fence() {}

func enableRadio() error {
	if memory == nil {
		reserveMemory()
	}
	start := uintptr(unsafe.Pointer(unsafe.SliceData(memory)))
	end := bankAddr + banks*bankSize
	if start == 0 || start > bankAddr || start+uintptr(len(memory)) < end+arenaSize {
		return errNoMemory
	}
	arena := unsafe.Slice((*byte)(unsafe.Pointer(end)), arenaSize)
	return espradio.Enable(espradio.Config{ArenaPool: arena})
}

// filler takes up memory. A value that looks like a pointer keeps only one of them.
type filler struct {
	next *filler
	_    [1020]byte
}

// reserveMemory fills the heap up to the banks, allocates memory, and frees the rest.
//
//go:noinline
func reserveMemory() {
	var all *filler
	// The heap can leave a small gap before a large block.
	const gap = 64
	for uintptr(unsafe.Pointer(all))+2*unsafe.Sizeof(filler{})+gap < bankAddr {
		all = &filler{next: all}
	}
	start := uintptr(unsafe.Pointer(all)) + unsafe.Sizeof(filler{})
	memory = make([]byte, bankAddr+banks*bankSize+arenaSize-start)
	for all != nil {
		next := all.next
		all.next = nil
		all = next
	}
	runtime.GC()
}

// Scratch returns at least 32 KB of RAM that programs can use between captures.
// Call it after Enable. Stream overwrites it.
func Scratch() unsafe.Pointer {
	return unsafe.Pointer(bankAddr + bankSize)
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
	return uint8(C.rom_chip_i2c_readReg(C.uint8_t(block), C.uint8_t(host), C.uint8_t(reg)))
}

func writeReg(block, host, reg, data uint8) {
	C.rom_chip_i2c_writeReg(C.uint8_t(block), C.uint8_t(host), C.uint8_t(reg), C.uint8_t(data))
}
