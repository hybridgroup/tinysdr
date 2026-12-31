//go:build esp32 || esp32c3 || esp32c6 || esp32s3

package tinysdr

// extern int set_chanfreq(int mhz, int second);
import "C"

// Rates are the sample rates that Capture accepts.
var Rates = [...]Rate{Rate80M, Rate40M, Rate16M}

func controlDivider(rate Rate) (bits uint32, ok bool) {
	switch rate {
	case Rate80M:
		return 0, true
	case Rate40M:
		return controlDiv2, true
	case Rate16M:
		return controlDiv5, true
	}
	return 0, false
}

// filterFor returns the filter curve for a bandwidth. These chips have only one.
func filterFor(int) filterCurve { return filterCodes }

// tune calibrates on the nearest WiFi channel, then programs the PLL.
func tune(mhz int) {
	p := planLO(mhz)
	setDivider(false)
	C.set_chanfreq(C.int(p.channelMHz), 0)
	if p.pllMHz != 0 {
		setPLL(p.pllMHz, p.pllKHz)
	}
	receiveOnly()
	setDivider(p.divider)
}

// setDivider switches the LO between the normal and the 5/6 divider.
// See CKGEN in esp-sdr docs/rx-controls.md, LO plan.
func setDivider(on bool) {
	old := readReg(dividerBlock, dividerHost, dividerReg)
	v := old &^ dividerBit
	if on {
		v |= dividerBit
	}
	if v != old {
		writeReg(dividerBlock, dividerHost, dividerReg, v)
	}
}
