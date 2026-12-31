package tinysdr

import "testing"

func TestPlanLO(t *testing.T) {
	tests := []struct {
		mhz  int
		want loPlan
	}{
		{2412, loPlan{channelMHz: 2412}},
		{2437, loPlan{channelMHz: 2437}},
		{2472, loPlan{channelMHz: 2472}},
		{2414, loPlan{channelMHz: 2412, pllMHz: 2414}},
		{2415, loPlan{channelMHz: 2417, pllMHz: 2415}},
		{2484, loPlan{channelMHz: 2472, pllMHz: 2484}},
		{2210, loPlan{channelMHz: 2412, pllMHz: 2210}},
		{2209, loPlan{channelMHz: 2472, pllMHz: 2650, pllKHz: 800, divider: true}},
		{2010, loPlan{channelMHz: 2412, pllMHz: 2412, divider: true}},
		{2001, loPlan{channelMHz: 2412, pllMHz: 2401, pllKHz: 200, divider: true}},
		{1842, loPlan{channelMHz: 2412, pllMHz: 2210, pllKHz: 400, divider: true}},
		{1841, loPlan{channelMHz: 2412, pllMHz: 1841}},
		{100, loPlan{channelMHz: 2412, pllMHz: 100}},
		{6000, loPlan{channelMHz: 2472, pllMHz: 6000}},
	}
	for _, tt := range tests {
		if got := planLO(tt.mhz); got != tt.want {
			t.Errorf("%d: got %+v, want %+v", tt.mhz, got, tt.want)
		}
	}
}
