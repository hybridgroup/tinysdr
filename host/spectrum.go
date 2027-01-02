package host

import (
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/protocol"
)

// SpectrumOptions are the settings of a spectrum.
type SpectrumOptions struct {
	Bins     int // 256, 512, 1024 or 2048
	Rate     tinysdr.Rate
	Peak     bool          // keep the maximum, not the mean
	Duration time.Duration // at least 1 ms, or UntilStopped for SpectrumFrames
}

// Spectrum is the power over a range of frequencies.
type Spectrum struct {
	CenterMHz int
	Rate      int       // samples per second, which is also the width in Hz
	Power     []float64 // dBFS, from the lowest to the highest frequency
	Captures  int
	FFTs      int
}

// MHz returns the frequency of Power[i].
func (s *Spectrum) MHz(i int) float64 {
	n := len(s.Power)
	return float64(s.CenterMHz) + float64(i-n/2)*float64(s.Rate)/float64(n)/1e6
}

// Spectrum measures for the given duration and combines the result.
func (c *Client) Spectrum(o SpectrumOptions) (*Spectrum, error) {
	if o.Duration == UntilStopped {
		return nil, errors.New("host: a combined spectrum needs a duration")
	}
	s := &Spectrum{}
	sums := make([]float64, o.Bins)
	err := c.SpectrumFrames(o, func(f *Spectrum) error {
		s.CenterMHz, s.Rate = f.CenterMHz, f.Rate
		s.Captures += f.Captures
		s.FFTs += f.FFTs
		for i, db := range f.Power {
			p := math.Pow(10, db/10)
			if o.Peak {
				sums[i] = max(sums[i], p)
			} else {
				sums[i] += p * float64(f.FFTs)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.FFTs == 0 {
		return nil, fmt.Errorf("%w: no spectrum frames", ErrReply)
	}
	for i, p := range sums {
		if !o.Peak {
			p /= float64(s.FFTs)
		}
		sums[i] = 10 * math.Log10(p)
	}
	s.Power = sums
	return s, nil
}

// SpectrumFrames calls receive with the spectrum of each capture. It is only valid
// during the call. Return ErrStop to end early.
func (c *Client) SpectrumFrames(o SpectrumOptions, receive func(*Spectrum) error) error {
	ms, err := milliseconds(o.Duration)
	if err != nil {
		return err
	}
	detector := 0
	if o.Peak {
		detector = 1
	}
	rest, err := c.query(fmt.Sprintf("SPEC %d 1 1 %d %d %d", ms, detector, o.Rate, o.Bins), "SPEC ")
	if err != nil {
		return err
	}
	s := &Spectrum{Captures: 1}
	var bins, samples int
	if _, err := fmt.Sscanf(rest, "%d %d %d %d", &bins, &s.Rate, &samples, &s.CenterMHz); err != nil || bins != o.Bins {
		return fmt.Errorf("%w: %q", ErrReply, rest)
	}

	s.Power = make([]float64, bins)
	frame := make([]byte, protocol.SpectrumHeaderSize+bins+4)
	var stop stopper
	for {
		tag, err := c.r.Peek(4)
		if err != nil {
			return err
		}
		if string(tag) == "SPEC" {
			break
		}
		if _, err := io.ReadFull(c.r, frame); err != nil {
			return err
		}
		header, codes, err := protocol.ParseSpectrumFrame(frame)
		if err != nil {
			return err
		}
		if stop.active() {
			continue
		}
		s.FFTs = int(header.FFTs)
		for i := range s.Power {
			// The receiver stores Q negated, so its bins go down in frequency.
			s.Power[i] = protocol.PowerDBFS(codes[(bins/2-i+bins)%bins])
		}
		if err := stop.check(c, receive(s)); err != nil {
			return err
		}
	}
	return c.finish("SPECEND", "spectrum", &stop)
}
