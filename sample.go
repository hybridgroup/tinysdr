package tinysdr

import "errors"

var (
	ErrLength     = errors.New("tinysdr: capture length out of range")
	ErrRate       = errors.New("tinysdr: sample rate not supported")
	ErrTimeout    = errors.New("tinysdr: capture timeout")
	ErrIncomplete = errors.New("tinysdr: capture incomplete")
)

// MaxSamples is the longest capture in samples.
const MaxSamples = 16380

// Rate is a sample rate code from the esp-sdr serial protocol.
type Rate uint8

// Rates that the ESP32-C3 supports.
const (
	Rate80M Rate = 0
	Rate40M Rate = 1
	Rate16M Rate = 6
)

// Gain selects the receiver gain. The zero value is hardware AGC.
type Gain struct {
	Manual bool
	Index  uint8 // PHY gain table index, not dB
}

// Sample is one raw capture word.
type Sample uint32

// IQ returns the signed 10-bit I and Q values.
func (s Sample) IQ() (i, q int16) {
	return int16(s<<6) >> 6, int16(s>>10<<6) >> 6
}

// Gain returns the receiver gain index that was active for this sample.
func (s Sample) Gain() uint8 {
	return uint8(s >> 20)
}
