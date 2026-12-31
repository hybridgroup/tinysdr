package tinysdr

import "testing"

func TestSample(t *testing.T) {
	tests := []struct {
		word Sample
		i, q int16
		gain uint8
	}{
		{0, 0, 0, 0},
		{0x000001ff, 511, 0, 0},
		{0x00000200, -512, 0, 0},
		{0x000003ff, -1, 0, 0},
		{0x0007fc00, 0, 511, 0},
		{0x00080000, 0, -512, 0},
		{0xfff00000, 0, 0, 255},
		{0x04cffc01, 1, -1, 76},
	}
	for _, tt := range tests {
		i, q := tt.word.IQ()
		if i != tt.i || q != tt.q || tt.word.Gain() != tt.gain {
			t.Errorf("%#08x: got %d %d %d, want %d %d %d", uint32(tt.word), i, q, tt.word.Gain(), tt.i, tt.q, tt.gain)
		}
	}
}
