package server

import (
	"errors"
	"fmt"
	"slices"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/host"
	"github.com/hybridgroup/tinysdr/protocol"
	"github.com/hybridgroup/tinysdr/spectrum"
)

// Modes select where the data comes from.
const (
	modeSpectrum = "spectrum" // the board calculates the spectra
	modeIQ       = "iq"       // bursts of raw samples
	modeStream   = "stream"   // samples without gaps
)

const (
	maxBins = 4096
	// streamOffset is how far the center of a stream is above the receiver frequency, in MHz.
	streamOffset = 4
	// autoGain selects hardware AGC.
	autoGain = -1
)

// Settings are what the page can change.
type Settings struct {
	Mode       string `json:"mode"`
	Freq       int    `json:"freq"`      // MHz
	Gain       int    `json:"gain"`      // index, or -1 for AGC
	Bandwidth  int    `json:"bandwidth"` // MHz, 0 is the widest
	Rate       int    `json:"rate"`      // samples per second, not for streams
	Bins       int    `json:"bins"`
	Peak       bool   `json:"peak"`
	Bits       int    `json:"bits"` // for I and for Q of raw samples
	Decimation int    `json:"decimation"`
	StreamBits int    `json:"streamBits"`
	Paused     bool   `json:"paused"`
}

// Device is what the page needs to know about the receiver.
type Device struct {
	Family     string          `json:"family"`
	MaxSamples int             `json:"maxSamples"`
	Build      protocol.Build  `json:"build"`
	Limits     protocol.Limits `json:"limits"`
	MinMHz     int             `json:"minMHz"`
	MaxMHz     int             `json:"maxMHz"`
	Modes      []string        `json:"modes"`
}

func readDevice(c *host.Client) (*Device, error) {
	info, err := c.Info()
	if err != nil {
		return nil, err
	}
	d := &Device{Family: info.Family, MaxSamples: info.MaxSamples}
	if d.Limits, err = c.Limits(); err != nil {
		return nil, err
	}
	d.Limits.Rates = slices.DeleteFunc(d.Limits.Rates, func(hz int) bool { _, ok := rateCode(hz); return !ok })
	if len(d.Limits.Rates) == 0 {
		return nil, errors.New("the receiver has no known sample rate")
	}
	if d.Build, err = c.Build(); err != nil {
		return nil, err
	}
	if d.MinMHz, d.MaxMHz, err = c.Range(); err != nil {
		return nil, err
	}
	caps, err := c.Caps()
	if err != nil {
		return nil, err
	}
	if slices.Contains(caps, "SPEC") {
		d.Modes = append(d.Modes, modeSpectrum)
	}
	d.Modes = append(d.Modes, modeIQ)
	if slices.Contains(caps, "IQS") {
		d.Modes = append(d.Modes, modeStream)
	}
	return d, nil
}

func rateCode(hz int) (tinysdr.Rate, bool) {
	for code := range tinysdr.Rate(255) {
		if hz != 0 && code.Hz() == hz {
			return code, true
		}
	}
	return 0, false
}

// fit changes settings that the receiver does not have.
func (s *Settings) fit(d *Device) {
	if !slices.Contains(d.Modes, s.Mode) {
		s.Mode = d.Modes[0]
	}
	if !slices.Contains(d.Limits.Rates, s.Rate) {
		s.Rate = slices.Max(d.Limits.Rates)
	}
	if !slices.Contains(d.Limits.Bits, s.Bits) && len(d.Limits.Bits) > 0 {
		s.Bits = d.Limits.Bits[0]
	}
	if s.Gain != autoGain {
		s.Gain = min(max(s.Gain, d.Limits.Gain[0]), d.Limits.Gain[1])
	}
	if b := d.Limits.Bandwidth; b == nil {
		s.Bandwidth = 0
	} else if s.Bandwidth != 0 {
		s.Bandwidth = min(max(s.Bandwidth, b[0]), b[1])
	}
	s.Freq = min(max(s.Freq, d.MinMHz+streamOffset), d.MaxMHz)
	s.fitBins()
}

// fitBins reduces the bins to what the mode has.
func (s *Settings) fitBins() {
	if s.Mode == modeSpectrum {
		s.Bins = min(s.Bins, spectrum.MaxBins)
	}
}

// check returns an error for settings that the receiver does not have.
func (s *Settings) check(d *Device) error {
	l := &d.Limits
	lowest, most := d.MinMHz, maxBins
	switch s.Mode {
	case modeStream:
		lowest += streamOffset
	case modeSpectrum:
		most = spectrum.MaxBins
	}
	switch {
	case !slices.Contains(d.Modes, s.Mode):
		return fmt.Errorf("the receiver has no mode %q", s.Mode)
	case s.Freq < lowest || s.Freq > d.MaxMHz:
		return fmt.Errorf("frequency must be from %d to %d MHz", lowest, d.MaxMHz)
	case s.Gain != autoGain && (s.Gain < l.Gain[0] || s.Gain > l.Gain[1]):
		return fmt.Errorf("gain must be from %d to %d, or -1 for AGC", l.Gain[0], l.Gain[1])
	case s.Bandwidth != 0 && l.Bandwidth == nil:
		return errors.New("the receiver has a fixed bandwidth")
	case s.Bandwidth != 0 && (s.Bandwidth < l.Bandwidth[0] || s.Bandwidth > l.Bandwidth[1]):
		return fmt.Errorf("bandwidth must be from %d to %d MHz, or 0", l.Bandwidth[0], l.Bandwidth[1])
	case !slices.Contains(l.Rates, s.Rate):
		return fmt.Errorf("the receiver has no rate of %d", s.Rate)
	case s.Bins < spectrum.MinBins || s.Bins > most || s.Bins&(s.Bins-1) != 0:
		return fmt.Errorf("bins must be a power of two from %d to %d", spectrum.MinBins, most)
	case !slices.Contains(l.Bits, s.Bits):
		return fmt.Errorf("the receiver has no captures with %d bits", s.Bits)
	case s.Decimation < 64 || s.Decimation > 1024 || s.Decimation&(s.Decimation-1) != 0:
		return errors.New("decimation must be a power of two from 64 to 1024")
	case s.StreamBits != 4 && s.StreamBits != 8 && s.StreamBits != 16:
		return errors.New("stream bits must be 4, 8 or 16")
	}
	return nil
}
