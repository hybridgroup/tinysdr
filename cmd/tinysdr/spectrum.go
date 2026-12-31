package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/host"
)

const (
	chartRows  = 40
	chartWidth = 50
)

type spectrumOptions struct {
	freq, bins int
	rate       uint
	peak       bool
	time       time.Duration
	output     string
}

func (o *spectrumOptions) register(fs *flag.FlagSet) {
	fs.IntVar(&o.freq, "freq", 0, "tune to this frequency in MHz first, 0 keeps the current one")
	fs.IntVar(&o.bins, "bins", 1024, "number of frequencies, 256, 512, 1024 or 2048")
	fs.UintVar(&o.rate, "rate", 0, "rate code such as 0=80 or 1=40 MS/s, tinysdr info lists all")
	fs.BoolVar(&o.peak, "peak", false, "keep the maximum power, not the average")
	fs.DurationVar(&o.time, "time", time.Second, "how long to measure")
	fs.StringVar(&o.output, "o", "", "output file, .csv, instead of a chart")
}

func (o *spectrumOptions) run(c *host.Client, out io.Writer) error {
	if o.output != "" && filepath.Ext(o.output) != ".csv" {
		return fmt.Errorf("unknown file type %q, use .csv", filepath.Ext(o.output))
	}
	if o.rate > math.MaxUint8 {
		return fmt.Errorf("rate code %d is too large", o.rate)
	}
	if o.freq != 0 {
		if err := c.SetFrequency(o.freq); err != nil {
			return err
		}
	}
	s, err := c.Spectrum(host.SpectrumOptions{
		Bins: o.bins, Rate: tinysdr.Rate(o.rate), Peak: o.peak, Duration: o.time,
	})
	if err != nil {
		return err
	}
	if o.output == "" {
		chart(out, s)
	} else if err := saveCSV(o.output, s); err != nil {
		return err
	}
	best := strongest(s)
	fmt.Fprintf(out, "%d FFTs from %d captures, strongest %.2f MHz at %.1f dBFS\n",
		s.FFTs, s.Captures, s.MHz(best), s.Power[best])
	if o.output != "" {
		fmt.Fprintf(out, "Wrote %d bins to %s\n", len(s.Power), o.output)
	}
	return nil
}

// strongest skips the center, where the receiver can have a false peak.
func strongest(s *host.Spectrum) int {
	best, center := 0, len(s.Power)/2
	for i, p := range s.Power {
		if p > s.Power[best] && (i < center-1 || i > center+1) {
			best = i
		}
	}
	return best
}

// chart prints the strongest bin of each group as a bar.
func chart(out io.Writer, s *host.Spectrum) {
	rows := make([]float64, chartRows)
	first := func(row int) int { return row * len(s.Power) / chartRows }
	low, high := math.Inf(1), math.Inf(-1)
	for row := range rows {
		rows[row] = math.Inf(-1)
		for _, p := range s.Power[first(row):first(row+1)] {
			rows[row] = max(rows[row], p)
		}
		low, high = min(low, rows[row]), max(high, rows[row])
	}
	fmt.Fprintln(out, "    MHz   dBFS")
	for row, p := range rows {
		width := 1
		if high > low {
			width += int(math.Round((p - low) / (high - low) * (chartWidth - 1)))
		}
		fmt.Fprintf(out, "%7.1f %6.1f %s\n", s.MHz(first(row)), p, strings.Repeat("#", width))
	}
}

func saveCSV(name string, s *host.Spectrum) error {
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	fmt.Fprintln(w, "mhz,dbfs")
	for i, p := range s.Power {
		fmt.Fprintf(w, "%.6f,%.2f\n", s.MHz(i), p)
	}
	err = w.Flush()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
