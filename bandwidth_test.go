package tinysdr

import "testing"

func TestFilterCode(t *testing.T) {
	for _, test := range []struct {
		name     string
		curve    filterCurve
		min, max int
		measured map[int]float64 // -3 dB widths by code
	}{
		{"ESP32", filterESP32, 12, 67, map[int]float64{16: 45.6, 24: 38.4, 32: 31.6, 48: 24.4, 64: 19.4, 78: 16.9, 96: 14.1, 127: 11.2}},
		{"C3", filterC3, 13, 60, map[int]float64{0: 60.2, 4: 47.7, 8: 42.5, 16: 30.2, 29: 21.7, 45: 16.2, 60: 13.0}},
		{"C6", filterC6, 12, 60, map[int]float64{1: 58.1, 2: 55.3, 4: 49.4, 8: 42.5, 16: 30.2, 29: 21.1, 63: 11.9}},
		{"S3", filterS3, 13, 69, map[int]float64{1: 64, 2: 61.6, 4: 54.4, 8: 45, 16: 32.5, 22: 27.2, 29: 23.1, 45: 17.2, 63: 13.1}},
	} {
		for code, mhz := range test.measured {
			// 7-bit codes are twice as fine.
			tolerance := (test.curve.max + 1) / 32
			if got := int(test.curve.code(int(mhz + 0.5))); got < code-tolerance || got > code+tolerance {
				t.Errorf("%s %v MHz: got code %d, want about %d", test.name, mhz, got, code)
			}
		}
		if got := test.curve.code(0); got != 0 {
			t.Errorf("%s widest: got code %d", test.name, got)
		}
		for mhz := test.min; mhz < test.max; mhz++ {
			if a, b := test.curve.code(mhz), test.curve.code(mhz+1); a < b || int(a) > test.curve.max {
				t.Errorf("%s %d MHz: code %d then %d", test.name, mhz, a, b)
			}
		}
	}
}
