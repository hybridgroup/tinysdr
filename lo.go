package tinysdr

// Tuning range that SetFrequency accepts. The PLL does not lock at every
// frequency in it.
const (
	MinMHz = 100
	MaxMHz = 6000
)

// DefaultMHz is the frequency after Enable.
const DefaultMHz = 2412

// loPlan is how to program the PLL for a receive frequency.
type loPlan struct {
	channelMHz int  // WiFi channel for the PHY calibration
	pllMHz     int  // PLL frequency, zero to stay on the channel
	pllKHz     int  // added to pllMHz
	divider    bool // the PLL runs at 6/5 of the receive frequency
}

// planLO follows the LO plan for the ESP32-C3, ESP32-C6 and ESP32-S3 in
// https://github.com/ESPARGOS/esp-sdr/blob/main/docs/rx-controls.md
func planLO(mhz int) loPlan {
	p := loPlan{pllMHz: mhz}
	if mhz >= 1842 && mhz <= 2209 {
		p.divider = true
		p.pllMHz = mhz * 6 / 5
		p.pllKHz = mhz * 6 % 5 * 200
	}
	channel := min(max((p.pllMHz-2407+2)/5, 1), 13)
	p.channelMHz = 2407 + 5*channel
	if !p.divider && p.pllMHz == p.channelMHz {
		p.pllMHz = 0
	}
	return p
}
