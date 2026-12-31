package host

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/protocol"
	"github.com/hybridgroup/tinysdr/spectrum"
)

// toneRadio receives a full scale tone at 1/8 of the sample rate above the center.
type toneRadio struct {
	fakeRadio
	work spectrum.Workspace
}

func (r *toneRadio) Workspace() *spectrum.Workspace { return &r.work }

func (r *toneRadio) Capture(n int, _ tinysdr.Rate) ([]tinysdr.Sample, time.Duration, error) {
	s := make([]tinysdr.Sample, n)
	for i := range s {
		sin, cos := math.Sincos(2 * math.Pi * float64(i%8) / 8)
		re, im := int(math.Round(511*cos)), int(math.Round(-511*sin))
		s[i] = tinysdr.Sample(re&0x3ff | im&0x3ff<<10)
	}
	return s, 205 * time.Microsecond, nil
}

func TestSpectrum(t *testing.T) {
	c := connect(t, &toneRadio{})
	if err := c.SetFrequency(2440); err != nil {
		t.Fatal(err)
	}
	for _, bins := range []int{256, 512, 1024, 2048} {
		for _, peak := range []bool{false, true} {
			s, err := c.Spectrum(SpectrumOptions{Bins: bins, Rate: tinysdr.Rate40M, Peak: peak, Duration: 20 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			best := 0
			for i, p := range s.Power {
				if p > s.Power[best] {
					best = i
				}
			}
			if s.MHz(best) != 2445 || math.Abs(s.Power[best]) > 0.5 {
				t.Errorf("%d bins: tone at %v MHz, %.1f dBFS", bins, s.MHz(best), s.Power[best])
			}
			if len(s.Power) != bins || s.Rate != 40e6 || s.FFTs != s.Captures*(16380/bins) || s.MHz(0) != 2420 {
				t.Errorf("%d bins: got %d bins, rate %d, %d captures, %d FFTs", bins, len(s.Power), s.Rate, s.Captures, s.FFTs)
			}
		}
	}
	if err := c.SetFrequency(2412); err != nil {
		t.Errorf("after a spectrum: %v", err)
	}
}

func TestSpectrumErrors(t *testing.T) {
	o := SpectrumOptions{Bins: 256, Duration: time.Second}
	const head = "SPEC 256 80000000 16380 2412\n"
	for _, tt := range []struct {
		reply string
		want  error
	}{
		{"ERR command\n", DeviceError("command")},
		{"SPEC 512 80000000 16380 2412\n", ErrReply},
		{head + "SPECEND 2 0 0 0 0 0 0 0 0 0 0 0\n", DeviceError("spectrum status 2")},
		{head + "SPECEND 0 0 0 0 0 0 0 0 0 0 0 0\n", ErrReply},
		{head + "SPECEND 0\n", ErrReply},
		{head + strings.Repeat("x", 288), protocol.ErrFrame},
	} {
		c := script(t, func(string) string { return tt.reply })
		if _, err := c.Spectrum(o); !errors.Is(err, tt.want) {
			t.Errorf("%.60q: got %v, want %v", tt.reply, err, tt.want)
		}
	}
	if _, err := connect(t, &toneRadio{}).Spectrum(SpectrumOptions{Bins: 256}); err == nil {
		t.Error("no error without a duration")
	}
}
