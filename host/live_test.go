package host

import (
	"slices"
	"testing"

	"github.com/hybridgroup/tinysdr"
)

func TestStopSpectrum(t *testing.T) {
	c := connect(t, &toneRadio{})
	for range 3 {
		frames := 0
		err := c.SpectrumFrames(SpectrumOptions{Bins: 256, Rate: tinysdr.Rate80M, Duration: UntilStopped},
			func(s *Spectrum) error {
				if frames++; frames == 3 {
					return ErrStop
				}
				return nil
			})
		if err != nil || frames != 3 {
			t.Fatalf("%d frames: %v", frames, err)
		}
		if err := c.SetFrequency(2440); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.Spectrum(SpectrumOptions{Bins: 256, Duration: UntilStopped}); err == nil {
		t.Error("a combined spectrum without an end")
	}
}

func TestStopStream(t *testing.T) {
	c := connectStream(t, &streamRadio{})
	for range 3 {
		calls := 0
		_, err := c.Stream(StreamOptions{Decimation: 64, Bits: 8, Duration: UntilStopped},
			func(uint64, []complex64) error {
				if calls++; calls == 3 {
					return ErrStop
				}
				return nil
			})
		if err != nil || calls != 3 {
			t.Fatalf("%d calls: %v", calls, err)
		}
		if err := c.SetFrequency(2440); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCapsAndRange(t *testing.T) {
	c := connect(t, &toneRadio{})
	if caps, err := c.Caps(); err != nil || !slices.Contains(caps, "SPEC") || slices.Contains(caps, "IQS") {
		t.Errorf("caps %v %v", caps, err)
	}
	if low, high, err := c.Range(); err != nil || low != 100 || high != 6000 {
		t.Errorf("range %d to %d %v", low, high, err)
	}
}
