//go:build esp32

package tinysdr

/*
#include <stdint.h>

extern uint8_t ram_chip_i2c_readReg(uint8_t block, uint8_t host, uint8_t reg);
extern void ram_chip_i2c_writeReg(uint8_t block, uint8_t host, uint8_t reg, uint8_t data);
extern void ram_rfpll_set_freq(int mhz, int crystal, int offset, uint8_t *sdm);
extern void ram_rfpll_reset(void);

// ROM addresses from ESP-IDF components/esp_rom/esp32/ld/esp32.rom.ld
static void rom_stop_tx_tone(int n) { ((void (*)(int))0x40003f98)(n); }
static void rom_pbus_workmode(void) { ((void (*)(void))0x4000446c)(); }
static void rom_pbus_xpd_tx_off(void) { ((void (*)(void))0x40004590)(); }
static void rom_pbus_xpd_rx_on(int on) { ((void (*)(int))0x4000453c)(on); }
static void rom_set_rxclk_en(int on) { ((void (*)(int))0x40003594)(on); }
static void rom_rx_gain_force(int on, int index) { ((void (*)(int, int))0x4000351c)(on, index); }
static void rom_write_rfpll_sdm(uint8_t *sdm) { ((void (*)(uint8_t *))0x40004740)(sdm); }
*/
import "C"

import (
	"time"
	"unsafe"

	"tinygo.org/x/espradio"
)

// Names of the receiver in the esp-sdr serial protocol.
const (
	Family  = "ESP32SDR"
	Profile = "esp32"
	// BaudRate is the highest speed of the CP2102 on many boards, see its datasheet.
	BaudRate = 1_000_000
)

// MaxSamples is the longest capture in samples. The WiFi driver uses the last
// 2 KB of the 64 KB of capture memory, see bank_esp32.c.
const MaxSamples = 15868

// Analog bandwidth in MHz that SetBandwidth accepts, at -3 dB.
const (
	MinBandwidth = 12
	MaxBandwidth = 67
)

var filterCodes = filterESP32

// The owner bits are DPORT_MAC_DUMP_MODE. See
// https://github.com/ESPARGOS/esp-sdr/blob/main/docs/how-it-works.md
const (
	ownerAddr    = 0x3FF000A8
	ownerMask    = 3 << 5
	ownerCapture = 3 << 5

	bankAddr  uintptr = 0x3FFE8000
	bankWords         = 15872

	// SRAM1 after the capture memory, see targets/esp32.ld in TinyGo.
	scratchAddr uintptr = 0x3FFF8000

	// The WiFi driver uses 29 KB of this.
	arenaSize = 48 * 1024

	controlAddr = 0x60033D90
	laneAddr    = 0x60033DC4
	gainAddr    = 0x6001C02C

	laneIQ = 1<<8 | 2<<16 | 3<<24

	controlDiv2 = 1 << 15
	controlDiv5 = 1 << 16

	filterReg  = 1
	filterMask = 0x7F

	dividerBlock = 0x65
	dividerHost  = 4
	dividerReg   = 0
	dividerBit   = 1 << 4
)

// The compiler adds memw to each volatile access.
func fence() {}

//go:extern _arena_start
var arenaStart [0]byte

func enableRadio() error {
	if uintptr(unsafe.Pointer(&arenaStart)) != scratchAddr {
		return errNoMemory
	}
	return espradio.Enable(espradio.Config{ArenaPool: make([]byte, arenaSize)})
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
	C.rom_stop_tx_tone(1)
	C.rom_pbus_workmode()
	C.rom_pbus_xpd_tx_off()
}

func startReceiver() {
	C.rom_pbus_xpd_rx_on(1)
	C.rom_set_rxclk_en(1)
}

// setPLL follows the steps of rom_set_channel_freq in the ROM. That function only
// takes a channel number.
func setPLL(mhz, khz int) {
	const block, host = 0x62, 1
	// Let the PLL search for its capacitor again, instead of the one for the channel.
	for _, reg := range [...]uint8{0, 2} {
		writeReg(block, host, reg, readReg(block, host, reg)&^(1<<7))
	}
	var sdm [4]C.uint8_t
	C.ram_rfpll_set_freq(C.int(mhz), 0, C.int(khz*1024/1000), &sdm[0])
	C.rom_write_rfpll_sdm(&sdm[0])
	C.ram_rfpll_reset()
	for i := 0; i < 100 && readReg(block, host, 7)&(1<<7) == 0; i++ {
		time.Sleep(20 * time.Microsecond)
	}
}

func forceGain(on, index int) { C.rom_rx_gain_force(C.int(on), C.int(index)) }

func readReg(block, host, reg uint8) uint8 {
	return uint8(C.ram_chip_i2c_readReg(C.uint8_t(block), C.uint8_t(host), C.uint8_t(reg)))
}

func writeReg(block, host, reg, data uint8) {
	C.ram_chip_i2c_writeReg(C.uint8_t(block), C.uint8_t(host), C.uint8_t(reg), C.uint8_t(data))
}
