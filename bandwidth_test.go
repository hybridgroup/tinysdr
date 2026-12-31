package tinysdr

import (
	"math"
	"testing"
)

func TestFilterCode(t *testing.T) {
	for _, test := range []struct {
		name     string
		curve    filterCurve
		min, max int
		measured map[int]float64 // -3 dB widths by code
	}{
		{"ESP32", filterESP32, 12, 67, map[int]float64{16: 45.6, 24: 38.4, 32: 31.6, 48: 24.4, 64: 19.4, 78: 16.9, 96: 14.1, 127: 11.2}},
		{"C3", filterC3, 13, 60, map[int]float64{0: 60.2, 4: 47.7, 8: 42.5, 16: 30.2, 29: 21.7, 45: 16.2, 60: 13.0}},
		{"C5", filterC5, 11, 23, map[int]float64{8: 20.7, 20: 17.1, 40: 13.6, 63: 10.6}},
		{"C5 wide", filterC5Wide, 24, 44, map[int]float64{0: 44.2, 8: 39.6, 20: 32.4, 40: 25.1, 63: 19.8}},
		{"C6", filterC6, 12, 60, map[int]float64{1: 58.1, 2: 55.3, 4: 49.4, 8: 42.5, 16: 30.2, 29: 21.1, 63: 11.9}},
		{"S3", filterS3, 13, 69, map[int]float64{1: 64, 2: 61.6, 4: 54.4, 8: 45, 16: 32.5, 22: 27.2, 29: 23.1, 45: 17.2, 63: 13.1}},
	} {
		for code, mhz := range test.measured {
			got := float64(test.curve.scale) / float64(code*10+test.curve.offset)
			if math.Abs(got-mhz) > mhz*0.06 {
				t.Errorf("%s code %d: got %.1f MHz, want about %v", test.name, code, got, mhz)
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
