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

const bankSize = bankWords * 4

// memory holds one aligned bank, and at least 32 KB before or after it.
var memory []byte

var (
	bankAddr     uintptr
	scratchAddr  uintptr
	ownerCapture uint32
)

// The compiler adds memw to each volatile access.
func fence() {}

func enableRadio() error {
	if err := espradio.Enable(espradio.Config{}); err != nil {
		return err
	}
	if memory == nil {
		memory = make([]byte, 2*bankSize)
	}
	start := uintptr(unsafe.Pointer(&memory[0]))
	bankAddr = (start + bankSize - 1) &^ (bankSize - 1)
	// The owner bits were measured on a XIAO ESP32S3, the esp-sdr docs do not give them.
	switch bankAddr {
	case 0x3FCB0000:
		ownerCapture = 1 << 0
	case 0x3FCC0000:
		ownerCapture = 1 << 1
	case 0x3FCD0000:
		ownerCapture = 1 << 2
	default:
		return errNoMemory
	}
	scratchAddr = start
	if bankAddr-start < bankSize/2 {
		scratchAddr = bankAddr + bankSize
	}
	return nil
}

// Scratch returns at least 32 KB of RAM that programs can use between captures.
// Call it after Enable.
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
	return uint8(C.rom_chip_i2c_readReg(C.uint8_t(block), C.uint8_t(host), C.uint8_t(reg)))
}

func writeReg(block, host, reg, data uint8) {
	C.rom_chip_i2c_writeReg(C.uint8_t(block), C.uint8_t(host), C.uint8_t(reg), C.uint8_t(data))
}
