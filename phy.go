//go:build esp32c3 || esp32c6 || esp32s3

package tinysdr

/*
#include <stdint.h>

extern int set_chanfreq(int mhz, int second);
extern void phy_set_freq(int mhz, int khz);
extern void phy_force_rx_gain(int force, int index);
*/
import "C"

import (
	"errors"
	"time"

	"tinygo.org/x/espradio"
)

var errNoMemory = errors.New("tinysdr: capture memory is not reserved")

// Enable starts the radio on channel 1 with DefaultBandwidth and turns the transmitter off.
func Enable() error {
	if err := enableRadio(); err != nil {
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
	stopTransmitter()
	startReceiver()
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
	return uint8(reg(gainAddr).Get() >> 8 & 0x7F)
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

// SetBandwidth sets the analog filter, from MinBandwidth to MaxBandwidth. Zero is the widest.
func SetBandwidth(mhz int) error {
	if mhz != 0 && (mhz < MinBandwidth || mhz > MaxBandwidth) {
		return ErrBandwidth
	}
	return SetFilterCode(int(filterCodes.code(mhz)))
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
		codes[i] = readReg(filterBlock, filterHost, uint8(filterReg+i)) & filterMask
	}
	return codes
}

func writeFilter(codes [2]uint8) {
	for i, code := range codes {
		reg := uint8(filterReg + i)
		old := readReg(filterBlock, filterHost, reg)
		writeReg(filterBlock, filterHost, reg, old&^filterMask|code)
	}
}

// setDivider switches the LO between the normal and the 5/6 divider.
// See CKGEN in esp-sdr docs/rx-controls.md, LO plan.
func setDivider(on bool) {
	old := readReg(dividerBlock, 1, dividerReg)
	v := old &^ dividerBit
	if on {
		v |= dividerBit
	}
	if v != old {
		writeReg(dividerBlock, 1, dividerReg, v)
	}
}
