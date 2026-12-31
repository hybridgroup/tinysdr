package tinysdr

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
