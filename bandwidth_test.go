package tinysdr

import "testing"

func TestFilterCode(t *testing.T) {
	// Measured -3 dB widths by code.
	measured := map[int]float64{0: 60.2, 4: 47.7, 8: 42.5, 16: 30.2, 29: 21.7, 45: 16.2, 60: 13.0}
	for code, mhz := range measured {
		if got := int(filterCode(int(mhz + 0.5))); got < code-2 || got > code+2 {
			t.Errorf("%v MHz: got code %d, want about %d", mhz, got, code)
		}
	}
	if got := filterCode(0); got != 0 {
		t.Errorf("widest: got code %d", got)
	}
	for mhz := MinBandwidth; mhz < MaxBandwidth; mhz++ {
		if a, b := filterCode(mhz), filterCode(mhz+1); a < b || a > 63 {
			t.Errorf("%d MHz: code %d then %d", mhz, a, b)
		}
	}
}
