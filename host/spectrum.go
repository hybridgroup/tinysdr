package host

import (
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/protocol"
)

// SpectrumOptions are the settings of a spectrum.
type SpectrumOptions struct {
	Bins     int // 256, 512, 1024 or 2048
	Rate     tinysdr.Rate
	Peak     bool          // keep the maximum, not the mean
	Duration time.Duration // at least 1 ms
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
	ms := o.Duration.Milliseconds()
	if ms < 1 {
		return nil, fmt.Errorf("host: spectrum duration %v is too short", o.Duration)
	}
	detector := 0
	if o.Peak {
		detector = 1
	}
	rest, err := c.query(fmt.Sprintf("SPEC %d 1 1 %d %d %d", ms, detector, o.Rate, o.Bins), "SPEC ")
	if err != nil {
		return nil, err
	}
	s := &Spectrum{}
	var bins, samples int
	if _, err := fmt.Sscanf(rest, "%d %d %d %d", &bins, &s.Rate, &samples, &s.CenterMHz); err != nil || bins != o.Bins {
		return nil, fmt.Errorf("%w: %q", ErrReply, rest)
	}

	sums := make([]float64, bins)
	frame := make([]byte, protocol.SpectrumHeaderSize+bins+4)
	for {
		tag, err := c.r.Peek(4)
		if err != nil {
			return nil, err
		}
		if string(tag) == "SPEC" {
			break
		}
		if _, err := io.ReadFull(c.r, frame); err != nil {
			return nil, err
		}
		header, codes, err := protocol.ParseSpectrumFrame(frame)
		if err != nil {
			return nil, err
		}
		s.Captures++
		s.FFTs += int(header.FFTs)
		for i := range sums {
			// The receiver stores Q negated, so its bins go down in frequency.
			p := math.Pow(10, protocol.PowerDBFS(codes[(bins/2-i+bins)%bins])/10)
			if o.Peak {
				sums[i] = max(sums[i], p)
			} else {
				sums[i] += p * float64(header.FFTs)
			}
		}
	}
	end, err := c.readLine()
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(end)
	if len(fields) != 13 || fields[0] != "SPECEND" {
		return nil, fmt.Errorf("%w: %q", ErrReply, end)
	}
	if fields[1] != "0" {
		return nil, DeviceError("spectrum status " + fields[1])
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
