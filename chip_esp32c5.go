//go:build esp32c5

package tinysdr

/*
#include <stdint.h>

extern int phy_set_chanfreq(int mhz, int second);
extern void phy_force_rx_gain(int force, int index);
extern void phy_stop_tx_tone(void);
extern void phy_pbus_workmode(void);
extern void phy_pbus_xpd_tx_off(void);
extern void phy_pbus_xpd_rx_on(int);
extern void phy_set_rxclk_en(int);
extern uint8_t phy_chip_i2c_readReg(uint8_t block, uint8_t host, uint8_t reg);
extern void phy_chip_i2c_writeReg(uint8_t block, uint8_t host, uint8_t reg, uint8_t data);
*/
import "C"

import (
	"device/esp"
	"device/riscv"
	"runtime"
	"unsafe"

	"tinygo.org/x/espradio"
)

// Names of the receiver in the esp-sdr serial protocol.
const (
	Family  = "C5SDR"
	Profile = "esp32c5"
	// BaudRate is the speed of the serial port, or zero for USB.
	BaudRate = 0
)

// Analog bandwidth in MHz that SetBandwidth accepts, at -3 dB.
const (
	MinBandwidth = 11
	MaxBandwidth = 44

	maxNarrowBandwidth = 23
)

// Rates are the sample rates that Capture accepts.
var Rates = [...]Rate{Rate80M, Rate40M, Rate20M, Rate10M, Rate8M, Rate4M}

// The owner bits are SRAM_USAGE and MAC_DUMP_ALLOC of HP_SYSTEM_SRAM_USAGE_CONF_REG in
// the ESP32-C5 technical reference manual. The CPU cannot use the block during a capture.
const (
	ownerAddr    = 0x60095004
	ownerMask    = 15<<8 | 1<<16
	ownerCapture = 1 << 10

	bankAddr  uintptr = 0x40840000
	bankWords         = 16384

	controlAddr = 0x600A9004
	modeAddr    = 0x600A9008
	laneAddr    = 0x600A9018
	gainAddr    = 0x600A702C

	filterReg  = 6
	filterMask = 0x3F
)

// Lanes and mode bits are from adctrig in librftest.a, see
// https://github.com/espressif/esp-phy-lib/tree/master/esp32c5
const (
	laneIQ = 24 | 25<<6 | 26<<12 | 27<<18 | 1<<24

	modeStart   = 15 << 17
	modeDivider = 21
	modeMask    = 127 << 17
)

func fence() { riscv.Asm("fence") }

// The block ends with the ROM data and the tables of the garbage collector, which
// nothing uses during a capture. No goroutine stack fits between memoryEnd and them.
const memoryEnd uintptr = 0x4085C000

// memory holds the block, so that the WiFi driver and goroutine stacks do not use it.
var memory []byte

func enableRadio() error {
	if err := espradio.Enable(espradio.Config{}); err != nil {
		return err
	}
	if memory == nil {
		reserveMemory()
	}
	start := uintptr(unsafe.Pointer(unsafe.SliceData(memory)))
	if start == 0 || start > bankAddr || start+uintptr(len(memory)) < memoryEnd {
		return errNoMemory
	}
	esp.MODEM_SYSCON.SetCLK_CONF_CLK_DATA_DUMP_EN(1)
	return nil
}

// reserveMemory fills the heap up to the bank, allocates the bank, and frees the rest.
// With inlining, old pointers in the stack frame of the caller keep the rest in use.
//
//go:noinline
func reserveMemory() {
	const first, margin = 32 * 1024, 2048
	a := make([]byte, first)
	start := uintptr(unsafe.Pointer(&a[0])) + first + margin
	if start < bankAddr {
		b := make([]byte, bankAddr-start)
		memory = make([]byte, memoryEnd-bankAddr+margin)
		runtime.KeepAlive(b)
	}
	runtime.KeepAlive(a)
}

// Scratch returns at least 32 KB of RAM that programs can use between captures.
// Call it after Enable.
func Scratch() unsafe.Pointer {
	return unsafe.Pointer(bankAddr + bankWords*4)
}

// The divider is in the mode register, not in the control register.
func controlDivider(rate Rate) (bits uint32, ok bool) { return 0, rate <= Rate4M }

// setDumpMode sets the divider, which has the same codes as Rate, and lets the
// trigger bit start a capture. Without it, the capture waits for a packet.
func setDumpMode(rate Rate) uint32 {
	old := reg(modeAddr).Get()
	reg(modeAddr).Set(old&^modeMask | modeStart | uint32(rate)<<modeDivider)
	return old
}

func restoreDumpMode(old uint32) { reg(modeAddr).Set(old) }

func stopTransmitter() {
	C.phy_stop_tx_tone()
	C.phy_pbus_workmode()
	C.phy_pbus_xpd_tx_off()
}

func startReceiver() {
	C.phy_pbus_xpd_rx_on(1)
	C.phy_set_rxclk_en(1)
}

var (
	tunedMHz   = DefaultMHz
	wideFilter bool
)

// tune needs no LO plan, because the PHY accepts any frequency on both bands.
func tune(mhz int) {
	second := C.int(0)
	if wideFilter {
		second = 1
	}
	C.phy_set_chanfreq(C.int(mhz), second)
	receiveOnly()
	tunedMHz = mhz
}

// filterFor selects the filter for 20 or 40 MHz channels, which needs a new calibration.
// See esp-sdr docs/rx-controls.md, bandwidth.
func filterFor(mhz int) filterCurve {
	if wide := mhz == 0 || mhz > maxNarrowBandwidth; wide != wideFilter {
		wideFilter = wide
		SetFrequency(tunedMHz)
	}
	if wideFilter {
		return filterC5Wide
	}
	return filterC5
}

func forceGain(on, index int) { C.phy_force_rx_gain(C.int(on), C.int(index)) }

func readReg(block, host, reg uint8) uint8 {
	return uint8(C.phy_chip_i2c_readReg(C.uint8_t(block), C.uint8_t(host), C.uint8_t(reg)))
}

func writeReg(block, host, reg, data uint8) {
	C.phy_chip_i2c_writeReg(C.uint8_t(block), C.uint8_t(host), C.uint8_t(reg), C.uint8_t(data))
}
