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

extern int set_chanfreq(int mhz, int second);
extern void phy_set_freq(int mhz, int khz);
extern void phy_force_rx_gain(int force, int index);
extern uint8_t rom1_chip_i2c_readReg(uint8_t block, uint8_t host, uint8_t reg);
extern void rom1_chip_i2c_writeReg(uint8_t block, uint8_t host, uint8_t reg, uint8_t data);

static uint32_t capture_memory_reserved(void) { return _rf_dump_mem_needed; }
*/
import "C"

import (
	"errors"
	"time"
	"unsafe"

	"tinygo.org/x/espradio"
)

var errNoMemory = errors.New("tinysdr: capture memory is not reserved")

//go:extern _spare_ram_start
var spareRAMStart [0]byte

//go:extern _spare_ram_end
var spareRAMEnd [0]byte

// spareRAM returns the memory below the capture bank. The Go heap is above the bank.
func spareRAM() []byte {
	start := unsafe.Pointer(&spareRAMStart)
	return unsafe.Slice((*byte)(start), uintptr(unsafe.Pointer(&spareRAMEnd))-uintptr(start))
}

// Enable starts the radio on channel 1 with DefaultBandwidth and turns the transmitter off.
func Enable() error {
	if C.capture_memory_reserved() == 0 {
		return errNoMemory
	}
	arena := spareRAM()
	if len(arena) == 0 {
		return errNoMemory
	}
	if err := espradio.Enable(espradio.Config{ArenaPool: arena}); err != nil {
		return err
	}
	if err := espradio.Start(); err != nil {
		return err
	}
	if err := espradio.BeginMonitor(1); err != nil {
		return err
	}
	receiveOnly()
	// The PHY calibration gives about 19 or 22 MHz, and it changes on restart.
	return SetBandwidth(DefaultBandwidth)
}

// receiveOnly turns the receiver on and the transmitter off.
func receiveOnly() {
	C.stop_tx_tone(1)
	C.rom_pbus_workmode()
	C.rom_pbus_xpd_tx_off()
	C.rom_pbus_xpd_rx_on(1)
	C.rom_set_rxclk_en(1)
	time.Sleep(3 * time.Millisecond)
}

// SetFrequency tunes the receiver. It does not report if the PLL locked.
func SetFrequency(mhz int) error {
	if mhz < MinMHz || mhz > MaxMHz {
		return ErrFrequency
	}
	p := planLO(mhz)
	// The PHY calibration needs AGC, the normal divider and its own filter codes.
	if gain.Manual {
		C.phy_force_rx_gain(0, 0)
	}
	setDivider(false)
	if filter.changed {
		writeFilter(filter.calibrated)
	}
	C.set_chanfreq(C.int(p.channelMHz), 0)
	if p.pllMHz != 0 {
		C.phy_set_freq(C.int(p.pllMHz), C.int(p.pllKHz))
	}
	receiveOnly()
	setDivider(p.divider)
	if filter.changed {
		writeFilter(filter.code)
	}
	if gain.Manual {
		C.phy_force_rx_gain(1, C.int(gain.Index))
	}
	return nil
}

var gain Gain

// MaxGain returns the highest manual gain index. Call it after Enable.
func MaxGain() uint8 {
	// Bits 8 to 14 hold the calibrated maximum, AGCPWR_CTRL7 in esp-sdr docs/rx-controls.md.
	return uint8(reg(0x6001C02C).Get() >> 8 & 0x7F)
}

// SetGain selects hardware AGC or a fixed gain index up to MaxGain.
func SetGain(g Gain) error {
	if !g.Manual {
		g.Index = 0
		C.phy_force_rx_gain(0, 0)
	} else {
		if g.Index > MaxGain() {
			return ErrGain
		}
		C.phy_force_rx_gain(1, C.int(g.Index))
	}
	gain = g
	return nil
}

// filter holds the codes for the I and Q filters. The PHY calibrates its own.
var filter struct {
	changed          bool
	calibrated, code [2]uint8
}

// SetBandwidth sets the analog filter, about 13 to 60 MHz wide. Zero is the widest.
func SetBandwidth(mhz int) error {
	if mhz != 0 && (mhz < MinBandwidth || mhz > MaxBandwidth) {
		return ErrBandwidth
	}
	return SetFilterCode(int(filterCode(mhz)))
}

// SetFilterCode sets the raw capacitor code of the analog filter, 0 to 63.
// FilterAuto restores the PHY calibration.
func SetFilterCode(code int) error {
	if code == FilterAuto {
		if filter.changed {
			writeFilter(filter.calibrated)
			filter.changed = false
		}
		return nil
	}
	if code < 0 || code > filterMask {
		return ErrBandwidth
	}
	if !filter.changed {
		filter.calibrated = readFilter()
		filter.changed = true
	}
	filter.code = [2]uint8{uint8(code), uint8(code)}
	writeFilter(filter.code)
	return nil
}

// FilterCode returns the selected code or FilterAuto, and the calibrated code.
func FilterCode() (selected, calibrated int) {
	if !filter.changed {
		return FilterAuto, int(readFilter()[0])
	}
	return int(filter.code[0]), int(filter.calibrated[0])
}

// The filter codes are the low 6 bits of BBTOP registers 4 and 5.
// See esp-sdr docs/rx-controls.md, bandwidth.
const (
	filterBlock = 0x67
	filterHost  = 1
	filterReg   = 4
	filterMask  = 0x3F
)

func readFilter() (codes [2]uint8) {
	for i := range codes {
		codes[i] = uint8(C.rom1_chip_i2c_readReg(filterBlock, filterHost, C.uint8_t(filterReg+i))) & filterMask
	}
	return codes
}

func writeFilter(codes [2]uint8) {
	for i, code := range codes {
		reg := C.uint8_t(filterReg + i)
		old := C.rom1_chip_i2c_readReg(filterBlock, filterHost, reg)
		C.rom1_chip_i2c_writeReg(filterBlock, filterHost, reg, old&^filterMask|C.uint8_t(code))
	}
}

// setDivider switches the LO between the normal and the 5/6 divider.
// See CKGEN 0x65:0[4] in esp-sdr docs/rx-controls.md, LO plan.
func setDivider(on bool) {
	const block, host, reg, bit = 0x65, 1, 0, 1 << 4
	old := C.rom1_chip_i2c_readReg(block, host, reg)
	v := old &^ bit
	if on {
		v |= bit
	}
	if v != old {
		C.rom1_chip_i2c_writeReg(block, host, reg, v)
	}
}
