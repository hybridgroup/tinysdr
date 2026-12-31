//go:build esp32c6

package tinysdr

/*
#include <stdint.h>

extern void ram_stop_tx_tone(void);
extern void pbus_workmode(void);
extern void rom_pbus_xpd_tx_off(void);
extern void rom_pbus_xpd_rx_on(int);
extern void set_rxclk_en(int);
extern uint8_t rom_chip_i2c_readReg(uint8_t block, uint8_t host, uint8_t reg);
extern void rom_chip_i2c_writeReg(uint8_t block, uint8_t host, uint8_t reg, uint8_t data);
*/
import "C"

import (
	"device/esp"
	"device/riscv"
	"unsafe"

	"tinygo.org/x/espradio"
)

// Names of the receiver in the esp-sdr serial protocol.
const (
	Family  = "C6SDR"
	Profile = "esp32c6"
)

// Analog bandwidth in MHz that SetBandwidth accepts, at -3 dB.
const (
	MinBandwidth = 12
	MaxBandwidth = 60
)

var filterCodes = filterC6

// The owner bits are SRAM_USAGE and MAC_DUMP_ALLOC of HP_SYSTEM_SRAM_USAGE_CONF_REG in
// the ESP32-C6 technical reference manual. The CPU cannot use the block during a capture.
const (
	ownerAddr    = 0x60095004
	ownerMask    = 15<<8 | 1<<16
	ownerCapture = 1 << 10

	bankAddr uintptr = 0x40840000
	blockEnd uintptr = 0x40860000

	controlAddr = 0x600A9004
	modeAddr    = 0x600A9008
	laneAddr    = 0x600A9014
	gainAddr    = 0x600A702C

	controlDiv2 = 1 << 15
	controlDiv5 = 3 << 15

	dividerBlock = 0x62
	dividerReg   = 16
	dividerBit   = 1 << 3
)

func fence() { riscv.Asm("fence") }

// memory holds the block, so that the WiFi driver does not use it.
var memory []byte

func enableRadio() error {
	if err := espradio.Enable(espradio.Config{}); err != nil {
		return err
	}
	if memory == nil {
		// The next allocation starts after this one, and has to reach the end of the block.
		start := uintptr(unsafe.Pointer(&make([]byte, 1024)[0]))
		if start >= bankAddr {
			return errNoMemory
		}
		memory = make([]byte, blockEnd-start)
	}
	start := uintptr(unsafe.Pointer(&memory[0]))
	if start > bankAddr || start+uintptr(len(memory)) < blockEnd {
		return errNoMemory
	}
	esp.MODEM_SYSCON.SetCLK_CONF_CLK_DATA_DUMP_EN(1)
	return nil
}

// Scratch returns at least 32 KB of RAM that programs can use between captures.
// Call it after Enable.
func Scratch() unsafe.Pointer {
	return unsafe.Pointer(bankAddr + bankWords*4)
}

// setDumpMode lets the trigger bit start a capture. Without it, the capture waits for
// a packet. The ESP32-C2 has the same bits, see esp-sdr docs/esp32c2.md.
func setDumpMode(Rate) uint32 {
	old := reg(modeAddr).Get()
	reg(modeAddr).Set(old | 15<<15)
	return old
}

func restoreDumpMode(old uint32) { reg(modeAddr).Set(old) }

func stopTransmitter() {
	C.ram_stop_tx_tone()
	C.pbus_workmode()
	C.rom_pbus_xpd_tx_off()
}

func startReceiver() {
	C.rom_pbus_xpd_rx_on(1)
	C.set_rxclk_en(1)
}

func readReg(block, host, reg uint8) uint8 {
	return uint8(C.rom_chip_i2c_readReg(C.uint8_t(block), C.uint8_t(host), C.uint8_t(reg)))
}

func writeReg(block, host, reg, data uint8) {
	C.rom_chip_i2c_writeReg(C.uint8_t(block), C.uint8_t(host), C.uint8_t(reg), C.uint8_t(data))
}
