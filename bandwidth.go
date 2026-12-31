package tinysdr

// DefaultBandwidth is the analog bandwidth in MHz after Enable.
const DefaultBandwidth = 22

// FilterAuto selects the filter code that the PHY calibrated.
const FilterAuto = -1

// filterCurve gives the -3 dB width of the analog filter for a capacitor code,
// MHz = scale / (code + offset). Both values are in tenths.
type filterCurve struct {
	scale, offset int
	max           int // highest code
}

// Fits to noise measured at 80 MS/s on one board of each chip.
var (
	filterESP32  = filterCurve{scale: 16480, offset: 201, max: 127}
	filterC3     = filterCurve{scale: 9950, offset: 166, max: 63}
	filterC5     = filterCurve{scale: 11990, offset: 501, max: 63}
	filterC5Wide = filterCurve{scale: 21900, offset: 476, max: 63}
	filterC6     = filterCurve{scale: 9500, offset: 155, max: 63}
	filterS3     = filterCurve{scale: 10190, offset: 146, max: 63}
)

// code returns the capacitor code for a bandwidth. Zero is the widest.
func (c filterCurve) code(mhz int) uint8 {
	if mhz == 0 {
		return 0
	}
	return uint8(min(max((c.scale/mhz-c.offset+5)/10, 0), c.max))
}
