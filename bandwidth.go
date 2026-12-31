package tinysdr

// Analog bandwidth that SetBandwidth accepts, at -3 dB.
const (
	MinBandwidth     = 13
	MaxBandwidth     = 60
	DefaultBandwidth = 22
)

// FilterAuto selects the filter code that the PHY calibrated.
const FilterAuto = -1

// filterCode returns the capacitor code for a bandwidth. Zero is the widest.
// The curve is a fit to noise measured at 80 MS/s on one XIAO-ESP32C3.
func filterCode(mhz int) uint8 {
	if mhz == 0 {
		return 0
	}
	// MHz = 995 / (code + 16.6)
	return uint8(min(max((9950/mhz-166+5)/10, 0), 63))
}
