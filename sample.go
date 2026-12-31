package tinysdr

import "errors"

var (
	ErrLength     = errors.New("tinysdr: capture length out of range")
	ErrFrequency  = errors.New("tinysdr: frequency out of range")
	ErrGain       = errors.New("tinysdr: gain index out of range")
	ErrBandwidth  = errors.New("tinysdr: bandwidth out of range")
	ErrRate       = errors.New("tinysdr: sample rate not supported")
	ErrTimeout    = errors.New("tinysdr: capture timeout")
	ErrIncomplete = errors.New("tinysdr: capture incomplete")
)

// Rate is a sample rate code from the esp-sdr serial protocol.
type Rate uint8

// Sample rates. Rates lists those of the chip.
const (
	Rate80M Rate = 0
	Rate40M Rate = 1
	Rate20M Rate = 2
	Rate10M Rate = 3
	Rate8M  Rate = 4
	Rate4M  Rate = 5
	Rate16M Rate = 6
)

// rateHz is the rate code table in esp-sdr docs/protocol.md, captures.
var rateHz = [...]int{80e6, 40e6, 20e6, 10e6, 8e6, 4e6, 16e6, 32e6, 10666667, 6.4e6}

// Hz returns the sample rate, or zero for an unknown code.
func (r Rate) Hz() int {
	if int(r) >= len(rateHz) {
		return 0
	}
	return rateHz[r]
}

// Gain selects the receiver gain. The zero value is hardware AGC.
type Gain struct {
	Manual bool
	Index  uint8 // PHY gain table index, not dB
}

// Sample is one raw capture word.
type Sample uint32

// IQ returns I and Q. The hardware stores Q negated, so this restores its sign.
// Checked with Bluetooth LE advertising at 2426 and 2480 MHz.
func (s Sample) IQ() (i, q int16) {
	return int16(s<<6) >> 6, -(int16(s>>10<<6) >> 6)
}

// Gain returns the receiver gain index that was active for this sample.
func (s Sample) Gain() uint8 {
	// The bit above the index is a packet flag on the ESP32.
	return uint8(s>>20) & 0x7F
}
